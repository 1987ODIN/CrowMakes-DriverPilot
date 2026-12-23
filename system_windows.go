package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed inventory.ps1
var inventoryPS string

//go:embed volumes.ps1
var volumesPS string

//go:embed sign.ps1
var signPS string

func sysfolder() string {
	var path [512]uint16
	n, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if n == 0 || n >= uintptr(len(path)) {
		panic("Pasta do Windows indisponível")
	}
	return syscall.UTF16ToString(path[:])
}
func powershell(ctx context.Context, script, verify string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	home := filepath.Join(sysfolder(), "WindowsPowerShell", "v1.0")
	cmd := exec.CommandContext(ctx, filepath.Join(home, "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Dir = sysfolder()
	// Only use modules from Windows PowerShell, even when run from pwsh 7.
	cmd.Env = append(os.Environ(), "PSModulePath="+filepath.Join(home, "Modules"))
	if verify != "" {
		cmd.Env = append(cmd.Env, "CROWMAKES_VERIFY_FILE="+verify)
	}
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			a := strings.TrimSpace(strings.SplitN(string(e.Stderr), "\nAt line:", 2)[0])
			if len(a) > 500 {
				a = a[:500]
			}
			if a != "" {
				return nil, errors.New(a)
			}
		}
		return nil, err
	}
	return data, nil
}
func inventory(ctx context.Context) (Inventory, error) {
	var v Inventory
	b, err := powershell(ctx, inventoryPS, "")
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("leitura do hardware incompleta (%v)", err)
	}
	return v, nil
}
func volumes(ctx context.Context) ([]USB, error) {
	var v []USB
	b, err := powershell(ctx, volumesPS, "")
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// SetupVerifyInfFileW verifies membership of this INF in its signed catalog.
// Refuse a generic Authenticode-only result or a different catalog.
func verifyINF(inf, cat string) error {
	var info struct {
		Size                     uint32
		Catalog, Signer, Version [260]uint16
		Score                    uint32
	}
	info.Size = uint32(unsafe.Sizeof(info))
	verify := syscall.NewLazyDLL(filepath.Join(sysfolder(), "setupapi.dll")).NewProc("SetupVerifyInfFileW")
	if err := verify.Find(); err != nil {
		return err
	}
	path, err := syscall.UTF16PtrFromString(inf)
	if err != nil {
		return err
	}
	ok, _, code := verify.Call(uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return fmt.Errorf("o Windows não validou o INF %s no catálogo (%v)", filepath.Base(inf), code)
	}
	catalog := syscall.UTF16ToString(info.Catalog[:])
	if !strings.EqualFold(filepath.Base(catalog), filepath.Base(cat)) {
		return errors.New("o catálogo assinado não corresponde ao INF")
	}
	name := strings.TrimSpace(syscall.UTF16ToString(info.Signer[:]))
	if !strings.EqualFold(name, "Microsoft Windows Hardware Compatibility Publisher") && !strings.EqualFold(name, "Microsoft Windows") {
		return fmt.Errorf("assinatura inesperada para o INF (%s)", name)
	}
	return nil
}
func signedIntel(ctx context.Context, file string) error {
	data, err := powershell(ctx, signPS, file)
	if err != nil {
		return fmt.Errorf("assinatura do instalador Intel não confirmada (%v)", err)
	}
	if strings.EqualFold(strings.TrimSpace(string(data)), "Intel Corporation") {
		return nil
	}
	return errors.New("editor da assinatura fora da lista permitida")
}

var shellDLL = syscall.NewLazyDLL("shell32.dll")

func wide(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
func ptr(p *uint16) uintptr { return uintptr(unsafe.Pointer(p)) }
func openItem(file string) bool {
	code, _, _ := shellDLL.NewProc("ShellExecuteW").Call(0, ptr(wide("open")), ptr(wide(file)), 0, 0, 1)
	return code > 32
}

type shellInfo struct {
	Size, Mask                        uint32
	Owner                             uintptr
	Verb, File, Args, Dir             *uint16
	Show                              int32
	Instance, IDList, Class, ClassKey uintptr
	Hot                               uint32
	Icon                              uintptr
	Process                           syscall.Handle
}

func startAndWait(owner uintptr, verb, path string, args ...string) (uint32, error) {
	var argv []string
	for _, arg := range args {
		argv = append(argv, syscall.EscapeArg(arg))
	}
	info := shellInfo{Mask: 0x40 | 0x100, Owner: owner, Verb: wide(verb), File: wide(path), Dir: wide(filepath.Dir(path)), Args: wide(strings.Join(argv, " ")), Show: 1}
	if verb == "runas" {
		info.Show = 0
	}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, err := shellDLL.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0, err
	}
	if info.Process == 0 {
		return 0, errors.New("o Windows não devolveu o processo")
	}
	defer syscall.CloseHandle(info.Process)
	if _, err = syscall.WaitForSingleObject(info.Process, syscall.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	err = syscall.GetExitCodeProcess(info.Process, &code)
	return code, err
}
func launchIntel(ctx context.Context, owner uintptr, r Row, root string) (uint32, error) {
	var err error
	var files []string
	names := map[string]string{"me": "SetupME.exe", "chipset": "SetupChipset.exe", "dtt": "Setup_DTT.exe"}
	err = filepath.WalkDir(root, func(p string, f os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !f.IsDir() && strings.EqualFold(f.Name(), names[r.Key]) {
			files = append(files, p)
		}
		return nil
	})
	if err != nil || len(files) != 1 {
		return 0, errors.New("sem instalador Intel inequívoco. O pacote ficou extraído")
	}
	if err = signedIntel(ctx, files[0]); err != nil {
		return 0, err
	}
	if !ask(owner, "Instalador Intel", r.Name+" "+r.New+"\n\nAbrir o instalador oficial assinado pela Intel? Confere os componentes propostos antes de continuar.") {
		return 0, errors.New("Instalação cancelada")
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	return startAndWait(owner, "open", files[0])
}
func flashUSB(ctx context.Context, want USB, b BIOS, notify Notify) (string, error) {
	if !b.Ready || !usbOK(want) {
		return "", errors.New("é necessária uma pen USB FAT32 pronta")
	}
	notify("A confirmar o modelo e a versão da BIOS…")
	inv, err := inventory(ctx)
	if err != nil {
		return "", err
	}
	live, err := readBIOS(ctx, inv)
	if err != nil {
		return "", err
	}
	if !live.Ready || live.Package != b.Package || live.Local != b.Local {
		return "", errors.New("o catálogo ou a BIOS local mudou. Volta a verificar")
	}
	temp, err := os.MkdirTemp("", "CrowMakes-MFlash-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	root, err := prepare(ctx, live.Package, temp, notify)
	if err != nil {
		return "", err
	}
	img, err := pickImage(root, live)
	if err != nil {
		return "", err
	}
	disks, err := volumes(ctx)
	if err != nil {
		return "", err
	}
	for _, vol := range disks {
		if sameUSB(want, vol) {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			notify("A copiar a imagem e a verificar a leitura na pen…")
			return copyFlash(img, vol.Drive+"\\", live)
		}
	}
	return "", errors.New("a pen mudou ou foi retirada. Confirma novamente")
}

func signGPU(ctx context.Context, file, key string) error {
	data, e := powershell(ctx, signPS, file)
	if e != nil {
		return fmt.Errorf("assinatura do fabricante não confirmada (%v)", e)
	}
	name := strings.TrimSpace(string(data))
	if verifiedVendorName(key, name) {
		return nil
	}
	return fmt.Errorf("editor da assinatura diferente do fabricante da gráfica (%q)", name)
}

func activeVersion(inv Inventory, r Row) string {
	if !inv.supported() {
		return ""
	}
	if isIntelSetup(r.Key) {
		for _, a := range msiRows(View{Inv: inv, Live: true, Catalog: map[string]Package{r.Key: r.Package}}) {
			return a.Current
		}
		return ""
	}
	for _, d := range inv.Devices {
		if d.Code == 0 && matchesDevice(r.Driver, d) && valid(d.Version) {
			return d.Version
		}
	}
	return ""
}
func afterInstall(ctx context.Context, r Row, code uint32) installResult {
	if code == 3010 || code == 1641 {
		return installResult{label: "Reiniciar", text: "Reinício necessário. Confirma a versão depois."}
	}
	pnp := !isIntelSetup(r.Key)
	if code != 0 && !(pnp && code == 259) {
		return installResult{text: fmt.Sprintf("O instalador devolveu o código %d. Verifica o dispositivo no Windows.", code)}
	}
	var current string
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			if !networkRow(r.Key) || ctx.Err() != nil {
				break
			}
			select {
			case <-ctx.Done():
				return installResult{text: "Verificação interrompida."}
			case <-time.After(4 * time.Second):
			}
		}
		inv, e := inventory(ctx)
		if e != nil {
			continue
		}
		current = activeVersion(inv, r)
		if same(current, r.New) {
			break
		}
	}
	if r.Key == "amd" || r.Key == "nvidia" {
		if valid(current) && valid(r.Driver.Version) && cmp(current, r.Driver.Version) > 0 {
			return installResult{label: "Confirmado", text: "Versão do driver de vídeo confirmada no Windows: " + current + "."}
		}
		return pnputilResult(code, current, "")
	}
	return pnputilResult(code, current, r.New)
}
func install(ctx context.Context, owner uintptr, r Row, root string, now Inventory) installResult {
	if ctx.Err() != nil || !now.supported() || !r.CanInstall || r.Package.Key != r.Key || (!allowedZIP(r.Package.URL) && !gpuURL(r.Package.URL, r.Key)) {
		return installResult{text: "Seleção não elegível ou operação interrompida."}
	}
	if isIntelSetup(r.Key) {
		code, err := launchIntel(ctx, owner, r, root)
		if err != nil {
			return installResult{text: friendlyError(err)}
		}
		return afterInstall(ctx, r, code)
	}
	candidates := []Row{r}
	if r.Key == "serial" {
		candidates = nil
		for _, d := range serialDevices(now) {
			one := now
			one.Devices = []Device{d}
			list := msiRows(View{Inv: one, Live: true, Catalog: map[string]Package{r.Key: r.Package}})
			if len(list) == 1 && list[0].CanInstall {
				candidates = append(candidates, list[0])
			}
		}
	}
	done := map[string]bool{}
	var messages []string
	hold := false
	label := ""
	nResults := 0
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			messages = append(messages, "Operação interrompida.")
			break
		}
		prefix := ""
		if r.Key == "serial" {
			prefix = candidate.Driver.Name + " — "
		}
		inf, cat, err := findINF(root, candidate)
		if err != nil {
			messages = append(messages, prefix+err.Error())
			continue
		}
		if done[inf] {
			continue
		}
		if err = verifyINF(inf, cat); err != nil {
			messages = append(messages, prefix+err.Error())
			continue
		}
		if ctx.Err() != nil {
			messages = append(messages, "Operação interrompida.")
			break
		}
		done[inf] = true
		code, err := startAndWait(owner, "runas", filepath.Join(sysfolder(), "pnputil.exe"), "/add-driver", inf, "/install")
		if err != nil {
			messages = append(messages, prefix+err.Error())
			break
		}
		result := afterInstall(ctx, candidate, code)
		messages = append(messages, prefix+result.text)
		hold = hold || result.hold
		nResults++
		if nResults == 1 {
			label = result.label
		} else if label != result.label {
			label = "Ver resultado"
		}
	}
	if len(messages) == 0 {
		return installResult{text: "Não há controladores aplicáveis."}
	}
	if nResults != len(messages) {
		label = "Ver resultado"
	}
	return installResult{text: strings.Join(messages, "\n"), hold: hold, label: label}
}
