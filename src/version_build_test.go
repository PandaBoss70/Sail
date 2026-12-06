package main

import "testing"

// The build number is what a reader sees in the About line, the log and the package name, and two
// builds cannot be told apart when it does not move. Pin it to the release it was cut for.
func TestPrivateBuildVersion(t *testing.T) {
	if got, want := fullVersion(), "0.10.0 Beta build 3"; got != want {
		t.Fatalf("fullVersion() = %q, want %q", got, want)
	}
}
