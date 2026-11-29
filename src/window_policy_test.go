package main

import "testing"

func TestWindowFitsWorkArea(t *testing.T) {
	for _, kind := range []string{"main", "preflight", "progress", "quality", "complete"} {
		for _, area := range [][2]int{{1366, 728}, {1280, 680}, {1920, 1040}, {800, 560}, {640, 400}} {
			for _, dpi := range []int{96, 120, 144, 192} {
				b := fitWindow(kind, -1920, 30, area[0], area[1], dpi)
				if b.X < -1920 || b.Y < 30 || b.X+b.Width > -1920+area[0] || b.Y+b.Height > 30+area[1] || b.MinWidth > b.Width || b.MinHeight > b.Height {
					t.Fatal(kind, area, dpi, b)
				}
			}
		}
	}
}
