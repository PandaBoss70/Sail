//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func updaterProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, e := os.FindProcess(pid)
	if e != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func updaterStartDetached(exe string, args []string, dir string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if e := cmd.Start(); e != nil {
		return e
	}
	go cmd.Wait()
	return nil
}
