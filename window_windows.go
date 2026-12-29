package main

// The window and the icon in the tray on Windows. The window shows the page from page.go with WebView2, which is part of Windows.
// The user decides when it goes into the tray: with the button for it, or when the window asks after a click on the X. It never does so by itself.

import (
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var hasTray = true

//go:embed assets/tray-on.png
var iconOn []byte

//go:embed assets/tray-paused.png
var iconPaused []byte

//go:embed assets/tray-wait.png
var iconWait []byte

const (
	wmDestroy, wmMove, wmSize, wmClose, wmSetFocus, wmGetMinMax, wmCommand, wmTimer = 0x2, 0x3, 0x5, 0x10, 0x7, 0x24, 0x111, 0x113
	wmLeftUp, wmRightUp, wmBalloonClick, wmDpiChanged                               = 0x202, 0x205, 0x405, 0x2E0
	wmEndSession, wmPower, powerSuspend, powerResume                                = 0x16, 0x218, 0x4, 0x12
	wmTray, wmShow, wmHide, wmQuit, wmTrayNew                                       = 0x8001, 0x8002, 0x8003, 0x8004, 0x8005
	timerTray, timerAsked, timerFree                                                = 1, 2, 3
	menuOpen, menuPause, menuQuit                                                   = 11, 12, 13
)

var (
	user32, shell32, gdi32, dwmapi, kernel32 = windows.NewLazySystemDLL("user32"), windows.NewLazySystemDLL("shell32"), windows.NewLazySystemDLL("gdi32"), windows.NewLazySystemDLL("dwmapi"), windows.NewLazySystemDLL("kernel32")
	registerClass, createWindow, defWindow   = user32.NewProc("RegisterClassExW"), user32.NewProc("CreateWindowExW"), user32.NewProc("DefWindowProcW")
	getMessage, translate, dispatch          = user32.NewProc("GetMessageW"), user32.NewProc("TranslateMessage"), user32.NewProc("DispatchMessageW")
	isDialogMessage, postMessage, postQuit   = user32.NewProc("IsDialogMessageW"), user32.NewProc("PostMessageW"), user32.NewProc("PostQuitMessage")
	show, foreground, destroyWindow          = user32.NewProc("ShowWindow"), user32.NewProc("SetForegroundWindow"), user32.NewProc("DestroyWindow")
	setTimer, killTimer, registerMessage     = user32.NewProc("SetTimer"), user32.NewProc("KillTimer"), user32.NewProc("RegisterWindowMessageW")
	createMenu, appendMenu, trackMenu        = user32.NewProc("CreatePopupMenu"), user32.NewProc("AppendMenuW"), user32.NewProc("TrackPopupMenu")
	destroyMenu, defaultItem, cursorAt       = user32.NewProc("DestroyMenu"), user32.NewProc("SetMenuDefaultItem"), user32.NewProc("GetCursorPos")
	loadIcon, loadCursor, iconFrom           = user32.NewProc("LoadIconW"), user32.NewProc("LoadCursorW"), user32.NewProc("CreateIconFromResourceEx")
	messageBox, allowForeground              = user32.NewProc("MessageBoxW"), user32.NewProc("AllowSetForegroundWindow")
	systemDpi, workArea, isIconic, setPos    = user32.NewProc("GetDpiForSystem"), user32.NewProc("SystemParametersInfoW"), user32.NewProc("IsIconic"), user32.NewProc("SetWindowPos")
	windowDpi                                = user32.NewProc("GetDpiForWindow")
	suspendNotice                            = user32.NewProc("RegisterSuspendResumeNotification")
	notifyIcon, solidBrush                   = shell32.NewProc("Shell_NotifyIconW"), gdi32.NewProc("CreateSolidBrush")
	windowAttribute, moduleHandle            = dwmapi.NewProc("DwmSetWindowAttribute"), kernel32.NewProc("GetModuleHandleW")
)

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }
type message struct {
	Window  uintptr
	Message uint32
	W, L    uintptr
	Time    uint32
	At      point
	_       uint32
}
type windowClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type minMax struct{ Reserved, MaxSize, MaxAt, MinTrack, MaxTrack point }

