package main

import (
	"context"
	"errors"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNetworkLast(t *testing.T) {
	var actions []string
	var mu sync.Mutex
	var rows []Row
	for _, k := range []string{"lan", "gna", "serial", "wifi", "bt"} {
		rows = append(rows, Row{Key: k, Name: k, CanInstall: true, CanSave: true})
	}
	noop := func(string) {}
	fetch := func(r Row) (string, error) {
		mu.Lock()
		actions = append(actions, "get-"+r.Key)
		mu.Unlock()
		if r.Key == "bt" {
			return "", &net.DNSError{Err: "no such host"}
		}
		return r.Key, nil
	}
	apply := func(r Row, root string) installResult {
		actions = append(actions, "install-"+r.Key)
		if root != r.Key {
			t.Fatal("mismatched package")
		}
		return installResult{text: "ok"}
	}
	b := batch(context.Background(), rows, "test", true, noop, fetch, apply, nil)
	if len(actions) != 9 {
		t.Fatal(actions)
	}
	sort.Strings(actions[:5])
	if !strings.Contains(b.text, "DNS") || strings.Contains(b.text, "no such host") || strings.Join(actions, ",") != "get-bt,get-gna,get-lan,get-serial,get-wifi,install-gna,install-serial,install-lan,install-wifi" {
		t.Fatal(actions, b)
	}
	actions = nil
	batch(context.Background(), rows, "test", false, noop, fetch, apply, nil)
	if len(actions) != 5 {
		t.Fatal(actions)
	}
}
func TestNetworkRetry(t *testing.T) {
	for _, test := range []struct {
		err   error
		tries int
	}{{&url.Error{Op: "Get", Err: &net.DNSError{Err: "no such host"}}, 3}, {errors.New("SHA-256"), 1}} {
		n := 0
		_, _ = fetchRetry(context.Background(), Row{}, func(string) {}, func(Row) (string, error) { n++; return "", test.err }, 0, 0)
		if n != test.tries {
			t.Fatal(n)
		}
	}
}
func TestWindowsPreference(t *testing.T) {
	r := Row{Key: "lan", Driver: mockPC().Devices[0], CanInstall: true, CanSave: true, Current: "1.1.4.43", New: "2.1.5.10"}
	if !pnputilResult(259, r.Current, r.New).hold || pnputilResult(259, r.New, r.New).hold || pnputilResult(259, "2.1.5.11", r.New).hold {
		t.Fatal("259")
	}
	rows := []Row{r, r, r}
	rows[1].New = "2.1.5.11"
	rows[2].Driver.IDs = []string{"PCI\\VEN_8086&DEV_125C"}
	holdRows(rows, []Row{r})
	if rows[0].CanInstall || !rows[1].CanInstall || !rows[2].CanInstall {
		t.Fatal(rows)
	}
}
func TestSystemView(t *testing.T) {
	i := mockPC()
	i.Memory = []DIMM{{Kind: 34, Capacity: 16 << 30, Configured: 6000}, {Kind: 34, Capacity: 16 << 30, Configured: 6000}}
	if i.ram() != "32 GB · DDR5-6000" || !strings.Contains(i.biosText(), "7E07vMA") {
		t.Fatal(i.ram(), i.biosText())
	}
	i.Memory[1].Configured = 0
	if strings.Contains(i.ram(), "6000") {
		t.Fatal("RAM inconsistente")
	}
	p, _ := parsePanel(reference)
	i.Devices = []Device{{Class: "System", Name: "Intel Serial IO I2C", Version: "30.100.2417.30"}, {Class: "System", Name: "Intel Serial IO UART", Version: "30.100.2221.20"}, {Class: "Net", Name: "Qualcomm NCM865", Code: 22}, {Class: "System", Name: "Intel GNA", Version: "3.5.0.1578"}}
	got := map[string]Row{}
	for _, r := range msiRows(View{Inv: i, Catalog: p, Live: true}) {
		got[r.Key] = r
	}
	if got["wifi"].Status != "Desativado" || got["wifi"].CanInstall || got["gna"].CanInstall || !got["serial"].CanInstall || got["serial"].Current != "30.100.2221.20" {
		t.Fatal(got)
	}
}

func TestMixedSelection(t *testing.T) {
	rows := []Row{{Key: "lan", Name: "LAN", CanSave: true, CanInstall: true}, {Key: "chipset", Name: "Chipset", CanSave: true}, {Key: "serial", Name: "Serial IO", CanSave: true, CanInstall: true}, {Key: "current"}}
	checks := markUpdates(rows)
	if len(checks) != 2 || checks["chipset"] {
		t.Fatal(checks)
	}
	checks["chipset"] = true
	checks["current"] = true
	work, n := plan(rows, checks)
	prompt := confirmBatch(work)
	if n != 2 || len(work) != 3 || !strings.Contains(prompt, "Apenas transferir (1)\nChipset") || !strings.Contains(prompt, "instalar (2)") {
		t.Fatal(work, prompt)
	}
	var installed []string
	b := batch(context.Background(), work, "test", true, func(string) {}, func(r Row) (string, error) { return r.Key, nil }, func(r Row, _ string) installResult {
		installed = append(installed, r.Key)
		return installResult{text: "ok"}
	}, nil)
	if b.verified != 3 || b.failed != 0 || strings.Join(installed, ",") != "serial,lan" {
		t.Fatal(b, installed)
	}
	if work, n := plan(rows, map[string]bool{"chipset": true}); len(work) != 1 || n != 0 {
		t.Fatal(work, n)
	}
}

func TestThreeDownloadsBeforeAnyInstall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var rows []Row
	for _, k := range []string{"lan", "serial", "gna", "bt"} {
		rows = append(rows, Row{Key: k, CanSave: true, CanInstall: true})
	}
	var mu sync.Mutex
	active, peak, finished := 0, 0, 0
	start := make(chan struct{})
	fetch := func(r Row) (string, error) {
		mu.Lock()
		active++
		if active > peak {
			peak = active
		}
		if active == 3 && finished == 0 {
			close(start)
		}
		mu.Unlock()
		select {
		case <-start:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		mu.Lock()
		active--
		finished++
		mu.Unlock()
		return r.Key, nil
	}
	apply := func(r Row, p string) installResult {
		if finished != 4 || active != 0 {
			t.Fatal("installer overlapped download")
		}
		return installResult{text: "OK"}
	}
	b := batch(ctx, rows, "x", true, func(string) {}, fetch, apply, nil)
	if peak != 3 || b.verified != 4 || ctx.Err() != nil {
		t.Fatal(peak, b)
	}
}
func TestMSIFallback(t *testing.T) {
	p, _ := parsePanel(reference)
	for _, key := range []string{"gna", "serial"} {
		orig := p[key]
		var seen []string
		_, err := fetchRetry(context.Background(), Row{Key: key, Package: orig}, func(string) {}, func(r Row) (string, error) {
			if r.Package.SHA != orig.SHA || !allowedZIP(r.Package.URL) {
				t.Fatal("invalid alternate")
			}
			seen = append(seen, r.Package.URL)
			if len(seen) == 1 {
				return "", &net.DNSError{Name: "download.msi.com", Err: "no such host"}
			}
			return "dir", nil
		}, 0)
		if err != nil || len(seen) != 2 || seen[1] != strings.Replace(orig.URL, "download.msi.com", "download-2.msi.com", 1) {
			t.Fatal(err, seen)
		}
	}
}
