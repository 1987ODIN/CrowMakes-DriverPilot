package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mockPC() Inventory {
	return Inventory{Board: "PRO Z790-A MAX WIFI (MS-7E07)", Maker: "Micro-Star International Co., Ltd.", OS: "Microsoft Windows 11 Pro", Build: 26100, Arch: "AMD64", BIOS: "M.A0",
		Devices: []Device{{Class: "Net", Name: "Intel(R) Ethernet Controller (3) I225-V", Version: "2.1.5.9", IDs: []string{"PCI\\VEN_8086&DEV_15F3&REV_03"}}}}
}
func TestStrictBoard(t *testing.T) {
	i := mockPC()
	if !i.supported() {
		t.Fatal("expected supported board")
	}
	for _, board := range []string{"MS-7E07", "PRO Z790-A WIFI", "PRO Z790-A MAX WIFI II", "PRO Z790-A MAX WIFI DDR4", "PRO Z790-A MAX WIFI (MS-7E06)", ""} {
		i.Board = board
		if i.supported() {
			t.Fatal(board)
		}
	}
	i = mockPC()
	i.OS = "Microsoft Windows 10"
	if i.supported() {
		t.Fatal("other OS")
	}
	i = mockPC()
	i.Arch = "ARM64"
	if i.supported() {
		t.Fatal("wrong arch")
	}
}
func TestCatalogRows(t *testing.T) {
	p, err := parsePanel(reference)
	if err != nil || len(p) != 10 {
		t.Fatalf("catalog: %v %d", err, len(p))
	}
	if p["lan"].Version != "2.1.5.10" || p["igpu"].Size != 1059293505 {
		t.Fatal("fixture parse")
	}
	i := mockPC()
	v := View{Inv: i, Catalog: p, Live: true}
	r := rowsFor(v)[0]
	if !r.CanInstall || r.Key != "lan" || !r.Recommended {
		t.Fatal(r)
	}
	for _, r := range rowsFor(v) {
		if r.Key != "lan" && r.CanInstall {
			t.Fatal(r)
		}
	}
	v.Live = false
	for _, r := range rowsFor(v) {
		if r.CanInstall || r.CanSave {
			t.Fatal("offline")
		}
	}
	v.Live = true
	v.Inv.Devices[0].Version = "2.1.5.15"
	for _, r := range rowsFor(v) {
		if r.CanInstall {
			t.Fatal("downgrade")
		}
	}
	v.Inv.Devices[0].Code = 28
	v.Inv.Devices[0].Version = ""
	if rowsFor(v)[0].Status != "Em falta" {
		t.Fatal("missing driver")
	}
	v.Inv.Board = "MS-7E07"
	if len(rowsFor(v)) > 0 {
		t.Fatal("unconfirmed board")
	}
}
func TestURLSafety(t *testing.T) {
	for _, s := range []string{"https://download.msi.com.e.invalid/dvr_exe/mb/a.zip", "http://download.msi.com/dvr_exe/mb/a.zip", "https://download.msi.com/dvr_exe/mb/a.zip?x", "https://download.msi.com/bos_exe/mb/7E07vMB.zip", "https://x@download.msi.com/dvr_exe/mb/a.zip", "https://download.msi.com/dvr_exe/mb/other.exe"} {
		if allowedZIP(s) {
			t.Fatal(s)
		}
	}
	if gpuURL("https://download.nvidia.com.evil.example/Windows/123.45/something.exe", "nvidia") {
		t.Fatal("spoofed host")
	}
}
func TestComparison(t *testing.T) {
	if !same("3.05.00.1578", "3.5.0.1578") || cmp("2.1.5.10", "2.1.5.9") <= 0 || valid("2.0 beta") || valid("") {
		t.Fatal("version")
	}
}
func TestHashGuard(t *testing.T) {
	b := []byte("test archive")
	p := Package{SHA: fmt.Sprintf("%x", sha256.Sum256(b))}
	a := filepath.Join(t.TempDir(), "one.zip")
	check := func(s []byte) error {
		return copyChecked(context.Background(), bytes.NewReader(s), a, p, func(string) {})
	}
	if check([]byte("changed")) == nil {
		t.Fatal("accepted mismatch")
	}
	if _, err := os.Stat(a); !os.IsNotExist(err) {
		t.Fatal("kept bad file")
	}
	if err := check(b); err != nil {
		t.Fatal(err)
	}
	if check(b) == nil {
		t.Fatal("overwrote a file")
	}
}
func TestZip(t *testing.T) {
	for _, s := range []string{"../bad", "/bad", "C:/temp/file", "dir\\..\\x", "dir/NUL.txt", "a/COM1", "ads:abc", "thing./file", "a//b"} {
		if _, e := safeName(s); e == nil {
			t.Fatal(s)
		}
	}
	for _, bad := range []bool{false, true} {
		dir := t.TempDir()
		f := filepath.Join(dir, "x.zip")
		out, _ := os.Create(f)
		z := zip.NewWriter(out)
		n := "network/x.inf"
		if bad {
			n = "../evil"
		}
		w, _ := z.Create(n)
		w.Write([]byte("OK"))
		z.Close()
		out.Close()
		e := extract(context.Background(), f, filepath.Join(dir, "folder"), false)
		if (e == nil) == bad {
			t.Fatal(n, e)
		}
		if _, e = os.Stat(filepath.Join(dir, "evil")); !os.IsNotExist(e) {
			t.Fatal("escape")
		}
	}
}

