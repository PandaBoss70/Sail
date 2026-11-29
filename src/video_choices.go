package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type DRMFlag struct{ Restricted bool }

func (d *DRMFlag) UnmarshalJSON(b []byte) error {
	d.Restricted = string(b) != "false" && string(b) != "null"
	return nil
}

type VideoFormatInfo struct {
	ID             string  `json:"format_id"`
	URL            string  `json:"url"`
	Ext            string  `json:"ext"`
	Height         int     `json:"height"`
	Width          int     `json:"width"`
	FPS            float64 `json:"fps"`
	Video          string  `json:"vcodec"`
	Audio          string  `json:"acodec"`
	DRM            DRMFlag `json:"has_drm"`
	FileSize       float64 `json:"filesize"`
	FileSizeApprox float64 `json:"filesize_approx"`
}

func (f VideoFormatInfo) knownSize() int64 {
	if f.FileSize > 0 {
		return int64(f.FileSize)
	}
	if f.FileSizeApprox > 0 {
		return int64(f.FileSizeApprox)
	}
	return 0
}

type VideoChoice struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Height    int      `json:"height"`
	FPS       float64  `json:"fps"`
	Ext       string   `json:"ext"`
	Video     string   `json:"vcodec"`
	Audio     string   `json:"acodec"`
	AudioOnly bool     `json:"audioOnly"`
	HasAudio  bool     `json:"hasAudio"`
	Format    string   `json:"-"`
	FormatIDs []string `json:"-"`
	EstSize   int64    `json:"estSize,omitempty"`
}
type videoInspection struct {
	App     *App
	URL     string
	Until   time.Time
	Choices []VideoChoice
}

var videoInspections = struct {
	sync.Mutex
	Items map[string]videoInspection
}{Items: map[string]videoInspection{}}

