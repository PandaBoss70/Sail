package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The popup status must not depend on an old "unlocked" field (Sail's state no longer has one), and the retired guest and
// invitation wording must not return in the extension or in any locale.
func TestNoGuestInvitationWording(t *testing.T) {
	popup, e := os.ReadFile("extension/popup.js")
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(popup), "unlocked") {
		t.Fatal("popup still reads the old unlocked field")
	}
	for _, dir := range []string{"locales", "extension/locales"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		if len(files) != 10 {
			t.Fatal("locale files missing in", dir)
		}
		for _, f := range files {
			b, _ := os.ReadFile(f)
			for _, bad := range []string{"guest copy", "needs an invitation", "Activation required", "guest package", "guest setup"} {
				if strings.Contains(string(b), bad) {
					t.Errorf("%s still has %q", f, bad)
				}
			}
		}
	}
}
