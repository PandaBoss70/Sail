//go:build !windows

package main

import "testing"

// Without a picker the first attempt cannot answer, so chooseFolder must land on the original path
// and return exactly the message this platform has always returned.
func TestChooseFolderFallsBackToTheOriginalPath(t *testing.T) {
	path, err := chooseFolder(`C:\Users\Ziad\Downloads`)
	if path != "" {
		t.Fatalf("chooseFolder returned %q without a picker", path)
	}
	if err == nil || err.Error() != "Folder browser is available in the Windows app. Enter an absolute path instead." {
		t.Fatalf("chooseFolder error = %v, want the message the app has always shown here", err)
	}
}
