package main

import (
	"testing"
	"time"
)

// videoHandoff posts one video candidate the way the extension does.
func videoHandoff(t *testing.T, a *App, url string) int {
	t.Helper()
	return repairRequest(t, a, "desktop-video", map[string]interface{}{"URL": url}).Code
}

// A quality window that closed, crashed or never opened must not block every later video. Its candidate is freed
// when the window ends, and the next video is accepted.
func TestVideoCandidateFreedWhenItsWindowEnds(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	if code := videoHandoff(t, a, "https://example.test/one.mp4"); code != 200 {
		t.Fatalf("first video %d", code)
	}
	if code := videoHandoff(t, a, "https://example.test/two.mp4"); code != 400 {
		t.Fatalf("a live candidate must still block another video, got %d", code)
	}
	a.clearPendingVideoView(a.pendingVideoView)
	if a.pendingVideoURL != "" {
		t.Fatalf("the window ended but its candidate stayed: %q", a.pendingVideoURL)
	}
	if code := videoHandoff(t, a, "https://example.test/two.mp4"); code != 200 {
		t.Fatalf("the next video was refused after its window ended: %d", code)
	}
	if a.pendingVideoURL != "https://example.test/two.mp4" {
		t.Fatalf("wrong candidate stored: %q", a.pendingVideoURL)
	}
}

// A candidate nobody came back for is replaced instead of blocking the next video forever.
func TestStaleVideoCandidateIsReplaced(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	if code := videoHandoff(t, a, "https://example.test/one.mp4"); code != 200 {
		t.Fatalf("first video %d", code)
	}
	a.videoPendingMu.Lock()
	a.pendingVideoAt = time.Now().Add(-11 * time.Minute)
	a.videoPendingMu.Unlock()
	if code := videoHandoff(t, a, "https://example.test/two.mp4"); code != 200 {
		t.Fatalf("a stale candidate blocked the next video: %d", code)
	}
	if a.pendingVideoURL != "https://example.test/two.mp4" {
		t.Fatalf("wrong candidate stored: %q", a.pendingVideoURL)
	}
}

// A window that closes late must not free a newer candidate that another window is showing.
func TestLateWindowCloseDoesNotFreeTheNewerCandidate(t *testing.T) {
	a := testApp(t)
	a.desktop = true
	if code := videoHandoff(t, a, "https://example.test/one.mp4"); code != 200 {
		t.Fatalf("first video %d", code)
	}
	oldView := a.pendingVideoView
	a.clearPendingVideoView(oldView)
	if code := videoHandoff(t, a, "https://example.test/two.mp4"); code != 200 {
		t.Fatalf("second video %d", code)
	}
	a.clearPendingVideoView(oldView) // the first window reports its end after the second one opened
	if a.pendingVideoURL != "https://example.test/two.mp4" {
		t.Fatalf("a late close freed the newer candidate: %q", a.pendingVideoURL)
	}
}
