package main

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
)

func TestNetworkLast(t *testing.T) {
	var actions []string
	var rows []Row
	for _, k := range []string{"lan", "gna", "serial", "wifi", "bt"} {
		rows = append(rows, Row{Key: k, Name: k, CanInstall: true, CanSave: true})
	}
	noop := func(string) {}
	fetch := func(r Row) (string, error) {
		actions = append(actions, "get-"+r.Key)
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
	b := batch(context.Background(), rows, "test", true, noop, fetch, apply)
	if !strings.Contains(b.text, "DNS") || strings.Contains(b.text, "no such host") || strings.Join(actions, ",") != "get-lan,get-gna,get-serial,get-wifi,get-bt,install-gna,install-serial,install-lan,install-wifi" {
		t.Fatal(actions, b)
	}
	actions = nil
	batch(context.Background(), rows, "test", false, noop, fetch, apply)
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
