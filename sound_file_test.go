package main

import (
	"encoding/binary"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func makeWAV(ch, bits uint16, rate uint32, dataBytes int) []byte {
	align := uint32(ch) * uint32(bits) / 8
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00")
	f := make([]byte, 16)
	binary.LittleEndian.PutUint16(f[0:], 1)
	binary.LittleEndian.PutUint16(f[2:], ch)
	binary.LittleEndian.PutUint32(f[4:], rate)
	binary.LittleEndian.PutUint32(f[8:], rate*align)
	binary.LittleEndian.PutUint16(f[12:], uint16(align))
	binary.LittleEndian.PutUint16(f[14:], bits)
	b = append(b, f...)
	b = append(b, []byte("data\x00\x00\x00\x00")...)
	binary.LittleEndian.PutUint32(b[len(b)-4:], uint32(dataBytes))
	b = append(b, make([]byte, dataBytes)...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func TestParseWAV(t *testing.T) {
	if e := parseWAV(makeWAV(2, 16, 44100, 44100*4)); e != nil {
		t.Fatal("valid 1 s stereo rejected", e)
	}
	bad := map[string][]byte{
		"short":      []byte("RIFF"),
		"not riff":   append([]byte("MZ"), make([]byte, 100)...),
		"too long":   makeWAV(1, 16, 8000, 8000*2*30+2),
		"no data":    makeWAV(1, 16, 8000, 0),
		"bad rate":   makeWAV(1, 16, 1000, 100),
		"24 bit":     makeWAV(1, 24, 8000, 300),
		"3 channels": makeWAV(3, 16, 8000, 600),
	}
	for n, b := range bad {
		if parseWAV(b) == nil {
			t.Fatal("accepted", n)
		}
	}
	trunc := makeWAV(1, 16, 8000, 1000)
	if parseWAV(trunc[:len(trunc)-10]) == nil {
		t.Fatal("data chunk larger than file accepted")
	}
	odd := makeWAV(2, 16, 8000, 1002)
	if parseWAV(odd) == nil {
		t.Fatal("data size not a multiple of block align accepted")
	}
	notPCM := makeWAV(1, 16, 8000, 160)
	binary.LittleEndian.PutUint16(notPCM[20:], 3)
	if parseWAV(notPCM) == nil {
		t.Fatal("non-PCM accepted")
	}
}

func TestCheckSoundPathAndImport(t *testing.T) {
	d := t.TempDir()
	app := filepath.Join(d, "app")
	good := filepath.Join(d, "ok.wav")
	os.WriteFile(good, makeWAV(1, 16, 8000, 1600), 0o600)
	if e := importSoundFile(good, app); e != nil {
		t.Fatal("valid file rejected", e)
	}
	ents, _ := os.ReadDir(filepath.Join(app, "sounds"))
	if len(ents) != 1 {
		t.Fatal("private copy missing")
	}
	cp := filepath.Join(app, "sounds", ents[0].Name())
	b, _ := os.ReadFile(cp)
	if len(b) != len(makeWAV(1, 16, 8000, 1600)) {
		t.Fatal("private copy wrong")
	}
	if fi, _ := os.Stat(cp); fi.Mode().Perm() != 0o600 {
		t.Fatal("private copy permissions", fi.Mode())
	}
	os.WriteFile(good, []byte("changed after import"), 0o600)
	if b2, _ := os.ReadFile(cp); len(b2) != len(b) {
		t.Fatal("the private copy must not follow later edits of the original")
	}
	for n, p := range map[string]string{"rel": "ok.wav", "unc": `\\host\share\a.wav`, "unc2": "//host/share/a.wav", "dots": d + "/x/../ok.wav", "ext": filepath.Join(d, "ok.mp3"), "missing": filepath.Join(d, "none.wav"), "dir": d} {
		if importSoundFile(p, app) == nil {
			t.Fatal("accepted", n)
		}
	}
	notwav := filepath.Join(d, "fake.wav")
	os.WriteFile(notwav, append([]byte("MZ"), make([]byte, 100)...), 0o600)
	if importSoundFile(notwav, app) == nil {
		t.Fatal("non-wav accepted")
	}
	big := filepath.Join(d, "big.wav")
	os.WriteFile(big, append(makeWAV(1, 16, 8000, 100), make([]byte, maxSoundFileBytes)...), 0o600)
	if importSoundFile(big, app) == nil {
		t.Fatal("oversize accepted")
	}
	real := filepath.Join(d, "realdir")
	os.Mkdir(real, 0o700)
	os.WriteFile(filepath.Join(real, "in.wav"), makeWAV(1, 16, 8000, 1600), 0o600)
	if os.Symlink(real, filepath.Join(d, "linkdir")) == nil {
		if importSoundFile(filepath.Join(d, "linkdir", "in.wav"), app) == nil {
			t.Fatal("a symlinked parent directory was accepted")
		}
	}
	if os.Symlink(real+"/in.wav", filepath.Join(d, "link.wav")) == nil {
		if importSoundFile(filepath.Join(d, "link.wav"), app) == nil {
			t.Fatal("a symlinked file was accepted")
		}
	}
}

func soundPost(a *App, route, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, strings.NewReader(body))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", "http://"+a.host)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.handler(w, r)
	return w
}

func soundFiles(a *App) []string {
	ents, _ := os.ReadDir(filepath.Join(a.dir, "sounds"))
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestSoundFileRoutesSaveClearAndReject(t *testing.T) {
	a := testApp(t)
	d := t.TempDir()
	good := filepath.Join(d, "ok.wav")
	os.WriteFile(good, makeWAV(1, 16, 8000, 1600), 0o600)
	body := `{"SoundFile":"` + strings.ReplaceAll(good, `\`, `\\`) + `"}`
	if w := soundPost(a, "sound-file", body); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	a.mu.Lock()
	first, kept := a.state.SoundCopy, a.state.SoundFile
	a.mu.Unlock()
	if kept != good || soundCopyPath(a.dir, first) == "" || len(soundFiles(a)) != 1 {
		t.Fatal("not recorded", kept, first, soundFiles(a))
	}
	if w := soundPost(a, "sound-file", `{"SoundFile":"relative.wav"}`); w.Code != 400 {
		t.Fatal("invalid path must be refused", w.Code)
	}
	a.mu.Lock()
	same := a.state.SoundFile == good && a.state.SoundCopy == first
	a.mu.Unlock()
	if !same || len(soundFiles(a)) != 1 {
		t.Fatal("a refused save must keep the previous choice and file")
	}
	if w := soundPost(a, "sound-preview", `{}`); w.Code != 200 {
		t.Fatal("preview", w.Code)
	}
	// saving again versions the copy: a new name, and the old file is pruned
	if w := soundPost(a, "sound-file", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	a.mu.Lock()
	second := a.state.SoundCopy
	a.mu.Unlock()
	if second == first || len(soundFiles(a)) != 1 || soundFiles(a)[0] != second {
		t.Fatal("expected one versioned copy", first, second, soundFiles(a))
	}
	if w := soundPost(a, "sound-file", `{"SoundFile":""}`); w.Code != 200 {
		t.Fatal("clear", w.Code)
	}
	a.mu.Lock()
	cleared := a.state.SoundFile == "" && a.state.SoundCopy == ""
	a.mu.Unlock()
	if !cleared || len(soundFiles(a)) != 0 {
		t.Fatal("clear must remove the state and every copy", soundFiles(a))
	}
}

func TestSoundFileSaveFailureKeepsOldChoice(t *testing.T) {
	a := testApp(t)
	d := t.TempDir()
	one, two := filepath.Join(d, "one.wav"), filepath.Join(d, "two.wav")
	os.WriteFile(one, makeWAV(1, 16, 8000, 1600), 0o600)
	os.WriteFile(two, makeWAV(1, 16, 8000, 3200), 0o600)
	if e := a.saveSoundChoice(one); e != nil {
		t.Fatal(e)
	}
	a.mu.Lock()
	oldCopy := a.state.SoundCopy
	a.mu.Unlock()
	oldBytes, _ := os.ReadFile(soundCopyPath(a.dir, oldCopy))
	// make persistence fail: state.tmp is a directory
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0o700)
	if e := a.saveSoundChoice(two); e == nil {
		t.Fatal("expected the injected save failure")
	}
	a.mu.Lock()
	still := a.state.SoundFile == one && a.state.SoundCopy == oldCopy
	a.mu.Unlock()
	nowBytes, _ := os.ReadFile(soundCopyPath(a.dir, oldCopy))
	if !still || string(nowBytes) != string(oldBytes) || len(soundFiles(a)) != 1 {
		t.Fatal("a failed save must keep the old state and file and leave no staged copy", soundFiles(a))
	}
	if e := a.saveSoundChoice(""); e == nil {
		t.Fatal("expected the injected failure on clear")
	}
	if len(soundFiles(a)) != 1 {
		t.Fatal("a failed clear must not delete the active copy")
	}
}

func TestSoundFileConcurrentSaveAndClearStayConsistent(t *testing.T) {
	a := testApp(t)
	d := t.TempDir()
	wav := filepath.Join(d, "a.wav")
	os.WriteFile(wav, makeWAV(1, 16, 8000, 1600), 0o600)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%3 == 0 {
				a.saveSoundChoice("")
			} else {
				a.saveSoundChoice(wav)
			}
		}(i)
	}
	wg.Wait()
	a.mu.Lock()
	name, p := a.state.SoundCopy, a.state.SoundFile
	a.mu.Unlock()
	files := soundFiles(a)
	if name == "" {
		if p != "" || len(files) != 0 {
			t.Fatal("cleared state must have no files", p, files)
		}
		return
	}
	if p != wav || len(files) != 1 || files[0] != name {
		t.Fatal("state and files disagree after concurrent save and clear", name, p, files)
	}
}

// v81: per-event sound files. Each event keeps its own private copy; saving, clearing or failing one never touches another.
func TestEventSoundFilesAreIsolatedPerEvent(t *testing.T) {
	a := testApp(t)
	src := filepath.Join(t.TempDir(), "s.wav")
	os.WriteFile(src, makeWAV(1, 16, 8000, 1600), 0o600)
	for _, ev := range []string{"done", "failure", "queuestart", "queueend"} {
		if e := a.saveEventSound(ev, src); e != nil {
			t.Fatal(ev, e)
		}
	}
	copies := map[string]string{}
	for _, ev := range []string{"done", "failure", "queuestart", "queueend"} {
		_, c := a.eventSound(ev)
		if c == "" || !strings.HasPrefix(c, soundEventPrefix[ev]+"-") {
			t.Fatal("wrong copy for", ev, c)
		}
		copies[ev] = c
	}
	// replacing one event removes only its own old copy
	if e := a.saveEventSound("failure", src); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(soundCopyPath(a.dir, copies["failure"])); e == nil {
		t.Fatal("old failure copy not pruned")
	}
	for _, ev := range []string{"done", "queuestart", "queueend"} {
		if _, e := os.Stat(soundCopyPath(a.dir, copies[ev])); e != nil {
			t.Fatal(ev, "copy lost when another event changed")
		}
	}
	// clearing one event leaves the others
	if e := a.saveEventSound("queuestart", ""); e != nil {
		t.Fatal(e)
	}
	if f, c := a.eventSound("queuestart"); f != "" || c != "" {
		t.Fatal("not cleared")
	}
	for _, ev := range []string{"done", "queueend"} {
		if _, e := os.Stat(soundCopyPath(a.dir, copies[ev])); e != nil {
			t.Fatal(ev, "copy lost on clear")
		}
	}
	if a.saveEventSound("nope", src) == nil {
		t.Fatal("unknown event must be refused")
	}
	if a.saveEventSound("failure", "relative.wav") == nil {
		t.Fatal("bad path must be refused")
	}
}

func TestEventSoundSaveFailureKeepsOldChoiceAndRoute(t *testing.T) {
	a := testApp(t)
	d := t.TempDir()
	one, two := filepath.Join(d, "one.wav"), filepath.Join(d, "two.wav")
	os.WriteFile(one, makeWAV(1, 16, 8000, 1600), 0o600)
	os.WriteFile(two, makeWAV(1, 16, 8000, 3200), 0o600)
	if e := a.saveEventSound("queueend", one); e != nil {
		t.Fatal(e)
	}
	_, old := a.eventSound("queueend")
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0o700)
	if a.saveEventSound("queueend", two) == nil {
		t.Fatal("expected injected failure")
	}
	if f, c := a.eventSound("queueend"); f != one || c != old || len(soundFiles(a)) != 1 {
		t.Fatal("failed save must keep old choice", soundFiles(a))
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
	// route: unknown event refused, known event saved
	post := func(body string) int {
		r := httptest.NewRequest("POST", "http://"+a.host+"/abc/sound-file", strings.NewReader(body))
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w.Code
	}
	js := strings.ReplaceAll(filepath.ToSlash(two), `"`, "")
	if c := post(`{"Event":"bogus","SoundFile":"` + js + `"}`); c != 400 {
		t.Fatal("unknown event code", c)
	}
	if c := post(`{"Event":"failure","SoundFile":"` + js + `"}`); c != 200 {
		t.Fatal("failure route code", c)
	}
	if f, _ := a.eventSound("failure"); f != two {
		t.Fatal("route did not save", f)
	}
}
