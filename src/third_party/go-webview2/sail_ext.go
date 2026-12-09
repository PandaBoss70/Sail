//go:build windows

package webview2

import (
	"fmt"
	"unsafe"

	"github.com/jchv/go-webview2/internal/w32"
	"github.com/jchv/go-webview2/pkg/edge"
)

func chromiumOf(wv WebView) *edge.Chromium {
	w, ok := wv.(*webview)
	if !ok || w == nil {
		return nil
	}
	c, _ := w.browser.(*edge.Chromium)
	return c
}

// ControllerState reports the web view controller bounds and visibility, for the application log.
func ControllerState(wv WebView) (out string) {
	defer func() {
		if recover() != nil {
			out = "controller state unavailable"
		}
	}()
	c := chromiumOf(wv)
	if c == nil || c.GetController() == nil {
		return "no controller"
	}
	ctl := c.GetController()
	b, err := ctl.GetBounds()
	if err != nil || b == nil {
		return fmt.Sprintf("bounds unreadable (%v)", err)
	}
	s := fmt.Sprintf("controller bounds %dx%d at %d,%d", b.Right-b.Left, b.Bottom-b.Top, b.Left, b.Top)
	return s
}

// SetBackground gives the web view an opaque background colour, so a page that has not painted yet is not white.
func SetBackground(wv WebView, r, g, b uint8) {
	defer func() { _ = recover() }()
	c := chromiumOf(wv)
	if c == nil || c.GetController() == nil {
		return
	}
	if c2 := c.GetController().GetICoreWebView2Controller2(); c2 != nil {
		_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: r, G: g, B: b})
	}
}

// Refresh makes the controller visible again and sets its bounds to the window client area.
func Refresh(wv WebView) {
	defer func() { _ = recover() }()
	c := chromiumOf(wv)
	if c == nil || c.GetController() == nil {
		return
	}
	ctl := c.GetController()
	_ = ctl.PutIsVisible(false)
	_ = ctl.PutIsVisible(true)
	var bounds w32.Rect
	if w, ok := wv.(*webview); ok {
		_, _, _ = w32.User32GetClientRect.Call(w.hwnd, uintptrOf(&bounds))
	}
	_ = ctl.PutBounds(bounds)
	_ = ctl.NotifyParentWindowPositionChanged()
	c.Resize()
}

func uintptrOf(r *w32.Rect) uintptr { return uintptr(unsafe.Pointer(r)) }

// SetLog routes the wrapper's error messages to the given function.
func SetLog(f func(format string, a ...interface{})) { edge.Logf = f }

// ApplyNativeFeel turns off the browser features that make a window feel like a web page: zoom, browser shortcut keys,
// the status bar and swipe navigation. Failures are ignored; the page script blocks the same things as well.
func ApplyNativeFeel(wv WebView) {
	defer func() { _ = recover() }()
	c := chromiumOf(wv)
	if c == nil {
		return
	}
	s, err := c.GetSettings()
	if err != nil || s == nil {
		return
	}
	_ = s.PutIsStatusBarEnabled(false)
	_ = s.PutIsZoomControlEnabled(false)
	_ = s.PutIsPinchZoomEnabled(false)
	_ = s.PutIsSwipeNavigationEnabled(false)
	_ = s.PutAreBrowserAcceleratorKeysEnabled(false)
}

// ApplyNativeFeel turns off the browser features that make a window feel like a web page: zoom, browser shortcut keys,
// the status bar and swipe navigation. Failures are ignored; the page script blocks the same things as well.

// PinZoom sets the page zoom to exactly 1. WebView2 keeps a zoom factor per site inside the profile, so a window that
// inherits an old profile can render every page larger than the window and clip it. Pinning the factor after the view
// is created and after every navigation makes the page always match the window.
func PinZoom(wv WebView) {
	defer func() { _ = recover() }()
	c := chromiumOf(wv)
	if c == nil || c.GetController() == nil {
		return
	}
	_ = c.GetController().PutZoomFactor(1)
}
