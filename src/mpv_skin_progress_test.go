package main

import (
	"strings"
	"testing"
)

// The player skin is Lua inside a Go string, so these tests lock the wiring that the seek bar and the control
// auto-hide depend on. They are source checks, not renders: the rendered evidence for the seek bar was taken
// by loading this same Lua against a stub player.
func TestSeekBarDrawsBufferedBandFromPlayerCache(t *testing.T) {
	skin := mpvSkinLua

	// The buffered band has to come from the player's own demuxer cache, which mpv reports for a network
	// stream. The torrent fraction alone only shows what is downloaded, not what is playable ahead.
	if !strings.Contains(skin, `mp.observe_property("demuxer-cache-state", "native"`) {
		t.Fatal("the skin does not observe demuxer-cache-state")
	}
	if !strings.Contains(skin, `state.dmx["seekable-ranges"]`) {
		t.Fatal("the seek bar does not read seekable-ranges")
	}
	// Order matters: the track first, then the downloaded band, then the buffered band, then the played part.
	track := strings.Index(skin, `rrect(sx0, sy - th/2, sx1, sy + th/2, th/2, fill("FFFFFF", 0xD6))`)
	down := strings.Index(skin, `seg_bar(sx0, sx0 + (sx1 - sx0) * math.min(1, state.loaded), sy, th, "FFFFFF", 0xD2)`)
	buffered := strings.Index(skin, `seg_bar(sx0 + (sx1 - sx0) * a, sx0 + (sx1 - sx0) * b, sy, th, "FFFFFF", 0x8A)`)
	played := strings.Index(skin, `if frac > 0 then rrect(sx0, sy - th/2, sx0 + (sx1 - sx0) * frac, sy + th/2, th/2, fill(C.mint)) end`)
	if track < 0 || down < 0 || buffered < 0 || played < 0 {
		t.Fatalf("seek bar layers missing: track %d downloaded %d buffered %d played %d", track, down, buffered, played)
	}
	if !(track < down && down < buffered && buffered < played) {
		t.Fatal("seek bar layers are drawn out of order")
	}
}

func TestSeekBarNarrowSegmentIsNotRounded(t *testing.T) {
	// A rounded rectangle whose radius is wider than half the segment draws nothing. Early in a stream the
	// band is a few pixels wide, so the narrow case has to fall back to a sharp rectangle.
	if !strings.Contains(mpvSkinLua, `if x1 - x0 < th then rect(x0, cy - th/2, x1, cy + th/2, fill(rgb, a))`) {
		t.Fatal("seg_bar does not draw narrow segments as sharp rectangles")
	}
	if !strings.Contains(mpvSkinLua, `local function seg_bar(`) {
		t.Fatal("seg_bar helper is missing")
	}
}

func TestControlsHideOnDeadlineNotOnNotifications(t *testing.T) {
	skin := mpvSkinLua

	// The hide has to be a deadline armed by a real move, not a poll of a timestamp that any mouse-pos
	// notification refreshed: that made the controls stay up forever.
	if !strings.Contains(skin, `hide_timer = mp.add_timeout(state.hide_after, try_hide)`) {
		t.Fatal("the hide deadline is not armed")
	}
	if strings.Contains(skin, `mp.get_time() - state.last_show < state.hide_after`) {
		t.Fatal("the old polling hide check is still there")
	}
	// A pointer that sits still can still report positions a pixel apart, so only a real move counts as movement.
	if !strings.Contains(skin, `local moved = dx >= 3 or dy >= 3`) {
		t.Fatal("the mouse handler does not tell a real move from a jittering position")
	}
	// The deadline is also checked on its own, so a timer that is dropped or never fires cannot leave the controls
	// on screen: that is what he saw twice.
	if !strings.Contains(skin, `mp.get_time() - (state.last_show or 0) < state.hide_after`) {
		t.Fatal("the deadline is not re-checked on its own")
	}
	// A pointer resting anywhere on the layout holds it up, however long it rests: the hover preview is what he
	// is looking at, and the layout used to fade out from under it. It may only fade when the pointer rests over
	// the middle of the video or near an edge away from the layout, where no control is under it.
	if !strings.Contains(skin, `if state.hover_id then return end`) {
		t.Fatal("a pointer resting on the layout can still lose it")
	}
	if strings.Contains(skin, `if state.hover_id and (mp.get_time() - (state.last_move or 0))`) {
		t.Fatal("a still pointer over a control still only holds the layout while it moves")
	}
	// The pointer itself goes with the layout.
	if !strings.Contains(skin, `mp.set_property("cursor-autohide", shown and "no" or "always")`) {
		t.Fatal("the cursor is not hidden with the layout")
	}
	if !strings.Contains(skin, `if moved then`) {
		t.Fatal("the mouse handler does not gate show and arm on a real move")
	}
	// Still up while paused, while a control is dragged, while a menu or a hover preview is open.
	for _, guard := range []string{
		`if mp.get_property_bool("pause", false) then return end`,
		`if state.vol_drag or state.seek_drag or state.speed_drag then return end`,
		`if state.menu or state.preview then return end`,
	} {
		if !strings.Contains(skin, guard) {
			t.Fatalf("hide guard missing: %s", guard)
		}
	}
	// Resuming playback arms the deadline again, and a paused player keeps the controls.
	if !strings.Contains(skin, `mp.observe_property("pause", "bool"`) {
		t.Fatal("the skin does not observe pause")
	}
}
