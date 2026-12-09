package main

import (
	"os"
	"strings"
	"testing"
)

// The page must never be able to scroll sideways: with the page wider than the window, focusing anything on the right
// scrolls the left navigation out of view, which is what he saw as a missing sidebar and a clipped right edge.
func TestPageCannotScrollSideways(t *testing.T) {
	b, err := os.ReadFile("theme.css")
	if err != nil {
		t.Fatal(err)
	}
	css := strings.ReplaceAll(string(b), " ", "")
	if !strings.Contains(css, "html,body{overflow-x:hidden}") {
		t.Fatal("theme.css does not stop the page from scrolling sideways")
	}
}

// The main window must fit the work area it was measured against. On his 125% screen the size was scaled twice, so the
// window came out wider than the screen.
func TestMainWindowAlwaysFitsTheWorkArea(t *testing.T) {
	areas := [][2]int{{1536, 830}, {1920, 1040}, {1366, 728}, {1024, 700}, {3840, 2080}}
	for _, a := range areas {
		b := fitWindow("main", 0, 0, a[0], a[1], 96)
		if b.Width > a[0] || b.Height > a[1] {
			t.Fatalf("window %dx%d does not fit a %dx%d work area", b.Width, b.Height, a[0], a[1])
		}
		if b.X < 0 || b.Y < 0 {
			t.Fatalf("window starts at %d,%d, outside the work area", b.X, b.Y)
		}
	}
}
