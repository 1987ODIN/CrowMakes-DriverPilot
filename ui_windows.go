package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	ww       = 948
	hh       = 676
	wmResult = 0x8001
	ink      = 0x142C3B
	muted    = 0x536977
	teal     = 0x076855
	white    = 0xFFFFFF
	pale     = 0xE2F4EC
	line     = 0xDCE5E7
	alt      = 0xF3F7F9
	blue     = 0x135991
	amber    = 0x965300
)

var (
	u          = syscall.NewLazyDLL("user32.dll")
	g          = syscall.NewLazyDLL("gdi32.dll")
	kernel     = syscall.NewLazyDLL("kernel32.dll")
	create     = u.NewProc("CreateWindowExW")
	msgBox     = u.NewProc("MessageBoxW")
	defProc    = u.NewProc("DefWindowProcW")
	post       = u.NewProc("PostMessageW")
	invalidate = u.NewProc("InvalidateRect")
	drawText   = u.NewProc("DrawTextW")
	fillRect   = u.NewProc("FillRect")
	selectObj  = g.NewProc("SelectObject")
	deleteObj  = g.NewProc("DeleteObject")
	brush      = g.NewProc("CreateSolidBrush")
	setColour  = g.NewProc("SetTextColor")
	fonts      = map[int]uintptr{}
)

type point struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }
type paintStruct struct {
	DC              uintptr
	Erase           int32
	Area            rect
	Restore, Update int32
	Reserved        [32]byte
}
type wndClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	Small                              uintptr
}
type winMsg struct {
	Window  uintptr
	Msg     uint32
	W, L    uintptr
	Time    uint32
	Pos     point
	Private uint32
}
type hit struct {
	x, y, w, h int
	id         string
}
type result struct {
	component, stage      string
	completed             *batchResult
	message, dialog, path string
	next                  *View
	pens                  []USB
	usb, done, rescan     bool
}

var events = make(chan result, 128)
var win uintptr
var sc = 1.0
var state View
var active, hover, focus string
var sel = map[string]bool{}
var buttons []hit
var pending bool
var cancelJob context.CancelFunc
var pen int
var lastSummary string
var held []Row
var activities = map[string]string{}
var lastCount string

func step(key, stage string) { send(result{component: key, stage: stage}) }

