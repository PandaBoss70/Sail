package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// metaFileInfo is the per-file episode row the Add window shows under a video file: its episode
// title, plot, rating and preview image.
type metaFileInfo struct {
	Idx       int    `json:"idx"`
	Season    int    `json:"season"`
	Episode   int    `json:"episode"`
	Name      string `json:"name"`
	Overview  string `json:"overview,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Rating    string `json:"rating,omitempty"`
}

// metaFilesFor maps the torrent's video files to their episodes. Only files whose names carry a
// season and episode get a row; a movie's file gets none (the card shows the poster instead).
func (a *App) metaFilesFor(hash string, m *mediaMeta) []metaFileInfo {
	if m == nil || len(m.Episodes) == 0 {
		return nil
	}
	vids := videoOrder(a.torrentEngine().videoNames(hash))
	var out []metaFileInfo
	for _, v := range vids {
		ep := m.episodeFor(v.n)
		if ep == nil {
			continue
		}
		out = append(out, metaFileInfo{
			Idx: v.i, Season: ep.Season, Episode: ep.Episode,
			Name: ep.Name, Overview: ep.Overview, Thumbnail: ep.Thumbnail, Rating: ep.Rating,
		})
	}
	return out
}

// metaImageHosts: the only hosts the meta-img route will fetch. Provider artwork comes from these.
var metaImageHosts = map[string]bool{
	"images.metahub.space":   true,
	"live.metahub.space":     true,
	"episodes.metahub.space": true,
	"static.tvmaze.com":      true,
	"image.tmdb.org":         true,
	"cdn.myanimelist.net":    true,
	"s4.anilist.co":          true,
	"artworks.thetvdb.com":   true,
	"assets.fanart.tv":       true,
	"m.media-amazon.com":     true,
	"ia.media-imdb.com":      true,
	"cdn.theporndb.net":      true,
	"thumb.theporndb.net":    true,
}

// metaImageHostOK reports whether an artwork address belongs to a provider host Sail will fetch from. The
// address must be https, short, carry no credentials and no odd port, and its host must be one
// Sail knows. Parsed as a URL, not split by hand, so "https://image.tmdb.org@evil.example/x"
// (userinfo trick) and "https://image.tmdb.org:8443/x" are refused.
func metaImageHostOK(raw string) bool {
	if len(raw) > 1024 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	if port := u.Port(); port != "" && port != "443" {
		return false
	}
	return metaImageHosts[strings.ToLower(u.Hostname())]
}

// metaArtRedirect re-validates every redirect hop of an artwork fetch against the same
// allowlist as the first address. The fetch used to follow redirects anywhere, so an allowed
// host answering 302 to an arbitrary address (or downgrading to http) was fetched anyway.
func metaArtRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many artwork redirects")
	}
	if !metaImageHostOK(req.URL.String()) {
		return fmt.Errorf("artwork redirect to a host Sail does not fetch from: %s", req.URL.Hostname())
	}
	return nil
}

// metaArtHTTP is the artwork client: same pool bounds as the metadata client, but redirects
// stay inside the artwork allowlist.
var metaArtHTTP = &http.Client{Timeout: 15 * time.Second, Transport: metaTransport(), CheckRedirect: metaArtRedirect}

// metaImageHost names the host of an artwork address for the log, without the rest of the link.
func metaImageHost(raw string) string {
	if !strings.HasPrefix(raw, "https://") {
		return "unknown host"
	}
	rest := raw[len("https://"):]
	if i := strings.Index(rest, "/"); i > 0 {
		return rest[:i]
	}
	return rest
}

// serveMetaImage proxies one provider artwork URL (GET /api/meta-img?u=...) so the page never loads
// a remote image itself (the content policy is 'self'). Results are cached on disk.
func (a *App) serveMetaImage(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	off := a.state.NoMetaLookup
	a.mu.Unlock()
	if off {
		http.Error(w, "off", 404)
		return
	}
	raw := r.URL.Query().Get("u")
	if !strings.HasPrefix(raw, "https://") || len(raw) > 1024 {
		http.Error(w, "bad image address", 400)
		return
	}
	if !metaImageHostOK(raw) {
		http.Error(w, "image host not allowed", 403)
		return
	}
	name := metaImageCachePath(a.dir, raw)
	if b, err := os.ReadFile(name); err == nil {
		w.Header().Set("Content-Type", metaImageType(raw))
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(b)
		return
	}
	// A card that closes takes its artwork requests with it. That is not a broken image, so it is not answered
	// as one, and a real failure names its host and its reason in the log: a missing poster can then be
	// checked instead of guessed at.
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := metaImageFetch(ctx, a.dir, raw); err != nil {
		if r.Context().Err() != nil {
			sailLogC("META", "artwork %s: the page stopped waiting before the image arrived", metaImageHost(raw))
		} else {
			sailLogC("META", "artwork %s: %v", metaImageHost(raw), err)
		}
		http.Error(w, "image not available", 502)
		return
	}
	b, err := os.ReadFile(name)
	if err != nil {
		http.Error(w, "image not available", 502)
		return
	}
	w.Header().Set("Content-Type", metaImageType(raw))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(b)
}

// serveMetaFrame serves the frame captured for a torrent as a PNG. It is the status window's last resort
// when the title has neither a wide backdrop nor a poster: the frame is kept as raw pixels for the player,
// so it is encoded once here and cached next to the raw file.
func (a *App) serveMetaFrame(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	off := a.state.NoMetaLookup
	a.mu.Unlock()
	if off {
		http.Error(w, "off", 404)
		return
	}
	hash := r.URL.Query().Get("hash")
	if len(hash) < 32 || len(hash) > 64 {
		http.Error(w, "bad hash", 400)
		return
	}
	for _, c := range hash {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			http.Error(w, "bad hash", 400)
			return
		}
	}
	idx := a.playingFileIndex(hash)
	if idx < 0 {
		idx = 0
	}
	raw := thumbCachePath(mpvPlayerDir(), hash, idx)
	if st, err := os.Stat(raw); err != nil || st.IsDir() {
		http.Error(w, "no frame", 404)
		return
	}
	pngPath := strings.TrimSuffix(raw, ".bgra") + ".png"
	if b, err := os.ReadFile(pngPath); err == nil {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=60")
		w.Write(b)
		return
	}
	pix, err := os.ReadFile(raw)
	if err != nil {
		http.Error(w, "no frame", 404)
		return
	}
	var meta struct {
		W int `json:"w"`
		H int `json:"h"`
	}
	if b, err := os.ReadFile(strings.TrimSuffix(raw, ".bgra") + ".json"); err == nil {
		_ = json.Unmarshal(b, &meta)
	}
	if meta.W < 8 || meta.H < 8 || len(pix) < meta.W*meta.H*4 {
		http.Error(w, "no frame", 404)
		return
	}
	img := image.NewNRGBA(image.Rect(0, 0, meta.W, meta.H))
	for i := 0; i < meta.W*meta.H; i++ {
		img.Pix[i*4+0] = pix[i*4+2]
		img.Pix[i*4+1] = pix[i*4+1]
		img.Pix[i*4+2] = pix[i*4+0]
		img.Pix[i*4+3] = 0xff
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		http.Error(w, "no frame", 500)
		return
	}
	_ = os.WriteFile(pngPath, buf.Bytes(), 0o600)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Write(buf.Bytes())
}

// serveMetaFrame serves the frame captured for a torrent as a PNG. It is the status window's last resort
// when the title has neither a wide backdrop nor a poster: the frame is kept as raw pixels for the player,
// so it is encoded once here and cached next to the raw file.
func metaImageCachePath(dir, raw string) string { return metaArtworkPath(dir, raw) }

// metaArtworkPath is where one artwork file lives in the disk cache. The name is a hash of the provider
// address, so a picture is fetched once however many places show it, and no address from a provider ever
// becomes a file name.
func metaArtworkPath(stateDir, raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return filepath.Join(stateDir, "meta-cache", "img", hex.EncodeToString(sum[:16]))
}

// metaImageFetch downloads one artwork URL into the disk cache. The image route and the player
// hover cards both read the cached file; a fetch that is already cached is a no-op.
func metaImageFetch(ctx context.Context, dir, raw string) error {
	// The allowlist is enforced here, not only in the image route: the player's artwork and
	// hover-card stills fetch cached provider URLs through this same door, and a URL that
	// reached the cache by any route must not become a fetch to an arbitrary host.
	if !metaImageHostOK(raw) {
		return fmt.Errorf("image host not allowed: %s", metaImageHost(raw))
	}
	name := metaImageCachePath(dir, raw)
	if st, err := os.Stat(name); err == nil && !st.IsDir() {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", metaUserAgent)
	resp, err := metaArtHTTP.Do(req)
	if err != nil {
		// Transient DNS/connect failures (seen live: backdrop/logo timed out once, then loaded)
		// get one retry after a short pause instead of a black card until the next poll.
		select {
		case <-ctx.Done():
			return fmt.Errorf("image not available: %v", err)
		case <-time.After(1500 * time.Millisecond):
		}
		req2, e2 := http.NewRequestWithContext(ctx, "GET", raw, nil)
		if e2 != nil {
			return fmt.Errorf("image not available: %v", err)
		}
		req2.Header.Set("User-Agent", metaUserAgent)
		resp, err = metaArtHTTP.Do(req2)
		if err != nil {
			return fmt.Errorf("image not available: %v", err)
		}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("image not available: %v", err)
	}
	if resp.StatusCode != 200 || len(b) < 32 {
		return fmt.Errorf("image not available: the server answered %d with %d byte(s)", resp.StatusCode, len(b))
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp-%d-%d", name, os.Getpid(), time.Now().UnixNano())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// metaImageBGRA converts a cached artwork file to the raw BGRA pixels plus size sidecar the player
// skin needs for its hover card (mpv overlays only take raw pixels). The .bgra and .json files sit
// next to the original in the image cache. JPEG and PNG decode; anything else keeps the card's
// drawn placeholder.
func metaImageBGRA(cacheFile string) (string, error) {
	out := cacheFile + ".bgra"
	side := cacheFile + ".json"
	if st, err := os.Stat(out); err == nil && !st.IsDir() {
		if _, err := os.Stat(side); err == nil {
			return out, nil
		}
	}
	f, err := os.Open(cacheFile)
	if err != nil {
		return "", err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return "", err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 8 || h < 8 {
		return "", fmt.Errorf("image too small")
	}
	var buf bytes.Buffer
	buf.Grow(w * h * 4)
	px := make([]byte, 4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, al := img.At(x, y).RGBA()
			px[0], px[1], px[2], px[3] = byte(bl>>8), byte(g>>8), byte(r>>8), byte(al>>8)
			buf.Write(px)
		}
	}
	if err := os.WriteFile(out, buf.Bytes(), 0o600); err != nil {
		return "", err
	}
	m, _ := json.Marshal(map[string]int{"w": w, "h": h})
	if err := os.WriteFile(side, m, 0o600); err != nil {
		return "", err
	}
	return out, nil
}

func metaImageType(u string) string {
	switch {
	case strings.HasSuffix(u, ".png"):
		return "image/png"
	case strings.HasSuffix(u, ".webp"):
		return "image/webp"
	case strings.HasSuffix(u, ".svg"):
		return "image/svg+xml"
	default:
		return "image/jpeg"
	}
}

// thumbCachePath is where the hover-card frame of one video file lives once captured.
func thumbCachePath(playerDir, hash string, idx int) string {
	return filepath.Join(playerDir, fmt.Sprintf("sail-thumb-%s-%d.bgra", hash, idx))
}

// playingFileIndex is the video file index of the stream playing for this torrent, or -1.
func (a *App) playingFileIndex(hash string) int {
	e := a.torrentEngine()
	if e == nil {
		return -1
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if st := e.streams[hash]; st != nil {
		return st.File
	}
	return -1
}

// siblingThumb is the cached hover-card frame of one video file, or "" when it has not been captured.
func (a *App) siblingThumb(hash string, idx int) string {
	p := thumbCachePath(mpvPlayerDir(), hash, idx)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	return ""
}
