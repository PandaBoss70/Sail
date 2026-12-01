//go:build windows

package main

import (
	"fmt"
	webview2 "github.com/jchv/go-webview2"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type diagRect struct{ Left, Top, Right, Bottom int32 }

// describeWindow reports what Windows knows about a window and its child windows (the WebView2 host is a child).
// A visible window whose child has a zero-size rectangle, or no child at all, explains a plain white window.
func describeWindow(hwnd uintptr) string {
	user := syscall.NewLazyDLL("user32.dll")
	var sb strings.Builder
	var wr, cr diagRect
	user.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	user.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	vis, _, _ := user.NewProc("IsWindowVisible").Call(hwnd)
	icon, _, _ := user.NewProc("IsIconic").Call(hwnd)
	fg, _, _ := user.NewProc("GetForegroundWindow").Call()
	dpi := uintptr(0)
	if p := user.NewProc("GetDpiForWindow"); p.Find() == nil {
		dpi, _, _ = p.Call(hwnd)
	}
	fmt.Fprintf(&sb, "pid %d, visible %v, minimized %v, foreground %v, window %dx%d at %d,%d, client %dx%d, dpi %d",
		os.Getpid(), vis != 0, icon != 0, fg == hwnd, wr.Right-wr.Left, wr.Bottom-wr.Top, wr.Left, wr.Top, cr.Right-cr.Left, cr.Bottom-cr.Top, dpi)
	count := 0
	cb := syscall.NewCallback(func(child, _ uintptr) uintptr {
		count++
		if count > 8 {
			return 0
		}
		var r diagRect
		user.NewProc("GetWindowRect").Call(child, uintptr(unsafe.Pointer(&r)))
		v, _, _ := user.NewProc("IsWindowVisible").Call(child)
		name := make([]uint16, 64)
		user.NewProc("GetClassNameW").Call(child, uintptr(unsafe.Pointer(&name[0])), 64)
		fmt.Fprintf(&sb, "; child %s %dx%d visible %v", syscall.UTF16ToString(name), r.Right-r.Left, r.Bottom-r.Top, v != 0)
		return 1
	})
	user.NewProc("EnumChildWindows").Call(hwnd, cb, 0)
	if count == 0 {
		sb.WriteString("; NO child windows (the web view has not attached)")
	}
	return sb.String()
}

func logWindowState(kind, tag string, hwnd uintptr) {
	sailLogC("WINDOW", "%s window state (%s): %s", kind, tag, describeWindow(hwnd))
}

// samplePaint reads a grid of pixels from the screen inside the window's client area and counts how many are
// near-white. It reports what is really on the screen, which a page that believes it is loaded cannot.
func samplePaint(hwnd uintptr) (white, total int) {
	user := syscall.NewLazyDLL("user32.dll")
	gdi := syscall.NewLazyDLL("gdi32.dll")
	var cr diagRect
	user.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	pt := struct{ X, Y int32 }{0, 0}
	user.NewProc("ClientToScreen").Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	dc, _, _ := user.NewProc("GetDC").Call(0)
	if dc == 0 {
		return 0, 0
	}
	defer user.NewProc("ReleaseDC").Call(0, dc)
	w, h := cr.Right-cr.Left, cr.Bottom-cr.Top
	if w < 40 || h < 40 {
		return 0, 0
	}
	for gx := 1; gx <= 8; gx++ {
		for gy := 1; gy <= 8; gy++ {
			c, _, _ := gdi.NewProc("GetPixel").Call(dc, uintptr(pt.X+w*int32(gx)/9), uintptr(pt.Y+h*int32(gy)/9))
			if c == 0xFFFFFFFF {
				continue
			}
			total++
			if c&0xFF >= 0xE8 && (c>>8)&0xFF >= 0xE8 && (c>>16)&0xFF >= 0xE8 {
				white++
			}
		}
	}
	return white, total
}

// paintGuard checks what is on screen a few seconds after a separate window opens. A window that is still white
// is repaired (controller visibility and bounds), checked again, and if it stays white the page is opened in
// the default browser and the blank window is closed.
func paintGuard(w webview2.WebView, address, dir, kind string, hwnd uintptr) {
	go func() {
		for i, d := range []time.Duration{2500 * time.Millisecond, 2500 * time.Millisecond, 3000 * time.Millisecond} {
			time.Sleep(d)
			done := make(chan struct{})
			w.Dispatch(func() {
				defer close(done)
				white, total := samplePaint(hwnd)
				sailLogC("WINDOW", "%s window paint check %d: %d of %d sample points are white; %s", kind, i+1, white, total, webview2.ControllerState(w))
				if total == 0 || white*100/total < 90 {
					return
				}
				if i < 2 {
					webview2.Refresh(w)
					sailLogC("WINDOW", "%s window: the window looks blank, controller visibility and bounds were set again", kind)
					return
				}
				sailLogC("WINDOW", "%s window: still blank after repair; opening the page in the default browser and closing this window", kind)
				cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
				quietProcess(cmd)
				cmd.Start()
				w.Terminate()
			})
			<-done
		}
	}()
}
