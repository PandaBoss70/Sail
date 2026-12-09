//go:build windows

package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

type comGUID struct {
	A    uint32
	B, C uint16
	D    [8]byte
}

func comCall(ptr uintptr, index uintptr, args ...uintptr) (uintptr, uintptr, syscall.Errno) {
	table := *(*uintptr)(unsafe.Pointer(ptr))
	fn := *(*uintptr)(unsafe.Pointer(table + index*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{ptr}, args...)
	return syscall.SyscallN(fn, all...)
}
func hresultFailed(r uintptr) bool { return int32(r) < 0 }

// currentThreadID is the id of the OS thread the caller is running on.
func currentThreadID() uint64 {
	r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentThreadId").Call()
	return uint64(r)
}

// chooseFolderHere is the original path: the dialog on the thread that runs the request. It is the
// fallback, and it can still freeze the window when that thread owns the main window.
func chooseFolderHere(initial string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := syscall.NewLazyDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if hresultFailed(hr) {
		return "", errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer ole.NewProc("CoUninitialize").Call()
	path, cancelled, e := showFolderDialog(initial)
	if e != nil {
		return "", e
	}
	if cancelled {
		return "", nil
	}
	return path, nil
}

// folderAttemptOnOwnThread shows the dialog on a goroutine that locks a thread of its own, so the
// dialog's modal loop cannot take over the thread that owns the main window. A thread that turns
// out to be the window's thread is reported back without opening anything, so the caller can try
// once more or fall back. The entry point is a Go goroutine, never syscall.NewCallback: this
// dialog blocks for minutes and a callback may not.
func folderAttemptOnOwnThread(initial string) folderAttempt {
	done := make(chan folderAttempt, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		a := folderAttempt{Thread: currentThreadID()}
		if onWindowThread(a.Thread, mainWindowThread.Load()) {
			a.WindowThread = true
			done <- a
			return
		}
		ole := syscall.NewLazyDLL("ole32.dll")
		hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
		if hresultFailed(hr) {
			a.COMFailed = true
			done <- a
			return
		}
		defer ole.NewProc("CoUninitialize").Call()
		a.Path, a.Cancelled, a.Err = showFolderDialog(initial)
		done <- a
	}()
	return <-done
}

// showFolderDialog shows the folder browser on the calling thread, whose COM apartment must
// already be set up. cancelled is true when the user closed the dialog without choosing a folder.
func showFolderDialog(initial string) (string, bool, error) {
	ole := syscall.NewLazyDLL("ole32.dll")
	cls := comGUID{0xdc1c5a9c, 0xe88a, 0x4dde, [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iid := comGUID{0xd57c7288, 0xd4ad, 0x4768, [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	var dialog uintptr
	hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dialog)))
	if hresultFailed(hr) || dialog == 0 {
		return "", false, errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer comCall(dialog, 2)
	var options uint32
	comCall(dialog, 10, uintptr(unsafe.Pointer(&options)))
	hr, _, _ = comCall(dialog, 9, uintptr(options|0x20|0x40|0x800|0x02000000))
	if hresultFailed(hr) {
		return "", false, errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	if filepath.IsAbs(initial) {
		itemIID := comGUID{0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
		name, _ := syscall.UTF16PtrFromString(initial)
		var item uintptr
		hr, _, _ = syscall.NewLazyDLL("shell32.dll").NewProc("SHCreateItemFromParsingName").Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&itemIID)), uintptr(unsafe.Pointer(&item)))
		if !hresultFailed(hr) && item != 0 {
			comCall(dialog, 12, item)
			comCall(item, 2)
		}
	}
	hr, _, _ = comCall(dialog, 3, 0)
	if uint32(hr) == 0x800704c7 {
		return "", true, nil
	}
	if hresultFailed(hr) {
		return "", false, errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	var result uintptr
	hr, _, _ = comCall(dialog, 20, uintptr(unsafe.Pointer(&result)))
	if hresultFailed(hr) || result == 0 {
		return "", false, errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer comCall(result, 2)
	var name *uint16
	hr, _, _ = comCall(result, 5, 0x80058000, uintptr(unsafe.Pointer(&name)))
	if hresultFailed(hr) || name == nil {
		return "", false, errors.New("Folder browser could not open. Enter an absolute path instead.")
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(name)))
	n := 0
	for *(*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(name)) + uintptr(n)*2)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(name, n)), false, nil
}
