package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bodgit/sevenzip"
)

const nvProducts = "https://www.nvidia.com/Download/API/lookupValueSearch.aspx?TypeID=3"
const nvService = "https://gfwsl.geforce.com/services_toolkit/services/com/nvidia/services/AjaxDriverService.php"
const nvidiaPage = "https://www.nvidia.com/en-us/geforce/drivers/"
const amdPage = "https://www.amd.com/en/support/download/drivers.html"

var nvDownload = rx("^https://([a-z0-9-]+[.])?download[.]nvidia[.]com/Windows/[0-9.]+/[a-z0-9._-]+[.]exe$")
var amdDownload = rx("^https://drivers[.]amd[.]com/drivers/([a-z0-9_-]+/)*[a-z0-9._-]+[.]exe$")
var amdProduct = rx("^AMD Radeon(?:\\(TM\\)|™)? RX ([5-9][0-9]{3})\\s*(XT|XTX|GRE)?$")
var amdLink = rx("https://drivers[.]amd[.]com/drivers/[a-z0-9_./-]+[.]exe")
var amdVer = rx("(?:^|[-_])([0-9]{2}[.-][0-9]{1,2}[.-][0-9]{1,2})(?:[-_]|[.]exe)")

func gpuURL(s, vendor string) bool {
	if strings.Contains(s, "..") {
		return false
	}
	if vendor == "nvidia" {
		return nvDownload.MatchString(s)
	}
	return vendor == "amd" && amdDownload.MatchString(s)
}
func gpuGet(ctx context.Context, s, vendor string, exe bool) (*http.Response, error) {
	check := func(s string) bool {
		if exe {
			return gpuURL(s, vendor)
		}
		u, e := url.Parse(s)
		if e != nil || u.User != nil || u.Scheme != "https" {
			return false
		}
		if vendor == "nvidia" {
			return u.Host == "www.nvidia.com" || u.Host == "gfwsl.geforce.com"
		}
		return vendor == "amd" && u.Host == "www.amd.com"
	}
	if !check(s) {
		return nil, errors.New("URL de fabricante inválido")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", s, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "CrowMakes-DriverPilot/"+build+" (Windows 11; x64)")
	if vendor == "amd" {
		req.Header.Set("Referer", "https://www.amd.com/")
	} else {
		req.Header.Set("Referer", nvidiaPage)
	}
	cli := http.Client{CheckRedirect: func(req *http.Request, prev []*http.Request) error {
		if !check(req.URL.String()) || len(prev) > 3 {
			return errors.New("redirecionamento bloqueado")
		}
		return nil
	}}
	res, e := cli.Do(req)
	if e != nil {
		return nil, e
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return res, nil
}
func metadata(ctx context.Context, link, vendor string) ([]byte, error) {
	r, e := gpuGet(ctx, link, vendor, false)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	return io.ReadAll(io.LimitReader(r.Body, 10<<20))
}
func normGPU(name string) string {
	name = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(name)), "NVIDIA ")
	return strings.Join(strings.Fields(name), " ")
}
func nvProduct(data []byte, name string) (string, string, error) {
	// Both attributes and child elements occur in NVIDIA lookup exports.
	body := decodeINF(data)
	if pos := strings.Index(body, "?>"); pos >= 0 && pos < 250 {
		body = body[pos+2:]
	}
	dec := xml.NewDecoder(strings.NewReader(body))
	dec.Strict = false
	num := regexp.MustCompile("^[0-9]{1,7}$")
	var a, b string
	count := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		elem, ok := tok.(xml.StartElement)
		if !ok || !strings.EqualFold(elem.Name.Local, "LookupValue") {
			continue
		}
		count++
		fields := map[string]string{}
		for _, att := range elem.Attr {
			fields[strings.ToLower(att.Name.Local)] = strings.TrimSpace(att.Value)
		}
		for {
			t, e := dec.Token()
			if e != nil {
				break
			}
			if end, ok := t.(xml.EndElement); ok && end.Name == elem.Name {
				break
			}
			if start, ok := t.(xml.StartElement); ok {
				var val string
				if dec.DecodeElement(&val, &start) == nil {
					fields[strings.ToLower(start.Name.Local)] = strings.TrimSpace(val)
				}
			}
		}
		n, e := url.QueryUnescape(fields["name"])
		if e != nil {
			continue
		}
		if normGPU(n) != normGPU(name) {
			continue
		}
		series, part := fields["parentid"], fields["value"]
		if !num.MatchString(series) || !num.MatchString(part) {
			continue
		}
		if b != "" && (part != b || series != a) {
			return "", "", errors.New("modelo NVIDIA ambíguo")
		}
		a, b = series, part
	}
	if a == "" {
		return "", "", fmt.Errorf("modelo NVIDIA sem correspondência exata (%d entradas)", count)
	}
	return a, b, nil
}
func nvPackage(data []byte) (Package, error) {
	var response struct {
		IDS []struct {
			DownloadInfo struct {
				Version, DownloadURL string
				ReleaseDateTime      any
			}
		}
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return Package{}, errors.New("resposta NVIDIA inválida")
	}
	var p Package
	for _, item := range response.IDS {
		d := item.DownloadInfo
		link, err := url.PathUnescape(d.DownloadURL)
		if err != nil || !gpuURL(link, "nvidia") || !valid(d.Version) || !strings.Contains(link, "/"+d.Version+"/") || !strings.Contains(strings.ToLower(link), "whql") || strings.Contains(strings.ToLower(link), "notebook") {
			continue
		}
		if p.Key == "" || cmp(d.Version, p.Version) > 0 {
			p = Package{Key: "nvidia", Title: "GeForce Game Ready WHQL", URL: link, Version: d.Version, Released: fmt.Sprint(d.ReleaseDateTime)}
		}
	}
	if p.Key == "" {
		return p, errors.New("sem pacote Game Ready WHQL para este modelo")
	}
	return p, nil
}
func nvDriver(ctx context.Context, d Device) (Package, error) {
	products, e := metadata(ctx, nvProducts, "nvidia")
	if e != nil {
		return Package{}, e
	}
	a, b, e := nvProduct(products, d.Name)
	if e != nil {
		return Package{}, e
	}
	q := url.Values{"func": {"DriverManualLookup"}, "psid": {a}, "pfid": {b}, "osID": {"135"}, "languageCode": {"1033"}, "beta": {"0"}, "dltype": {"-1"}, "dch": {"1"}, "qnf": {"0"}, "sort1": {"0"}, "numberOfResults": {"1"}, "upCRD": {"0"}, "isWHQL": {"1"}}
	reply, e := metadata(ctx, nvService+"?"+q.Encode(), "nvidia")
	if e != nil {
		return Package{}, e
	}
	p, e := nvPackage(reply)
	if e != nil {
		return p, fmt.Errorf("%w (série %s, produto %s)", e, a, b)
	}
	return p, nil
}
func nvMarketing(s string) string {
	p := strings.Split(s, ".")
	if !valid(s) || len(p) != 4 || len(p[2]) < 1 || len(p[3]) > 4 {
		return ""
	}
	n, _ := strconv.Atoi(p[3])
	digits := fmt.Sprintf("%04d", n)
	return p[2][len(p[2])-1:] + digits[:2] + "." + digits[2:]
}
func amdURL(n string) string {
	m := amdProduct.FindStringSubmatch(strings.TrimSpace(n))
	if m == nil {
		return ""
	}
	slug := m[1]
	if m[2] != "" {
		slug += "-" + strings.ToLower(m[2])
	}
	return "https://www.amd.com/en/support/downloads/drivers.html/graphics/radeon-rx/radeon-rx-" + m[1][:1] + "000-series/amd-radeon-rx-" + slug + ".html"
}
func amdPackage(data []byte) (Package, error) {
	var p Package
	for _, link := range amdLink.FindAllString(html.UnescapeString(string(data)), -1) {
		low := strings.ToLower(link)
		if !gpuURL(link, "amd") || !strings.Contains(low, "whql") || !strings.Contains(low, "adrenalin") || !strings.Contains(low, "win1") || strings.Contains(low, "minimalsetup") || strings.Contains(low, "win10-32") {
			continue
		}
		m := amdVer.FindStringSubmatch(link)
		if m == nil {
			continue
		}
		v := strings.ReplaceAll(m[1], "-", ".")
		if p.Key == "" || cmp(v, p.Version) > 0 {
			p = Package{Key: "amd", Title: "AMD Adrenalin WHQL", URL: link, Version: v}
		}
	}
	if p.Key == "" {
		return p, errors.New("pacote AMD WHQL não identificado")
	}
	return p, nil
}
func gpuRow(ctx context.Context, inv Inventory, d Device) (Row, bool) {
	if !inv.supported() || !strings.EqualFold(d.Class, "Display") || d.Code != 0 {
		return Row{}, false
	}
	ids := strings.ToUpper(strings.Join(d.IDs, " "))
	r := Row{Name: d.Name, Driver: d, Current: d.Version}
	var p Package
	var err error
	if strings.HasPrefix(normGPU(d.Name), "GEFORCE ") && strings.Contains(ids, "PCI\\VEN_10DE&") {
		r.Source = "NVIDIA"
		r.Key = "nvidia"
		r.Current = nvMarketing(d.Version)
		p, err = nvDriver(ctx, d)
	} else if strings.Contains(ids, "PCI\\VEN_1002&") && strings.Contains(strings.ToUpper(d.Name), "RADEON") {
		r.Source = "AMD"
		r.Key = "amd"
		r.Current = inv.Radeon
		addr := amdURL(d.Name)
		if addr == "" {
			err = errors.New("modelo Radeon sem página exata")
		} else {
			var b []byte
			b, err = metadata(ctx, addr, "amd")
			if err == nil {
				p, err = amdPackage(b)
			}
		}
	} else {
		return Row{}, false
	}
	if err != nil {
		r.Status = "Ver no site"
		r.Info = r.Source + " · " + err.Error()
		return r, true
	}
	r.Package = p
	r.New = p.Version
	r.Info = p.Title + " · Só o driver de imagem. Versão Windows " + d.Version
	if !valid(r.Current) {
		r.Status = "Verificar INF"
		r.CanSave = true
		r.CanInstall = valid(d.Version)
	} else if cmp(r.Current, r.New) < 0 {
		r.Status = "Disponível"
		r.CanSave = true
		r.CanInstall = valid(d.Version)
	} else if same(r.Current, r.New) {
		r.Status = "Mesma versão"
	} else {
		r.Status = "Manter"
	}
	return r, true
}

