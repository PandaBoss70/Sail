//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

func updaterProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const synchronize = 0x00100000
	h, e := syscall.OpenProcess(synchronize, false, uint32(pid))
	if e != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	r, _ := syscall.WaitForSingleObject(h, 0)
	return r == uint32(syscall.WAIT_TIMEOUT)
}

func updaterStartDetached(exe string, args []string, dir string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	// DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP: the helper outlives Sail.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200}
	if e := cmd.Start(); e != nil {
		return e
	}
	go cmd.Wait()
	return nil
}