// trayData is NOTIFYICONDATAW.
type trayData struct {
	Size             uint32
	Window           uintptr
	ID               uint32
	Flags            uint32
	Callback         uint32
	Icon             uintptr
	Tip              [128]uint16
	State, StateMask uint32
	Info             [256]uint16
	Version          uint32
	InfoTitle        [64]uint16
	InfoFlags        uint32
	Guid             windows.GUID
	BalloonIcon      uintptr
}

// window is the only one there is. Everything here runs on the first thread; others reach it with postMessage.
type window struct {
	relay      *Relay
	quit       func()
	link       string
	handle     uintptr
	web        *edge.Chromium // nil when WebView2 is missing: then the page opens in the browser
	icons      map[string]uintptr
	tray       trayData
	trayThere  bool
	shown      string // icon and tip that the tray has now
	explorer   uintptr
	toldInTray bool
	embedding  bool
	freed      bool // there was a page, and it comes back with the window
}

var win *window
var winHandle atomic.Uintptr

func post(what uintptr) {
	if h := winHandle.Load(); h != 0 {
		postMessage.Call(h, what, 0, 0)
	}
}
func showWindow()           { post(wmShow) }
func hideWindow()           { post(wmHide) }
func letOthersComeForward() { allowForeground.Call(^uintptr(0)) }
func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func ask(text string, kind uintptr) uintptr {
	r, _, _ := messageBox.Call(winHandle.Load(), uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("IdleRelay"))), kind|0x10000)
	return r
}
func complain(text string) { ask(text, 0x10) }

func dark() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

var onScreen atomic.Bool

// windowShown: the user can see the window.
func windowShown() bool { return onScreen.Load() }

func runWindow(ctx context.Context, relay *Relay, link string, quit func(), background, updated bool) {
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	w := &window{relay: relay, quit: quit, link: link, icons: map[string]uintptr{}}
	win = w
	for name, png := range map[string][]byte{"on": iconOn, "paused": iconPaused, "wait": iconWait} {
		w.icons[name], _, _ = iconFrom.Call(uintptr(unsafe.Pointer(&png[0])), uintptr(len(png)), 1, 0x30000, 32, 32, 0)
	}
	module, _, _ := moduleHandle.Call(0)
	icon, _, _ := loadIcon.Call(module, 1)
	cursor, _, _ := loadCursor.Call(0, 32512)
	paper := uintptr(0xfbf0d9) // the sky of page.html, so nothing flashes; Windows writes blue first
	if dark() {
		paper = 0x582a2c
	}
	brush, _, _ := solidBrush.Call(paper)
	name := wide("IdleRelayWindow")
	class := windowClass{Proc: syscall.NewCallback(windowProc), Instance: module, Icon: icon, SmallIcon: icon, Cursor: cursor, Background: brush, Name: name}
	class.Size = uint32(unsafe.Sizeof(class))
	registerClass.Call(uintptr(unsafe.Pointer(&class)))
	dpi := 96.0
	if systemDpi.Find() == nil { // Windows 10 and newer
		d, _, _ := systemDpi.Call()
		dpi = float64(d)
	}
	area := rect{0, 0, 1280, 720}
	workArea.Call(0x30, 0, uintptr(unsafe.Pointer(&area)), 0)
	width, height := min(int32(480*dpi/96), area.Right-area.Left), min(int32(760*dpi/96), area.Bottom-area.Top)
	x, y := area.Left+(area.Right-area.Left-width)/2, area.Top+(area.Bottom-area.Top-height)/2
	w.handle, _, _ = createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(wide("IdleRelay"))), 0xCF0000|0x2000000, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0, 0, module, 0)
	if w.handle == 0 {
		browse(link) // still better than nothing at all
		<-ctx.Done()
		return
	}
	winHandle.Store(w.handle)
	if suspendNotice.Find() == nil { // also on computers with "modern standby", which tell nobody otherwise
		suspendNotice.Call(w.handle, 0)
	}
	if dark() {
		on := int32(1)
		windowAttribute.Call(w.handle, 20, uintptr(unsafe.Pointer(&on)), 4)
	}
	r, _, _ := registerMessage.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	w.explorer = r
	w.updateTray()
	go func() {
		for seen := int64(-1); ctx.Err() == nil; {
			seen = relay.wait(ctx, seen, time.Hour)
			post(wmTrayNew)
		}
	}()
	context.AfterFunc(ctx, func() { post(wmQuit) })
	if background && updated {
		w.balloon("IdleRelay was updated", "Version "+version+" runs now, in the tray as before.")
	} else if background {
		w.balloon("IdleRelay started with Windows", "Its icon is next to the clock, maybe behind the small arrow. Click it to open the window.")
	} else {
		w.open()
	}
	var m message
	for {
		r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		translate.Call(uintptr(unsafe.Pointer(&m)))
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
	winHandle.Store(0)
}

