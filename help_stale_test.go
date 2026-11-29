package main

import (
	"os"
	"strings"
	"testing"
)

func TestHelpPagesHaveNoStaleClaims(t *testing.T) {
	for _, f := range []string{"help-guest.html"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"Apply-Sail-Update", "from 1 to 16", "Sail 0.7.1", "cross-compiled", "executed here"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s still contains %q", f, bad)
			}
		}
	}
}
