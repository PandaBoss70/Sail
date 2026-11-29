//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

func platformFileID(f *os.File, st os.FileInfo) (string, error) {
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("no file id")
	}
	return fmt.Sprintf("%d-%d", uint64(s.Dev), uint64(s.Ino)), nil
}