// closeWeb ends WebView2 and its processes. The package has no function for the end, so this calls what Microsoft calls Close and Release.
func closeWeb(web *edge.Chromium) {
	const release, end = 2, 24 // their places in ICoreWebView2Controller
	do := func(object unsafe.Pointer, which uintptr) {
		table := *(*unsafe.Pointer)(object)
		syscall.SyscallN(*(*uintptr)(unsafe.Add(table, which*unsafe.Sizeof(uintptr(0)))), uintptr(object))
	}
	controller, environment := unsafe.Pointer(web.GetController()), unsafe.Pointer(web.Environment())
	do(controller, end)
	do(controller, release)
	do(environment, release)
}

// webFolder is where WebView2 keeps its files, and the mark that says that it did not work.
func webFolder() (folder, mark string) {
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	folder = filepath.Join(base, "idle-relay")
	return folder, filepath.Join(folder, "window-failed")
}

func (w *window) canEmbed() bool {
	if found, err := webviewloader.GetInstalledVersion(); err != nil || found == "" {
		return false
	}
	_, mark := webFolder()
	data, err := os.ReadFile(mark)
	return err != nil || string(data) != version
}

// embed puts the page into the window, the first time it opens. A mark on the disk remembers when that did not work, and the next start uses the browser.
func (w *window) embed() bool {
	if w.web != nil {
		return true
	}
	if w.embedding { // still on its way
		return true
	}
	w.embedding = true
	defer func() { w.embedding = false }()
	if !w.canEmbed() {
		return false
	}
	folder, mark := webFolder()
	os.MkdirAll(folder, 0o700)
	os.WriteFile(mark, []byte(version), 0o600)
	web := edge.NewChromium()
	web.DataPath = filepath.Join(folder, "WebView2")
	web.MessageCallback = func(text string) {
		if text == "asked" { // the page shows the question of close()
			killTimer.Call(w.handle, timerAsked)
		}
	}
	web.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	if !web.Embed(w.handle) {
		return false
	}
	os.Remove(mark)
	if s, err := web.GetSettings(); err == nil {
		s.PutAreDefaultContextMenusEnabled(false)
		s.PutAreDevToolsEnabled(false)
		s.PutIsStatusBarEnabled(false)
		s.PutIsZoomControlEnabled(false)
		s.PutAreBrowserAcceleratorKeysEnabled(false)
	}
	if c := web.GetController().GetICoreWebView2Controller2(); c != nil {
		color := edge.COREWEBVIEW2_COLOR{A: 255, R: 0xd9, G: 0xf0, B: 0xfb}
		if dark() {
			color = edge.COREWEBVIEW2_COLOR{A: 255, R: 0x2c, G: 0x2a, B: 0x58}
		}
		c.PutDefaultBackgroundColor(color)
	}
	w.web, w.freed = web, false
	inWindow.Store(true)
	web.Resize()
	web.Navigate(w.link)
	return true
}

