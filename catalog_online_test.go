package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Optional read-only compatibility checks. A vendor outage must stay visible
// in the results without making offline builds impossible. No downloads run.
func TestPublicCatalogs(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CHECK_FEEDS") != "1" {
		t.Skip("verificação online opcional")
	}
	i := mockPC()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	t.Run("MSI", func(t *testing.T) {
		p, e := catalog(ctx)
		if e != nil {
			t.Skipf("SERVICO MSI indisponível: %v", e)
		}
		t.Logf("CATALOGO MSI: %d pacotes", len(p))
	})
	t.Run("BIOS", func(t *testing.T) {
		b, e := readBIOS(ctx, i)
		if e != nil {
			t.Skipf("SERVICO BIOS indisponível: %v", e)
		}
		t.Logf("CATALOGO BIOS: %s", b.Version)
	})
	for _, test := range []Device{
		{Name: "NVIDIA GeForce RTX 3090", Class: "Display", Version: "31.0.15.0000", IDs: []string{"PCI\\VEN_10DE&DEV_2204"}},
		{Name: "AMD Radeon RX 7900 XTX", Class: "Display", Version: "31.0.12000.0", IDs: []string{"PCI\\VEN_1002&DEV_744C"}},
	} {
		t.Run(test.Name, func(t *testing.T) {
			r, ok := gpuRow(ctx, i, test)
			if !ok {
				t.Fatal("placa não identificada")
			}
			if !r.CanSave {
				if r.Key == "nvidia" {
					// Show only matching public product XML in developer diagnostics.
					b, err := metadata(ctx, nvProducts, "nvidia")
					if err == nil {
						body := decodeINF(b)
						i := strings.Index(body, "3090")
						t.Logf("CATALOGO NVIDIA XML %d bytes, modelo no índice %d", len(b), i)
						if i >= 0 && strings.Contains(body, "LookupValue") {
							t.Logf("CATALOGO linha do modelo %q", body[max(0, i-110):min(len(body), i+165)])
						}
					}
				}
				t.Skipf("SERVICO %s", r.Info)
			}
			t.Logf("CATALOGO %s: %s", r.Source, r.New)
		})
	}
}
