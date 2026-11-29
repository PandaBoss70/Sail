//go:build !linux && !windows

package main

import (
	"errors"
	"os"
)

func openSyncBaselineFile(string) (*os.File, error) {
	return nil, errors.New("Synchronization baseline is unsupported on this platform")
}
