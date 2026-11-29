//go:build windows

package main

import (
	"os/exec"
	"strconv"
)

func configureVideoProcess(cmd *exec.Cmd) {
	quietProcess(cmd)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		kill := exec.Command("taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		quietProcess(kill)
		return kill.Run()
	}
}
