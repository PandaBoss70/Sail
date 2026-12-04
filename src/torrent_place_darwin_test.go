//go:build darwin

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"golang.org/x/sys/unix"
)

func hasQuarantine(p string) bool {
	_, err := unix.Lgetxattr(p, quarantineAttr, nil)
	return err == nil
}

// On macOS a torrent never takes a name that is already used: not when it is added (the library would take the other
// file as finished without checking it), not when Set location or Keep moves it, and never through a symlink. A
// torrent saved into a free folder finishes normally and its files carry the downloaded-from-the-internet mark.
func TestTorrentFinishDoesNotOverwriteExisting(t *testing.T) {
	e, hash, idx, data, _, peer := streamSwarmPeer(t)
	a := testApp(t)
	a.torrents = e
	var files []torrentFileInfo
	for _, ti := range e.list(true) {
		if ti.Hash == hash {
			files = ti.Files
		}
	}
	if len(files) != 2 {
		t.Fatalf("files %+v", files)
	}
	for i := range files {
		files[i].Priority = "normal" // as the Add window sends them
	}
	post := func(body map[string]interface{}) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", bytes.NewReader(b)))
		return w
	}
	addPeer := func() {
		e.mu.Lock()
		if lt := e.find(hash); lt != nil {
			lt.AddPeers([]torrent.PeerInfo{peer})
		}
		e.mu.Unlock()
	}

	// 1. A folder that already has the torrent's file name, with a file of the same size: refused by add-check and by
	// add-confirm; the user's file is not touched, and no .part appears next to it.
	taken := t.TempDir()
	os.MkdirAll(filepath.Join(taken, "pack"), 0o755)
	mine := bytes.Repeat([]byte("mine"), len(data)/4)
	userFile := filepath.Join(taken, "pack", "movie.mkv")
	os.WriteFile(userFile, mine, 0o644)
	for _, action := range []string{"add-check", "add-confirm"} {
		w := post(map[string]interface{}{"Action": action, "Hash": hash, "Files": files, "Dir": taken, "Name": "pack"})
		if w.Code != 400 || !strings.Contains(w.Body.String(), errTorrentNameTaken) {
			t.Fatalf("%s into a folder with a taken name: %d %q", action, w.Code, w.Body.String())
		}
	}
	addPeer()
	time.Sleep(1500 * time.Millisecond)
	if b, _ := os.ReadFile(userFile); !bytes.Equal(b, mine) {
		t.Fatal("the user's file changed")
	}
	if _, err := os.Lstat(userFile + ".part"); err == nil {
		t.Fatal("a .part appeared next to the user's file")
	}
	if e.dirOf(hash) == taken {
		t.Fatal("the torrent moved to the refused folder")
	}

	// 2. Other ways a name can be taken: a symlink at the name (to a file in the same folder or elsewhere), a .part,
	// or a symlinked folder on the way. All refused; nothing is written through the link.
	victim := filepath.Join(t.TempDir(), "victim.txt")
	os.WriteFile(victim, []byte("victim"), 0o644)
	for name, setup := range map[string]func(dir string){
		"symlink outside": func(dir string) { os.Symlink(victim, filepath.Join(dir, "pack", "movie.mkv")) },
		"symlink inside": func(dir string) {
			os.WriteFile(filepath.Join(dir, "inside.txt"), []byte("inside"), 0o644)
			os.Symlink(filepath.Join(dir, "inside.txt"), filepath.Join(dir, "pack", "movie.mkv"))
		},
		"dangling symlink": func(dir string) { os.Symlink(filepath.Join(dir, "nothing"), filepath.Join(dir, "pack", "movie.mkv")) },
		"part file":        func(dir string) { os.WriteFile(filepath.Join(dir, "pack", "movie.mkv.part"), []byte("x"), 0o644) },
		"symlinked folder": func(dir string) {
			os.Remove(filepath.Join(dir, "pack"))
			os.Symlink(filepath.Dir(victim), filepath.Join(dir, "pack"))
		},
	} {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
		setup(dir)
		if err := e.NamesFree(hash, dir, nil); err == nil || err.Error() != errTorrentNameTaken {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// Skipped files do not count: only other.bin is wanted, so movie.mkv's name may be taken.
	skipMovie := map[int]bool{idx: true}
	if err := e.NamesFree(hash, taken, skipMovie); err != nil {
		t.Fatalf("skipped file counted: %v", err)
	}

	// 3. A free folder: the download finishes and every file is marked as downloaded.
	free := t.TempDir()
	if w := post(map[string]interface{}{"Action": "add-confirm", "Hash": hash, "Files": files, "Dir": free, "Name": "pack"}); w.Code != 200 {
		t.Fatalf("add-confirm into a free folder: %d %s", w.Code, w.Body.String())
	}
	got := filepath.Join(free, "pack", "movie.mkv")
	done := false
	for i := 0; i < 150 && !done; i++ {
		addPeer()
		l := e.List()
		b, _ := os.ReadFile(got)
		done = len(l) == 1 && l[0].Status == "seeding" && bytes.Equal(b, data) && hasQuarantine(got) &&
			hasQuarantine(filepath.Join(free, "pack", "other.bin"))
		if !done {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if !done {
		b, _ := os.ReadFile(got)
		t.Fatalf("download into a free folder: list %+v, same data %v, marked %v", e.List(), bytes.Equal(b, data), hasQuarantine(got))
	}

	// 4. Set location into a folder where the name is taken: refused before anything moves; the torrent and its
	// files stay where they were and the other file is not touched.
	other := t.TempDir()
	os.MkdirAll(filepath.Join(other, "pack"), 0o755)
	os.WriteFile(filepath.Join(other, "pack", "other.bin"), []byte("someone else's"), 0o644)
	if err := e.Relocate(hash, other, true); err == nil || err.Error() != errTorrentNameTaken {
		t.Fatalf("Set location onto a taken name: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(other, "pack", "other.bin")); string(b) != "someone else's" {
		t.Fatal("Set location replaced a file")
	}
	if b, _ := os.ReadFile(got); !bytes.Equal(b, data) || e.dirOf(hash) != free {
		t.Fatal("the torrent did not stay where it was")
	}
	if l := e.List(); len(l) != 1 {
		t.Fatalf("the torrent left the list: %+v", l)
	}

	// 5. Set location into a free folder still moves the files.
	moved := t.TempDir()
	if err := e.Relocate(hash, moved, true); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(moved, "pack", "movie.mkv")); err != nil || !bytes.Equal(b, data) {
		t.Fatalf("moved file: %v", err)
	}
	if _, err := os.Lstat(got); err == nil {
		t.Fatal("the old file is still there")
	}
	if !hasQuarantine(filepath.Join(moved, "pack", "movie.mkv")) {
		t.Fatal("the moved file lost its mark")
	}
}

// The move used by Set location never replaces a file or writes through a symlink at the new name, and keeps the
// old file when it cannot move it.
func TestTorrentMoveNoReplace(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "from.bin")
	os.WriteFile(from, []byte("payload"), 0o444)
	victim := filepath.Join(dir, "victim.txt")
	os.WriteFile(victim, []byte("victim"), 0o644)
	existing := filepath.Join(dir, "existing.bin")
	os.WriteFile(existing, []byte("existing"), 0o644)
	link := filepath.Join(dir, "link.bin")
	os.Symlink(victim, link)
	dangling := filepath.Join(dir, "dangling.bin")
	os.Symlink(filepath.Join(dir, "nowhere.bin"), dangling)
	for _, to := range []string{existing, link, dangling} {
		if err := torrentMoveNoReplace(from, to); !errors.Is(err, os.ErrExist) {
			t.Fatalf("%s: want exists, got %v", filepath.Base(to), err)
		}
	}
	if b, _ := os.ReadFile(victim); string(b) != "victim" {
		t.Fatal("wrote through the symlink")
	}
	if b, _ := os.ReadFile(existing); string(b) != "existing" {
		t.Fatal("replaced the existing file")
	}
	if _, err := os.Lstat(filepath.Join(dir, "nowhere.bin")); err == nil {
		t.Fatal("created the dangling link's target")
	}
	if b, _ := os.ReadFile(from); string(b) != "payload" {
		t.Fatal("the source was lost")
	}
	// A symlink as the source is not moved.
	if err := torrentMoveNoReplace(link, filepath.Join(dir, "new.bin")); err == nil {
		t.Fatal("moved a symlink")
	}
	to := filepath.Join(dir, "sub", "to.bin")
	os.MkdirAll(filepath.Dir(to), 0o755)
	if err := torrentMoveNoReplace(from, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(to); string(b) != "payload" || !hasQuarantine(to) {
		t.Fatal("moved file wrong or unmarked")
	}
	if st, _ := os.Stat(to); st.Mode().Perm() != 0o444 {
		t.Fatalf("mode changed: %v", st.Mode())
	}
	if _, err := os.Lstat(from); err == nil {
		t.Fatal("the source is still there")
	}
}
