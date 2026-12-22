package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const biosURL = "https://www.msi.com/api/v1/product/support/panel?product=PRO-Z790-A-MAX-WIFI&type=bios"
const biosPage = "https://www.msi.com/Motherboard/PRO-Z790-A-MAX-WIFI/support#bios"
const flashGuide = "https://www.msi.com/support/technical_details/MB_BIOS_Update"
const manualURL = "https://download.msi.com/archive/mnu_exe/mb/PROZ790-AMAXWIFI_EN.pdf#page=55"

type BIOS struct {
	Package
	Local, Status string
	Ready         bool
}
type USB struct {
	Drive, FS, Label, Unique string
	Free, Size               int64
}

var biosPattern = rx("^7E07vM[0-9A-Z]$")
var biosLocal = rx("^(?:E7E07IMS[.]|7E07v)?M[.]?([A-Z0-9])0?$")
var biosPath = rx("^https://download(-2|-3)?[.]msi[.]com/bos_exe/mb/7E07vM[0-9A-Z][.]zip$")

func localBIOS(s string) string {
	a := biosLocal.FindStringSubmatch(strings.TrimSpace(s))
	if a == nil {
		return ""
	}
	return "7E07vM" + strings.ToUpper(a[1])
}
func parseBIOS(b []byte, inv Inventory) (BIOS, error) {
	result := BIOS{Local: inv.BIOS}
	if !inv.supported() {
		return result, errors.New("é necessária a identificação exata da placa")
	}
	var panel struct {
		Status struct{ Code int }
		Result struct {
			Category, Title string
			Downloads       map[string]json.RawMessage
		}
	}
	if json.Unmarshal(b, &panel) != nil || panel.Status.Code != 200 || panel.Result.Category != "mb" || panel.Result.Title != boardName {
		return result, errors.New("modelo de BIOS diferente")
	}
	var entries []map[string]any
	if json.Unmarshal(panel.Result.Downloads["AMI BIOS"], &entries) != nil {
		return result, errors.New("lista de BIOS inválida")
	}
	current := localBIOS(inv.BIOS)
	known := ""
	for _, m := range entries {
		str := func(k string) string { return strings.TrimSpace(fmt.Sprint(m[k])) }
		v, dt, link, hash := str("download_version"), str("download_release"), str("download_url"), shaPattern.FindStringSubmatch(str("download_sha256"))
		if !biosPattern.MatchString(v) || !biosPath.MatchString(link) || !strings.HasSuffix(link, "/"+v+".zip") || len(hash) != 2 {
			continue
		}
		if _, err := time.Parse("2006-01-02", dt); err != nil {
			continue
		}
		if strings.EqualFold(current, v) {
			known = dt
		}
		if dt > result.Released {
			result.Package = Package{Key: "bios", Title: "AMI BIOS", URL: link, Version: v, Released: dt, SHA: strings.ToLower(hash[1])}
		}
	}
	if result.Version == "" {
		return result, errors.New("nenhuma versão estável validada")
	}
	switch {
	case known == "":
		result.Status = "Versão local não reconhecida. Confirma o modelo e a versão na UEFI."
	case strings.EqualFold(result.Version, current):
		result.Status = "A BIOS instalada corresponde à versão estável mais recente."
	case known < result.Released && strings.ToUpper(result.Version) > strings.ToUpper(current):
		result.Status = "Atualização estável disponível"
		result.Ready = true
	default:
		result.Status = "Ordem das versões inconclusiva. Cópia desativada."
	}
	return result, nil
}
func readBIOS(ctx context.Context, inv Inventory) (BIOS, error) {
	if !inv.supported() {
		return BIOS{}, errors.New("modelo não suportado")
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	resp, err := request(ctx, biosURL)
	if err != nil {
		return BIOS{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return BIOS{}, err
	}
	return parseBIOS(b, inv)
}
func pickImage(root string, b BIOS) (string, error) {
	if !biosPattern.MatchString(b.Version) {
		return "", errors.New("versão inesperada")
	}
	want := "E7E07IMS." + strings.ToUpper(b.Version[len(b.Version)-2:]) + "0"
	var found string
	err := filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		if !strings.EqualFold(e.Name(), want) {
			return nil
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		if found != "" || !st.Mode().IsRegular() || st.Size() < 8<<20 || st.Size() > 128<<20 {
			return errors.New("tamanho ou número de imagens de BIOS inesperado")
		}
		found = p
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("o ficheiro %s não consta do ZIP. Cópia interrompida", want)
	}
	return found, nil
}
func usbOK(u USB) bool {
	return rx("^[D-Z]:$").MatchString(u.Drive) && u.Unique != "" && strings.EqualFold(u.FS, "FAT32") && u.Free >= 160<<20
}
func sameUSB(a, b USB) bool {
	return usbOK(a) && usbOK(b) && a.Drive == b.Drive && a.Unique == b.Unique && a.Size == b.Size
}
func copyFlash(image, root string, b BIOS) (string, error) {
	if !b.Ready || !biosPattern.MatchString(b.Version) || !strings.EqualFold(filepath.Base(image), "E7E07IMS."+b.Version[len(b.Version)-2:]+"0") {
		return "", errors.New("imagem não reconhecida")
	}
	// The destination is always a new folder. Never overwrite another image.
	dest := filepath.Join(root, b.Version)
	if err := os.Mkdir(dest, 0755); err != nil {
		return "", fmt.Errorf("não criei %s. Verifica se já existe uma pasta com esse nome ou se a pen está protegida", b.Version)
	}
	// Include the release notes supplied alongside the image, never an installer.
	entries, err := os.ReadDir(filepath.Dir(image))
	if err != nil {
		return "", err
	}
	for _, f := range entries {
		ext := strings.ToLower(filepath.Ext(f.Name()))
		if !f.Type().IsRegular() || ext != ".txt" && ext != ".pdf" {
			continue
		}
		src := filepath.Join(filepath.Dir(image), f.Name())
		if _, err = safeName(f.Name()); err != nil {
			return "", err
		}
		if _, err = copyVerified(src, dest); err != nil {
			return "", err
		}
	}
	return copyVerified(image, dest)
}
func copyVerified(image, dest string) (string, error) {
	target := filepath.Join(dest, filepath.Base(image))
	tmp := target + ".part"
	in, err := os.Open(image)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	syncErr := out.Sync()
	closeErr := out.Close()
	if err != nil || syncErr != nil || closeErr != nil {
		return "", errors.New("cópia incompleta. Não uses esta pasta")
	}
	a, e1 := digest(image)
	c, e2 := digest(tmp)
	if e1 != nil || e2 != nil || a != c {
		return "", errors.New("não consegui verificar a cópia na pen")
	}
	if _, err = os.Lstat(target); !os.IsNotExist(err) {
		return "", errors.New("o nome de destino está ocupado")
	}
	if err = os.Rename(tmp, target); err != nil {
		return "", err
	}
	got, err := digest(target)
	if err != nil || got != a {
		return "", errors.New("a leitura final da pen falhou")
	}
	return target, nil
}
