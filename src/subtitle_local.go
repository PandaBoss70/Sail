package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var localSubExt = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".vtt": true, ".sub": true}
var hashRe = regexp.MustCompile(`^[A-Fa-f0-9]{40,64}$`)

// saveLocalSubtitle stores a subtitle file the user picked, so the player can load it from disk.
func (a *App) saveLocalSubtitle(hash, name, b64 string) (string, error) {
	if !hashRe.MatchString(hash) {
		return "", errors.New("Unknown torrent")
	}
	ext := strings.ToLower(filepath.Ext(filepath.Base(name)))
	if !localSubExt[ext] {
		return "", errors.New("Choose a subtitle file (.srt, .ass, .ssa, .vtt or .sub).")
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(data) == 0 || len(data) > 5<<20 {
		return "", errors.New("That subtitle file could not be read, or it is larger than 5 MB.")
	}
	dir := filepath.Join(a.subtitleDir(), "local-"+strings.ToLower(hash))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "chosen"+ext)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	return p, nil
}
