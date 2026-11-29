//go:build windows

package main

import (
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
		if trayHidesWindow(msg, wp, kind) {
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
				user.NewProc("AppendMenuW").Call(menu, 0, 2, uintptr(unsafe.Pointer(exit)))
				var pt trayPoint
				user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
				user.NewProc("SetForegroundWindow").Call(h)
				choice, _, _ := user.NewProc("TrackPopupMenu").Call(menu, 0x100|2, uintptr(pt.X), uintptr(pt.Y), 0, h, 0)
				if choice == 1 {
					restore()
				}
				if choice == 2 {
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
	data := trayNotifyData{Window: hwnd, ID: 1, Flags: 0x10, InfoFlags: 1}
	data.Size = uint32(unsafe.Sizeof(data))
	title, _ := syscall.UTF16FromString(nativeText(dir, "Download complete"))
	body, _ := syscall.UTF16FromString(nativeText(dir, "Saved file"))
	copy(data.InfoTitle[:], title)
	copy(data.Info[:], body)
	syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW").Call(1, uintptr(unsafe.Pointer(&data)))
}
