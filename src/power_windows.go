//go:build windows

package main

import (
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Windows power requests. Cross-compiled only; NOT validated on native Windows.
// Keep-awake: SetThreadExecutionState is per thread, so one locked thread owns the request until it is released.
// Wake timer: a resumable waitable timer is held by one thread until it fires or is replaced.
const powerSupported = true

var (
	powerMu       sync.Mutex
	awakeStop     chan struct{}
	wakeCancel    chan struct{}
	kern32        = syscall.NewLazyDLL("kernel32.dll")
	procExecState = kern32.NewProc("SetThreadExecutionState")
	procCreateWT  = kern32.NewProc("CreateWaitableTimerW")
	procSetWT     = kern32.NewProc("SetWaitableTimer")
	procWaitOne   = kern32.NewProc("WaitForSingleObject")
	procCloseH    = kern32.NewProc("CloseHandle")
)

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

func platformKeepAwake(on bool) {
	powerMu.Lock()
	defer powerMu.Unlock()
	if on == (awakeStop != nil) {
		return
	}
	if !on {
		close(awakeStop)
		awakeStop = nil
		return
	}
	stop := make(chan struct{})
	awakeStop = stop
	go func() {
		runtime.LockOSThread()
		procExecState.Call(uintptr(esContinuous | esSystemRequired))
		<-stop
		procExecState.Call(uintptr(esContinuous))
	}()
}

// platformArmWake replaces any earlier wake timer. unix 0 only cancels.
func platformArmWake(unix int64) error {
	powerMu.Lock()
	defer powerMu.Unlock()
	if wakeCancel != nil {
		close(wakeCancel)
		wakeCancel = nil
	}
	if unix <= 0 {
		return nil
	}
	h, _, e := procCreateWT.Call(0, 1, 0)
	if h == 0 {
		return e
	}
	due := (unix + 11644473600) * 10000000
	r, _, e := procSetWT.Call(h, uintptr(unsafe.Pointer(&due)), 0, 0, 0, 1)
	if r == 0 {
		procCloseH.Call(h)
		return e
	}
	cancel := make(chan struct{})
	wakeCancel = cancel
	go func() {
		runtime.LockOSThread()
		defer procCloseH.Call(h)
		for {
			select {
			case <-cancel:
				return
			default:
			}
			if r, _, _ := procWaitOne.Call(h, 5000); r != 0x102 {
				return
			}
			if time.Now().Unix() > unix+3600 {
				return
			}
		}
	}()
	return nil
}
