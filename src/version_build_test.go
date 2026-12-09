package main

import "testing"

// The private build number is what Ziad reads in the About line, the log and the package name, and he cannot
// tell two builds apart when it does not move. Pin it to the release it was cut for.
func TestPrivateBuildVersion(t *testing.T) {
	if got, want := fullVersion(), "0.10.0 Beta build 3.8"; got != want {
		t.Fatalf("fullVersion() = %q, want %q", got, want)
	}
}
