//go:build windows

package main

import (
	"sync/atomic"
	"syscall"
	"unsafe"
)

type trayNotifyData struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Timeout             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                [16]byte
	Balloon             uintptr
}
type trayPoint struct{ X, Y int32 }

// trayMainEval runs a script in the main window's page (set while the main window lives). It backs the
// tray's "Pause all" item, which clicks the same button the Downloads view offers.
var trayMainEval func(script string)

func attachTray(hwnd uintptr, kind string, dir string, customIcon uintptr) (func(), bool) {
	mainWindow := kind == "main"
	user := syscall.NewLazyDLL("user32.dll")
	shell := syscall.NewLazyDLL("shell32.dll")
	setProc := user.NewProc("SetWindowLongPtrW")
	callProc := user.NewProc("CallWindowProcW")
	show := user.NewProc("ShowWindow")
	notify := shell.NewProc("Shell_NotifyIconW")
	module, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	icon, _, _ := user.NewProc("LoadImageW").Call(module, 1, 1, 32, 32, 0)
	if customIcon != 0 {
		icon = customIcon
	}
	title, _ := syscall.UTF16FromString(nativeText(dir, "Sail Downloads"))
	data := trayNotifyData{Window: hwnd, ID: 1, Flags: 7, Callback: 0x8001, Icon: icon}
	data.Size = uint32(unsafe.Sizeof(data))
	copy(data.Tip[:], title)
	ok, _, _ := notify.Call(0, uintptr(unsafe.Pointer(&data)))
	if ok == 0 {
		return func() {}, false
	}
	var old uintptr
	restore := func() { show.Call(hwnd, 9); forceForeground(hwnd) }
	taskbarCreated, _, _ := user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("TaskbarCreated"))))
	trayCallback := syscall.NewCallback(func(h uintptr, msg uint32, wp, lp uintptr) uintptr {
		if taskbarCreated != 0 && uintptr(msg) == taskbarCreated {
			// Explorer restarted and dropped the icon: add it again; if that fails, show the window so Sail is not left unseen.
			if r, _, _ := notify.Call(0, uintptr(unsafe.Pointer(&data))); r == 0 {
				restore()
			}
			return 0
		}
		if mainWindow {
			if msg == 0x232 || (msg == 5 && (wp == 0 || wp == 2)) { // end of move/resize, restored, maximized
				saveMainPlacement(h, dir)
			}
		}
		if trayHidesWindow(msg, wp, kind) {
			if mainWindow {
				saveMainPlacement(h, dir)
			}
			show.Call(h, 0)
			return 0
		}
		if msg == 0x8001 {
			if lp == 0x203 {
				restore()
				return 0
			}
			if lp == 0x205 {
				menu, _, _ := user.NewProc("CreatePopupMenu").Call()
				defer user.NewProc("DestroyMenu").Call(menu)
				r, _ := syscall.UTF16PtrFromString(nativeText(dir, "Restore Sail"))
				exit, _ := syscall.UTF16PtrFromString(nativeText(dir, "Close"))
				if mainWindow {
					exit, _ = syscall.UTF16PtrFromString(nativeText(dir, "Exit Sail and pause downloads"))
				}
				user.NewProc("AppendMenuW").Call(menu, 0, 1, uintptr(unsafe.Pointer(r)))
				if mainWindow {
					pause, _ := syscall.UTF16PtrFromString(nativeText(dir, "Pause all and hold queues"))
					user.NewProc("AppendMenuW").Call(menu, 0, 3, uintptr(unsafe.Pointer(pause)))
				}
				user.NewProc("AppendMenuW").Call(menu, 0, 2, uintptr(unsafe.Pointer(exit)))
				var pt trayPoint
				user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
				user.NewProc("SetForegroundWindow").Call(h)
				choice, _, _ := user.NewProc("TrackPopupMenu").Call(menu, 0x100|2, uintptr(pt.X), uintptr(pt.Y), 0, h, 0)
				if choice == 1 {
					restore()
				}
				if choice == 3 {
					if hook := trayMainEval; hook != nil {
						hook(`(document.getElementById("pauseAll")||{click(){}}).click()`)
					}
				}
				if choice == 2 {
					// Exit from the tray. It is the same exit as closing the window: the bounded shutdown in the app,
					// which always ends in os.Exit. Leaving it to a window message is not enough, because a window that
					// never closes keeps the process in Task Manager and the next start is refused as already running.
					if mainWindow {
						if exit := sailExitRequest(); exit != nil {
							show.Call(h, 0) // the window goes first, so the exit looks like a close
							go exit()
							return 0
						}
					}
					callProc.Call(old, h, 0x10, 0, 0)
				}
				return 0
			}
		}
		result, _, _ := callProc.Call(old, h, uintptr(msg), wp, lp)
		return result
	})
	old, _, _ = setProc.Call(hwnd, ^uintptr(3), trayCallback)
	if old == 0 {
		notify.Call(2, uintptr(unsafe.Pointer(&data)))
		return func() {}, false
	}
	return func() { notify.Call(2, uintptr(unsafe.Pointer(&data))) }, true
}

func notifyCompletion(hwnd uintptr, dir string) {
	showBalloon(hwnd, nativeText(dir, "Download complete"), nativeText(dir, "Saved file"))
}

// showBalloon raises a notification balloon on the window's own tray icon (ID 1). It does nothing when notifications are off.
func showBalloon(hwnd uintptr, title, body string) {
	if hwnd == 0 || notificationsHidden.Load() {
		return
	}
	data := trayNotifyData{Window: hwnd, ID: 1, Flags: 0x10, InfoFlags: 1}
	data.Size = uint32(unsafe.Sizeof(data))
	t, _ := syscall.UTF16FromString(title)
	b, _ := syscall.UTF16FromString(body)
	if len(t) > len(data.InfoTitle) {
		t = append(t[:len(data.InfoTitle)-1], 0)
	}
	if len(b) > len(data.Info) {
		b = append(b[:len(data.Info)-1], 0)
	}
	copy(data.InfoTitle[:], t)
	copy(data.Info[:], b)
	syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW").Call(1, uintptr(unsafe.Pointer(&data)))
}

var mainTrayWindow atomic.Uintptr

func setMainTrayWindow(hwnd uintptr) { mainTrayWindow.Store(hwnd) }

// showMainBalloon raises a notification on the main window's tray icon, so no extra window is needed.
func showMainBalloon(title, body string) { showBalloon(mainTrayWindow.Load(), title, body) }
