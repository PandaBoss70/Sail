//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// The Setup wizard: one owner-drawn window in Sail's dark look (navy background, mint accent), three pages
// (choose, installing, finished), plain Win32 and GDI, no extra files. Every control is drawn by hand so the
// colors match the app; only the folder path field is a real edit control, recolored dark.

const (
	wsChild      = 0x40000000
	wsVisible    = 0x10000000
	wsTabstop    = 0x00010000
	wsCaption    = 0x00C00000
	wsSysmenu    = 0x00080000
	wsMinimize   = 0x00020000
	wmCreate     = 0x0001
	wmDestroy    = 0x0002
	wmClose      = 0x0010
	wmPaint      = 0x000F
	wmErase      = 0x0014
	wmSetFont    = 0x0030
	wmCtlEdit    = 0x0133
	wmMouseMove  = 0x0200
	wmMouseLeave = 0x02A3
	wmLDown      = 0x0201
	wmLUp        = 0x0202
	wmTimer      = 0x0113
	wmApp        = 0x8000
	wmInstalled  = wmApp + 1
	idInstall    = 101
	idCancel     = 102
	idBrowse     = 103
	idFinish     = 104
	idDesktop    = 201
	idStartup    = 202
	idTorrents   = 203
	idRunNow     = 204
	kBtnP        = 1
	kBtn         = 2
	kCheck       = 3
	// GDI colors are 0x00BBGGRR
	colBg        = 0x0020120B // #0B1220 Sail navy
	colPanel     = 0x002B1A11 // #111A2B
	colBorder    = 0x00523A2A // #2A3A52
	colText      = 0x00F5EEE8 // #E8EEF5
	colMuted     = 0x00B5A08F // #8FA0B5
	colMint      = 0x00B4E83D // #3DE8B4
	colMintHover = 0x00C8F06F // #6FF0C8
	colMintPress = 0x0096C42B // #2BC496
	colMintText  = 0x001A2306 // #06231A
	dtLeft       = 0
	dtCenter     = 1
	dtRight      = 2
	dtVCenter    = 4
	dtSingle     = 0x20
	dtWordBreak  = 0x10
	srccopy      = 0xCC0020
)

type wrect struct{ l, t, r, b int32 }
type wctl struct {
	id   int
	kind int
	rc   wrect
}
type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   syscall.Handle
	Icon       syscall.Handle
	Cursor     syscall.Handle
	Background syscall.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     syscall.Handle
}
type paintStruct struct {
	Hdc       uintptr
	Erase     int32
	Rc        wrect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}
type trackMouse struct {
	Size      uint32
	Flags     uint32
	Hwnd      uintptr
	HoverTime uint32
}
type winMsg struct {
	Hwnd    syscall.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      [2]int32
}

var (
	gdi32  = syscall.NewLazyDLL("gdi32.dll")
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")
	wz     struct {
		hwnd, edit            syscall.Handle
		page                  int
		checks                map[int]bool
		hover, pressed        int
		tracking              bool
		busy                  bool
		spin                  int
		err                   error
		dir, exe              string
		fTitle, fBody, fSmall uintptr
		brPanel               syscall.Handle
	}
)

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func sendMsg(h syscall.Handle, m uint32, w, l uintptr) uintptr {
	r, _, _ := user32.NewProc("SendMessageW").Call(uintptr(h), uintptr(m), w, l)
	return r
}

func cfont(px, weight int) uintptr {
	h, _, _ := gdi32.NewProc("CreateFontW").Call(uintptr(uint32(int32(-px))), 0, 0, 0, uintptr(uint32(weight)), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u16("Segoe UI"))))
	return h
}

func brushFor(c uintptr) syscall.Handle {
	r, _, _ := gdi32.NewProc("CreateSolidBrush").Call(c)
	return syscall.Handle(r)
}

func fillRect(dc uintptr, rc wrect, color uintptr) {
	b := brushFor(color)
	user32.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&rc)), uintptr(b))
	gdi32.NewProc("DeleteObject").Call(uintptr(b))
}

