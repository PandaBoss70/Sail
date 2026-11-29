package main

import (
	"testing"
)

func TestStableToolVersionOrderNumeric(t *testing.T) {
	for _, v := range [][2]string{{"v2.10.0", "v2.9.9"}, {"9.1.1", "9.1"}, {"2026.11.23", "2026.10.30"}} {
		if !toolVersionNewer(v[0], v[1]) || toolVersionNewer(v[1], v[0]) {
			t.Fatal(v)
		}
	}
}
