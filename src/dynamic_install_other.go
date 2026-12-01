//go:build !linux && !windows && !darwin

package main

import "errors"

func moveDynamicNoReplace(source, target string) error {
	return errors.New("No-replace move unavailable on this platform; retained data was kept")
}
