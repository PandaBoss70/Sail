package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The four built-in rules must exist on a first start, with the three destination rules on and the time-window
// rule off, and they must never come back after the owner deletes them.
func TestDefaultSmartRulesSeededOnce(t *testing.T) {
	dir := t.TempDir()
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	home, _ := os.UserHomeDir()
	want := []struct {
		id      string
		enabled bool
		exts    []string
		folder  string
	}{
		{"builtin-video", true, []string{"mp4", "mkv", "avi", "mov"}, filepath.Join(home, "Videos")},
		{"builtin-programs", true, []string{"exe", "msi", "zip", "rar", "7z"}, filepath.Join(home, "Programs")},
		{"builtin-images", true, []string{"jpg", "png", "webp", "gif"}, filepath.Join(home, "Pictures")},
	}
	if len(a.state.SmartRules) != 4 {
		t.Fatalf("first start has %d rules, want 4", len(a.state.SmartRules))
	}
	for _, w := range want {
		var got *SmartRule
		for i := range a.state.SmartRules {
			if a.state.SmartRules[i].ID == w.id {
				got = &a.state.SmartRules[i]
			}
		}
		if got == nil {
			t.Fatalf("rule %s missing", w.id)
		}
		if got.Enabled != w.enabled || got.Folder != w.folder {
			t.Fatalf("rule %s: enabled %v folder %q", w.id, got.Enabled, got.Folder)
		}
		if len(got.Extensions) != len(w.exts) {
			t.Fatalf("rule %s extensions %v", w.id, got.Extensions)
		}
	}
	var large *SmartRule
	for i := range a.state.SmartRules {
		if a.state.SmartRules[i].ID == "builtin-large" {
			large = &a.state.SmartRules[i]
		}
	}
	if large == nil || large.Enabled || large.LargerMB != 500 || large.StartFrom != "01:00" || large.StartTo != "07:00" {
		t.Fatalf("large-file rule wrong: %+v", large)
	}
	if a.state.TrackerListURL != defaultTrackerListURL {
		t.Fatalf("tracker list %q", a.state.TrackerListURL)
	}

	// The owner deletes every rule and turns the tracker list off; a restart must not put anything back.
	a.mu.Lock()
	a.state.SmartRules = nil
	a.state.TrackerListURL = ""
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	b, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	if len(b.state.SmartRules) != 0 {
		t.Fatalf("rules re-seeded after the owner deleted them: %d", len(b.state.SmartRules))
	}
}
