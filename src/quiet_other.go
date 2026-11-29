//go:build !windows

package main

import "os/exec"

func quietProcess(cmd *exec.Cmd) {}
