package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

func networkRow(k string) bool { return k == "lan" || k == "wifi" }
func offline(err error) bool {
	var dns *net.DNSError
	var op *net.OpError
	var timeout net.Error
	return errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &timeout) && timeout.Timeout()) || errors.As(err, &dns) || errors.As(err, &op) || errors.Is(err, context.DeadlineExceeded)
}
func friendlyError(err error) string {
	var dns *net.DNSError
	if errors.Is(err, context.Canceled) {
		return "Operação cancelada."
	}
	if errors.As(err, &dns) {
		return "O Windows não conseguiu localizar o servidor " + dns.Name + " (DNS). Verifica a ligação e tenta novamente."
	}
	if offline(err) {
		return "A ligação ao servidor falhou. Quando a rede estiver disponível, tenta novamente."
	}
	return err.Error()
}

type staged struct {
	row  Row
	root string
	err  error
}
type batchResult struct {
	text, folder     string
	held             []Row
	verified, failed int
}
type installResult struct {
	text  string
	hold  bool
	label string
}
type progressFn func(string, string)

func plan(rows []Row, checked map[string]bool) ([]Row, int) {
	var work []Row
	n := 0
	for _, r := range rows {
		if !checked[r.Key] || !r.CanSave {
			continue
		}
		work = append(work, r)
		if r.CanInstall {
			n++
		}
	}
	return work, n
}

func markUpdates(rows []Row) map[string]bool {
	eligible := map[string]bool{}
	for _, r := range rows {
		if r.CanInstall && r.CanSave {
			eligible[r.Key] = true
		}
	}
	return eligible
}

func confirmBatch(rows []Row) string {
	var install, save []string
	for _, r := range rows {
		if !r.CanSave {
			continue
		}
		title := r.Name + "   " + r.New
		if r.CanInstall {
			install = append(install, title)
		} else {
			save = append(save, title)
		}
	}
	s := fmt.Sprintf("Transferir e instalar (%d)\n%s", len(install), strings.Join(install, "\n"))
	if len(save) > 0 {
		s += fmt.Sprintf("\n\nApenas transferir (%d)\n%s", len(save), strings.Join(save, "\n"))
	}
	return s + "\n\nOs pacotes são verificados antes de instalar. Se um falhar, os outros continuam. O Windows pode pedir autorização por driver. A rede é atualizada no fim e pode desligar-se por instantes. Continuar?"
}

type fetchFn func(Row) (string, error)
type applyFn func(Row, string) installResult

func fetchRetry(ctx context.Context, r Row, note Notify, fetch fetchFn, waits ...time.Duration) (string, error) {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		candidate := r
		if attempt == 1 && r.Package.Key == r.Key && allowedZIP(r.Package.URL) {
			alt := strings.Replace(r.Package.URL, "https://download.msi.com/", "https://download-2.msi.com/", 1)
			if alt != r.Package.URL && allowedZIP(alt) {
				candidate.Package.URL = alt
				note("A tentar o segundo servidor da MSI para " + r.Name + "…")
			}
		}
		root, err := fetch(candidate)
		if err == nil || !offline(err) || attempt >= len(waits) {
			return root, err
		}
		note(fmt.Sprintf("A aguardar a rede para %s. Nova tentativa %d de %d…", r.Name, attempt+1, len(waits)))
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(waits[attempt]):
		}
	}
}

