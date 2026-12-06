package main

// windowBounds is the outer native rectangle, including title bar and borders.
type windowBounds struct{ X, Y, Width, Height, MinWidth, MinHeight int }

func fitWindow(kind string, left, top, workWidth, workHeight, dpi int) windowBounds {
	if dpi < 96 {
		dpi = 96
	}
	scale := func(v int) int { return v * dpi / 96 }
	width, height := 1180, 820
	switch kind {
	case "preflight":
		width, height = 700, 700
	case "torrentadd":
		width, height = 700, 760
	case "progress":
		width, height = 780, 720
	case "quality":
		width, height = 780, 760
	case "complete":
		width, height = 700, 560
	case "playlistdone":
		width, height = 700, 620
	case "watch":
		// The pre-player status card: wide enough for the title's backdrop to read, larger than the old card.
		width, height = 960, 620
	}
	if workWidth <= 0 {
		workWidth = 1024
	}
	if workHeight <= 0 {
		workHeight = 700
	}
	// Leave space inside the work area. Never impose a minimum larger than it.
	margin := scale(12)
	if margin*2 >= workWidth || margin*2 >= workHeight {
		margin = 0
	}
	maxW, maxH := workWidth-margin*2, workHeight-margin*2
	width, height = scale(width), scale(height)
	if width > maxW {
		width = maxW
	}
	if height > maxH {
		height = maxH
	}
	minW, minH := scale(540), scale(420)
	if minW > width {
		minW = width
	}
	if minH > height {
		minH = height
	}
	return windowBounds{left + (workWidth-width)/2, top + (workHeight-height)/2, width, height, minW, minH}
}
