package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadOnlyWindows(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CHECK_WINDOWS") != "1" {
		t.Skip("opcional")
	}
	ctx := context.Background()
	inv, err := inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Build <= 0 || len(inv.Devices) == 0 || !strings.Contains(inv.OS, "Windows") {
		t.Fatal("Windows inventory invalid")
	}
	if _, err = volumes(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = powershell(ctx, signPS, filepath.Join(sysfolder(), "WindowsPowerShell", "v1.0", "powershell.exe")); err != nil {
		t.Fatal(err)
	}
}

// Exercise only the read-only and extraction paths in a temporary directory.
// No installer, volume or permission prompt is invoked by this test.
func TestVendorArchives(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CHECK_PACKAGES") != "1" {
		t.Skip("verificação de arquivo opcional")
	}
	i := mockPC()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	noop := func(string) {}
	t.Run("Ethernet", func(t *testing.T) {
		p, e := catalog(ctx)
		if e != nil {
			t.Skipf("SERVICO MSI indisponível: %v", e)
		}
		r := rowsFor(View{Inv: i, Catalog: p, Live: true})
		if len(r) == 0 || r[0].Key != "lan" || !r[0].CanInstall {
			t.Skip("SERVICO sem atualização de rede para o exemplo")
		}
		root, e := prepare(ctx, r[0].Package, t.TempDir(), noop)
		if e != nil {
			t.Skipf("SERVICO ZIP Ethernet não validado: %v", e)
		}
		inf, cat, e := findINF(root, r[0])
		if e != nil {
			t.Fatalf("SERVICO falha INF do catálogo MSI: %v", e)
		}
		if e = verifyINF(inf, cat); e != nil {
			t.Fatalf("SERVICO falha de assinatura: %v", e)
		}
		t.Logf("CATALOGO Ethernet validado %s %s", r[0].New, filepath.Base(inf))
		copy, err := os.OpenFile(inf, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = copy.WriteString("\r\n; altered test fixture\r\n")
		copy.Close()
		if err != nil {
			t.Fatal(err)
		}
		if verifyINF(inf, cat) == nil {
			t.Fatal("INF modificado aceite")
		}
		t.Log("CATALOGO INF modificado rejeitado")
	})
	t.Run("Imagem", func(t *testing.T) {
		b, e := readBIOS(ctx, i)
		if e != nil {
			t.Skipf("SERVICO BIOS: %v", e)
		}
		root, e := prepare(ctx, b.Package, t.TempDir(), noop)
		if e != nil {
			t.Skipf("SERVICO ZIP BIOS não validado: %v", e)
		}
		image, e := pickImage(root, b)
		if e != nil {
			t.Fatalf("SERVICO imagem inesperada: %v", e)
		}
		t.Logf("CATALOGO imagem validada %s", filepath.Base(image))
	})
}

// Windows can retain a handle on a large catalog after signature checks.
// Let that handle close before the test runner removes temporary files.
func TestVerifyIsolatedCatalog(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CATALOG_CHILD") != "1" {
		return
	}
	if err := verifyINF(os.Getenv("DRIVERPILOT_TEST_INF"), os.Getenv("DRIVERPILOT_TEST_CAT")); err != nil {
		t.Fatal(err)
	}
}

// Both self-extractors can be large. Only fetch them on an explicit test run.
// Use synthetic hardware IDs. Do not start the downloaded EXEs or install INFs.
func TestGraphicsArchives(t *testing.T) {
	if os.Getenv("DRIVERPILOT_CHECK_GRAPHICS") != "1" {
		t.Skip("teste de pacotes de vídeo opcional")
	}
	for _, card := range []Device{
		{Name: "NVIDIA GeForce RTX 3090", Class: "Display", Version: "31.0.15.0000", IDs: []string{"PCI\\VEN_10DE&DEV_2204"}},
		{Name: "AMD Radeon RX 7900 XTX", Class: "Display", Version: "31.0.12000.0", IDs: []string{"PCI\\VEN_1002&DEV_744C&REV_C8", "PCI\\VEN_1002&DEV_744C"}},
	} {
		t.Run(card.Name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 7*time.Minute)
			defer cancel()
			r, ok := gpuRow(ctx, mockPC(), card)
			if !ok || !r.CanInstall {
				t.Skipf("SERVICO sem atualização para %s (%s)", card.Name, r.Info)
			}
			note := func(s string) {
				if !strings.HasPrefix(s, "A transferir") && !strings.HasPrefix(s, "A extrair o driver") {
					t.Log(s)
				}
			}
			dir, err := downloadGPU(ctx, r.Package, t.TempDir(), note, signGPU)
			if err != nil {
				t.Fatalf("SERVICO pacote de vídeo %s indisponível ou bloqueado (%v)", card.Name, err)
			}
			inf, cat, err := findINF(dir, r)
			if err != nil {
				t.Errorf("SERVICO %s correspondência: %v", card.Name, err)
				return
			}
			bin, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, bin, "-test.run=^TestVerifyIsolatedCatalog$")
			cmd.Env = append(os.Environ(), "DRIVERPILOT_CATALOG_CHILD=1", "DRIVERPILOT_TEST_INF="+inf, "DRIVERPILOT_TEST_CAT="+cat)
			if result, e := cmd.CombinedOutput(); e != nil {
				t.Errorf("SERVICO %s assinatura: %v %s", card.Name, e, result)
				return
			}
			t.Logf("CATALOGO vídeo %s %s validado %s", card.Name, r.New, filepath.Base(inf))
		})
	}
}