// away: nobody can see the page now. What draws it takes far more memory than all the rest, so it goes when the window stays away.
// A quick look at something else should not cost anything, so that takes a moment.
func (w *window) away() {
	if w.web != nil {
		w.web.Hide()
		setTimer.Call(w.handle, timerFree, 15000, 0)
	}
}

func (w *window) back() {
	killTimer.Call(w.handle, timerFree)
	w.web.Show()
}

func (w *window) free() {
	killTimer.Call(w.handle, timerFree)
	if w.web == nil {
		return
	}
	closeWeb(w.web)
	w.web, w.freed = nil, true
	debug.FreeOSMemory()
}

func (w *window) open() {
	if w.web == nil && !w.embedding && w.canEmbed() { // the first time takes seconds on a slow computer: nobody should wonder whether it started
		show.Call(w.handle, 5)
		foreground.Call(w.handle)
	}
	if !w.embed() {
		show.Call(w.handle, 0)
		browse(w.link)
		return
	}
	if w.web == nil {
		return
	}
	if iconic, _, _ := isIconic.Call(w.handle); iconic != 0 {
		show.Call(w.handle, 9)
	} else {
		show.Call(w.handle, 5)
	}
	onScreen.Store(true)
	w.back()
	w.web.Resize()
	foreground.Call(w.handle)
	w.web.Focus()
}

func (w *window) hide() {
	onScreen.Store(false)
	w.away()
	show.Call(w.handle, 0)
	if !w.toldInTray {
		w.toldInTray = true
		w.balloon("IdleRelay is in the tray", "It goes on running. Its icon is next to the clock, maybe behind the small arrow. Click it to open the window, right-click it to pause or quit.")
	}
}

// close is the X. The page asks what the user wants. When it does not answer, Windows asks.
func (w *window) close() {
	if w.web == nil {
		w.askNative()
		return
	}
	setTimer.Call(w.handle, timerAsked, 1500, 0)
	w.web.Eval("askToClose()")
}

func (w *window) askNative() {
	switch ask("Should IdleRelay go on running in the tray?\n\nYes: minimize to the tray.\nNo: quit. Accounts that use this connection leave the game.", 0x23) {
	case 6:
		w.hide()
	case 7:
		w.quit()
	}
}

func short(to []uint16, text string) {
	from, _ := windows.UTF16FromString(text)
	if len(from) > len(to) {
		from = from[:len(to)]
		from[len(to)-1] = 0
	}
	clear(to)
	copy(to, from)
}

func (w *window) updateTray() {
	icon, text, _, _ := w.relay.glance()
	if w.trayThere && w.shown == icon+text {
		return
	}
	d := &w.tray
	d.Size, d.Window, d.ID, d.Callback, d.Icon, d.Flags = uint32(unsafe.Sizeof(*d)), w.handle, 1, wmTray, w.icons[icon], 1|2|4
	short(d.Tip[:], "IdleRelay: "+text)
	how := uintptr(0)
	if w.trayThere {
		how = 1
	}
	if ok, _, _ := notifyIcon.Call(how, uintptr(unsafe.Pointer(d))); ok != 0 {
		w.trayThere, w.shown = true, icon+text
		killTimer.Call(w.handle, timerTray)
	} else {
		w.trayThere = false
		setTimer.Call(w.handle, timerTray, 2000, 0) // the taskbar may not be there yet
	}
}

func (w *window) balloon(title, text string) {
	d := w.tray
	d.Flags, d.InfoFlags = 0x10, 1
	short(d.InfoTitle[:], title)
	short(d.Info[:], text)
	notifyIcon.Call(1, uintptr(unsafe.Pointer(&d)))
}

