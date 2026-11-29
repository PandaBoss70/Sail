package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// Every script Sail serves to its windows and to the browser extension must be valid JavaScript.
func TestServedScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not available")
	}
	var files []string
	for _, pattern := range []string{"*.js", "extension/*.js"} {
		m, _ := filepath.Glob(pattern)
		files = append(files, m...)
	}
	if len(files) < 10 {
		t.Fatalf("expected the served scripts, found %d", len(files))
	}
	for _, f := range files {
		if out, err := exec.Command(node, "--check", f).CombinedOutput(); err != nil {
			t.Errorf("%s does not parse: %v\n%s", f, err, out)
		}
	}
}
