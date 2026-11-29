package main

import (
	"fmt"
	"os"
)

// Both inputs must share a filesystem. First prefer hardlink, otherwise use
// only an OS primitive with explicit no-replace semantics. Plain os.Rename is
// never a fallback, since Unix rename overwrites existing destinations.
func installDynamicNoReplace(source, target string) error {
	if e := os.Link(source, target); e != nil {
		if moveError := moveDynamicNoReplace(source, target); moveError != nil {
			return fmt.Errorf("Cannot publish without overwriting: link: %v; no-replace move: %w", e, moveError)
		}
	}
	return nil
}
