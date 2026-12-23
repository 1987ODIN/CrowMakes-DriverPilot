package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Inspect only the archives linked by this board's live MSI panel.
// Never run an installer or publish files taken from a vendor bundle.
func TestPackageLayouts(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CHECK_PACKAGES") != "1" {
		t.Skip("opcional")
	}
	p, e := catalog(context.Background())
	if e != nil {
		t.Skipf("SERVICO MSI indisponível: %v", e)
	}
	field := regexp.MustCompile("(?im)^\\s*(DriverVer|Class|CatalogFile(?:.ntamd64)?)\\s*=\\s*([^;\\r\\n]+)")
	ids := rx("(?:PCI|USB|ACPI)\\\\(?:VEN_|VID_|INTC)[0-9A-F]{4}(?:&(?:DEV|PID)_[0-9A-F]{4})?")
	for _, key := range []string{"serial", "gna", "bt", "wifi", "chipset", "audio", "me", "dtt"} {
		t.Run(key, func(t *testing.T) {
			if key != "serial" && key != "gna" && os.Getenv("DRIVERPILOT_CHECK_LAYOUTS") != "1" {
				t.Skip("inventário alargado opcional")
			}
			pkg, ok := p[key]
			if !ok {
				t.Skip("sem pacote")
			}
			ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
			defer stop()
			dir, err := prepare(ctx, pkg, t.TempDir(), func(string) {})
			if err != nil {
				t.Skipf("SERVICO %s: %v", key, err)
			}
			cases := map[string][]string{
				"serial": {"ACPI\\INTC1056", "PCI\\VEN_8086&DEV_7ACC", "PCI\\VEN_8086&DEV_7AAA", "PCI\\VEN_8086&DEV_7AA8"},
				"gna":    {"PCI\\VEN_8086&DEV_A74F"},
			}
			for _, id := range cases[key] {
				r := Row{Key: key, CanInstall: true, New: pkg.Version, Driver: Device{IDs: []string{id}}}
				inf, cat, err := findINF(dir, r)
				if err != nil {
					t.Fatalf("SERVICO %s %s: %v", key, id, err)
				}
				validateCatalog(t, ctx, inf, cat)
				t.Logf("CATALOGO %s %s assinado %s", key, pkg.Version, filepath.Base(inf))
			}
			count := 0
			err = filepath.WalkDir(dir, func(path string, d os.DirEntry, e error) error {
				if e != nil || d.IsDir() {
					return e
				}
				name := strings.ToLower(d.Name())
				if strings.HasSuffix(name, ".exe") && strings.Contains(name, "setup") {
					t.Log("PACOTE", key, d.Name())
				}
				if !strings.HasSuffix(name, ".inf") || count >= 25 {
					return nil
				}
				body, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				s := decodeINF(body)
				var meta []string
				for _, m := range field.FindAllStringSubmatch(s, 4) {
					meta = append(meta, strings.TrimSpace(m[2]))
				}
				if len(meta) < 2 {
					return nil
				}
				count++
				var seen = map[string]bool{}
				var sample []string
				for _, id := range ids.FindAllString(s, -1) {
					if !seen[id] && len(sample) < 10 {
						seen[id] = true
						sample = append(sample, id)
					}
				}
				t.Log("PACOTE", key, d.Name(), meta, sample)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Log("PACOTE", key, "INF", count)
		})
	}
}

// Download only the two small packages involved in the DNS incident.
// Reuse the hash from the live catalog, never execute a downloaded file.
func TestMSIAlternate(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CHECK_PACKAGES") != "1" {
		t.Skip("opcional")
	}
	ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
	defer stop()
	p, err := catalog(ctx)
	if err != nil {
		t.Skip(err)
	}
	for _, key := range []string{"gna", "serial"} {
		pkg, ok := p[key]
		if !ok {
			t.Skip(key)
		}
		pkg.URL = strings.Replace(pkg.URL, "https://download.msi.com/", "https://download-2.msi.com/", 1)
		if !strings.HasPrefix(pkg.URL, "https://download-2.msi.com/") {
			t.Skip("origem alterada")
		}
		if _, e := prepare(ctx, pkg, t.TempDir(), func(string) {}); e != nil {
			t.Logf("MIRROR %s indisponível: %v", key, e)
			continue
		}
		t.Logf("MIRROR download-2.msi.com %s SHA-256 confirmado", key)
	}
}