func roundBox(dc uintptr, rc wrect, rad int32, fill, pen int, penW int) {
	b := brushFor(uintptr(fill))
	p, _, _ := gdi32.NewProc("CreatePen").Call(0, uintptr(penW), uintptr(pen))
	ob, _, _ := gdi32.NewProc("SelectObject").Call(dc, uintptr(b))
	op, _, _ := gdi32.NewProc("SelectObject").Call(dc, p)
	gdi32.NewProc("RoundRect").Call(dc, uintptr(rc.l), uintptr(rc.t), uintptr(rc.r), uintptr(rc.b), uintptr(rad), uintptr(rad))
	gdi32.NewProc("SelectObject").Call(dc, ob)
	gdi32.NewProc("SelectObject").Call(dc, op)
	gdi32.NewProc("DeleteObject").Call(uintptr(b))
	gdi32.NewProc("DeleteObject").Call(p)
}

func drawText(dc uintptr, rc wrect, s string, color uintptr, font uintptr, flags uintptr) {
	gdi32.NewProc("SelectObject").Call(dc, font)
	gdi32.NewProc("SetBkMode").Call(dc, 1) // TRANSPARENT
	gdi32.NewProc("SetTextColor").Call(dc, color)
	user32.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(u16(s))), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), flags)
}

func wizCtls(page int) []wctl {
	w := int32(560)
	switch page {
	case 1:
		return []wctl{
			{idBrowse, kBtn, wrect{w - 128, 154, w - 32, 192}},
			{idDesktop, kCheck, wrect{32, 212, w - 32, 236}},
			{idStartup, kCheck, wrect{32, 246, w - 32, 270}},
			{idTorrents, kCheck, wrect{32, 280, w - 32, 304}},
			{idInstall, kBtnP, wrect{w - 240, 352, w - 128, 396}},
			{idCancel, kBtn, wrect{w - 118, 352, w - 32, 396}},
		}
	case 3:
		return []wctl{
			{idRunNow, kCheck, wrect{32, 196, w - 32, 220}},
			{idFinish, kBtnP, wrect{w - 128, 352, w - 32, 396}},
		}
	}
	return nil
}

func wizCtlText(id int) string {
	switch id {
	case idInstall:
		return say(lang, "installBtn")
	case idCancel:
		return say(lang, "cancel")
	case idBrowse:
		return say(lang, "browse")
	case idFinish:
		return say(lang, "finish")
	case idDesktop:
		return say(lang, "optDesktop")
	case idStartup:
		return say(lang, "optStartup")
	case idTorrents:
		return say(lang, "optTorrents")
	case idRunNow:
		return say(lang, "runNow")
	}
	return ""
}

func wizHit(x, y int32) int {
	for _, c := range wizCtls(wz.page) {
		if x >= c.rc.l && x < c.rc.r && y >= c.rc.t && y < c.rc.b {
			return c.id
		}
	}
	return 0
}

func wizInvalidate() {
	user32.NewProc("InvalidateRect").Call(uintptr(wz.hwnd), 0, 0)
}

func drawButton(dc uintptr, c wctl) {
	txt := wizCtlText(c.id)
	if c.kind == kBtnP {
		fill := colMint
		if wz.pressed == c.id && wz.hover == c.id {
			fill = colMintPress
		} else if wz.hover == c.id {
			fill = colMintHover
		}
		roundBox(dc, c.rc, 10, fill, fill, 1)
		drawText(dc, c.rc, txt, colMintText, wz.fBody, dtCenter|dtVCenter|dtSingle)
		return
	}
	pen := colBorder
	if wz.hover == c.id {
		pen = colMint
	}
	roundBox(dc, c.rc, 10, colPanel, pen, 1)
	drawText(dc, c.rc, txt, colText, wz.fBody, dtCenter|dtVCenter|dtSingle)
}

func drawCheck(dc uintptr, c wctl) {
	on := wz.checks[c.id]
	box := wrect{c.rc.l, c.rc.t + 2, c.rc.l + 20, c.rc.t + 22}
	fill := colPanel
	if on {
		fill = colMint
	}
	pen := colBorder
	if wz.hover == c.id || on {
		pen = colMint
	}
	roundBox(dc, box, 5, fill, pen, 1)
	if on {
		p, _, _ := gdi32.NewProc("CreatePen").Call(0, 2, colMintText)
		op, _, _ := gdi32.NewProc("SelectObject").Call(dc, p)
		gdi32.NewProc("MoveToEx").Call(dc, uintptr(box.l+5), uintptr(box.t+9), 0)
		gdi32.NewProc("LineTo").Call(dc, uintptr(box.l+9), uintptr(box.t+14))
		gdi32.NewProc("LineTo").Call(dc, uintptr(box.l+16), uintptr(box.t+5))
		gdi32.NewProc("SelectObject").Call(dc, op)
		gdi32.NewProc("DeleteObject").Call(p)
	}
	tr := wrect{c.rc.l + 30, c.rc.t, c.rc.r, c.rc.b}
	drawText(dc, tr, wizCtlText(c.id), colText, wz.fBody, dtLeft|dtVCenter|dtSingle)
}

