//go:build windows

package main

import (
	"context"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// Polls the clipboard change counter once a second and reads text only when it
// changes, only while the setting is on. Cross-compiled only; NOT validated on
// native Windows. Existing clipboard content at start is ignored.
//
// The counter is remembered only after a successful read, so a busy clipboard
// is retried (up to 5 times). The text is copied and the clipboard and memory
// handle are released before the callback runs. Content marked by its source as
// excluded from monitoring (password managers) is not read.
var platformClipboardSource clipSourceFactory = func(ctx context.Context, onText func(string)) {
	user := syscall.NewLazyDLL("user32.dll")
	kern := syscall.NewLazyDLL("kernel32.dll")
	seq := user.NewProc("GetClipboardSequenceNumber")
	open := user.NewProc("OpenClipboard")
	closeC := user.NewProc("CloseClipboard")
	get := user.NewProc("GetClipboardData")
	avail := user.NewProc("IsClipboardFormatAvailable")
	reg := user.NewProc("RegisterClipboardFormatW")
	lock := kern.NewProc("GlobalLock")
	unlock := kern.NewProc("GlobalUnlock")
	size := kern.NewProc("GlobalSize")
	format := func(name string) uintptr {
		p, _ := syscall.UTF16PtrFromString(name)
		f, _, _ := reg.Call(uintptr(unsafe.Pointer(p)))
		return f
	}
	excluded := []uintptr{format("ExcludeClipboardContentFromMonitorProcessing"), format("Clipboard Viewer Ignore")}
	readText := func() (string, bool, bool) { // text, done (do not retry), ok
		if r, _, _ := open.Call(0); r == 0 {
			return "", false, false
		}
		defer closeC.Call()
		for _, f := range excluded {
			if f != 0 {
				if r, _, _ := avail.Call(f); r != 0 {
					return "", true, false
				}
			}
		}
		h, _, _ := get.Call(13) // CF_UNICODETEXT
		if h == 0 {
			return "", true, false // not text
		}
		n, _, _ := size.Call(h)
		if n == 0 || n > 2*clipMaxText+2 {
			return "", true, false
		}
		p, _, _ := lock.Call(h)
		if p == 0 {
			return "", false, false
		}
		defer unlock.Call(h)
		words := make([]uint16, 0, n/2)
		for i := uintptr(0); i+1 < n; i += 2 {
			c := *(*uint16)(unsafe.Pointer(p + i))
			if c == 0 {
				break
			}
			words = append(words, c)
		}
		return string(utf16.Decode(words)), true, true
	}
	last, _, _ := seq.Call()
	tries := 0
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cur, _, _ := seq.Call()
		if cur == last {
			continue
		}
		text, done, ok := readText() // clipboard and handle are released here
		if !done {
			if tries++; tries < 5 {
				continue // retry next tick, counter not consumed
			}
		}
		tries = 0
		last = cur
		if ok {
			onText(text)
		}
	}
}