func (w *window) menu() {
	_, text, paused, ready := w.relay.glance()
	menu, _, _ := createMenu.Call()
	defer destroyMenu.Call(menu)
	add := func(flags, id uintptr, label string) {
		appendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(wide(label))))
	}
	add(1, 0, text)
	add(0x800, 0, "")
	add(0, menuOpen, "Open IdleRelay")
	if ready {
		if paused {
			add(0, menuPause, "Resume")
		} else {
			add(0, menuPause, "Pause")
		}
	}
	add(0, menuQuit, "Quit")
	defaultItem.Call(menu, menuOpen, 0)
	var at point
	cursorAt.Call(uintptr(unsafe.Pointer(&at)))
	foreground.Call(w.handle) // otherwise the menu stays when somebody clicks elsewhere
	trackMenu.Call(menu, 0x2, uintptr(at.X), uintptr(at.Y), 0, w.handle, 0)
	postMessage.Call(w.handle, 0, 0, 0)
}

func windowProc(handle, what, wp, lp uintptr) uintptr {
	w := win
	if w == nil || w.handle == 0 && what != wmGetMinMax {
		r, _, _ := defWindow.Call(handle, what, wp, lp)
		return r
	}
	switch what {
	case wmShow:
		w.open()
		return 0
	case wmHide:
		w.hide()
		return 0
	case wmTrayNew:
		w.updateTray()
		return 0
	case wmQuit:
		notifyIcon.Call(2, uintptr(unsafe.Pointer(&w.tray)))
		destroyWindow.Call(handle)
		return 0
	case wmTray:
		switch uint32(lp) & 0xffff {
		case wmLeftUp, wmBalloonClick:
			w.open()
		case wmRightUp:
			w.menu()
		}
		return 0
	case wmCommand:
		switch wp & 0xffff {
		case menuOpen:
			w.open()
		case menuPause:
			go w.relay.toggle()
		case menuQuit:
			w.quit()
		}
		return 0
	case wmTimer:
		switch wp {
		case timerAsked:
			killTimer.Call(handle, timerAsked)
			w.askNative()
		case timerFree:
			w.free()
		default:
			w.updateTray()
		}
		return 0
	case wmEndSession: // Windows shuts down or the user signs out
		if wp != 0 {
			w.relay.goodbye()
		}
		return 0
	case wmPower:
		switch wp {
		case powerSuspend:
			w.relay.sleep()
		case powerResume:
			w.relay.wake()
		}
		return 1
	case wmClose:
		w.close()
		return 0
	case wmSize:
		switch {
		case wp == 1: // minimized to the taskbar
			onScreen.Store(false)
			w.away()
		case w.web != nil:
			onScreen.Store(true)
			w.back()
			w.web.Resize()
		case w.freed: // and back from there
			post(wmShow)
		}
		return 0
	case wmMove:
		if w.web != nil {
			w.web.NotifyParentWindowPositionChanged()
		}
	case wmSetFocus:
		if w.web != nil {
			w.web.Focus()
		}
		return 0
	case wmDpiChanged:
		r := (*rect)(pointer(lp))
		setPos.Call(handle, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x14)
		return 0
	case wmGetMinMax:
		scale := int32(96)
		if windowDpi.Find() == nil {
			d, _, _ := windowDpi.Call(handle)
			scale = int32(max(d, 96))
		}
		(*minMax)(pointer(lp)).MinTrack = point{380 * scale / 96, 480 * scale / 96}
		return 0
	case wmDestroy:
		postQuit.Call(0)
		return 0
	}
	if what == w.explorer { // the taskbar is new, so our icon is gone
		w.trayThere = false
		w.updateTray()
		return 0
	}
	r, _, _ := defWindow.Call(handle, what, wp, lp)
	return r
}

// pointer turns what Windows handed to windowProc into a pointer.
func pointer(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }
