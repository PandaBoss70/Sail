package main

import (
	"strings"
	"testing"
)

func TestPlayerScriptComesToFront(t *testing.T) {
	if !strings.Contains(mpvLuaScript, `set_property_bool("ontop", true)`) || !strings.Contains(mpvLuaScript, `set_property_bool("ontop", false)`) {
		t.Fatal("player script must briefly set the window on top and then release it")
	}
	bringPlayerToFront(0) // no-op off Windows; must not panic
}
