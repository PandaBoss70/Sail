package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	maxSoundFileBytes = 5 << 20
	maxSoundSeconds   = 30
)

var errSoundFile = errors.New("Choose a local .wav file")
var errSoundFormat = errors.New("The sound file must be a plain PCM .wav file of at most 5 MB and 30 seconds")

// checkSoundPath: string and path rules only (absolute, cleaned, .wav, not UNC or device, parents resolve to themselves, not a
// network drive). It reads nothing from the file. Caller must not hold a.mu: the checks touch the disk and can block.
func checkSoundPath(p string) error {
	if len(p) > 1024 || strings.ContainsRune(p, 0) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return errSoundFile
	}
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ToLower(filepath.Ext(p)) != ".wav" {
		return errSoundFile
	}
	if real, e := filepath.EvalSymlinks(p); e != nil || !strings.EqualFold(filepath.Clean(real), p) {
		return errSoundFile
	}
	if soundPathIsRemote(p) {
		return errSoundFile
	}
	return nil
}

// parseWAV accepts only plain PCM: RIFF/WAVE, a fmt chunk (format 1, 1 or 2 channels, 8000 to 48000 Hz, 8 or 16 bits, consistent
// block align and byte rate), a data chunk that fits in the file, and at most maxSoundSeconds of audio. Other chunks are skipped.
func parseWAV(b []byte) error {
	if len(b) < 44 || len(b) > maxSoundFileBytes || !bytes.Equal(b[:4], []byte("RIFF")) || !bytes.Equal(b[8:12], []byte("WAVE")) {
		return errSoundFormat
	}
	if int64(binary.LittleEndian.Uint32(b[4:8]))+8 > int64(len(b)) {
		return errSoundFormat
	}
	var rate, align, bytesPerSec uint32
	haveFmt, haveData := false, false
	for off := 12; off+8 <= len(b); {
		id := string(b[off : off+4])
		size := int64(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		body := int64(off + 8)
		if body+size > int64(len(b)) {
			return errSoundFormat
		}
		switch id {
		case "fmt ":
			if size < 16 || haveFmt {
				return errSoundFormat
			}
			f := b[body : body+16]
			format, ch, bits := binary.LittleEndian.Uint16(f[0:]), binary.LittleEndian.Uint16(f[2:]), binary.LittleEndian.Uint16(f[14:])
			rate, bytesPerSec, align = binary.LittleEndian.Uint32(f[4:]), binary.LittleEndian.Uint32(f[8:]), uint32(binary.LittleEndian.Uint16(f[12:]))
			if format != 1 || ch < 1 || ch > 2 || rate < 8000 || rate > 48000 || (bits != 8 && bits != 16) {
				return errSoundFormat
			}
			if align != uint32(ch)*uint32(bits)/8 || bytesPerSec != rate*align {
				return errSoundFormat
			}
			haveFmt = true
		case "data":
			if !haveFmt || haveData || size == 0 {
				return errSoundFormat
			}
			if size%int64(align) != 0 || size > int64(maxSoundSeconds)*int64(bytesPerSec) {
				return errSoundFormat
			}
			haveData = true
		}
		off = int(body + size + size%2)
	}
	if !haveFmt || !haveData {
		return errSoundFormat
	}
	return nil
}

var soundCopyName = regexp.MustCompile(`^(completion|failure|queuestart|queueend)-[0-9a-f]{16}\.wav$`)

// Sound events: "done" is the original completed-download sound (SoundFile/SoundCopy); the others keep their own choice in
// EventSounds. Each event has its own private copy prefix, so saving or clearing one event never touches another's copy.
var soundEventPrefix = map[string]string{"done": "completion", "failure": "failure", "queuestart": "queuestart", "queueend": "queueend"}

// soundCopyPath: the private copy for a recorded copy name, or "" when the name is not one this app wrote.
func soundCopyPath(dir, name string) string {
	if !soundCopyName.MatchString(name) {
		return ""
	}
	return filepath.Join(dir, "sounds", name)
}

// stageSoundFile reads the chosen file once (bounded), validates the bytes, and writes them to a new, uniquely named, immutable
// private file. Nothing existing is touched, so a failure afterwards leaves the old choice intact. Caller must not hold a.mu.
func stageSoundFile(src, dir string) (string, error) {
	return stageSoundFileFor(src, dir, "completion")
}

func stageSoundFileFor(src, dir, prefix string) (string, error) {
	if e := checkSoundPath(src); e != nil {
		return "", e
	}
	f, e := os.Open(src)
	if e != nil {
		return "", errSoundFile
	}
	defer f.Close()
	if fi, e := f.Stat(); e != nil || !fi.Mode().IsRegular() || fi.Size() > maxSoundFileBytes {
		return "", errSoundFile
	}
	data, e := io.ReadAll(io.LimitReader(f, maxSoundFileBytes+1))
	if e != nil {
		return "", errSoundFile
	}
	if e := parseWAV(data); e != nil {
		return "", e
	}
	if e := os.MkdirAll(filepath.Join(dir, "sounds"), 0o700); e != nil {
		return "", e
	}
	name := prefix + "-" + randomID(8) + ".wav"
	if soundCopyPath(dir, name) == "" {
		return "", errors.New("Could not name the sound copy")
	}
	if e := os.WriteFile(soundCopyPath(dir, name), data, 0o600); e != nil {
		os.Remove(soundCopyPath(dir, name))
		return "", e
	}
	return name, nil
}

// pruneSoundCopies removes every completed-sound copy except keep (and leftover .new/.bak files). Best effort: a copy that is
// still playing may refuse deletion on Windows and is retried at the next save or clear.
func pruneSoundCopies(dir, keep string) { pruneSoundCopiesFor(dir, "completion", keep, true) }

// pruneSoundCopiesFor removes copies of one prefix only; other events' copies are never touched.
func pruneSoundCopiesFor(dir, prefix, keep string, leftovers bool) {
	ents, _ := os.ReadDir(filepath.Join(dir, "sounds"))
	for _, e := range ents {
		n := e.Name()
		if n == keep {
			continue
		}
		if (soundCopyName.MatchString(n) && strings.HasPrefix(n, prefix+"-")) || (leftovers && (strings.HasSuffix(n, ".new") || strings.HasSuffix(n, ".bak"))) {
			os.Remove(filepath.Join(dir, "sounds", n))
		}
	}
}

// importSoundFile stages without changing state (tests).
func importSoundFile(src, dir string) error {
	_, e := stageSoundFile(src, dir)
	return e
}

// Caller holds a.mu; no disk access here. SoundFile records the original path (display only); SoundCopy names the private copy.
func (a *App) setSoundFile(p, copyName string) error {
	oldP, oldC := a.state.SoundFile, a.state.SoundCopy
	a.state.SoundFile, a.state.SoundCopy = p, copyName
	if e := a.save(); e != nil {
		a.state.SoundFile, a.state.SoundCopy = oldP, oldC
		return e
	}
	return nil
}

// saveSoundChoice is the whole save/clear transaction for the completed-download sound.
func (a *App) saveSoundChoice(path string) error { return a.saveEventSound("done", path) }

// eventSound returns the recorded original path and private copy name for an event. Caller holds a.mu.
func (a *App) eventSound(event string) (file, copyName string) {
	if event == "done" {
		return a.state.SoundFile, a.state.SoundCopy
	}
	c := a.state.EventSounds[event]
	return c.File, c.Copy
}

// setEventSound: caller holds a.mu; no disk access. Rolls back on a save failure.
func (a *App) setEventSound(event, p, copyName string) error {
	if event == "done" {
		return a.setSoundFile(p, copyName)
	}
	old, had := a.state.EventSounds[event]
	if a.state.EventSounds == nil {
		a.state.EventSounds = map[string]SoundChoice{}
	}
	if p == "" {
		delete(a.state.EventSounds, event)
	} else {
		a.state.EventSounds[event] = SoundChoice{File: p, Copy: copyName}
	}
	if e := a.save(); e != nil {
		if had {
			a.state.EventSounds[event] = old
		} else {
			delete(a.state.EventSounds, event)
		}
		return e
	}
	return nil
}

// saveEventSound: soundMu serializes it, so two requests cannot interleave. The new copy is staged first, the state is
// committed second, and old copies of that event are removed last; if the commit fails the staged copy is removed and the
// previous choice and its file are untouched. Disk work happens outside a.mu. An unknown event is refused.
func (a *App) saveEventSound(event, path string) error {
	prefix, ok := soundEventPrefix[event]
	if !ok {
		return errors.New("Unknown sound event")
	}
	a.soundMu.Lock()
	defer a.soundMu.Unlock()
	name := ""
	if path != "" {
		var e error
		if name, e = stageSoundFileFor(path, a.dir, prefix); e != nil {
			return e
		}
	}
	a.mu.Lock()
	e := a.setEventSound(event, path, name)
	dir := a.dir
	a.mu.Unlock()
	if e != nil {
		if name != "" {
			os.Remove(soundCopyPath(dir, name))
		}
		return e
	}
	pruneSoundCopiesFor(dir, prefix, name, event == "done")
	return nil
}

// playEventSound: caller holds a.mu. Nothing here touches the disk; the goroutine falls back to the event's standard sound
// when the private copy is missing.
func (a *App) playEventSound(event string, kind int) {
	_, c := a.eventSound(event)
	if c == "" {
		go playSystemSound(kind)
		return
	}
	go playPrivateSoundOrDefaultKind(soundCopyPath(a.dir, c), kind)
}

// playCompletion: caller holds a.mu. Nothing here touches the disk; the goroutine falls back to the standard sound when the
// private copy is missing.
func (a *App) playCompletion() {
	if a.state.SoundCopy == "" {
		go playSystemSound(soundDone)
		return
	}
	go playPrivateSoundOrDefault(soundCopyPath(a.dir, a.state.SoundCopy))
}

func playPrivateSoundOrDefault(copyPath string) { playPrivateSoundOrDefaultKind(copyPath, soundDone) }

func playPrivateSoundOrDefaultKind(copyPath string, kind int) {
	if copyPath != "" {
		if fi, e := os.Lstat(copyPath); e == nil && fi.Mode().IsRegular() {
			playWavFile(copyPath)
			return
		}
	}
	playSystemSound(kind)
}
