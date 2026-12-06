package main

// The player's artwork and the hover-card frames. Both feed sail-pn.json, which the skin reads: the title's
// wide background and its logo are drawn behind the spinner while the video has no frame yet, and a captured
// frame is shown on the Previous and Next cards. Everything here runs after the player has started, so a slow
// provider or a slow capture never delays playback.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// pnThumbCapMu serializes frame captures: each one runs the player binary headless, and a torrent with many
// siblings must not start several at once.
var pnThumbCapMu sync.Mutex

// episodeLabel is the short season/episode mark the hover card shows ("S01E02"), or "" for a file whose name
// carries no episode marker.
func episodeLabel(name string) string {
	season, ep, ok := episodeMarker(name)
	if !ok {
		return ""
	}
	return fmt.Sprintf("S%02dE%02d", season, ep)
}

// preparePlayerArt fetches the title's artwork for the player's loading screen and converts it to the raw
// pixels the overlay reads, then rewrites sail-pn.json so the screen picks it up without a restart. A record
// with no picture at all gets a frame from the middle of the video, so the loading screen of a title nothing
// could dress is never blank.
func (a *App) preparePlayerArt(hash string, cur int) {
	a.mu.Lock()
	dir := a.dir
	a.mu.Unlock()
	if dir == "" {
		return
	}
	bg, logo := a.playerArtCached(hash)
	video := a.siblingVideoOnDisk(hash, cur)
	if bg == "" || logo == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		if e := metaCacheRead(dir, hash); e != nil && e.Meta != nil {
			if bg == "" {
				if u := metaArtURL(e.Meta, "bg"); u != "" {
					if p, err := metaArtworkBGRA(ctx, dir, u); err == nil {
						bg = p
					}
				}
			}
			if logo == "" && e.Meta.Logo != "" {
				if p, err := metaArtworkBGRA(ctx, dir, e.Meta.Logo); err == nil {
					logo = p
				}
			}
		}
		cancel()
	}
	if bg == "" && video != "" {
		// Nothing to draw: one frame from the middle of the file stands in for the backdrop.
		pnThumbCapMu.Lock()
		if p, _, _, err := mpvCaptureThumbAt(video, mpvPlayerDir(), "50%"); err == nil {
			bg = p
		}
		pnThumbCapMu.Unlock()
	}
	if bg != "" || logo != "" {
		a.refreshPnJSON(hash, cur)
	}
}

// playerArtCached is the artwork already on disk for a torrent: the .bgra files of its backdrop and logo, or
// "" for one that has not been fetched yet. It only reads what is there, so it is safe on the hop path.
func (a *App) playerArtCached(hash string) (bg, logo string) {
	a.mu.Lock()
	dir := a.dir
	a.mu.Unlock()
	e := metaCacheRead(dir, hash)
	if e == nil || e.Meta == nil {
		return "", ""
	}
	have := func(u string) string {
		if u == "" {
			return ""
		}
		p := metaArtworkPath(dir, u) + ".bgra"
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		return ""
	}
	return have(metaArtURL(e.Meta, "bg")), have(e.Meta.Logo)
}

// metaArtworkBGRA downloads one artwork address into the disk cache and converts it to the raw pixels the
// player's overlay reads.
func metaArtworkBGRA(ctx context.Context, stateDir, raw string) (string, error) {
	if err := metaImageFetch(ctx, stateDir, raw); err != nil {
		return "", err
	}
	return metaImageBGRA(metaArtworkPath(stateDir, raw))
}

// capturePnThumbs captures the frames of the videos beside the one playing now, so the Previous and Next
// cards show a real picture instead of the drawn placeholder. Only a sibling that is already complete on disk
// is captured; the frame lands where the card reads it and sail-pn.json is rewritten so a card that is
// already open picks it up.
func (a *App) capturePnThumbs(hash string, cur int) {
	e := a.torrentEngine()
	if e == nil {
		return
	}
	vids := videoOrder(e.videoNames(hash))
	var want []int
	for k, v := range vids {
		if v.i != cur {
			continue
		}
		if k > 0 {
			want = append(want, vids[k-1].i)
		}
		if k+1 < len(vids) {
			want = append(want, vids[k+1].i)
		}
		break
	}
	if len(want) == 0 {
		return
	}
	dir := mpvPlayerDir()
	captured := false
	for _, idx := range want {
		if a.siblingThumb(hash, idx) != "" {
			continue
		}
		video := a.siblingVideoOnDisk(hash, idx)
		if video == "" {
			continue
		}
		pnThumbCapMu.Lock()
		p, _, _, err := mpvCaptureThumbAt(video, dir, "15%")
		if err == nil && p != "" {
			if err = moveThumbToCache(p, thumbCachePath(dir, hash, idx)); err == nil {
				captured = true
			}
		}
		pnThumbCapMu.Unlock()
		if err != nil {
			sailLogC("TORRENT", "hover card frame for %s file %d: %v", hash, idx, err)
		}
	}
	if captured {
		a.refreshPnJSON(hash, cur)
	}
}

// moveThumbToCache puts a just-captured frame where the hover card reads it, moving the size sidecar with it.
func moveThumbToCache(captured, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	if err := os.Rename(captured, dest); err != nil {
		return err
	}
	side := strings.TrimSuffix(captured, ".bgra") + ".json"
	_ = os.Rename(side, strings.TrimSuffix(dest, ".bgra")+".json")
	return nil
}
