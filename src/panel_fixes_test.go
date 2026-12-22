package main

import (
	"strings"
	"testing"
)

// A long result name is clamped to one line with an ellipsis and clipped to its own row, so it cannot run over
// the next column or over the rows beside it.
func TestPanelRowsAreClampedToTheirColumn(t *testing.T) {
	for _, want := range []string{
		"local function fit(str)",
		`utf8_cut(str, maxc - 3) .. "..."`, // clamped without splitting a multi-byte character
		"clip(%d,%d,%d,%d)",
		"text(x0 + 14 * L.s + xoff, y + 11 * L.s, 15 * L.s, txc(ncol), shown, 7, clip)",
	} {
		if !strings.Contains(mpvSkinLua, want) {
			t.Fatalf("the panel lost %q", want)
		}
	}
}

// The downloaded-subtitle block was pasted several times, so one file was added several times over: several
// copies of the same cues, and more than one could be drawn. There is one handler now, and a pick removes the
// previous external track once the new one has loaded and been selected, so exactly one subtitle renders and
// a failed pick keeps the subtitle that was on screen.
func TestOnlyOneSubtitleIsAppliedAtATime(t *testing.T) {
	if n := strings.Count(mpvLuaScript, "local function load_downloaded_subs()"); n != 1 {
		t.Fatalf("%d copies of the downloaded-subtitle handler", n)
	}
	if n := strings.Count(mpvLuaScript, "local function sail_dir()"); n != 1 {
		t.Fatalf("%d copies of sail_dir", n)
	}
	if n := strings.Count(mpvLuaScript, "mp.add_periodic_timer(2, load_downloaded_subs)"); n != 1 {
		t.Fatalf("%d copies of the subtitle timer", n)
	}
	if n := strings.Count(mpvLuaScript, "local function drop_external_subs(keep)"); n != 1 {
		t.Fatalf("%d copies of drop_external_subs", n)
	}
	// The previous external track is removed only after the new one loads (add_sub_url, sparing the
	// track just selected), so a failed pick keeps the subtitle that was on screen. The one bare
	// call left is the embedded-track pick, which needs no loading.
	if n := strings.Count(mpvLuaScript, "drop_external_subs()"); n != 1 {
		t.Fatalf("drop_external_subs() bare calls %d, want 1 (embedded pick only)", n)
	}
	if !strings.Contains(mpvLuaScript, `if ok then drop_external_subs(mp.get_property_number("sid")) end`) {
		t.Fatal("the old external subtitle must be dropped only after the new one loads")
	}
	// the list of already-downloaded files never selects a track by itself
	if strings.Contains(mpvLuaScript, `"sub-add", path, first and "select"`) {
		t.Fatal("a downloaded subtitle is still applied automatically")
	}
}

// A result that names no episode is a season pack: it stays in the list, says what it is, and is never applied
// by Sail itself.
func TestSeasonWideResultsAreMarked(t *testing.T) {
	ss := &subSession{Cands: []subCand{
		{Service: "SubDL", Lang: "ar", Name: "Reacher.S02.WEBRip.Amazon.srt"},
		{Service: "SubDL", Lang: "ar", Name: "Reacher.S02E04.720p.srt"},
	}}
	online := subOnlineFromSession(ss)
	rows := online["Arabic"]
	if len(rows) != 2 {
		t.Fatalf("rows: %+v", rows)
	}
	if !strings.Contains(rows[0].Note, "Season pack") {
		t.Fatalf("the season-wide result is not marked: %+v", rows[0])
	}
	if strings.Contains(rows[1].Note, "Season pack") {
		t.Fatalf("an episode result was marked as a season pack: %+v", rows[1])
	}
}

// The layout stays up while the pointer rests on it: on an arrow, a button or the panel. It may only idle-hide
// when the pointer rests over the video itself.
func TestLayoutStaysWhileThePointerRestsOnIt(t *testing.T) {
	if strings.Contains(mpvSkinLua, "state.hover_id and (mp.get_time() - (state.last_move or 0)) < state.hide_after") {
		t.Fatal("the layout still fades while the pointer rests on a control")
	}
	if !strings.Contains(mpvSkinLua, "if state.hover_id then return end") {
		t.Fatal("the idle check does not keep the layout up over a control")
	}
	if !strings.Contains(mpvSkinLua, `mp.register_script_message("sail-osc-hide", function()`) {
		t.Fatal("Sail's own hide request ignores the pointer")
	}
	if !strings.Contains(mpvSkinLua, "if state.hover_id or state.preview or state.menu then return end") {
		t.Fatal("Sail's own hide request does not keep the layout up over a control or the preview")
	}
}

