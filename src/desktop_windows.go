//go:build windows

package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

//go:embed sail-transfer.ico
var transferIcon []byte

func desktopMessage(s string) {
	text, _ := syscall.UTF16PtrFromString(s)
	title, _ := syscall.UTF16PtrFromString("Sail Desktop")
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
}
func runDesktop(address, dir string, hidden bool) (err error) {
	openedAt := time.Now()
	if strings.Contains(address, "#") {
		release, owned := ownAuxiliaryView(address)
		if !owned {
			sailLogC("WINDOW", "window process: the same window is already open, so it was brought to the front and this process exits")
			return nil
		}
		defer release()
	}

	webview2.SetLog(func(format string, a ...interface{}) { sailLogC("WINDOW", "web view: "+format, a...) })
	version, err := webviewloader.GetInstalledVersion()
	if err != nil || version == "" {
		return fmt.Errorf("Microsoft Edge WebView2 Runtime is missing or unavailable. Install the Evergreen Runtime from Microsoft: https://developer.microsoft.com/microsoft-edge/webview2/ . No automatic installation was attempted.")
	}
	runtime.LockOSThread()
	separate := strings.Contains(address, "#")
	if !separate {
		defer runtime.UnlockOSThread()
	}
	if separate {
		// A separate window runs on its own thread inside the main process. COM is set up per thread, and the web view
		// cannot be created on a thread that has not done it (only the main thread did, at program start).
		ole := syscall.NewLazyDLL("ole32.dll")
		hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
		sailLogC("WINDOW", "separate window thread: COM initialised (result %#x)", hr)
		// The thread is left locked, so it ends with this window and takes its COM state with it.
	}
	title := nativeText(dir, "Sail Downloads")
	// The kind decides whether this window is the program's main window or a card of its own: a card that is
	// mistaken for the main window can never be closed from Sail and takes over the main window's placement.
	kind := auxWindowKind(address)
	switch kind {
	case "preflight":
		title = "Sail · " + nativeText(dir, "Review download")
	case "torrentadd":
		title = "Sail · " + nativeText(dir, "Add torrent")
	case "complete":
		title = "Sail · " + nativeText(dir, "Download complete")
	case "playlistdone":
		title = "Sail · " + nativeText(dir, "Playlist finished")
	case "progress":
		title = "Sail · " + nativeText(dir, "Download progress")
	case "quality":
		title = "Sail · " + nativeText(dir, "Video ")
	}
	if kind == "quality" {
		defer func() {
			req, e := http.NewRequest("POST", strings.Split(address, "#")[0]+"desktop-video", strings.NewReader(fmt.Sprintf(`{"Action":"clear-view","ID":%q}`, strings.TrimPrefix(strings.SplitN(address, "#quality=", 2)[1], "#"))))
			if e != nil {
				return
			}
			req.Header.Set("X-Sail", "1")
			req.Header.Set("Content-Type", "application/json")
			client := &http.Client{Timeout: 2 * time.Second}
			if res, e := client.Do(req); e == nil {
				res.Body.Close()
			}
		}()
	}
	sailLogC("WINDOW", "%s window: WebView2 runtime %s, creating the window", kind, version)
	defer sailLogC("WINDOW", "%s window: closed", kind)
	bounds := nativeWindowBounds(kind)
	// Every window gets its own web view profile folder. Two web view environments on one folder in the same
	// process is what left the second window of a kind blank, and a profile left behind by a failed window kept
	// every later window of that kind blank, in this build and in the next one. Separate folders per kind mean
	// one kind can never take another down.
	dataPath, startMarker := webViewProfilePaths(dir, kind)
	if kind == "main" {
		sweepWebViewProfileLeftovers(dir)
	}
	// The marker exists while the web view is being created. If it is still there at the next start, the last
	// creation crashed or hung, so that profile folder is retired and the window opens on a clean one. The folder is
	// not simply deleted again under the same name: the old web view processes are given time to let go, and when the
	// folder cannot be moved at all the window opens on a new folder name, because repeating the same name is what
	// kept the window from opening run after run.
	if _, e := os.Stat(startMarker); e == nil {
		sailLogC("WINDOW", "%s window: the last web view creation did not finish; replacing its web view profile folder", kind)
		if !retireWebViewProfile(dataPath, "WINDOW", kind+" window profile", webViewProfileWait) {
			old := dataPath
			dataPath = freshWebViewProfilePath(old)
			deleteWebViewProfileLater(old)
			sailLogC("WINDOW", "%s window: the old profile folder could not be moved yet; the window opens on a new profile folder %s", kind, filepath.Base(dataPath))
		}
		os.Remove(startMarker)
	}
	if e := os.WriteFile(startMarker, []byte(time.Now().Format(time.RFC3339)), 0600); e != nil {
		sailLogC("WINDOW", "%s window: could not write the creation marker: %v", kind, e)
	}
	sailLogC("WINDOW", "%s window: web view data folder %s", kind, dataPath)
	var created int32
	defer func() {
		if r := recover(); r != nil {
			atomic.StoreInt32(&created, 2)
			sailLogC("WINDOW", "%s window: panic %v\n%s", kind, r, debug.Stack())
			if kind != "main" {
				// The page's own error state is what the user sees; a browser window would hide the problem.
				os.RemoveAll(dataPath)
				sailLogC("WINDOW", "%s window: the window failed; its profile folder was replaced so the next one starts clean", kind)
			} else {
				// Returned instead of re-panicking: a panic in this goroutine used to end the process with nothing in
				// the log, because a window build has no console to print a stack to. The caller logs the reason.
				err = fmt.Errorf("the window failed: %v", r)
			}
		}
	}()
	go func() {
		time.Sleep(20 * time.Second)
		if atomic.LoadInt32(&created) == 0 {
			sailLogC("WINDOW", "%s window: creating the web view did not finish in 20 seconds", kind)
			if kind == "main" {
				sailLogC("WINDOW", "%s window: exiting with the creation marker left in place, so the next start replaces the profile folder", kind)
				os.Exit(3)
			}
		}
	}()
	newWindow := func(path string) webview2.WebView {
		return webview2.NewWithOptions(webview2.WebViewOptions{Debug: false, AutoFocus: true, DataPath: path, WindowOptions: webview2.WindowOptions{Title: title, IconId: 1, Width: uint(bounds.Width), Height: uint(bounds.Height), Center: false, Hidden: kind != "main"}})
	}
	w := newWindow(dataPath)
	if w == nil {
		// A profile left behind by a failed creation stops every later window, so the folder is retired and the window
		// is created once more on a clean one - for the main window too, because a main window that never opens is the
		// worst outcome there is. This is what heals a machine without the user having to delete anything.
		sailLogC("WINDOW", "%s window: web view creation failed; replacing its profile folder and trying once more", kind)
		if !retireWebViewProfile(dataPath, "WINDOW", kind+" window profile", webViewProfileWait) {
			old := dataPath
			dataPath = freshWebViewProfilePath(old)
			deleteWebViewProfileLater(old)
			sailLogC("WINDOW", "%s window: the old profile folder could not be moved yet; the second attempt uses %s", kind, filepath.Base(dataPath))
		}
		w = newWindow(dataPath)
	}
	atomic.StoreInt32(&created, 1)
	if w != nil {
		os.Remove(startMarker)
		sailLogC("WINDOW", "%s window: web view created (%d ms after the request)", kind, time.Since(openedAt).Milliseconds())
	}
	if w == nil {
		sailLogC("WINDOW", "%s window: WebView2 creation FAILED (no window object) even on a clean profile folder", kind)
		if kind != "main" {
			// Say it in the log and leave the profile clean for the next attempt instead of opening a browser.
			os.RemoveAll(dataPath)
			os.Remove(startMarker)
			sailLogC("WINDOW", "%s window: opened the page in the default browser instead", kind)
			return nil
		}
		return fmt.Errorf("Sail could not open WebView2. Install Microsoft Edge WebView2 Evergreen Runtime from Microsoft, then try again. Existing downloads/settings are unchanged. https://developer.microsoft.com/microsoft-edge/webview2/")
	}
	defer w.Destroy()
	if kind != "main" {
		webview2.SetBackground(w, 0x0e, 0x18, 0x20)
		sailLogC("WINDOW", "%s window: %s", kind, webview2.ControllerState(w))
	}
	webview2.PinZoom(w)
	w.SetSize(bounds.MinWidth, bounds.MinHeight, webview2.HintMin)
	hwnd := uintptr(w.Window())
	if kind == "main" {
		// Only the program's own window may claim this handle: every raise, every prompt and the tray menu go
		// through it, so a card that claimed it would send all of them to the card instead.
		if old := atomic.LoadUintptr(&mainWindowHandle); old != 0 && old != hwnd {
			sailLogC("WINDOW", "window %d takes over the main window handle from %d", hwnd, old)
		}
		atomic.StoreUintptr(&mainWindowHandle, hwnd)
	} else {
		sailLogC("WINDOW", "%s window %d opens as a card of its own", kind, hwnd)
	}
	webview2.ApplyNativeFeel(w)
	positionNativeWindow(hwnd, bounds)
	startMaximized := false
	if kind == "main" {
		trayMainEval = func(script string) { w.Dispatch(func() { w.Eval(script) }) }
		defer func() { trayMainEval = nil }()
		startMaximized = restoreMainPlacement(hwnd, dir, bounds)
		defer saveMainPlacement(hwnd, dir)
		_ = w.Bind("sailTaskbar", func(state string, percent int) {
			w.Dispatch(func() { setTaskbarProgress(hwnd, state, percent) })
		})
		defer setTaskbarProgress(hwnd, "none", 0)
	}
	applyWindowColors(hwnd)
	if kind != "main" {
		unmark := markAuxiliaryView(hwnd, address)
		defer unmark()
		if e := w.Bind("sailCloseView", func() { w.Dispatch(func() { w.Terminate() }) }); e != nil {
			return e
		}
		// The main window can close this one by the kind and id in its address, so a status window whose
		// player has opened does not stay behind.
		if k, id := auxAddressParts(address); k == kind && id != "" {
			forget := registerAuxViewCloser(k, id, func() { w.Dispatch(func() { w.Terminate() }) })
			forgetHandle := rememberAuxViewHandle(k, id, hwnd)
			sailLogC("WINDOW", "%s window %q can be closed from Sail now", kind, id)
			defer forget()
			defer forgetHandle()
		} else {
			sailLogC("WINDOW", "window %d is not registered for closing: address kind %q, window kind %q", hwnd, k, kind)
		}
	}

	hidden = hidden && kind == "main" // only the main window can start hidden
	if hidden {
		// The window library shows the window while creating it; hide it again at once (a brief flash is possible).
		syscall.NewLazyDLL("user32.dll").NewProc("ShowWindow").Call(hwnd, 0)
	} else if kind == "main" {
		if startMaximized {
			syscall.NewLazyDLL("user32.dll").NewProc("ShowWindow").Call(hwnd, 3)
		} else {
			syscall.NewLazyDLL("user32.dll").NewProc("ShowWindow").Call(hwnd, 9)
		}
		forceForeground(hwnd)
	}
	// A separate window is created hidden and shown once its page has loaded (or after 1.5 s at the latest), so it is
	// never shown empty.
	var shownOnce sync.Once
	showAux := func() {
		shownOnce.Do(func() {
			w.Dispatch(func() {
				syscall.NewLazyDLL("user32.dll").NewProc("ShowWindow").Call(hwnd, 9)
				forceForeground(hwnd)
				sailLogC("WINDOW", "%s window: shown (%d ms after the request)", kind, time.Since(openedAt).Milliseconds())
				if kind == "watch" {
					// The card is on screen: the player may start now.
					signalWatchCardShown()
				}
				// The web view was created while its window was hidden, so its own child windows can stay invisible and
				// the page does not paint for seconds. Make it visible at show time, then once more shortly after.
				webview2.Refresh(w)
				sailLogC("WINDOW", "%s window: web view made visible at show time", kind)
			})
			go func() {
				for _, d := range []time.Duration{250 * time.Millisecond, 900 * time.Millisecond} {
					time.Sleep(d)
					w.Dispatch(func() { webview2.Refresh(w) })
				}
			}()
		})
	}
	if kind != "main" {
		go func() {
			time.Sleep(1500 * time.Millisecond)
			showAux()
		}()
	}
	logWindowState(kind, "after create", hwnd)
	var customIcon uintptr
	if strings.Contains(address, "#progress=") || strings.Contains(address, "#complete=") {
		iconPath := filepath.Join(dir, "progress-window.ico")
		if os.WriteFile(iconPath, transferIcon, 0600) == nil {
			iconName, _ := syscall.UTF16PtrFromString(iconPath)
			user := syscall.NewLazyDLL("user32.dll")
			customIcon, _, _ = user.NewProc("LoadImageW").Call(0, uintptr(unsafe.Pointer(iconName)), 1, 32, 32, 0x10)
			if customIcon != 0 {
				user.NewProc("SendMessageW").Call(hwnd, 0x80, 0, customIcon)
				user.NewProc("SendMessageW").Call(hwnd, 0x80, 1, customIcon)
				defer user.NewProc("DestroyIcon").Call(customIcon)
			}
		}
	}
	sailLogC("WINDOW", "%s window: created (handle %d), navigating (%d ms after the request)", kind, hwnd, time.Since(openedAt).Milliseconds())
	w.Navigate(address)
	webview2.PinZoom(w)
	logWindowState(kind, "after navigate call", hwnd)
	if kind != "main" {
		watchWindowLoad(w, address, dir, kind, hwnd, showAux)
	}
	cleanupTray, trayOK := attachTray(uintptr(w.Window()), kind, dir, customIcon)
	sailLogC("WINDOW", "%s window: tray icon available: %v", kind, trayOK)
	if kind == "main" && trayOK {
		setMainTrayWindow(uintptr(w.Window()))
		defer setMainTrayWindow(0)
	}
	defer func() { cleanupTray() }() // read at exit: a retry below may replace it (always on the window thread)
	if hidden {
		showWin := func() {
			syscall.NewLazyDLL("user32.dll").NewProc("ShowWindow").Call(hwnd, 9)
			syscall.NewLazyDLL("user32.dll").NewProc("SetForegroundWindow").Call(hwnd)
		}
		if step := hiddenTrayStep(1, trayOK); step == "show" {
			showWin()
		} else if step == "retry" {
			var attached int32
			stopRetry := make(chan struct{})
			defer close(stopRetry)
			go func() {
				for n := 2; ; n++ {
					select {
					case <-stopRetry:
						return
					case <-time.After(time.Second):
					}
					if atomic.LoadInt32(&attached) == 1 {
						return
					}
					w.Dispatch(func() {
						if atomic.LoadInt32(&attached) == 1 {
							return
						}
						c, ok := attachTray(hwnd, "main", dir, customIcon)
						if ok {
							setMainTrayWindow(hwnd)
							cleanupTray = c
							atomic.StoreInt32(&attached, 1)
						}
						if hiddenTrayStep(n, ok) == "show" {
							showWin()
						}
					})
					if n >= hiddenTrayTries {
						return
					}
				}
			}()
		}
	}
	if strings.Contains(address, "#complete=") {
		notifyCompletion(hwnd, dir)
	}
	if strings.Contains(address, "#") {
		done := make(chan struct{})
		defer close(done)
		go func() {
			client := &http.Client{Timeout: 2 * time.Second}
			fails := 0
			for {
				select {
				case <-done:
					return
				case <-time.After(3 * time.Second):
				}
				req, e := http.NewRequest("GET", strings.Split(address, "#")[0]+"state", nil)
				if e != nil {
					return
				}
				req.Header.Set("X-Sail", "1")
				res, e := client.Do(req)
				if e == nil {
					var state struct{ State struct{ Jobs []*Job } }
					decoded := json.NewDecoder(res.Body).Decode(&state)
					res.Body.Close()
					if res.StatusCode == 200 && decoded == nil {
						fails = 0
						parsed, _ := url.Parse(address)
						fragment, _ := url.ParseQuery(parsed.Fragment)
						closeWindow := false
						for _, j := range state.State.Jobs {
							if fragment.Get("preflight") == j.ID && j.Status != "pending" {
								closeWindow = true
							}
							if fragment.Get("progress") == j.ID && j.Status == "complete" {
								closeWindow = true
							}
						}
						if closeWindow {
							w.Dispatch(func() { w.Terminate() })
							return
						}
						continue
					}
				}
				fails++
				if fails >= 3 {
					w.Dispatch(func() { w.Terminate() })
					return
				}
			}
		}()
	}

	doneLanguage := make(chan struct{})
	defer close(doneLanguage)
	go func() {
		client := &http.Client{Timeout: 2 * time.Second}
		last := ""
		for {
			select {
			case <-doneLanguage:
				return
			case <-time.After(1500 * time.Millisecond):
			}
			req, e := http.NewRequest("GET", strings.Split(address, "#")[0]+"state", nil)
			if e != nil {
				continue
			}
			req.Header.Set("X-Sail", "1")
			res, e := client.Do(req)
			if e != nil {
				continue
			}
			var status struct{ State struct{ Language string } }
			e = json.NewDecoder(res.Body).Decode(&status)
			res.Body.Close()
			if e != nil || status.State.Language == last {
				continue
			}
			last = status.State.Language
			key := "Sail Downloads"
			if strings.Contains(address, "#preflight=") {
				key = "Review download"
			}
			if strings.Contains(address, "#progress=") {
				key = "Download progress"
			}
			if strings.Contains(address, "#quality=") {
				key = "Video "
			}
			if strings.Contains(address, "#complete=") {
				key = "Download complete"
			}
			title := nativeText(dir, key)
			w.Dispatch(func() { w.SetTitle(title) })
		}
	}()
	w.Run()
	return nil
}

