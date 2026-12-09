package main

import (
	"os/exec"
	"testing"
)

func TestExtensionStopsPollingALinkSailRefused(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	if out, e := exec.Command(node, "extension_refused_link_test.cjs").CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}
