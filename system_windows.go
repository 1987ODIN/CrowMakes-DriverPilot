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
func openItem(file string) {
	shellDLL.NewProc("ShellExecuteW").Call(0, ptr(wide("open")), ptr(wide(file)), 0, 0, 1)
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
func install(ctx context.Context, owner uintptr, r Row, root string) (string, error) {
	if !r.CanInstall || r.Package.Key != r.Key || (!allowedZIP(r.Package.URL) && !gpuURL(r.Package.URL, r.Key)) {
		return "", errors.New("seleção não elegível")
	}
	var code uint32
	var err error
	if r.Key == "chipset" || r.Key == "me" || r.Key == "dtt" {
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
			return "", errors.New("sem instalador Intel inequívoco. O pacote ficou extraído")
		}
		if err = signedIntel(ctx, files[0]); err != nil {
			return "", err
		}
		if !ask(owner, "Instalador Intel", r.Name+" "+r.New+"\n\nAbrir o instalador oficial assinado pela Intel? Confere os componentes propostos antes de continuar.") {
			return "Instalação cancelada", nil
		}
		code, err = startAndWait(owner, "open", files[0])
	} else {
		inf, cat, e := findINF(root, r)
		if e != nil {
			return "", e
		}
		if e = verifyINF(inf, cat); e != nil {
			return "", e
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		code, err = startAndWait(owner, "runas", filepath.Join(sysfolder(), "pnputil.exe"), "/add-driver", inf, "/install")
	}
	if err != nil {
		return "", err
	}
	switch code {
	case 3010, 1641:
		return "O Windows pediu um reinício. Confirma a versão depois.", nil
	case 0:
	default:
		return "", fmt.Errorf("o instalador devolveu o código %d", code)
	}
	after, e := inventory(ctx)
	if e == nil && after.supported() {
		if r.Key == "nvidia" || r.Key == "amd" {
			for _, d := range after.Devices {
				if d.Name == r.Driver.Name && valid(d.Version) && cmp(d.Version, r.Driver.Version) > 0 {
					return "Versão " + d.Version + " confirmada no Windows", nil
				}
			}
		}
		for _, a := range msiRows(View{Inv: after, Catalog: map[string]Package{r.Key: r.Package}, Live: true}) {
			if same(a.Current, r.New) {
				return "Versão " + r.New + " confirmada no Windows", nil
			}
		}
	}
	return "Pedido concluído, mas a versão ativa não foi confirmada. Volta a verificar após reiniciar.", nil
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
	name := strings.ToLower(strings.TrimSpace(string(data)))
	if key == "nvidia" && name == "nvidia corporation" || key == "amd" && (name == "advanced micro devices, inc." || name == "advanced micro devices inc." || name == "advanced micro devices, inc") {
		return nil
	}
	return errors.New("editor da assinatura diferente do fabricante da gráfica")
}
