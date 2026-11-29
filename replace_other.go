//go:build !windows

package main

import "os"

func replaceLicenseFile(from, to string) error { return os.Rename(from, to) }
