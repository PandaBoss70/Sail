package main

import (
	"testing"
)

func TestToolsFinalCompareSwitchRejectsInterveningChange(t *testing.T) {
	r, e := openToolRegistry(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	before := settingsToken(r.selected)
	// Model another registry mutation after download preparation but before commit.
	r.selected = ManagedToolSelection{"deno": "intervening"}
	if e = r.switchSelectionIfCurrent(ManagedToolSelection{}, before); e == nil {
		t.Fatal("stale switch accepted")
	}
	if r.selected["deno"] != "intervening" {
		t.Fatal("selection overwritten")
	}
}
