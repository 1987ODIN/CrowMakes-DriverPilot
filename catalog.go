package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const appName = "CrowMakes DriverPilot"
const build = "0.1.2"
const boardName = "PRO Z790-A MAX WIFI"
const supportURL = "https://www.msi.com/Motherboard/PRO-Z790-A-MAX-WIFI/support#driver"
const panelURL = "https://www.msi.com/api/v1/product/support/panel?product=PRO-Z790-A-MAX-WIFI&type=driver&os=Win11%2064"

//go:embed msi-sample.json
var reference []byte

type Device struct {
	Name, Version, Provider, Class, Inf string
	IDs                                 []string
	Code                                int
}
type Inventory struct {
	BIOSDate                                  string
	Memory                                    []DIMM
	Board, Maker, CPU, OS, BIOS, Arch, Radeon string
	Build                                     int
	Devices                                   []Device
	Packages                                  []struct{ Name, Version string }
}
type Definition struct {
	Key, Title, Label, Class string
	Match                    *regexp.Regexp
}

func rx(s string) *regexp.Regexp { return regexp.MustCompile("(?i)" + s) }

var definitions = []Definition{
	{"lan", "Intel Network Drivers", "Ethernet Intel 2,5 Gb/s", "Net", rx("Intel.*I22[56]-[VL]|PCI\\\\VEN_8086&DEV_(15F3|15F2|125C|125B)\\b")},
	{"wifi", "Qualcomm NCM865 WIFI Drivers", "Wi-Fi 7 Qualcomm", "Net", rx("Qualcomm.*(FastConnect 7800|NCM865|Wi-Fi 7)|PCI\\\\VEN_17CB&DEV_1107\\b")},
	{"bt", "Qualcomm NCM865 BlueTooth Drivers", "Bluetooth Qualcomm", "Bluetooth", rx("Qualcomm.*Bluetooth|USB\\\\VID_0CF3&PID_E700\\b|USB\\\\VID_0489&PID_(E0F3|E0FC|E100|E103|E10A|E10D|E11B|E11C|E11F)\\b")},
	{"audio", "Realtek HD Universal Driver", "Áudio Realtek USB", "MEDIA", rx("Realtek.*USB.*Audio|Realtek.*USB.*Áudio|Realtek.*ALC4080|USB\\\\VID_0DB0&PID_(0D64|543D|8AF7|80A5|5F5D|6CC9|4240|A228|1D34|E06C)\\b")},
	{"igpu", "Intel SVGA Drivers", "Gráficos integrados Intel", "Display", rx("Intel.*UHD Graphics")},
	{"gna", "Intel GNA Scoring Accelerator", "Intel GNA", "System", rx("Intel.*(GNA|Gaussian)|PCI\\\\VEN_8086&DEV_(A74F|464F|467E)\\b")},
	{"serial", "Intel Serial IO Drivers", "Intel Serial IO", "System", rx("Intel.*Serial (?:IO|I/O).*(I2C|SPI|UART|GPIO)|ACPI\\\\INTC(1056|1055|1085)\\b|PCI\\\\VEN_8086&DEV_(7ACC|7ACD|7ACE|7ACF|7AFC|7AFD|7AAA|7AAB|7AFB|7AF9|7AA8|7AA9|7AFE|7ADC)\\b")},
	{"dtt", "Intel Dynamic Tuning Technology", "Intel Dynamic Tuning", "", rx("Intel.*(Dynamic Tuning|Innovation Platform)")},
	{"me", "Intel Management Engine Driver", "Intel Management Engine", "", rx("Intel.*Management Engine")},
	{"chipset", "Intel Chipset Driver", "Intel Chipset", "", rx("Intel.*Chipset Device Software")},
}

type Package struct {
	Key, Title, URL, SHA, Version, Released string
	Size                                    int64
}
type Row struct {
	Key, Name, Current, New, Source, Status, Info string
	CanInstall, CanSave, Recommended              bool
	Driver                                        Device
	Package                                       Package
}
type View struct {
	Flash BIOS
	Pens  []USB

	Inv            Inventory
	Rows           []Row
	Status, Source string
	Live, Scanned  bool
	Catalog        map[string]Package
	Notes          []string
}

func (i Inventory) supported() bool {
	b := strings.ToUpper(strings.TrimSpace(i.Board))
	return (b == boardName || b == boardName+" (MS-7E07)") && rx("Micro-Star|^MSI\\b").MatchString(i.Maker) && i.Arch == "AMD64" && i.Build >= 22000 && strings.Contains(i.OS, "Windows 11")
}

var versionPattern = regexp.MustCompile("^[0-9]{1,6}(\\.[0-9]{1,6}){1,3}$")