// watchWindowLoad makes sure a separate Sail window never stays blank. The page confirms its own load to Sail.
// If no confirmation arrives the page is requested again, and after that a visible message is shown, the details
// are written to window.log in the data folder, and the page is opened in the default browser.
func watchWindowLoad(w webview2.WebView, address, dir, kind string, hwnd uintptr, showAux func()) {
	nudgeWebView(w, dir, kind, hwnd)
	paintGuard(w, address, dir, kind, hwnd)
	base := strings.Split(address, "#")[0]
	id := ""
	if parts := strings.SplitN(address, "#"+kind+"=", 2); len(parts) == 2 {
		id = parts[1]
	}
	if u, e := url.QueryUnescape(id); e == nil {
		id = u
	}
	query := "view-loaded?kind=" + url.QueryEscape(kind) + "&id=" + url.QueryEscape(id)
	go func() {
		client := &http.Client{Timeout: 2 * time.Second}
		start := time.Now()
		retries := 0
		var served int64 = -1
		for {
			time.Sleep(120 * time.Millisecond)
			req, e := http.NewRequest("GET", base+query, nil)
			if e != nil {
				return
			}
			req.Header.Set("X-Sail", "1")
			res, e := client.Do(req)
			if e == nil {
				var st struct {
					Loaded bool
					Served int64
				}
				e = json.NewDecoder(res.Body).Decode(&st)
				res.Body.Close()
				if e == nil {
					served = st.Served
					if st.Loaded {
						sailLogC("WINDOW", "%s window: the page reported it was loaded (%d ms after navigating)", kind, time.Since(start).Milliseconds())
						showAux()
						return
					}
				}
			}
			elapsed := time.Since(start)
			switch {
			case retries == 0 && elapsed > 3*time.Second:
				retries++
				appendWindowLog(dir, kind+" window: page not confirmed after 3s, requesting it again (page requests so far "+fmt.Sprint(served)+")")
				w.Dispatch(func() { w.Navigate(address); webview2.PinZoom(w) })
			case retries == 1 && elapsed > 7*time.Second:
				retries++
				appendWindowLog(dir, kind+" window: page not confirmed after 7s, requesting it again (page requests so far "+fmt.Sprint(served)+")")
				w.Dispatch(func() { w.Navigate(address); webview2.PinZoom(w) })
			case retries == 2 && elapsed > 12*time.Second:
				appendWindowLog(dir, kind+" window: page never loaded in 12s (page requests so far "+fmt.Sprint(served)+"); showing the error in the window instead of opening a browser")
				title := nativeText(dir, "This window could not load")
				body := nativeText(dir, "Close this window and try again. Details were saved to the Sail log (Settings, Diagnostics).")
				page := "<!doctype html><meta charset=utf-8><body style=\"font-family:Segoe UI,sans-serif;background:#0e1820;color:#e8f4f1;padding:24px\" dir=\"" + dirFor(dir) + "\"><h1>" + htmlEscape(title) + "</h1><p>" + htmlEscape(body) + "</p></body>"
				w.Dispatch(func() { w.SetHtml(page) })
				return
			}
		}
	}()
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func dirFor(dir string) string {
	if savedLanguage(dir) == "ar" {
		return "rtl"
	}
	return "ltr"
}

// nudgeWebView resizes the window by one pixel and back shortly after it opens. A web view that was created while
// its window was hidden can keep an empty drawing area (a plain white window) until the window size changes.
func nudgeWebView(w webview2.WebView, dir, kind string, hwnd uintptr) {
	go func() {
		// Later attempts matter: a window created while the player still held the foreground, or just after it
		// closed, is the one Windows most often leaves behind the other windows.
		for _, d := range []time.Duration{700 * time.Millisecond, 1800 * time.Millisecond, 3500 * time.Millisecond, 6000 * time.Millisecond} {
			time.Sleep(d)
			w.Dispatch(func() {
				user := syscall.NewLazyDLL("user32.dll")
				var r struct{ Left, Top, Right, Bottom int32 }
				if ok, _, _ := user.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
					return
				}
				width, height := uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top)
				const flags = 0x0004 | 0x0010 // SWP_NOZORDER | SWP_NOACTIVATE
				setPos := user.NewProc("SetWindowPos")
				setPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), width+1, height, flags)
				setPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), width, height, flags)
				appendWindowLog(dir, kind+" window: size nudge done ("+fmt.Sprint(width)+"x"+fmt.Sprint(height)+")")
				forceForeground(hwnd)
				// If Windows still refuses the foreground, the taskbar button flashes instead: the window is
				// then impossible to miss even though it is not on top yet.
				if fg, _, _ := user.NewProc("GetForegroundWindow").Call(); fg != hwnd {
					flashWindow(user, hwnd)
				}
				logWindowState(kind, "after nudge", hwnd)
			})
		}
	}()
}

