package main

import "os"

// Artwork and failure bookkeeping for the metadata card. These helpers were missing from the tree that was
// rebuilt after the source loss; they carry the rules the card and the status window follow.

// metaArtURL is the picture shown in one slot of the status window. The wide backdrop is preferred for the
// background slot and falls back to the poster, so a record that only carries a poster or a scene still is never
// left black. The logo slot never borrows the poster: a logo is a logo or nothing.
func metaArtURL(m *mediaMeta, slot string) string {
	if m == nil {
		return ""
	}
	switch slot {
	case "bg", "background":
		if m.Background != "" {
			return m.Background
		}
		return m.Poster
	case "poster":
		return m.Poster
	}
	return ""
}

// metaWantsFrame reports whether a frame of the video should be captured for the status window: only when the
// record resolved and has no artwork of its own, so the capture never runs for a title that already has a
// backdrop or a poster.
func (a *App) metaWantsFrame(hash string) bool {
	e := metaCacheRead(a.dir, hash)
	if e == nil || e.Meta == nil {
		return false
	}
	return e.Meta.Background == "" && e.Meta.Poster == ""
}

// metaForgetFailure drops a cached failure once the picker found the title by hand, so the card cannot keep
// failing on a stale record. A resolved record is kept, and anything that is not a torrent hash is refused.
func (a *App) metaForgetFailure(hash string) {
	if !isTorrentHash(hash) {
		return
	}
	e := metaCacheRead(a.dir, hash)
	if e == nil || !e.Failed {
		return
	}
	_ = os.Remove(metaCachePath(a.dir, hash))
}

// metaCachePath is the cache file of one torrent.
func metaCachePath(stateDir, hash string) string {
	return metaCacheDir(stateDir) + string(os.PathSeparator) + hash + ".json"
}

// isTorrentHash reports whether s can be a torrent hash, so a value from a request never becomes a file name.
func isTorrentHash(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// metaFailReason is the reason a cached failure carries: nothing answered at all is "noanswer", which is what
// puts the connection message on the card instead of claiming no source knows the title.
func metaFailReason(failed, answered int, err error) string {
	if answered == 0 {
		return "noanswer"
	}
	if failed > 0 {
		return "somefailed"
	}
	return ""
}
