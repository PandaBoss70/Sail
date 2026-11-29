//go:build !windows

package main

import "os"

func syncDynamicDirectory(path string) error {
	directory, e := os.Open(path)
	if e != nil {
		return e
	}
	defer directory.Close()
	return directory.Sync()
}
