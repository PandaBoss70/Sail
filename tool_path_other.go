//go:build !windows

package main

import (
	"errors"
	"os"
)

func rejectToolReparse(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return errors.New("Managed tool symbolic links are not allowed")
	}
	return nil
}