func cacheVideoInspection(a *App, url string, choices []VideoChoice) string {
	videoInspections.Lock()
	defer videoInspections.Unlock()
	for id, i := range videoInspections.Items {
		if time.Now().After(i.Until) {
			delete(videoInspections.Items, id)
		}
	}
	if len(videoInspections.Items) >= 256 {
		for id := range videoInspections.Items {
			delete(videoInspections.Items, id)
			break
		}
	}
	token := randomID(24)
	videoInspections.Items[token] = videoInspection{a, url, time.Now().Add(10 * time.Minute), choices}
	return token
}
func inspectChoice(a *App, url, token, id string) (VideoChoice, error) {
	videoInspections.Lock()
	defer videoInspections.Unlock()
	i, ok := videoInspections.Items[token]
	if !ok || i.App != a || i.URL != url || time.Now().After(i.Until) {
		return VideoChoice{}, errors.New("Inspect this URL again before choosing a format.")
	}
	for _, c := range i.Choices {
		if c.ID == id {
			return c, nil
		}
	}
	return VideoChoice{}, errors.New("The selected source format is unavailable. Inspect this URL again.")
}
func knownCodec(c string) bool { return c != "" && c != "none" && c != "unknown" }
func usableFormat(f VideoFormatInfo) bool {
	return !f.DRM.Restricted && f.ID != "" && validateURL(f.URL) == nil
}
func exactFormatSelector(id string) (string, error) {
	// IDs come from the extractor, but still must not become selector grammar.
	if id == "" || len(id) > 200 || strings.ContainsAny(id, "[]\r\n\x00") {
		return "", errors.New("Unsupported source format identifier.")
	}
	b, _ := json.Marshal(id)
	return "all[format_id=" + string(b) + "]", nil
}
func sourceCodecPredicate(selector string, f VideoFormatInfo) string {
	for _, kv := range [][2]string{{"vcodec", f.Video}, {"acodec", f.Audio}, {"ext", f.Ext}} {
		if kv[1] != "" && kv[1] != "unknown" {
			b, _ := json.Marshal(kv[1])
			selector += "[" + kv[0] + "=" + string(b) + "]"
		}
	}
	return selector
}
func sourceVideoFormats(info VideoInfo) []VideoFormatInfo {
	if len(info.Formats) > 0 {
		return info.Formats
	}
	if info.URL != "" {
		f := info.VideoFormatInfo
		if f.ID == "" {
			f.ID = "0"
		}
		return []VideoFormatInfo{f}
	}
	return nil
}
func buildVideoChoices(info VideoInfo) ([]VideoChoice, error) {
	if reason := unsupportedVideoMetadata(info); reason != "" {
		return nil, errors.New(reason)
	}
	formats := sourceVideoFormats(info)
	var bestAudio *VideoFormatInfo
	for i := range formats {
		f := &formats[i]
		if usableFormat(*f) && knownCodec(f.Audio) && f.Video == "none" {
			if _, e := exactFormatSelector(f.ID); e == nil {
				bestAudio = f
			}
		}
	}
	// If no audio-only stream exists, a source-confirmed muxed stream may supply MP3.
	if bestAudio == nil {
		for i := range formats {
			f := &formats[i]
			if usableFormat(*f) && knownCodec(f.Audio) {
				if _, e := exactFormatSelector(f.ID); e == nil {
					bestAudio = f
				}
			}
		}
	}
	choices := []VideoChoice{}
	for _, f := range formats {
		if !usableFormat(f) || f.Video == "none" || (!knownCodec(f.Video) && f.Height <= 0 && f.Ext != "mp4" && f.Ext != "webm" && f.Ext != "mkv" && f.Ext != "mov") {
			continue
		}
		selector, e := exactFormatSelector(f.ID)
		if e != nil {
			continue
		}
		if f.Height > 0 {
			selector += fmt.Sprintf("[height=%d]", f.Height)
		}
		if f.FPS > 0 {
			selector += fmt.Sprintf("[fps=%g]", f.FPS)
		}
		selector = sourceCodecPredicate(selector, f)
		c := VideoChoice{ID: fmt.Sprintf("v%d", len(choices)), Height: f.Height, FPS: f.FPS, Ext: f.Ext, Video: f.Video, Audio: f.Audio, Format: selector, FormatIDs: []string{f.ID}, HasAudio: knownCodec(f.Audio), EstSize: f.knownSize()}
		if f.Audio == "none" && bestAudio != nil && bestAudio.Video == "none" {
			audio, _ := exactFormatSelector(bestAudio.ID)
			audio = sourceCodecPredicate(audio, *bestAudio)
			c.Format += "+" + audio
			c.FormatIDs = append(c.FormatIDs, bestAudio.ID)
			c.HasAudio = true
			c.Audio = bestAudio.Audio
			if c.EstSize > 0 && bestAudio.knownSize() > 0 {
				c.EstSize += bestAudio.knownSize()
			} else {
				c.EstSize = 0
			}
		}
		bits := []string{}
		if f.Height > 0 {
			bits = append(bits, fmt.Sprintf("%dp", f.Height))
		}
		if f.FPS > 0 {
			bits = append(bits, fmt.Sprintf("%g fps", f.FPS))
		}
		for _, s := range []string{f.Ext, f.Video, "acodec=" + c.Audio, "id=" + f.ID} {
			if s != "" {
				bits = append(bits, s)
			}
		}
		c.Label = strings.Join(bits, " · ")
		choices = append(choices, c)
	}
	if bestAudio != nil {
		selector, _ := exactFormatSelector(bestAudio.ID)
		selector = sourceCodecPredicate(selector, *bestAudio)
		choices = append(choices, VideoChoice{ID: "mp3", Label: "Audio only, MP3", AudioOnly: true, HasAudio: true, Audio: bestAudio.Audio, Format: selector, FormatIDs: []string{bestAudio.ID}, EstSize: bestAudio.knownSize()})
	}
	if len(choices) == 0 {
		return nil, errors.New("No confirmed playable source formats are available.")
	}
	return choices, nil
}
func verifySelectedFormats(info VideoInfo, ids []string) error {
	if reason := unsupportedVideoMetadata(info); reason != "" {
		return errors.New(reason)
	}
	available := map[string]bool{}
	for _, f := range sourceVideoFormats(info) {
		if usableFormat(f) {
			available[f.ID] = true
		}
	}
	if len(ids) == 0 {
		return errors.New("Inspect this URL again before choosing a format.")
	}
	for _, id := range ids {
		if !available[id] {
			return errors.New("The selected source format is unavailable. Inspect this URL again.")
		}
	}
	return nil
}
