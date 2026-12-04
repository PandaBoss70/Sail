package main

import (
	"os/exec"
	"testing"
)

// Settings › Power options shows only where the power settings work (powerSupported: Windows); see power_panel_test.cjs.
func TestPowerPanelFollowsPowerAvailable(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	if out, e := exec.Command(node, "power_panel_test.cjs").CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}