func wizPaintPage(dc uintptr) {
	w := int32(560)
	rtl := lang == "ar"
	headFlags := uintptr(dtLeft | dtSingle)
	bodyFlags := uintptr(dtLeft | dtWordBreak)
	if rtl {
		headFlags = dtRight | dtSingle
		bodyFlags = dtRight | dtWordBreak
	}
	switch wz.page {
	case 1:
		drawText(dc, wrect{32, 28, w - 32, 60}, say(lang, "welcome"), colText, wz.fTitle, headFlags)
		fillRect(dc, wrect{32, 62, 80, 66}, colMint)
		drawText(dc, wrect{32, 82, w - 32, 122}, say(lang, "welcomeBody", "{version}", version), colMuted, wz.fSmall, bodyFlags)
		drawText(dc, wrect{32, 132, w - 32, 152}, say(lang, "dirLabel"), colText, wz.fBody, headFlags)
		roundBox(dc, wrect{30, 154, w - 140, 192}, 8, colPanel, colBorder, 1)
	case 2:
		drawText(dc, wrect{32, 160, w - 32, 190}, say(lang, "installing"), colText, wz.fTitle, headFlags)
		bar := wrect{32, 210, w - 32, 226}
		roundBox(dc, bar, 8, colPanel, colBorder, 1)
		span := (bar.r - bar.l) / 3
		pos := bar.l - span + int32(wz.spin%int((bar.r-bar.l)+span))
		seg := wrect{pos, bar.t + 3, pos + span, bar.b - 3}
		if seg.l < bar.l+3 {
			seg.l = bar.l + 3
		}
		if seg.r > bar.r-3 {
			seg.r = bar.r - 3
		}
		if seg.r > seg.l {
			roundBox(dc, seg, 5, colMint, colMint, 1)
		}
	case 3:
		drawText(dc, wrect{32, 90, w - 32, 124}, say(lang, "finishBody", "{version}", version), colText, wz.fTitle, headFlags)
		fillRect(dc, wrect{32, 126, 80, 130}, colMint)
	}
	for _, c := range wizCtls(wz.page) {
		switch c.kind {
		case kBtnP, kBtn:
			drawButton(dc, c)
		case kCheck:
			drawCheck(dc, c)
		}
	}
}

func wizActivate(id int) {
	switch id {
	case idDesktop, idStartup, idTorrents, idRunNow:
		wz.checks[id] = !wz.checks[id]
		wizInvalidate()
	case idBrowse:
		if p := pickFolder(wz.hwnd, say(lang, "dirLabel")); p != "" {
			if !strings.EqualFold(filepath.Base(p), "Sail") {
				p = filepath.Join(p, "Sail")
			}
			user32.NewProc("SetWindowTextW").Call(uintptr(wz.edit), uintptr(unsafe.Pointer(u16(p))))
		}
	case idCancel:
		if !wz.busy {
			user32.NewProc("DestroyWindow").Call(uintptr(wz.hwnd))
		}
	case idInstall:
		dir := strings.TrimSpace(editText(wz.edit))
		if !filepath.IsAbs(dir) {
			box(say(lang, "title"), say(lang, "failed")+"\n\n"+dir, 0x10)
			return
		}
		if inUse(filepath.Join(dir, "Sail.exe")) {
			box(say(lang, "title"), say(lang, "running"), 0x30)
			return
		}
		wz.dir = dir
		desk, start, tor := wz.checks[idDesktop], wz.checks[idStartup], wz.checks[idTorrents]
		wz.busy = true
		wz.page = 2
		user32.NewProc("ShowWindow").Call(uintptr(wz.edit), 0)
		wizInvalidate()
		go func() {
			wz.err = installInto(dir, desk, start, tor)
			user32.NewProc("PostMessageW").Call(uintptr(wz.hwnd), wmInstalled, 0, 0)
		}()
	case idFinish:
		if wz.exe != "" && wz.checks[idRunNow] {
			cmd := exec.Command(wz.exe)
			cmd.Dir = filepath.Dir(wz.exe)
			cmd.Start()
		}
		user32.NewProc("DestroyWindow").Call(uintptr(wz.hwnd))
	}
}

func wizProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmCreate:
		dwmapi.NewProc("DwmSetWindowAttribute").Call(hwnd, 20, uintptr(unsafe.Pointer(&[]int32{1}[0])), 4) // dark title bar
		bg := int32(colBg)
		fg := int32(colText)
		dwmapi.NewProc("DwmSetWindowAttribute").Call(hwnd, 35, uintptr(unsafe.Pointer(&bg)), 4)
		dwmapi.NewProc("DwmSetWindowAttribute").Call(hwnd, 36, uintptr(unsafe.Pointer(&fg)), 4)
		user32.NewProc("SetTimer").Call(hwnd, 1, 33, 0)
		return 0
	case wmErase:
		return 1
	case wmPaint:
		var ps paintStruct
		dc, _, _ := user32.NewProc("BeginPaint").Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		mem, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(dc)
		bmp, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(dc, 560, 420)
		old, _, _ := gdi32.NewProc("SelectObject").Call(mem, bmp)
		fillRect(mem, wrect{0, 0, 560, 420}, colBg)
		wizPaintPage(mem)
		gdi32.NewProc("BitBlt").Call(dc, 0, 0, 560, 420, mem, 0, 0, srccopy)
		gdi32.NewProc("SelectObject").Call(mem, old)
		gdi32.NewProc("DeleteObject").Call(bmp)
		gdi32.NewProc("DeleteDC").Call(mem)
		user32.NewProc("EndPaint").Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmCtlEdit:
		gdi32.NewProc("SetTextColor").Call(wp, colText)
		gdi32.NewProc("SetBkColor").Call(wp, colPanel)
		return uintptr(wz.brPanel)
	case wmMouseMove:
		if !wz.tracking {
			tm := trackMouse{Flags: 2, Hwnd: hwnd}
			tm.Size = uint32(unsafe.Sizeof(tm))
			user32.NewProc("TrackMouseEvent").Call(uintptr(unsafe.Pointer(&tm)))
			wz.tracking = true
		}
		id := wizHit(int32(uint16(lp&0xFFFF)), int32(uint16((lp>>16)&0xFFFF)))
		if id != wz.hover {
			wz.hover = id
			wizInvalidate()
		}
		return 0
	case wmMouseLeave:
		wz.tracking = false
		if wz.hover != 0 {
			wz.hover = 0
			wizInvalidate()
		}
		return 0
	case wmLDown:
		wz.pressed = wizHit(int32(uint16(lp&0xFFFF)), int32(uint16((lp>>16)&0xFFFF)))
		wizInvalidate()
		return 0
	case wmLUp:
		id := wizHit(int32(uint16(lp&0xFFFF)), int32(uint16((lp>>16)&0xFFFF)))
		p := wz.pressed
		wz.pressed = 0
		wizInvalidate()
		if id != 0 && id == p && !wz.busy {
			wizActivate(id)
		}
		return 0
	case wmTimer:
		if wz.busy && wz.page == 2 {
			wz.spin += 6
			wizInvalidate()
		}
		return 0
	case wmInstalled:
		wz.busy = false
		if wz.err != nil {
			box(say(lang, "title"), say(lang, "failed")+"\n\n"+wz.err.Error(), 0x10)
			user32.NewProc("DestroyWindow").Call(hwnd)
			return 0
		}
		wz.exe = filepath.Join(wz.dir, "Sail.exe")
		wz.page = 3
		wizInvalidate()
		return 0
	case wmClose:
		if wz.busy {
			return 0
		}
		user32.NewProc("DestroyWindow").Call(hwnd)
		return 0
	case wmDestroy:
		user32.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	r, _, _ := user32.NewProc("DefWindowProcW").Call(hwnd, msg, wp, lp)
	return r
}