// Each worker owns a separate slot. Finish all transfers before any UAC
// prompt. A serial install phase allows Windows to finish each PnP change.
func batch(ctx context.Context, rows []Row, dir string, apply bool, note Notify, fetch fetchFn, install applyFn, progress progressFn) batchResult {
	var b batchResult
	var tasks []staged
	var messages []string
	if progress == nil {
		progress = func(string, string) {}
	}
	for _, r := range rows {
		if !r.CanSave {
			continue
		}
		tasks = append(tasks, staged{row: r})
		progress(r.Key, "Em fila")
	}
	if len(tasks) == 0 {
		b.text = "Não há pacotes selecionados."
		return b
	}
	note(fmt.Sprintf("A preparar %d pacotes. Acompanha o progresso na coluna Operação.", len(tasks)))
	queue := make(chan *staged, len(tasks))
	for i := range tasks {
		queue <- &tasks[i]
	}
	close(queue)
	var workers sync.WaitGroup
	// Avoid extracting two multi-GB graphics archives simultaneously.
	heavy := make(chan struct{}, 1)
	for range min(3, len(tasks)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for task := range queue {
				r := task.row
				if ctx.Err() != nil {
					task.err = ctx.Err()
					progress(r.Key, "Cancelado")
					continue
				}
				large := r.Key == "amd" || r.Key == "nvidia" || r.Package.Size > 256<<20
				if large {
					select {
					case heavy <- struct{}{}:
					case <-ctx.Done():
						task.err = ctx.Err()
						progress(r.Key, "Cancelado")
						continue
					}
				}
				progress(r.Key, "A transferir")
				task.root, task.err = fetch(r)
				if large {
					<-heavy
				}
				switch {
				case task.err != nil:
					label := "Falhou"
					var dns *net.DNSError
					if errors.As(task.err, &dns) {
						label = "Falha de DNS"
					} else if errors.Is(task.err, context.Canceled) {
						label = "Cancelado"
					}
					progress(r.Key, label)
				case apply && r.CanInstall:
					progress(r.Key, "Pronto")
				default:
					progress(r.Key, "Transferido")
				}
			}
		}()
	}
	workers.Wait()
	var ready []staged
	for _, task := range tasks {
		r := task.row
		if task.err != nil {
			b.failed++
			messages = append(messages, r.Name+" — não foi possível preparar o pacote. "+friendlyError(task.err))
			continue
		}
		b.verified++
		b.folder = dir
		rel, err := filepath.Rel(dir, task.root)
		if err != nil || !filepath.IsLocal(rel) {
			rel = filepath.Base(task.root)
		}
		line := r.Name + " " + r.New + " — pacote verificado e extraído.\nPasta: DriverPilot-Dados" + string(filepath.Separator) + rel
		if apply && r.CanInstall {
			ready = append(ready, task)
		} else if apply {
			line += "\nSó transferência. A aplicação não confirmou os requisitos para instalar."
		}
		messages = append(messages, line)
	}
	if len(ready) > 0 {
		sort.SliceStable(ready, func(i, j int) bool { return !networkRow(ready[i].row.Key) && networkRow(ready[j].row.Key) })
		messages = append(messages, "INSTALAÇÃO")
		for i, task := range ready {
			r := task.row
			if ctx.Err() != nil {
				progress(r.Key, "Não instalado")
				continue
			}
			note(fmt.Sprintf("Instalação %d de %d · %s", i+1, len(ready), r.Name))
			progress(r.Key, "A instalar")
			status := install(r, task.root)
			if status.label == "" {
				status.label = "Ver resultado"
			}
			progress(r.Key, status.label)
			messages = append(messages, r.Name+" — "+status.text)
			if status.hold {
				b.held = append(b.held, r)
			}
		}
	}
	if ctx.Err() != nil {
		messages = append(messages, "Operação interrompida. Confirma as versões antes de continuar.")
	}
	b.text = fmt.Sprintf("Pacotes verificados: %d de %d.\n\n", b.verified, len(tasks)) + strings.Join(messages, "\n\n")
	return b
}
func matchesDevice(a, b Device) bool {
	if len(a.IDs) == 0 || len(b.IDs) == 0 {
		return false
	}
	return strings.EqualFold(a.IDs[0], b.IDs[0])
}
func holdRows(rows []Row, held []Row) {
	for i := range rows {
		r := &rows[i]
		for _, old := range held {
			if r.Key == old.Key && same(r.New, old.New) && r.Current == old.Current && matchesDevice(r.Driver, old.Driver) && r.CanInstall {
				r.CanInstall = false
				r.CanSave = false
				r.Status = "Windows manteve"
				r.Info = "O Windows não aplicou este pacote (259). A repetição está suspensa nesta sessão. Consulta o relatório."
			}
		}
	}
}
func pnputilResult(code uint32, current, target string) installResult {
	if same(current, target) {
		return installResult{"Versão " + current + " confirmada no Windows.", false, "Confirmado"}
	}
	if valid(current) && valid(target) && cmp(current, target) > 0 {
		return installResult{"O Windows já usa uma versão mais recente (" + current + ").", false, "Mais recente"}
	}
	active := "O Windows ainda não comunicou a versão ativa."
	if valid(current) {
		active = "Versão ativa no Windows: " + current + "."
	}
	if code == 259 {
		return installResult{"O Windows não aplicou o pacote (259). " + active + " O controlador atual tem preferência ou o pacote não corresponde ao dispositivo. Não forces a instalação.", true, "Sem alteração"}
	}
	return installResult{"Pedido aceite. " + active + " A versão pretendida ainda não foi confirmada. Volta a verificar depois de reiniciar.", false, "Por confirmar"}
}
