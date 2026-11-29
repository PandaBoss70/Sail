//go:build !linux

package main

import "os"

func nlinkOf(st os.FileInfo) uint64 { return 1 }