const infData = "[Version]\r\nClass = Net\r\nDriverVer=01/10/2026, 2.1.5.10\r\nCatalogFile.NTamd64 = my.cat\r\n[Models.NTamd64]\r\n%Desc%=IntelInstall,PCI\\VEN_8086&DEV_15F3&REV_03 ; test\r\n"

func TestINF(t *testing.T) {
	r := Row{Key: "lan", Driver: mockPC().Devices[0], CanInstall: true, New: "2.1.5.10"}
	if cat, n := infMatch(infData, r); cat != "my.cat" || n == 0 {
		t.Fatal(cat, n)
	}
	for _, s := range []string{strings.Replace(infData, "REV_03", "REV_04", 1), strings.Replace(infData, "Class = Net", "Class = Firmware", 1), strings.Replace(infData, "my.cat", "..\\my.cat", 1), strings.Replace(infData, "2.1.5.10", "2.1.5.1", 1)} {
		if _, n := infMatch(s, r); n > 0 {
			t.Fatal(s)
		}
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "one.inf"), []byte(infData), 0600)
	if _, _, e := findINF(dir, r); e == nil {
		t.Fatal("no cat")
	}
	os.WriteFile(filepath.Join(dir, "my.cat"), []byte("dummy"), 0600)
	if _, _, e := findINF(dir, r); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(dir, "two.inf"), []byte(infData), 0600)
	if _, _, e := findINF(dir, r); e == nil {
		t.Fatal("ambiguous")
	}
}
func biosFixture() []byte {
	var entries []string
	for _, p := range [][]string{{"MB", "2026-09-22", ""}, {"MA", "2026-03-13", ""}, {"M9", "2025-08-22", ""}, {"MC1", "2026-12-01", "(Beta version)"}, {"A9", "2026-11-11", ""}} {
		entries = append(entries, fmt.Sprintf("{\"download_url\":\"https://download.msi.com/bos_exe/mb/7E07v%s.zip\",\"download_version\":\"7E07v%s%s\",\"download_release\":\"%s\",\"download_sha256\":\"SHA-256:%s<br>\"}", p[0], p[0], p[2], p[1], strings.Repeat("a", 64)))
	}
	return []byte("{\"status\":{\"code\":200},\"result\":{\"category\":\"mb\",\"title\":\"PRO Z790-A MAX WIFI\",\"downloads\":{\"AMI BIOS\":[" + strings.Join(entries, ",") + "]}}}")
}
func TestBIOS(t *testing.T) {
	for v, expect := range map[string]bool{"M.A0": true, "M.90": true, "MA0": true, "E7E07IMS.MA0": true, "7E07vM9": true, "M.B0": false, "M.91": false, "A.90": false, "M.C0": false, "": false, "E7E06IMS.M90": false} {
		i := mockPC()
		i.BIOS = v
		b, e := parseBIOS(biosFixture(), i)
		if e != nil || b.Version != "7E07vMB" || b.Ready != expect {
			t.Fatal(v, b, e)
		}
	}
}
func TestSimulatedUSB(t *testing.T) {
	u := USB{FS: "FAT32", Drive: "E:", Free: 500 << 20, Size: 1 << 30, Unique: "A"}
	other := u
	other.Unique = "B"
	if sameUSB(u, other) || !sameUSB(u, u) {
		t.Fatal("USB swapped")
	}
	other = u
	other.FS = "NTFS"
	if usbOK(other) {
		t.Fatal("non-FAT32")
	}
	other = u
	other.Drive = "C:"
	if usbOK(other) {
		t.Fatal("system volume")
	}
	b, _ := parseBIOS(biosFixture(), mockPC())
	src, usb := t.TempDir(), t.TempDir()
	create := func(name string) {
		p, e := os.Create(filepath.Join(src, name))
		if e != nil {
			t.Fatal(e)
		}
		p.Truncate(8 << 20)
		p.Close()
	}
	create("E7E07IMS.AB0")
	if _, e := pickImage(src, b); e == nil {
		t.Fatal("wrong branch")
	}
	os.Remove(filepath.Join(src, "E7E07IMS.AB0"))
	create("E7E07IMS.MB0")
	os.WriteFile(filepath.Join(src, "notas.txt"), []byte("MSI"), 0600)
	path, e := pickImage(src, b)
	if e != nil {
		t.Fatal(e)
	}
	out, e := copyFlash(path, usb, b)
	if e != nil || filepath.Base(out) != "E7E07IMS.MB0" {
		t.Fatal(out, e)
	}
	if raw, e := os.ReadFile(filepath.Join(filepath.Dir(out), "notas.txt")); e != nil || string(raw) != "MSI" {
		t.Fatal("release notes")
	}
	if _, e = copyFlash(path, usb, b); e == nil {
		t.Fatal("overwrite")
	}
}
func TestGPU(t *testing.T) {
	if nvMarketing("32.0.16.2147") != "621.47" || nvMarketing("32.0.16.1088") != "610.88" {
		t.Fatal("NVIDIA version")
	}
	xml := []byte("<LookupValueSearch><LookupValues><LookupValue><Name>GeForce RTX 3090</Name><ParentID>123</ParentID><Value>456</Value></LookupValue></LookupValues></LookupValueSearch>")
	if a, b, e := nvProduct(xml, "NVIDIA GeForce RTX 3090"); e != nil || a != "123" || b != "456" {
		t.Fatal(a, b, e)
	}
	alt := []byte("<?xml version=\"1.0\" encoding=\"utf-16\"?><LookupValueSearch><LookupValues><LookupValue ParentID=\"123\" Value=\"456\" Name=\"GeForce%20RTX%203090\"/></LookupValues></LookupValueSearch>")
	if a, b, e := nvProduct(alt, "GeForce RTX 3090"); e != nil || a != "123" || b != "456" {
		t.Fatal(e)
	}
	if _, _, e := nvProduct(xml, "NVIDIA GeForce RTX 3090 Ti"); e == nil {
		t.Fatal("not Ti")
	}
	raw := []byte("{\"IDS\":[{\"downloadInfo\":{\"Version\":\"621.47\",\"DownloadURL\":\"https://us.download.nvidia.com/Windows/621.47/621.47-desktop-win10-win11-64bit-international-dch-whql.exe\"}}]}")
	if p, e := nvPackage(raw); p.Version != "621.47" || e != nil {
		t.Fatal(p, e)
	}
	if !strings.HasSuffix(amdURL("AMD Radeon RX 7900 XTX"), "radeon-rx-7000-series/amd-radeon-rx-7900-xtx.html") || amdURL("AMD Radeon RX 7900M") != "" {
		t.Fatal("AMD mapping")
	}
	if p, e := amdPackage([]byte("https://drivers.amd.com/drivers/whql-amd-software-adrenalin-edition-26.12.1-win11-a.exe")); p.Version != "26.12.1" || e != nil {
		t.Fatal(p, e)
	}
}
func TestGPUArchive(t *testing.T) {
	// Synthetic 7z with text files only. No driver redistributables.
	content, e := base64.StdEncoding.DecodeString("N3q8ryccAASI2ZhmzwAAAAAAAAAWAAAAAAAAANbAKrfgAC8AF10AJR1KZ2ybLUOL+1DdpMHCS34TH1BQAAAA4AEHAKhdAACBMweuD8/88GwP1GpefeXX3Qg9eTikv1BVV5H8Zm8MO3ja811vK9ax2gqiaTqvfy6o0hnqVVdjJQsW7X7N7AwQtW+EBLk6l/rXcQbRgCgkSpGXy+QIbFA4br4umYRybFH+HHmRbR1C+1ACylq5y8IhL+nrosYg8CJAxcnd/UzfDuWEThChtmT5AlYH3fuRpSyOxA/xjiCNBtFrb+r4I+EHYc0x6UAAAAAXBh8BCYCwAAcLAQABISEBGAyBCAAA")
	if e != nil {
		t.Fatal(e)
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "sample.bin")
	os.WriteFile(src, append(make([]byte, (1<<20)+64), content...), 0600)
	for k, f := range map[string]string{"nvidia": "Display.Driver/sample.inf", "amd": "Packages/Drivers/Display/fake/s.inf"} {
		root := filepath.Join(tmp, k)
		if e = extractGPU(context.Background(), src, root, k, nil); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(filepath.Join(root, filepath.FromSlash(f))); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(filepath.Join(root, "optional", "extra.txt")); !os.IsNotExist(e) {
			t.Fatal("extra file extracted")
		}
	}
}
func TestGraphicsPublisher(t *testing.T) {
	for _, s := range []string{"Advanced Micro Devices", "Advanced Micro Devices, Inc.", "Advanced Micro Devices Inc", "\"Advanced Micro Devices, Inc.\""} {
		if !verifiedVendorName("amd", s) || verifiedVendorName("nvidia", s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"Fake Advanced Micro Devices Inc.", "Advanced Micro Devices, Inc. Software", "AMD", "NVIDIA Corporation", ""} {
		if verifiedVendorName("amd", s) {
			t.Fatal(s)
		}
	}
}

func TestMSICacheTampering(t *testing.T) {
	p, _ := parsePanel(reference)
	pkg := p["gna"]
	dir := t.TempDir()
	data := []byte("original")
	pkg.SHA = fmt.Sprintf("%x", sha256.Sum256(data))
	file := cachedArchive(pkg, dir)
	if file == "" || !strings.HasSuffix(file, ".zip") {
		t.Fatal(file)
	}
	for _, payload := range []string{"modified", "original"} {
		if err := os.WriteFile(file, []byte(payload), 0600); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, "stage.zip")
		ok := reuseVerified(context.Background(), file, dest, pkg, func(string) {})
		if ok != (payload == "original") {
			t.Fatal(payload)
		}
		if !ok {
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatal("kept corrupt zip")
			}
		}
	}
	pkg.Key = "bios"
	if cachedArchive(pkg, dir) != "" {
		t.Fatal("BIOS must never use driver cache")
	}
}