var mainWindowHandle uintptr

// mainWindow is the handle of the Sail window, or 0 before it exists. The player tab hangs its stage window here.
func mainWindow() uintptr { return atomic.LoadUintptr(&mainWindowHandle) }

// raiseMainWindow shows the main window (restoring it from the tray or the taskbar) and brings it to the front.
// evalInMain runs a script in the main window's page, from any goroutine. It is how the player's close tells the
// page to show the Keep or Delete question instead of leaving it behind whatever tab was open.
func evalInMain(script string) {
	if f := trayMainEval; f != nil {
		f(script)
	}
}

func raiseMainWindow() {
	h := atomic.LoadUintptr(&mainWindowHandle)
	if h == 0 {
		return
	}
	// This runs when the player closes on a stream-only file, and the Keep or Delete question is shown in this
	// window. A single raise is not enough there: the player's own window is still the foreground window at that
	// moment, so Windows refuses the first attempts. It is retried while the player exits, and if Windows still
	// refuses, the taskbar button flashes so the window cannot be missed.
	user := syscall.NewLazyDLL("user32.dll")
	steps := []time.Duration{0, 400 * time.Millisecond, 1200 * time.Millisecond, 2500 * time.Millisecond}
	for i, d := range steps {
		if d > 0 {
			time.Sleep(d)
		}
		user.NewProc("ShowWindow").Call(h, 9) // SW_RESTORE
		forceForeground(h)
		if fg, _, _ := user.NewProc("GetForegroundWindow").Call(); fg != h && i == len(steps)-1 {
			flashWindow(user, h)
		}
	}
}