// The chip at the end of a variant row takes its own width out of the line before the name is measured, so the
// name is shortened to make room for it. It used to be drawn straight over the name.
func TestVariantChipCannotSitOnTheName(t *testing.T) {
	for _, want := range []string{
		"if o.badge then badge_w = #o.badge * 7.4 * L.s + 16 * L.s + 8 * L.s end",
		"local textw = x1 - x0 - 28 * L.s - badge_w - sel_w",
		"local maxc = math.max(4, math.floor(textw / (7.2 * L.s)))",
	} {
		if !strings.Contains(mpvSkinLua, want) {
			t.Fatalf("the row does not reserve room for its chip: %q", want)
		}
	}
	if strings.Contains(mpvSkinLua, "local maxc = math.max(8, math.floor((x1 - x0 - 30 * L.s) / (7.2 * L.s)))") {
		t.Fatal("the name is still measured without the chip's width")
	}
}

// A disabled arrow is dim all over: the disc used to look exactly like a live one, so the first episode's
// Previous arrow read as enabled.
func TestDisabledArrowIsDimAllOver(t *testing.T) {
	if !strings.Contains(mpvSkinLua, `local disc = enabled and (hov and fill(C.mint, 0xD0) or fill("FFFFFF", 0xE6)) or fill("FFFFFF", 0x3A)`) {
		t.Fatal("a disabled arrow still draws a live-looking disc")
	}
	if !strings.Contains(mpvSkinLua, `or fill(C.text, 0x4D))`) {
		t.Fatal("a disabled arrow's chevron is not dimmed")
	}
}

// A name too long for its row scrolls inside the row while the pointer rests on it, and the overlay is redrawn
// while one is scrolling.
func TestLongNameScrollsUnderThePointer(t *testing.T) {
	for _, want := range []string{
		"if shown ~= name and o.hov then",
		"state.scroll_on = true",
		"mp.add_periodic_timer(0.05, function()",
	} {
		if !strings.Contains(mpvSkinLua, want) {
			t.Fatalf("the row does not scroll its long name: %q", want)
		}
	}
}

// The arrows open the neighbour Sail wrote down last, not the one this launch started with: after a hop the
// launch options still name the episode before.
func TestArrowUsesTheLiveNeighbourAddress(t *testing.T) {
	for _, want := range []string{
		`if type(t.next_url) == "string" then ep_next = t.next_url end`,
		`if type(t.prev_url) == "string" then ep_prev = t.prev_url end`,
		`local url = (ep_next ~= "") and ep_next or opts.next`,
		`local url = (ep_prev ~= "") and ep_prev or opts.prev`,
	} {
		if !strings.Contains(mpvLuaScript, want) {
			t.Fatalf("the arrow does not read the live neighbour: %q", want)
		}
	}
}

// The arrow's dim state and its card come from one reading of the neighbour, so a missing neighbour always dims
// its arrow and a live arrow always has a card behind it.
func TestArrowAndCardShareOneNeighbour(t *testing.T) {
	for _, want := range []string{
		`arrow(50 * s, "prev", neighbour("prev").on, "chevl")`,
		`arrow(w - 50 * s, "next", neighbour("next").on, "chevr")`,
		"local nb = neighbour(which)",
		"local enabled = nb.on",
		"if n.name == \"\" then n.on = false end",
	} {
		if !strings.Contains(mpvSkinLua, want) {
			t.Fatalf("the arrow and its card do not share one neighbour: %q", want)
		}
	}
}

// A remembered position belongs to the file it was saved on: the key is the address the player is on, and Sail's
// own record of the playing file has to agree before it is restored. A hop used to carry the previous episode's
// position (592 MB in) into the new episode.
func TestPositionIsOnlyRestoredOnItsOwnFile(t *testing.T) {
	for _, want := range []string{
		"local function ep_key()\n  return mp.get_property(\"path\", \"\")\nend",
		"local function ep_key_ok(k)",
		"return ep_cur == k",
		"if not ep_key_ok(k) then return end",
	} {
		if !strings.Contains(mpvLuaScript, want) {
			t.Fatalf("a position can still cross to another episode: %q", want)
		}
	}
	if strings.Contains(mpvLuaScript, `if (p == opts.next or p == opts.prev) and ep_cur ~= "" then return ep_cur end`) {
		t.Fatal("the position key still falls back to the address Sail is about to rewrite")
	}
}

// The arrow starts a never-visited neighbour at its own beginning, and a neighbour visited
// before resumes at its own remembered position: the hop must not delete the target's memory
// (that made Next-then-Prev restart the previous episode at zero and the memory dead code),
// while the episode being left is saved under its own key.
func TestHopRestoresTheNeighboursRememberedPosition(t *testing.T) {
	if n := strings.Count(mpvLuaScript, "ep_mem[url] = nil"); n != 0 {
		t.Fatalf("the hop clears the neighbour's remembered position %d times, want 0", n)
	}
	if n := strings.Count(mpvLuaScript, "save_here()"); n < 2 {
		t.Fatalf("the hop saves the episode being left %d times, want next and previous", n)
	}
}