func dim(n int) int       { return int(float64(n)*sc + 0.5) }
func px(n int) uintptr    { return uintptr(dim(n)) }
func color(c int) uintptr { return uintptr((c&255)<<16 | (c & 65280) | ((c >> 16) & 255)) }
func box(x, y, w, h int) rect {
	return rect{int32(dim(x)), int32(dim(y)), int32(dim(x + w)), int32(dim(y + h))}
}
func fill(dc uintptr, x, y, w, h, c int) {
	a := box(x, y, w, h)
	b, _, _ := brush.Call(color(c))
	fillRect.Call(dc, uintptr(unsafe.Pointer(&a)), b)
	deleteObj.Call(b)
}
func font(size int, bold bool) uintptr {
	k := size
	weight := 400
	if bold {
		k += 100
		weight = 600
	}
	if h := fonts[k]; h != 0 {
		return h
	}
	h, _, _ := g.NewProc("CreateFontW").Call(uintptr(-dim(size)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, ptr(wide("Segoe UI")))
	fonts[k] = h
	return h
}
func text(dc uintptr, x, y, w, h int, s string, size, c int, bold, center bool) {
	r := box(x, y, w, h)
	old, _, _ := selectObj.Call(dc, font(size, bold))
	setColour.Call(dc, color(c))
	flags := uintptr(0x20 | 4 | 0x8000 | 0x800)
	if center {
		flags |= 1
	}
	drawText.Call(dc, ptr(wide(strings.ReplaceAll(s, "\x00", ""))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
	selectObj.Call(dc, old)
}
func action(dc uintptr, id, name string, x, y, w, h int, primary, enabled bool) {
	bg, fg := alt, ink
	if primary {
		bg, fg = teal, white
	}
	if enabled {
		buttons = append(buttons, hit{x, y, w, h, id})
		if hover == id || focus == id {
			bg, fg = 0xD4EEE4, teal
			if primary {
				bg, fg = 0x044838, white
			}
		}
	} else {
		bg, fg = 0xE8EDF0, 0x758993
	}
	fill(dc, x, y, w, h, bg)
	text(dc, x+4, y, w-8, h, name, 14, fg, true, true)
	if focus == id && enabled {
		fill(dc, x, y+h-3, w, 3, 0x49C3A6)
	}
}
func ask(owner uintptr, title, s string) bool {
	ans, _, _ := msgBox.Call(owner, ptr(wide(s)), ptr(wide(title)), 0x4|0x20|0x100)
	return ans == 6
}
func info(title, s string) { msgBox.Call(win, ptr(wide(s)), ptr(wide(title)), 0x40) }
func redraw()              { invalidate.Call(win, 0, 0) }
func send(r result)        { events <- r; post.Call(win, wmResult, 0, 0) }
func note(s string)        { send(result{message: s}) }
func run(work func(context.Context) result) {
	if pending {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancelJob = cancel
	pending = true
	focus = ""
	redraw()
	go func() { defer cancel(); out := work(ctx); out.done = true; send(out) }()
}
func scan() {
	sel = map[string]bool{}
	run(func(ctx context.Context) result {
		v, err := inspect(ctx, note)
		if err != nil {
			v.Status = "Não foi possível concluir a verificação."
			return result{next: &v, dialog: err.Error()}
		}
		return result{next: &v}
	})
}
func readPens() {
	run(func(ctx context.Context) result {
		note("A procurar pens USB removíveis…")
		p, e := volumes(ctx)
		out := result{pens: p, usb: true, message: "Escolhe uma pen FAT32. Nenhum disco será formatado."}
		if e != nil {
			out.dialog = e.Error()
			out.message = "Não foi possível identificar a pen."
		} else if len(p) == 0 {
			out.message = "Insere uma pen USB e carrega em «Procurar pen»."
		}
		return out
	})
}
func selected() ([]Row, int) { return plan(state.Rows, sel) }
func handle(id string) {
	if id == "" || pending {
		return
	}
	switch id {
	case "all":
		if len(sel) > 0 {
			sel = map[string]bool{}
		} else {
			sel = markUpdates(state.Rows)
		}
	case "folder":
		dir, e := outputDir()
		if e != nil {
			info("Pasta", e.Error())
		} else if !openItem(dir) {
			info("Pasta de dados", dir)
		}
	case "scan":
		scan()
	case "drivers":
		active = ""
		hover = ""
		focus = ""
	case "hardware":
		active = "hardware"
		hover, focus = "", ""
	case "bios":
		active = "bios"
		hover = ""
		focus = ""
		if state.Flash.Ready {
			readPens()
		}
	case "report":
		p, e := report(state, lastSummary)
		if e != nil {
			info("Relatório", e.Error())
		} else {
			openItem(p)
		}
	case "support":
		openItem(supportURL)
	case "guide":
		openItem(flashGuide)
	case "manual":
		openItem(manualURL)
	case "biosweb":
		openItem(biosPage)
	case "pens":
		readPens()
	case "next":
		if len(state.Pens) > 0 {
			pen = (pen + 1) % len(state.Pens)
		}
	case "flash":
		b := state.Flash
		if !b.Ready || pen >= len(state.Pens) || !state.Inv.supported() {
			return
		}
		which := state.Pens[pen]
		if !usbOK(which) {
			return
		}
		if !ask(win, "Confirmar a pen", fmt.Sprintf("%s   %s   ·   %.1f GB\n\nCopiar a BIOS %s de %s para uma nova pasta nesta pen FAT32?\n\nNão há formatação nem alteração da BIOS no Windows. Guarda a chave de recuperação do BitLocker antes de usar o M-FLASH.", which.Drive, which.Label, float64(which.Size)/1e9, b.Version, boardName)) {
			return
		}
		run(func(ctx context.Context) result {
			p, e := flashUSB(ctx, which, b, note)
			if e != nil {
				return result{message: "Preparação interrompida.", dialog: e.Error()}
			}
			return result{message: "Pen verificada. Reinicia manualmente quando estiveres pronto.", dialog: "Ficheiro confirmado na pen\n" + p + "\n\nGuarda a chave de recuperação do BitLocker, se ativo. Reinicia com a pen inserida e prime Delete para entrar na BIOS. Abre M-FLASH e seleciona este ficheiro. Confirma o modelo antes de avançar. Não retires a pen nem cortes a alimentação durante a atualização."}
		})
	case "save", "apply":
		rows, n := selected()
		apply := id == "apply"
		if len(rows) == 0 || apply && n == 0 || !state.Inv.supported() {
			return
		}
		if apply && !ask(win, "Confirmar atualização", confirmBatch(rows)) {
			return
		}
		activities = map[string]string{}
		lastCount = ""
		run(func(ctx context.Context) result {
			out := operate(ctx, win, rows, apply, note, step)
			summary := fmt.Sprintf("%d de %d pacotes verificados. Consulta o resultado com R.", out.verified, len(rows))
			return result{completed: &out, path: out.folder, message: summary, rescan: apply && out.verified > 0}
		})

	default:
		for _, r := range state.Rows {
			if id != "row/"+r.Key {
				continue
			}
			if r.CanSave {
				if sel[r.Key] {
					delete(sel, r.Key)
				} else {
					sel[r.Key] = true
				}
			} else if r.Status == "Ver no site" {
				if r.Key == "amd" {
					openItem(amdPage)
				} else if r.Key == "nvidia" {
					openItem(nvidiaPage)
				}
			} else {
				info(r.Name, r.Info+"\n\n"+r.Source+"   "+r.New+"   "+r.Package.Released)
			}
			break
		}
	}
	redraw()
}
func drawDrivers(dc uintptr) {
	if !state.Inv.supported() {
		message := "A verificar o computador…"
		sub := "A aplicação não instala nada ao abrir."
		if !pending {
			message = "Não foi possível validar esta configuração"
			sub = "É necessário Windows 11 x64 e uma MSI " + boardName + ". O código MS-7E07, por si só, não chega."
		}
		text(dc, 45, 200, 858, 46, message, 24, ink, true, true)
		text(dc, 45, 252, 858, 48, sub, 15, muted, false, true)
		text(dc, 40, 306, 868, 42, state.Inv.Board+"    "+state.Inv.OS, 16, muted, false, true)
		return
	}
	fill(dc, 24, 137, 900, 31, alt)
	for _, t := range []struct {
		x int
		s string
	}{{64, "COMPONENTE"}, {341, "INSTALADO"}, {474, "DISPONÍVEL"}, {604, "ESTADO"}, {752, "OPERAÇÃO"}} {
		text(dc, t.x, 137, 178, 31, t.s, 12, muted, true, false)
	}
	rows, n := selected()
	desc := "Marca vários drivers ou usa «Marcar atualizações». Os pacotes com «Ver pacote» são apenas para transferência."
	if len(rows) > 0 {
		desc = fmt.Sprintf("Para instalar: %d    ·    Apenas transferir: %d    ·    As instalações são feitas uma a uma, com a rede no fim.", n, len(rows)-n)
	}
	if len(rows) == 0 && lastCount != "" {
		desc = lastCount
	}
	for i, r := range state.Rows {
		y := 168 + i*31
		id := "row/" + r.Key
		if !pending {
			buttons = append(buttons, hit{24, y, 900, 31, id})
		}
		if hover == id || focus == id {
			fill(dc, 24, y, 900, 31, alt)
			desc = r.Info
			if r.Package.Size > 0 {
				desc += fmt.Sprintf("   ·   %.1f MB   ·   %s", float64(r.Package.Size)/1e6, r.Package.Released)
			}
		}
		if sel[r.Key] {
			fill(dc, 24, y, 900, 31, pale)
		}
		if r.CanSave {
			fill(dc, 37, y+8, 15, 15, muted)
			fill(dc, 38, y+9, 13, 13, white)
			if sel[r.Key] {
				fill(dc, 37, y+8, 15, 15, teal)
				text(dc, 36, y+4, 17, 22, "✓", 14, white, true, true)
			}
		}
		text(dc, 64, y, 273, 31, r.Name, 14, ink, true, false)
		text(dc, 341, y, 130, 31, display(r.Current), 13, muted, false, false)
		text(dc, 474, y, 127, 31, display(r.New), 13, ink, false, false)
		c := muted
		if r.CanInstall {
			c = teal
		} else if r.CanSave || r.Status == "Ver no site" {
			c = amber
		}
		text(dc, 604, y, 145, 31, r.Status, 13, c, true, false)
		stage := activities[r.Key]
		color := blue
		switch stage {
		case "Transferido", "Confirmado", "Pronto":
			color = teal
		case "Falhou", "Falha de DNS", "Cancelado", "Sem alteração", "Ver resultado", "Por confirmar", "Reiniciar":
			color = amber
		}
		text(dc, 752, y, 168, 31, stage, 13, color, true, false)
		fill(dc, 24, y+30, 900, 1, line)
	}
	text(dc, 29, 541, 895, 31, desc, 13, muted, false, false)
	available := len(markUpdates(state.Rows))
	label := "Marcar atualizações"
	if len(rows) > 0 {
		label = "Limpar seleção"
	}
	action(dc, "all", label, 24, 611, 181, 39, false, !pending && (available > 0 || len(rows) > 0))
	action(dc, "folder", "Abrir pasta", 215, 611, 133, 39, false, !pending)
	action(dc, "report", "Relatório (R)", 358, 611, 136, 39, false, !pending)
	action(dc, "save", fmt.Sprintf("Só transferir (%d)", len(rows)), 504, 611, 181, 39, false, len(rows) > 0 && !pending)
	action(dc, "apply", fmt.Sprintf("Instalar (%d)", n), 695, 611, 229, 39, true, !pending && n > 0)
}
func drawBIOS(dc uintptr) {
	b := state.Flash
	text(dc, 33, 144, 865, 32, "BIOS  /  "+boardName, 15, teal, true, false)
	fill(dc, 32, 188, 884, 93, alt)
	text(dc, 52, 194, 225, 31, "VERSÃO INSTALADA", 12, muted, true, false)
	text(dc, 52, 220, 260, 46, display(state.Inv.BIOS), 24, ink, true, false)
	text(dc, 350, 194, 240, 31, "ESTÁVEL NA MSI", 12, muted, true, false)
	text(dc, 350, 220, 273, 46, display(b.Version), 24, ink, true, false)
	text(dc, 647, 194, 228, 31, "PUBLICADA EM", 12, muted, true, false)
	text(dc, 647, 220, 249, 46, display(b.Released), 24, ink, true, false)
	text(dc, 33, 289, 882, 31, b.Status, 16, ink, true, false)
	text(dc, 33, 331, 878, 28, "1. Insere uma pen USB FAT32. A aplicação cria uma pasta nova e verifica a cópia.", 15, ink, false, false)
	text(dc, 33, 359, 878, 28, "2. Guarda a chave de recuperação se usares BitLocker. Reinicia e prime Delete para abrir a BIOS.", 15, ink, false, false)
	text(dc, 33, 387, 878, 28, "3. Em M-FLASH, escolhe a imagem com o nome original. Mantém a alimentação e a pen ligadas.", 15, ink, false, false)
	msg := "Nenhuma pen selecionada"
	ok := false
	if pen < len(state.Pens) {
		disk := state.Pens[pen]
		ok = usbOK(disk)
		msg = fmt.Sprintf("%s  %s  ·  %s  ·  %.1f GB livres", disk.Drive, disk.Label, disk.FS, float64(disk.Free)/1e9)
		if !ok {
			msg += "  ·  Requer FAT32 e 160 MB"
		}
	}
	fill(dc, 33, 441, 881, 55, alt)
	text(dc, 46, 441, 522, 55, msg, 14, ink, true, false)
	action(dc, "next", "Outra pen", 574, 450, 135, 37, false, !pending && len(state.Pens) > 1)
	action(dc, "pens", "Procurar pen", 723, 450, 177, 37, false, !pending && b.Ready)
	text(dc, 33, 505, 880, 45, "M-FLASH lê a pen diretamente. Não é preciso torná-la arrancável nem mudar o nome para MSI.ROM.", 14, muted, false, false)
	action(dc, "guide", "Guia M-FLASH", 29, 611, 162, 39, false, !pending)
	action(dc, "manual", "Manual da placa", 205, 611, 165, 39, false, !pending)
	action(dc, "biosweb", "BIOS na MSI", 384, 611, 157, 39, false, !pending)
	action(dc, "flash", "Preparar pen para M-FLASH", 637, 611, 287, 39, true, !pending && b.Ready && ok)
}
func paint(dc uintptr) {
	buttons = nil
	g.NewProc("SetBkMode").Call(dc, 1)
	fill(dc, 0, 0, ww, hh, white)
	fill(dc, 0, 0, ww, 77, ink)
	fill(dc, 24, 21, 6, 36, 0x50D7AB)
	text(dc, 43, 9, 175, 25, "C R O W M A K E S", 12, 0x75E1C5, true, false)
	text(dc, 41, 29, 194, 38, "DriverPilot", 27, white, true, false)
	text(dc, 252, 9, 512, 32, boardName, 17, white, true, false)
	detail := "Windows 11 x64   ·   Portátil   ·   v" + build
	if state.Inv.supported() {
		detail = state.Inv.CPU + "   ·   BIOS " + display(state.Inv.BIOS) + "   ·   v" + build
	}
	text(dc, 252, 37, 506, 26, detail, 13, 0xC0D4DF, false, false)
	action(dc, "scan", "Verificar agora", 766, 20, 158, 38, true, !pending)
	action(dc, "drivers", "Drivers", 24, 89, 126, 37, active == "", !pending)
	label := "BIOS e pen USB"
	if state.Flash.Ready {
		label += "   •"
	}
	action(dc, "bios", label, 160, 89, 179, 37, active == "bios", !pending && state.Inv.supported())
	action(dc, "hardware", "Hardware", 349, 89, 145, 37, active == "hardware", !pending && state.Inv.Board != "")
	action(dc, "support", "Suporte MSI  ↗", 766, 89, 158, 37, false, !pending)
	if active == "hardware" {
		drawHardware(dc)
	} else if active == "bios" {
		drawBIOS(dc)
	} else {
		drawDrivers(dc)
	}
	fill(dc, 24, 575, 900, 1, line)
	c := muted
	if pending {
		c = teal
	}
	text(dc, 26, 577, 687, 29, state.Status, 14, c, pending, false)
	text(dc, 718, 577, 204, 29, state.Source, 13, muted, true, true)
}
func render() {
	var ps paintStruct
	dc, _, _ := u.NewProc("BeginPaint").Call(win, uintptr(unsafe.Pointer(&ps)))
	mem, _, _ := g.NewProc("CreateCompatibleDC").Call(dc)
	bmp, _, _ := g.NewProc("CreateCompatibleBitmap").Call(dc, px(ww), px(hh))
	old, _, _ := selectObj.Call(mem, bmp)
	paint(mem)
	g.NewProc("BitBlt").Call(dc, 0, 0, px(ww), px(hh), mem, 0, 0, 0xCC0020)
	selectObj.Call(mem, old)
	deleteObj.Call(bmp)
	g.NewProc("DeleteDC").Call(mem)
	u.NewProc("EndPaint").Call(win, uintptr(unsafe.Pointer(&ps)))
}
func at(pos uintptr) string {
	x := int(float64(int16(pos)) / sc)
	y := int(float64(int16(pos>>16)) / sc)
	for _, b := range buttons {
		if x >= b.x && x < b.x+b.w && y >= b.y && y < b.y+b.h {
			return b.id
		}
	}
	return ""
}
func proc(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
	switch msg {
	case 0x000F:
		if win != 0 {
			render()
			return 0
		}
	case 0x0014:
		return 1
	case 0x0200:
		h := at(l)
		if h != hover {
			hover = h
			focus = ""
			redraw()
		}
		return 0
	case 0x0202:
		handle(at(l))
		return 0
	case 0x0100:
		if w == 'A' && !pending && active == "" && state.Inv.supported() {
			handle("all")
		} else if w == 'P' && !pending {
			handle("folder")
		} else if w == 'R' && !pending && state.Inv.Board != "" {
			handle("report")
		} else if w == 0x74 && !pending {
			handle("scan")
		} else if w == 13 || w == 32 {
			handle(focus)
		} else if len(buttons) > 0 && (w == 9 || w >= 37 && w <= 40) {
			idx := -1
			for i, b := range buttons {
				if b.id == focus {
					idx = i
				}
			}
			step := 1
			if w == 37 || w == 38 {
				step = -1
			}
			focus = buttons[(idx+step+len(buttons))%len(buttons)].id
			hover = ""
			redraw()
		}
		return 0
	case wmResult:
		var r result
		select {
		case r = <-events:
		default:
			return 0
		}
		if r.component != "" {
			activities[r.component] = r.stage
		}
		if r.next != nil {
			state = *r.next
			holdRows(state.Rows, held)
			pen = 0
		}
		if r.usb {
			state.Pens = r.pens
			pen = 0
		}
		if r.message != "" {
			state.Status = r.message
		}
		if r.done {
			pending = false
		}
		redraw()
		if r.dialog != "" {
			info(appName, r.dialog)
		}
		if r.path != "" && !r.rescan {
			openItem(r.path)
		}
		if r.completed != nil {
			out := r.completed
			lastCount = r.message
			lastSummary = out.text
			held = append(held, out.held...)
			path, err := saveResult(lastSummary)
			if err != nil || !openItem(path) {
				info("Resultado da operação", lastSummary)
			}
		}
		if r.rescan {
			scan()
		}
		return 0
	case 0x10:
		if pending {
			if ask(win, appName, "Pedir para parar a operação? Um instalador já iniciado poderá ter de terminar antes de fechares.") {
				cancelJob()
			}
			return 0
		}
		u.NewProc("DestroyWindow").Call(hwnd)
		return 0
	case 2:
		u.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	code, _, _ := defProc.Call(hwnd, uintptr(msg), w, l)
	return code
}
func main() {
	runtime.LockOSThread()
	u.NewProc("SetProcessDPIAware").Call()
	dpi, _, _ := u.NewProc("GetDpiForSystem").Call()
	sc = float64(dpi) / 96
	sx, _, _ := u.NewProc("GetSystemMetrics").Call(0)
	sy, _, _ := u.NewProc("GetSystemMetrics").Call(1)
	for sc > 0.6 && (px(ww+25) > sx || px(hh+100) > sy) {
		sc -= 0.025
	}
	mod, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	cursor, _, _ := u.NewProc("LoadCursorW").Call(0, 32512)
	icon, _, _ := u.NewProc("LoadIconW").Call(mod, 1)
	if icon == 0 {
		icon, _, _ = u.NewProc("LoadIconW").Call(0, 32512)
	}
	cl := wndClass{Proc: syscall.NewCallback(proc), Instance: mod, Name: wide("CrowMakes.DriverPilot.Window"), Cursor: cursor, Icon: icon}
	cl.Size = uint32(unsafe.Sizeof(cl))
	if ok, _, _ := u.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&cl))); ok == 0 {
		info(appName, "Não consegui iniciar a janela.")
		os.Exit(1)
	}
	style := uintptr(0x00CA0000)
	r := box(0, 0, ww, hh)
	u.NewProc("AdjustWindowRect").Call(uintptr(unsafe.Pointer(&r)), style, 0)
	width, height := uintptr(r.R-r.L), uintptr(r.B-r.T)
	win, _, _ = create.Call(0, ptr(cl.Name), ptr(wide(appName+"  ·  "+boardName)), style, (sx-width)/2, (sy-height)/2, width, height, 0, 0, mod, 0)
	if win == 0 {
		info(appName, "O Windows não conseguiu criar a janela.")
		os.Exit(1)
	}
	u.NewProc("ShowWindow").Call(win, 5)
	scan()
	var msg winMsg
	get := u.NewProc("GetMessageW")
	trans := u.NewProc("TranslateMessage")
	dispatch := u.NewProc("DispatchMessageW")
	for {
		ok, _, _ := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ok) <= 0 {
			break
		}
		trans.Call(uintptr(unsafe.Pointer(&msg)))
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
	for _, f := range fonts {
		deleteObj.Call(f)
	}
}

func drawHardware(dc uintptr) {
	v := state.Inv
	for i, pair := range [][2]string{{"Placa-mãe", v.Board}, {"Processador", v.CPU}, {"BIOS instalada", v.biosText()}, {"Sistema", fmt.Sprintf("%s · versão %d · %s", v.OS, v.Build, v.Arch)}, {"Memória RAM", v.ram()}} {
		y := 143 + i*35
		text(dc, 34, y, 165, 33, pair[0], 15, muted, true, false)
		text(dc, 203, y, 706, 33, pair[1], 16, ink, true, false)
	}
	fill(dc, 24, 330, 900, 32, alt)
	for _, h := range []struct {
		x int
		s string
	}{{34, "POSIÇÃO"}, {196, "TAMANHO"}, {305, "CONFIGURAÇÃO"}, {500, "FABRICANTE"}, {658, "REFERÊNCIA"}} {
		text(dc, h.x, 330, 160, 32, h.s, 12, muted, true, false)
	}
	for i, m := range v.Memory {
		if i >= 4 {
			break
		}
		y := 366 + i*39
		text(dc, 34, y, 157, 38, display(m.Slot), 14, ink, true, false)
		text(dc, 196, y, 106, 38, capacity(m.Capacity), 14, ink, false, false)
		text(dc, 305, y, 190, 38, m.label(), 14, ink, false, false)
		text(dc, 500, y, 155, 38, display(m.Maker), 14, ink, false, false)
		text(dc, 658, y, 261, 38, display(m.Part), 14, ink, false, false)
		fill(dc, 24, y+38, 900, 1, line)
	}
	text(dc, 33, 534, 876, 32, "O Windows comunica a configuração da RAM através do SMBIOS. A velocidade não é medida em tempo real.", 14, muted, false, false)
	text(dc, 26, 611, 635, 39, "R abre o relatório em texto. F5 repete a verificação.", 15, muted, false, false)
	action(dc, "report", "Abrir relatório (R)", 700, 611, 224, 39, true, !pending)
}
