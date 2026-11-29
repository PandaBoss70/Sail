//go:build linux

package main

import (
	"os"
	"syscall"
)

func nlinkOf(st os.FileInfo) uint64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(s.Nlink)
	}
	return 1
}