func runWizard(dir string) error {
	runtime.LockOSThread()
	ole32.NewProc("CoInitialize").Call(0)
	wz.page = 1
	wz.dir = dir
	wz.checks = map[int]bool{idTorrents: true, idRunNow: true}
	wz.fTitle = cfont(26, 700)
	wz.fBody = cfont(17, 400)
	wz.fSmall = cfont(15, 400)
	wz.brPanel = brushFor(colPanel)
	cls := u16("SailSetupWizard")
	inst, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	cur, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	wc := wndClassEx{Instance: syscall.Handle(inst), Cursor: syscall.Handle(cur), ClassName: cls, WndProc: syscall.NewCallback(wizProc)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc)))
	w, h := 560, 420
	style := uintptr(wsCaption | wsSysmenu | wsMinimize)
	rc := wrect{0, 0, int32(w), int32(h)}
	user32.NewProc("AdjustWindowRectEx").Call(uintptr(unsafe.Pointer(&rc)), style, 0, 0)
	ww, wh := rc.r-rc.l, rc.b-rc.t
	sw, _, _ := user32.NewProc("GetSystemMetrics").Call(0)
	sh, _, _ := user32.NewProc("GetSystemMetrics").Call(1)
	x, y := (int(sw)-int(ww))/2, (int(sh)-int(wh))/2
	hw, _, _ := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(u16(say(lang, "title")))),
		style, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), 0, 0, inst, 0)
	if hw == 0 {
		return errors.New("the Setup window could not be created")
	}
	wz.hwnd = syscall.Handle(hw)
	ex := uintptr(0x200 | wsChild | wsTabstop) // ES_AUTOHSCROLL
	r, _, _ := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(u16("EDIT"))), uintptr(unsafe.Pointer(u16(dir))),
		ex|wsVisible, 34, 161, uintptr(w-182), 26, hw, 0, 0, 0)
	wz.edit = syscall.Handle(r)
	sendMsg(wz.edit, wmSetFont, wz.fBody, 1)
	user32.NewProc("ShowWindow").Call(hw, 5)
	user32.NewProc("UpdateWindow").Call(hw)
	var m winMsg
	for {
		rv, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(rv) <= 0 {
			break
		}
		if ok, _, _ := user32.NewProc("IsDialogMessageW").Call(hw, uintptr(unsafe.Pointer(&m))); ok != 0 {
			continue
		}
		user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
	_ = os.Getenv
	return nil
}

// --- helpers the wizard calls -------------------------------------------------

// editText reads back what the folder field holds.
func editText(h syscall.Handle) string {
	n, _, _ := user32.NewProc("GetWindowTextLengthW").Call(uintptr(h))
	buf := make([]uint16, int(n)+1)
	if len(buf) < 2 {
		return ""
	}
	user32.NewProc("GetWindowTextW").Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

type browseInfo struct {
	Owner       syscall.Handle
	Root        uintptr
	DisplayName *uint16
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	Param       uintptr
	Image       int32
}

// pickFolder asks the Windows shell for a folder. It returns "" when the user cancels, and never blocks the
// window it belongs to: the shell owns the dialog.
func pickFolder(owner syscall.Handle, title string) string {
	ole32.NewProc("CoInitializeEx").Call(0, 2)                                         // apartment threaded, harmless if it is already initialised
	bi := browseInfo{Owner: owner, Title: u16(title), Flags: 0x0001 | 0x0010 | 0x0040} // folders only, edit box, new folder
	var pidl uintptr
	r, _, _ := shell32.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&bi)))
	pidl = r
	if pidl == 0 {
		return ""
	}
	defer ole32.NewProc("CoTaskMemFree").Call(pidl)
	buf := make([]uint16, 260)
	if ok, _, _ := shell32.NewProc("SHGetPathFromIDListW").Call(pidl, uintptr(unsafe.Pointer(&buf[0]))); ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// installInto writes the package into dir and finishes the install: the uninstaller copy, the Start menu entry,
// the desktop shortcut when it was asked for, the uninstall entry and the two program-side options. It is the
// wizard's version of install(): same steps, no questions.
func installInto(dir string, desktop, startup, torrents bool) error {
	if len(payload) < 1000 {
		return errors.New("this Setup does not contain the Sail package")
	}
	zr, e := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if e != nil {
		return e
	}
	if e := os.MkdirAll(dir, 0755); e != nil {
		return e
	}
	if _, e := extractPackage(zr, dir); e != nil {
		return e
	}
	self, _ := os.Executable()
	if e := copyFile(self, filepath.Join(dir, "Uninstall.exe")); e != nil {
		return e
	}
	exe := filepath.Join(dir, "Sail.exe")
	if p := known(0x2); p != "" {
		if e := makeShortcut(filepath.Join(p, "Sail.lnk"), exe, dir); e != nil {
			return e
		}
	}
	if desktop {
		if p := known(0x10); p != "" {
			makeShortcut(filepath.Join(p, "Sail.lnk"), exe, dir)
		}
	}
	if e := writeUninstallEntry(dir, exe); e != nil {
		return e
	}
	sailOption(exe, "startup", startup)
	sailOption(exe, "torrents", torrents)
	return nil
}