func valid(v string) bool { return versionPattern.MatchString(v) }
func cmp(a, b string) int {
	aa, bb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 4; i++ {
		x, y := 0, 0
		if i < len(aa) {
			x, _ = strconv.Atoi(aa[i])
		}
		if i < len(bb) {
			y, _ = strconv.Atoi(bb[i])
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}
func same(a, b string) bool { return valid(a) && valid(b) && cmp(a, b) == 0 }
func containsID(d Device, s string) bool {
	if len(s) < 8 {
		return false
	}
	for _, a := range d.IDs {
		if strings.EqualFold(a, s) {
			return true
		}
	}
	return false
}

var shaPattern = rx("^(?:SHA-256:\\s*)?([a-f0-9]{64})(?:<br\\s*/?>)?$")
var zipPattern = rx("^/dvr_exe/mb/[a-z0-9_().+-]+\\.zip$")

func allowedZIP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Scheme != "https" || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || !zipPattern.MatchString(u.Path) || strings.Contains(u.Path, "..") {
		return false
	}
	switch strings.ToLower(u.Host) {
	case "download.msi.com", "download-2.msi.com", "download-3.msi.com":
		return true
	}
	return false
}
func parsePanel(data []byte) (map[string]Package, error) {
	var p struct {
		Status struct{ Code int }
		Result struct {
			Category, Title string
			Downloads       map[string]json.RawMessage
		}
	}
	if json.Unmarshal(data, &p) != nil || p.Status.Code != 200 || p.Result.Title != boardName || p.Result.Category != "mb" {
		return nil, errors.New("o catálogo não corresponde ao modelo")
	}
	packs := map[string]Package{}
	for _, raw := range p.Result.Downloads {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			continue
		}
		for _, row := range list {
			var m map[string]any
			decoder := json.NewDecoder(strings.NewReader(string(row)))
			decoder.UseNumber()
			if decoder.Decode(&m) != nil {
				continue
			}
			str := func(k string) string { v, _ := m[k].(string); return strings.TrimSpace(v) }
			url := str("download_url")
			v := str("download_version")
			label := str("download_title")
			hash := shaPattern.FindStringSubmatch(str("download_sha256"))
			size, _ := strconv.ParseInt(fmt.Sprint(m["download_size"]), 10, 64)
			dt := str("download_release")
			if len(hash) != 2 || size <= 0 || size > 2<<30 || !allowedZIP(url) || !valid(v) || !strings.Contains(fmt.Sprint(m["os"]), "Win11 64") {
				continue
			}
			if _, err := time.Parse("2006-01-02", dt); err != nil {
				continue
			}
			for _, def := range definitions {
				if !strings.EqualFold(label, def.Title) {
					continue
				}
				old, ok := packs[def.Key]
				if !ok || cmp(v, old.Version) > 0 || same(v, old.Version) && dt > old.Released {
					packs[def.Key] = Package{def.Key, label, url, strings.ToLower(hash[1]), v, dt, size}
				}
			}
		}
	}
	if len(packs) == 0 {
		return nil, errors.New("não há entradas MSI reconhecidas com SHA-256")
	}
	return packs, nil
}

var msiTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 25 * time.Second
	return t
}()

