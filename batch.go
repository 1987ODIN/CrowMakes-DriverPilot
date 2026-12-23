package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

func networkRow(k string) bool { return k == "lan" || k == "wifi" }
func offline(err error) bool {
	var dns *net.DNSError
	var op *net.OpError
	return errors.As(err, &dns) || errors.As(err, &op) || errors.Is(err, context.DeadlineExceeded)
}
func friendlyError(err error) string {
	var dns *net.DNSError
	if errors.Is(err, context.Canceled) {
		return "Operação cancelada."
	}
	if errors.As(err, &dns) {
		return "O Windows não conseguiu localizar o servidor de transferências (DNS). Verifica a ligação e tenta novamente."
	}
	if offline(err) {
		return "A ligação ao servidor falhou. Quando a rede estiver disponível, tenta novamente."
	}
	return err.Error()
}

type staged struct {
	row  Row
	root string
}
type batchResult struct {
	text, folder string
	held         []Row
}
type installResult struct {
	text string
	hold bool
}
type fetchFn func(Row) (string, error)
type applyFn func(Row, string) installResult

func fetchRetry(ctx context.Context, r Row, note Notify, fetch fetchFn, waits ...time.Duration) (string, error) {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		root, err := fetch(r)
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

// Stage every download before running the first installer. A network driver
// can interrupt connectivity even when Windows returns success.
func batch(ctx context.Context, rows []Row, dir string, apply bool, note Notify, fetch fetchFn, install applyFn) batchResult {
	var b batchResult
	var tasks []staged
	var messages []string
	for _, r := range rows {
		if ctx.Err() != nil {
			break
		}
		if apply && !r.CanInstall || !apply && !r.CanSave {
			continue
		}
		note("A transferir e verificar " + r.Name + "…")
		root, err := fetch(r)
		if err != nil {
			messages = append(messages, r.Name+" — transferência não concluída. "+friendlyError(err))
			continue
		}
		tasks = append(tasks, staged{r, root})
		if !apply {
			messages = append(messages, r.Name+" — pacote verificado e extraído.")
		}
	}
	if len(tasks) > 0 {
		b.folder = dir
	}
	if len(tasks) == 1 {
		b.folder = tasks[0].root
	}
	if apply {
		sort.SliceStable(tasks, func(i, j int) bool { return !networkRow(tasks[i].row.Key) && networkRow(tasks[j].row.Key) })
		for _, task := range tasks {
			if ctx.Err() != nil {
				break
			}
			status := install(task.row, task.root)
			messages = append(messages, task.row.Name+" — "+status.text)
			if status.hold {
				b.held = append(b.held, task.row)
			}
		}
	}
	if ctx.Err() != nil {
		messages = append(messages, "Operação interrompida. Confirma as versões antes de continuar.")
	}
	b.text = strings.Join(messages, "\n\n")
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
		return installResult{"Versão " + current + " confirmada no Windows.", false}
	}
	if valid(current) && valid(target) && cmp(current, target) > 0 {
		return installResult{"O Windows já usa uma versão mais recente (" + current + ").", false}
	}
	active := "O Windows ainda não comunicou a versão ativa."
	if valid(current) {
		active = "Versão ativa no Windows: " + current + "."
	}
	if code == 259 {
		return installResult{"O Windows não aplicou o pacote (259). " + active + " O controlador atual tem preferência ou o pacote não corresponde ao dispositivo. Não forces a instalação.", true}
	}
	return installResult{"Pedido aceite. " + active + " A versão pretendida ainda não foi confirmada. Volta a verificar depois de reiniciar.", false}
}
