//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

func platformFileID(f *os.File, st os.FileInfo) (string, error) {
	var d syscall.ByHandleFileInformation
	if e := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); e != nil {
		return "", e
	}
	return fmt.Sprintf("%d-%d-%d", d.VolumeSerialNumber, d.FileIndexHigh, d.FileIndexLow), nil
}
