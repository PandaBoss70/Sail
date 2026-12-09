//go:build windows

package main

import (
	"os"
	"syscall"
	"unsafe"
)

func singleInstance() (func(), error) {
	dll := syscall.NewLazyDLL("kernel32.dll")
	create := dll.NewProc("CreateMutexW")
	closeH := dll.NewProc("CloseHandle")
	name, _ := syscall.UTF16PtrFromString("Local\\Sail-" + deviceID())
	h, _, e := create.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return nil, e
	}
	held := e == syscall.Errno(183)
	if held {
		closeH.Call(h)
	}
	// The name on its own does not keep a start out: only a Sail that is still running does. A name left behind
	// with no live Sail is taken over, so a Sail that was closed, crashed or ended in Task Manager never blocks
	// the next start.
	release, err := takeInstanceOwner(instanceDataDir(), os.Getpid(), held, processAlive)
	if err != nil {
		return nil, err
	}
	return func() {
		release()
		if !held {
			closeH.Call(h)
		}
	}, nil
}

// instanceDataDir is the folder the running Sail records itself in, empty when it cannot be worked out.
func instanceDataDir() string {
	base, e := sailDataDir(executableDir())
	if e != nil {
		return ""
	}
	return base
}

// processAlive reports whether pid names a process that is still running.
func processAlive(pid int) bool {
	k := syscall.NewLazyDLL("kernel32.dll")
	h, _, _ := k.NewProc("OpenProcess").Call(0x1000, 0, uintptr(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if h == 0 {
		return false
	}
	defer k.NewProc("CloseHandle").Call(h)
	var code uint32
	if r, _, _ := k.NewProc("GetExitCodeProcess").Call(h, uintptr(unsafe.Pointer(&code))); r == 0 {
		return false
	}
	return code == 259 // STILL_ACTIVE
}
