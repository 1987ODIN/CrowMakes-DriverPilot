package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func inspect(ctx context.Context, note Notify) (View, error) {
	note("A identificar a placa e os dispositivos presentes no Windows…")
	inv, err := inventory(ctx)
	v := View{Inv: inv, Scanned: true}
	if err != nil {
		return v, err
	}
	if !inv.supported() {
		v.Status = "Modelo ou sistema incompatível. As transferências estão bloqueadas."
		return v, nil
	}
	note("A consultar os catálogos oficiais da placa, da BIOS e da gráfica…")
	var wg sync.WaitGroup
	var boardErr, biosErr error
	var extra []Row
	wg.Add(3)
	go func() { defer wg.Done(); v.Catalog, boardErr = catalog(ctx) }()
	go func() { defer wg.Done(); v.Flash, biosErr = readBIOS(ctx, inv) }()
	go func() {
		defer wg.Done()
		c, cancel := context.WithTimeout(ctx, 22*time.Second)
		defer cancel()
		seen := map[string]bool{}
		for _, d := range inv.Devices {
			if row, ok := gpuRow(c, inv, d); ok && !seen[row.Key] {
				seen[row.Key] = true
				extra = append(extra, row)
			}
		}
	}()
	wg.Wait()
	if ctx.Err() != nil {
		return v, ctx.Err()
	}
	v.Live = boardErr == nil
	if !v.Live {
		v.Catalog, _ = parsePanel(reference)
		v.Notes = append(v.Notes, "Catálogo MSI indisponível. Referência de 22/12/2026, só para consulta. "+boardErr.Error())
		v.Source = "MSI offline · referência de 22/12/2026"
	} else {
		v.Source = "MSI · " + time.Now().Format("15:04")
	}
	if biosErr != nil {
		v.Flash.Status = "Sem informação online da BIOS. Volta a verificar."
		v.Notes = append(v.Notes, "BIOS · "+biosErr.Error())
	}
	v.Rows = append(extra, rowsFor(v)...)
	if len(v.Rows) > 12 {
		v.Rows = v.Rows[:12]
	}
	switch {
	case !v.Live:
		v.Status = "MSI indisponível. A lista de 22/12/2026 é só para consulta."
	case v.Flash.Ready:
		v.Status = "Existe uma nova BIOS estável. Consulta o separador BIOS e pen USB."
	default:
		v.Status = "Verificação concluída. Escolhe as atualizações que pretendes."
	}
	return v, nil
}
func outputDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	start := []string{filepath.Dir(exe)}
	if base, err := os.UserHomeDir(); err == nil {
		start = append(start, filepath.Join(base, "Downloads"))
	}
	for _, base := range start {
		path := filepath.Join(base, "DriverPilot-Dados")
		if os.MkdirAll(path, 0700) != nil {
			continue
		}
		if f, e := os.CreateTemp(path, ".teste-"); e == nil {
			f.Close()
			os.Remove(f.Name())
			return path, nil
		}
	}
	return "", fmt.Errorf("usa uma pasta onde possas guardar ficheiros")
}
func report(v View) (string, error) {
	root, e := outputDir()
	if e != nil {
		return "", e
	}
	var s strings.Builder
	line := func(vals ...string) { s.WriteString(strings.Join(vals, "  |  ") + "\r\n") }
	line("\uFEFF"+appName, build, time.Now().Format("02/01/2006 15:04"))
	line(v.Inv.Board, v.Inv.OS)
	line("Versão local da BIOS", display(v.Inv.BIOS), "Estável MSI", display(v.Flash.Version))
	line(v.Flash.Status)
	line()
	line("Componente", "Instalado", "Publicado", "Origem", "Estado")
	for _, r := range v.Rows {
		line(r.Name, display(r.Current), display(r.New), r.Source, r.Status)
		if r.Driver.Version != "" {
			line("    "+r.Driver.Name, r.Driver.Version, r.Driver.Inf)
		}
		if r.Info != "" {
			line("    " + r.Info)
		}
	}
	for _, n := range v.Notes {
		line(n)
	}
	out, e := os.CreateTemp(root, "Drivers-"+time.Now().Format("20060102-150405")+"-*.txt")
	if e != nil {
		return "", e
	}
	_, e = out.WriteString(s.String())
	end := out.Close()
	if e != nil {
		return "", e
	}
	return out.Name(), end
}
func refreshRow(inv Inventory, r Row) (Row, error) {
	if !inv.supported() {
		return Row{}, fmt.Errorf("o modelo já não coincide")
	}
	if r.Key == "amd" || r.Key == "nvidia" {
		for _, d := range inv.Devices {
			if d.Name != r.Driver.Name || !strings.EqualFold(d.Class, "Display") || d.Code != 0 {
				continue
			}
			for _, id := range d.IDs {
				if containsID(r.Driver, id) && d.Version == r.Driver.Version {
					r.Driver = d
					return r, nil
				}
			}
		}
	} else {
		for _, fresh := range msiRows(View{Inv: inv, Live: true, Catalog: map[string]Package{r.Key: r.Package}}) {
			if fresh.Key == r.Key && fresh.CanInstall && fresh.Current == r.Current {
				return fresh, nil
			}
		}
	}
	return Row{}, fmt.Errorf("o dispositivo ou a versão mudou. Volta a verificar")
}
func operate(ctx context.Context, owner uintptr, rows []Row, apply bool, note Notify) (string, string) {
	dir, e := outputDir()
	if e != nil {
		return e.Error(), ""
	}
	var results, dirs []string
	for _, r := range rows {
		if ctx.Err() != nil {
			results = append(results, "Operação interrompida.")
			break
		}
		if apply && !r.CanInstall || !apply && !r.CanSave {
			continue
		}
		note("A preparar " + r.Name + "…")
		var root string
		var err error
		if r.Key == "nvidia" || r.Key == "amd" {
			root, err = downloadGPU(ctx, r.Package, dir, note, signGPU)
		} else {
			root, err = prepare(ctx, r.Package, dir, note)
		}
		if err != nil {
			results = append(results, r.Name+" — "+err.Error())
			continue
		}
		dirs = append(dirs, root)
		if !apply {
			results = append(results, r.Name+" — pacote verificado e extraído")
			continue
		}
		note("A confirmar o hardware para " + r.Name + "…")
		now, err := inventory(ctx)
		if err == nil {
			r, err = refreshRow(now, r)
		}
		if err != nil {
			results = append(results, err.Error())
			continue
		}
		note("A validar a assinatura e a pedir a instalação ao Windows…")
		status, err := install(ctx, owner, r, root)
		if err != nil {
			status = err.Error()
		}
		results = append(results, r.Name+" — "+status)
	}
	if len(dirs) == 0 {
		return strings.Join(results, "\n\n"), ""
	}
	if len(dirs) == 1 {
		dir = dirs[0]
	}
	return strings.Join(results, "\n\n"), dir
}
