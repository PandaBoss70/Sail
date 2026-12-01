//go:build !linux && !darwin

package main

import (
	"errors"
	"os"
)

func commitSyncCandidateCopy(*os.Root, string, string) error {
	return errors.New("Separate copy publication is unavailable until native no-replace directory binding is verified")
}
func supportsSyncCandidateCopy() bool { return false }