// applyWindowColors gives every Sail window a dark title bar and border in the Sail colours instead of the system
// accent colour. Needs Windows 11; older versions refuse the setting and keep the system look.
func applyWindowColors(hwnd uintptr) {
	defer func() { _ = recover() }()
	set := func(attr uintptr, value uint32) uintptr {
		r, _, _ := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute").Call(hwnd, attr, uintptr(unsafe.Pointer(&value)), 4)
		return r
	}
	set(20, 1)          // dark title bar
	set(35, 0x00201810) // title bar: navy (0x00BBGGRR)
	set(34, 0x00706B1F) // border: teal
	set(36, 0x00F1F4E8) // title text
}

// flashWindow makes a window's taskbar button flash until it is activated. It is the fallback for a window that
// Windows will not let a background process raise.
func flashWindow(user *syscall.LazyDLL, hwnd uintptr) {
	var fwi struct {
		Size     uint32
		Hwnd     uintptr
		Flags    uint32
		Count    uint32
		Timeout  uint32
	}
	fwi.Size = uint32(unsafe.Sizeof(fwi))
	fwi.Hwnd = hwnd
	fwi.Flags = 0x00000002 | 0x0000000C // FLASHW_TRAY | FLASHW_TIMERNOFG
	user.NewProc("FlashWindowEx").Call(uintptr(unsafe.Pointer(&fwi)))
}
