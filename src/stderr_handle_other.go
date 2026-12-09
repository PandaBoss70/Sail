//go:build !windows

package main

import "os"

// setStderrHandle is only needed on Windows, where the runtime writes a fatal error to the process error handle.
func setStderrHandle(f *os.File) {}