func verifiedVendorName(key, name string) bool {
	if len(name) > 1 && name[0] == '"' && name[len(name)-1] == '"' {
		name = name[1 : len(name)-1]
	}
	return key == "nvidia" && strings.EqualFold(name, "NVIDIA Corporation") ||
		key == "amd" && (strings.EqualFold(name, "Advanced Micro Devices") || rx("^Advanced Micro Devices,? Inc[.]?$").MatchString(name))
}

// Read the signed self-extractor as an archive. Never run its installer.
func extractGPU(ctx context.Context, archive, root, key string, notify Notify) error {
	srcFile, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer srcFile.Close()
	st, err := srcFile.Stat()
	if err != nil {
		return err
	}
	ar, err := sevenzip.NewReader(srcFile, st.Size())
	if err != nil {
		// Some signed SFX files start the 7z data after a large launcher.
		prefix, readErr := io.ReadAll(io.LimitReader(srcFile, 32<<20))
		if readErr != nil {
			return readErr
		}
		signature := []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}
		off := 0
		for tries := 0; tries < 24 && off < len(prefix); tries++ {
			pos := bytes.Index(prefix[off:], signature)
			if pos < 0 {
				break
			}
			off += pos
			size := st.Size() - int64(off)
			ar, err = sevenzip.NewReader(io.NewSectionReader(srcFile, int64(off), size), size)
			if err == nil {
				break
			}
			off += len(signature)
		}
		if err != nil {
			return errors.New("o instalador assinado não tem um arquivo 7z reconhecido")
		}
	}
	if err = os.Mkdir(root, 0700); err != nil {
		return err
	}
	d, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer d.Close()
	limit := uint64(6 << 30)
	count := 0
	var last time.Time
	for _, file := range ar.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if file.Mode().IsDir() {
			continue
		}
		clean := strings.ReplaceAll(file.Name, "\\", "/")
		p := "/" + strings.ToLower(clean)
		if key == "nvidia" && !strings.Contains(p, "/display.driver/") || key == "amd" && !strings.Contains(p, "/packages/drivers/display/") {
			continue
		}
		name, err := safeName(clean)
		if err != nil {
			return err
		}
		if count > 30000 || file.UncompressedSize > limit || !file.Mode().IsRegular() {
			return errors.New("estrutura de pacote GPU inesperada")
		}
		limit -= file.UncompressedSize
		count++
		if err = d.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		src, err := file.Open()
		if err != nil {
			return err
		}
		dst, err := d.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			src.Close()
			return err
		}
		n, err := io.Copy(dst, io.LimitReader(src, int64(file.UncompressedSize)+1))
		e := dst.Close()
		src.Close()
		if err != nil {
			return err
		}
		if e != nil {
			return e
		}
		if n != int64(file.UncompressedSize) {
			return errors.New("extração incompleta")
		}
		if notify != nil && time.Since(last) > 500*time.Millisecond {
			notify(fmt.Sprintf("A extrair o driver de vídeo  ·  %.1f MB  ·  %d ficheiros", float64((6<<30)-limit)/1e6, count))
			last = time.Now()
		}
	}
	if count == 0 {
		return errors.New("o pacote não contém a pasta de vídeo esperada")
	}
	return nil
}
func downloadGPU(ctx context.Context, p Package, folder string, notify Notify, verify func(context.Context, string, string) error) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Minute)
	defer cancel()
	work, e := os.MkdirTemp(folder, p.Key+"-"+p.Version+"-")
	if e != nil {
		return "", e
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(work)
		}
	}()
	res, e := gpuGet(ctx, p.URL, p.Key, true)
	if e != nil {
		return "", e
	}
	defer res.Body.Close()
	path := filepath.Join(work, "pacote.part")
	file, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return "", e
	}
	buf := make([]byte, 128<<10)
	var total int64
	var last time.Time
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > 3<<30 {
				file.Close()
				return "", errors.New("pacote de vídeo demasiado grande")
			}
			if _, e = file.Write(buf[:n]); e != nil {
				file.Close()
				return "", e
			}
			if time.Since(last) > 350*time.Millisecond {
				notify(fmt.Sprintf("A transferir %s  ·  %.1f MB", p.Title, float64(total)/1e6))
				last = time.Now()
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			file.Close()
			return "", err
		}
	}
	if e = file.Close(); e != nil {
		return "", e
	}
	if total < 25<<20 {
		return "", errors.New("o fabricante não enviou um instalador completo")
	}
	exe := filepath.Join(work, "original.exe")
	if e = os.Rename(path, exe); e != nil {
		return "", e
	}
	notify("A confirmar a assinatura de " + strings.ToUpper(p.Key) + "…")
	if e = verify(ctx, exe, p.Key); e != nil {
		return "", e
	}
	notify("A extrair apenas os ficheiros do controlador gráfico…")
	root := filepath.Join(work, "Video")
	if e = extractGPU(ctx, exe, root, p.Key, notify); e != nil {
		return "", e
	}
	os.Remove(exe)
	ok = true
	return root, nil
}
