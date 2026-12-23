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
		v.Notes = append(v.Notes, "Catálogo MSI indisponível. Referência de 22/12/2026, só para consulta. "+friendlyError(boardErr))
		v.Source = "MSI offline · referência de 22/12/2026"
	} else {
		v.Source = "MSI · " + time.Now().Format("15:04")
	}
	if biosErr != nil {
		v.Flash.Status = "Sem informação online da BIOS. Volta a verificar."
		v.Notes = append(v.Notes, "BIOS · "+friendlyError(biosErr))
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
func report(v View, latest string) (string, error) {
	root, e := outputDir()
	if e != nil {
		return "", e
	}
	var s strings.Builder
	line := func(vals ...string) { s.WriteString(strings.Join(vals, "  |  ") + "\r\n") }
	line("\uFEFF"+appName, build, time.Now().Format("02/01/2006 15:04"))
	line(v.Inv.Board, v.Inv.OS)
	line("Processador", display(v.Inv.CPU))
	line("Memória RAM", v.Inv.ram())
	for _, m := range v.Inv.Memory {
		line("Módulo", display(m.Slot), capacity(m.Capacity), m.label(), display(m.Maker), display(m.Part))
	}
	if latest != "" {
		line()
		line("Última operação desta sessão")
		line(strings.ReplaceAll(latest, "\n", "\r\n"))
		line()
	}
	line("Versão local da BIOS", v.Inv.biosText(), "Estável MSI", display(v.Flash.Version))
	line(v.Flash.Status)
	line()
	line("Controladores")
	for _, r := range v.Rows {
		line()
		line(r.Name + ". " + r.Status + ".")
		local := r.Current
		if local == "" {
			local = "versão não identificada"
		}
		line("No computador: " + local + ". No catálogo " + r.Source + ": " + display(r.New) + ".")
		if r.Driver.Version != "" {
			line("    "+r.Driver.Name, r.Driver.Version, r.Driver.Inf)
		}
		if r.Info != "" {
			line("    " + r.Info)
		}
	}
	for _, d := range serialDevices(v.Inv) {
		line("Serial IO", d.Name, d.Version, d.Inf)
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
			if fresh.Key == r.Key && fresh.CanInstall && fresh.Current == r.Current && (isIntelSetup(r.Key) || matchesDevice(fresh.Driver, r.Driver)) {
				return fresh, nil
			}
		}
	}
	return Row{}, fmt.Errorf("o dispositivo ou a versão mudou. Volta a verificar")
}
func downloads(ctx context.Context, dir string, note Notify, progress progressFn) fetchFn {
	return func(r Row) (string, error) {
		message := func(s string) {
			switch {
			case strings.HasPrefix(s, "A transferir "):
				parts := strings.Split(s, "  ·  ")
				if len(parts) > 1 {
					progress(r.Key, "A transferir "+parts[len(parts)-1])
				}
			case strings.HasPrefix(s, "A validar o ZIP"):
				progress(r.Key, "A verificar ZIP")
			case strings.HasPrefix(s, "A aguardar"):
				progress(r.Key, "A repetir")
			case strings.HasPrefix(s, "A tentar o segundo"):
				progress(r.Key, "MSI · servidor 2")
			case strings.Contains(s, "extrair"):
				progress(r.Key, "A extrair")
			case strings.Contains(s, "assinatura"):
				progress(r.Key, "A verificar")
			}
			note(s)
		}
		get := func(candidate Row) (string, error) {
			if candidate.Key == "nvidia" || candidate.Key == "amd" {
				return downloadGPU(ctx, candidate.Package, dir, message, signGPU)
			}
			return prepare(ctx, candidate.Package, dir, message)
		}
		return fetchRetry(ctx, r, message, get, 2*time.Second, 5*time.Second)
	}
}
func operate(ctx context.Context, owner uintptr, rows []Row, apply bool, note Notify, progress progressFn) batchResult {
	dir, e := outputDir()
	if e != nil {
		return batchResult{text: e.Error(), failed: len(rows)}
	}
	fetch := downloads(ctx, dir, note, progress)
	applyOne := func(r Row, root string) installResult {
		note("A confirmar o hardware para " + r.Name + "…")
		now, err := inventory(ctx)
		if err != nil {
			return installResult{text: friendlyError(err)}
		}
		fresh, err := refreshRow(now, r)
		if err != nil {
			return installResult{text: err.Error()}
		}
		note("A validar as assinaturas e a pedir a instalação de " + r.Name + "…")
		return install(ctx, owner, fresh, root, now)
	}
	return batch(ctx, rows, dir, apply, note, fetch, applyOne, progress)
}

func saveResult(summary string) (string, error) {
	dir, err := outputDir()
	if err != nil {
		return "", err
	}
	out, err := os.CreateTemp(dir, "Resultado-"+time.Now().Format("20060102-150405")+"-*.txt")
	if err != nil {
		return "", err
	}
	_, err = fmt.Fprintf(out, "\uFEFF%s %s\r\n%s\r\n\r\n%s\r\n\r\nVolta a verificar as versões com F5. Para abrir o relatório completo usa a tecla R.\r\n", appName, build, time.Now().Format("02/01/2006 15:04"), strings.ReplaceAll(summary, "\n", "\r\n"))
	closeErr := out.Close()
	if err != nil {
		return "", err
	}
	return out.Name(), closeErr
}
