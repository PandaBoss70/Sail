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
		// The pre-player status card: the size the beta.2 card had. It must never open filling the screen.
		width, height = 780, 560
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
	// A high-DPI display must not turn a normal card into a screen-filling window. The work area is already in
	// physical pixels, so on a 1366-wide screen at 150% the scaled size alone would fill it; these caps keep every
	// auxiliary window at a size that reads as a card.
	if capW := workWidth * 65 / 100; capW > 0 && width > capW {
		width = capW
	}
	if capH := workHeight * 80 / 100; capH > 0 && height > capH {
		height = capH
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

// clampSavedWindow places a remembered window inside the work area it belongs to. It reports false when the remembered
// window cannot be made to fit: a window wider or taller than the whole work area is not restored at all, so the fitted
// window is used instead. A window that fits keeps its size, and its place when that place is inside the work area.
func clampSavedWindow(s savedWindow, workLeft, workTop, workWidth, workHeight int) (windowBounds, bool) {
	if workWidth <= 0 || workHeight <= 0 || s.Width <= 0 || s.Height <= 0 {
		return windowBounds{}, false
	}
	if s.Width > workWidth || s.Height > workHeight {
		return windowBounds{}, false
	}
	x, y := s.X, s.Y
	if maxX := workLeft + workWidth - s.Width; x > maxX {
		x = maxX
	}
	if x < workLeft {
		x = workLeft
	}
	if maxY := workTop + workHeight - s.Height; y > maxY {
		y = maxY
	}
	if y < workTop {
		y = workTop
	}
	return windowBounds{X: x, Y: y, Width: s.Width, Height: s.Height}, true
}

// playerNativeFrame decides how the player window is dressed. False: Sail draws the whole player, so the native
// title bar is stripped and the skin carries close, minimise and drag. True: the normal Windows title bar stays and
// the skin draws no window buttons. It is one line on purpose: Ziad has not confirmed which he wants.
const playerNativeFrame = true