func request(ctx context.Context, raw string) (*http.Response, error) {
	if raw != panelURL && raw != biosURL && !allowedZIP(raw) && !biosPath.MatchString(raw) {
		return nil, errors.New("origem fora da lista MSI")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CrowMakes-DriverPilot/"+build+" (Windows 11; x64)")
	if raw == panelURL || raw == biosURL {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("Referer", strings.Split(supportURL, "#")[0])
	cl := http.Client{Transport: msiTransport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if raw == panelURL || raw == biosURL || len(via) > 3 || (!allowedZIP(r.URL.String()) && !biosPath.MatchString(r.URL.String())) || (biosPath.MatchString(raw) != biosPath.MatchString(r.URL.String())) {
			return errors.New("redirecionamento bloqueado")
		}
		return nil
	}}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("MSI devolveu HTTP %d", resp.StatusCode)
	}
	return resp, nil
}
func catalog(ctx context.Context) (map[string]Package, error) {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	resp, err := request(ctx, panelURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	return parsePanel(data)
}
func isIntelSetup(key string) bool { return key == "chipset" || key == "me" }
func identifies(d Device, def Definition) bool {
	if def.Class != "" && !strings.EqualFold(d.Class, def.Class) && d.Code != 28 {
		return false
	}
	return def.Match.MatchString(d.Name) || def.Match.MatchString(strings.Join(d.IDs, " "))
}
func serialDevices(inv Inventory) []Device {
	var out []Device
	for _, def := range definitions {
		if def.Key == "serial" {
			for _, d := range inv.Devices {
				if identifies(d, def) && (d.Code == 0 || d.Code == 28) {
					out = append(out, d)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
func pick(inv Inventory, def Definition) (Device, bool) {
	var match Device
	score := 0
	for _, d := range inv.Devices {
		if d.Code != 0 && d.Code != 28 {
			continue
		}
		if !identifies(d, def) {
			continue
		}
		s := 1
		if valid(d.Version) {
			s++
		}
		if d.Code == 0 {
			s++
		}
		if def.Key == "serial" && strings.HasPrefix(d.Version, "30.") {
			s += 2
		}
		if def.Key == "audio" && strings.HasPrefix(d.Version, "6.4.") {
			s += 2
		}
		if def.Key == "serial" && d.Code == 28 {
			s = 7
		}
		lower := def.Key == "serial" && cmp(d.Version, match.Version) < 0
		tie := d.Version == match.Version && strings.Join(d.IDs, " ") < strings.Join(match.IDs, " ")
		if s > score || s == score && (lower || tie) {
			score = s
			match = d
		}
	}
	return match, score > 0
}
func msiRows(v View) []Row {
	var rows []Row
	if !v.Inv.supported() {
		return nil
	}
	for _, def := range definitions {
		p, ok := v.Catalog[def.Key]
		if !ok {
			continue
		}
		d, found := pick(v.Inv, def)
		row := Row{Key: def.Key, Name: def.Label, Driver: d, Package: p, Current: d.Version, New: p.Version, Source: "MSI", Info: d.Name}
		if !found {
			for _, other := range v.Inv.Devices {
				if other.Code == 22 && identifies(other, def) {
					row.Driver = other
					row.Status = "Desativado"
					row.Info = "Dispositivo desativado no Windows (22)."
					break
				}
			}
			if row.Status != "" {
				rows = append(rows, row)
				continue
			}
		}
		if def.Class == "" {
			row.Current = ""
			for _, pkg := range v.Inv.Packages {
				if matchPackage(def.Key, pkg.Name) && valid(pkg.Version) && (row.Current == "" || cmp(pkg.Version, row.Current) > 0) {
					row.Current = pkg.Version
					found = true
				}
			}
			if def.Key == "chipset" {
				found = true
			}
			row.Info = "Versão do pacote não identificada. Só é possível transferir."
			if valid(row.Current) {
				row.Info = "Versão do pacote Intel registado no Windows."
			}
			if valid(d.Version) {
				row.Info += " Driver do dispositivo: " + d.Version + "."
			}
		}
		if !found {
			row.Status = "Não detetado"
			row.Info = "O catálogo inclui este componente. O Windows não confirmou o dispositivo ativo."
			rows = append(rows, row)
			continue
		}
		if row.Info == "" {
			row.Info = def.Title
		}
		if !v.Live {
			row.Status = "Referência"
			row.Source = "MSI · 22/12/26"
			row.Info = "Lista guardada em 22/12/2026. Apenas consulta. " + row.Info
		} else if def.Class == "" {
			row.Status = "Ver pacote"
			row.CanSave = true
			if valid(row.Current) {
				switch cmp(row.Current, row.New) {
				case 0:
					row.Status = "Mesma versão"
					row.CanSave = false
				case 1:
					row.Status = "Manter"
					row.CanSave = false
				case -1:
					if isIntelSetup(def.Key) {
						row.Status = "Pacote novo"
						row.CanInstall = true
					}
				}
			}
		} else if !valid(row.Current) && d.Code != 28 || def.Key == "audio" && !strings.HasPrefix(row.Current, "6.4.") && d.Code != 28 || def.Key == "serial" && !strings.HasPrefix(row.Current, "30.") && d.Code != 28 {
			row.Status = "Ver pacote"
			row.CanSave = true
		} else if d.Code == 28 || cmp(row.Current, row.New) < 0 {
			row.Status = "Disponível"
			if def.Key == "serial" {
				row.Info = "É apresentada a versão mais antiga dos controladores Serial IO reconhecidos."
			}
			if def.Key == "gna" {
				row.Status = "Opcional"
			}
			row.CanSave = true
			row.CanInstall = true
			if d.Code == 28 {
				row.Status = "Em falta"
			}
			row.Recommended = def.Key == "lan" || d.Code == 28
		} else if cmp(row.Current, row.New) > 0 {
			row.Status = "Manter"
		} else {
			row.Status = "Mesma versão"
		}
		rows = append(rows, row)
	}
	return rows
}

func rowsFor(v View) []Row {
	rows := msiRows(v)
	sort.SliceStable(rows, func(i, j int) bool {
		rank := func(r Row) int {
			switch {
			case r.Recommended:
				return 0
			case r.CanInstall:
				return 1
			case r.CanSave:
				return 2
			}
			return 3
		}
		if rank(rows[i]) != rank(rows[j]) {
			return rank(rows[i]) < rank(rows[j])
		}
		return rows[i].Name < rows[j].Name
	})
	return rows
}
func display(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func matchPackage(key, name string) bool {
	switch key {
	case "me":
		return rx("^Intel.*Management Engine Components( Installer)?$").MatchString(name)
	case "chipset":
		return rx("^Intel.*Chipset Device Software( Installer)?$").MatchString(name)
	case "dtt":
		return rx("^Intel.*Dynamic Tuning Technology( Driver)?$").MatchString(name)
	}
	return false
}
