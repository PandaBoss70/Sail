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
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/sys/unix"
)

func hasQuarantine(p string) bool {
	_, err := unix.Lgetxattr(p, quarantineAttr, nil)
	return err == nil
}

// placeSwarm is an inspected torrent (pack/movie.mkv 600 KiB, pack/other.bin 100 KiB) with a local seeder and an App
// that serves its API.
type placeSwarm struct {
	t     *testing.T
	e     *torrentEngine
	a     *App
	hash  string
	idx   int
	data  []byte
	files []torrentFileInfo
	peer  torrent.PeerInfo
}

func newPlaceSwarm(t *testing.T) *placeSwarm {
	e, hash, idx, data, _, peer := streamSwarmPeer(t)
	a := testApp(t)
	a.torrents = e
	ps := &placeSwarm{t: t, e: e, a: a, hash: hash, idx: idx, data: data, peer: peer}
	for _, ti := range e.list(true) {
		if ti.Hash == hash {
			ps.files = ti.Files
		}
	}
	if len(ps.files) != 2 {
		t.Fatalf("files %+v", ps.files)
	}
	for i := range ps.files {
		ps.files[i].Priority = "normal" // as the Add window sends them
	}
	return ps
}

func (ps *placeSwarm) post(body map[string]interface{}) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	ps.a.torrentRoute(w, httptest.NewRequest("POST", "/api/torrents", bytes.NewReader(b)))
	return w
}

func (ps *placeSwarm) addPeer() {
	ps.e.mu.Lock()
	if lt := ps.e.find(ps.hash); lt != nil {
		lt.AddPeers([]torrent.PeerInfo{ps.peer})
	}
	ps.e.mu.Unlock()
}

func (ps *placeSwarm) confirm(dir string, extra map[string]interface{}) {
	ps.t.Helper()
	body := map[string]interface{}{"Action": "add-confirm", "Hash": ps.hash, "Files": ps.files, "Dir": dir, "Name": "pack"}
	for k, v := range extra {
		body[k] = v
	}
	if w := ps.post(body); w.Code != 200 {
		ps.t.Fatalf("add-confirm: %d %s", w.Code, w.Body.String())
	}
}

// status waits until the torrent shows want (and cond holds), feeding the peer and marking files meanwhile.
func (ps *placeSwarm) waitFor(want string, cond func() bool) torrentInfo {
	ps.t.Helper()
	var last []torrentInfo
	for i := 0; i < 200; i++ {
		ps.addPeer()
		ps.e.markStep()
		last = ps.e.list(true)
		for _, ti := range last {
			if ti.Hash == ps.hash && ti.Status == want && (cond == nil || cond()) {
				return ti
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	ps.t.Fatalf("never %s: %+v", want, last)
	return torrentInfo{}
}

func (ps *placeSwarm) other() []byte { return ps.data[:100<<10] }

// On macOS what is already in the folder is never replaced and never written through a link. A symlink or anything
// that is not a regular file at a name, a symlinked folder or a file of another size is refused; a regular name.part
// is resumed; a regular file of the right size is checked first and used only when it matches.
func TestTorrentFinishDoesNotOverwriteExisting(t *testing.T) {
	t.Run("unsafe entries are refused, a part file is not", func(t *testing.T) {
		ps := newPlaceSwarm(t)
		victim := filepath.Join(t.TempDir(), "victim.txt")
		os.WriteFile(victim, bytes.Repeat([]byte("v"), len(ps.data)), 0o644)
		movie := func(dir string) string { return filepath.Join(dir, "pack", "movie.mkv") }
		for name, c := range map[string]struct {
			setup func(dir string)
			ok    bool
		}{
			"symlink outside": {func(d string) { os.Symlink(victim, movie(d)) }, false},
			"symlink inside": {func(d string) {
				os.WriteFile(filepath.Join(d, "in"), ps.data, 0o644)
				os.Symlink(filepath.Join(d, "in"), movie(d))
			}, false},
			"dangling symlink": {func(d string) { os.Symlink(filepath.Join(d, "nothing"), movie(d)) }, false},
			"folder at name":   {func(d string) { os.Mkdir(movie(d), 0o755) }, false},
			"other size":       {func(d string) { os.WriteFile(movie(d), []byte("short"), 0o644) }, false},
			"symlinked folder": {func(d string) {
				os.Remove(filepath.Join(d, "pack"))
				os.Symlink(filepath.Dir(victim), filepath.Join(d, "pack"))
			}, false},
			"symlink part": {func(d string) { os.Symlink(victim, movie(d)+".part") }, false},
			"name and part": {func(d string) {
				os.WriteFile(movie(d), ps.data, 0o644)
				os.WriteFile(movie(d)+".part", []byte("x"), 0o644)
			}, false},
			"regular part":         {func(d string) { os.WriteFile(movie(d)+".part", []byte("x"), 0o644) }, true},
			"right size (checked)": {func(d string) { os.WriteFile(movie(d), ps.data, 0o644) }, true},
		} {
			dir := t.TempDir()
			os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
			c.setup(dir)
			err := ps.e.NamesFree(ps.hash, dir, nil)
			if c.ok != (err == nil) || (err != nil && err.Error() != errTorrentNameTaken) {
				t.Fatalf("%s: %v", name, err)
			}
			if !c.ok {
				w := ps.post(map[string]interface{}{"Action": "add-confirm", "Hash": ps.hash, "Files": ps.files, "Dir": dir, "Name": "pack"})
				if w.Code != 400 || !strings.Contains(w.Body.String(), errTorrentNameTaken) {
					t.Fatalf("%s: add-confirm %d %s", name, w.Code, w.Body.String())
				}
			}
		}
		if b, _ := os.ReadFile(victim); !bytes.Equal(b, bytes.Repeat([]byte("v"), len(ps.data))) {
			t.Fatal("the victim changed")
		}
		// Skipped files do not count.
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
		os.Symlink(victim, movie(dir))
		if err := ps.e.NamesFree(ps.hash, dir, map[int]bool{ps.idx: true}); err != nil {
			t.Fatalf("skipped file counted: %v", err)
		}
	})

	t.Run("same size, other content: checked, refused, untouched", func(t *testing.T) {
		ps := newPlaceSwarm(t)
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
		mine := bytes.Repeat([]byte("mine"), len(ps.data)/4)
		user := filepath.Join(dir, "pack", "movie.mkv")
		os.WriteFile(user, mine, 0o644)
		if w := ps.post(map[string]interface{}{"Action": "add-check", "Hash": ps.hash, "Files": ps.files, "Dir": dir, "Name": "pack"}); w.Code != 200 {
			t.Fatalf("add-check: %d %s", w.Code, w.Body.String())
		}
		ps.confirm(dir, nil)
		ti := ps.waitFor("error", nil)
		if ti.Error != errTorrentFilesDiffer {
			t.Fatalf("error %q", ti.Error)
		}
		for _, action := range []string{"start", "force-start", "recheck", "watch", "set-location"} {
			if w := ps.post(map[string]interface{}{"Action": action, "Hash": ps.hash, "Dir": t.TempDir()}); w.Code != 400 || !strings.Contains(w.Body.String(), errTorrentFilesDiffer) {
				t.Fatalf("%s allowed: %d %s", action, w.Code, w.Body.String())
			}
		}
		time.Sleep(time.Second)
		ps.addPeer()
		time.Sleep(time.Second)
		if b, _ := os.ReadFile(user); !bytes.Equal(b, mine) {
			t.Fatal("the user's file changed")
		}
		if _, err := os.Lstat(user + ".part"); err == nil {
			t.Fatal("a .part appeared")
		}
		if _, err := os.Lstat(filepath.Join(dir, "pack", "other.bin.part")); err == nil {
			t.Fatal("the torrent started downloading")
		}
		// Remove with files deletes nothing that was there before.
		if w := ps.post(map[string]interface{}{"Action": "remove", "Hash": ps.hash, "Delete": true}); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		if b, _ := os.ReadFile(user); !bytes.Equal(b, mine) || len(ps.e.list(true)) != 0 {
			t.Fatal("remove touched the user's file or left the torrent")
		}
	})

	t.Run("identical files on disk: checked and seeded", func(t *testing.T) {
		ps := newPlaceSwarm(t)
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
		os.WriteFile(filepath.Join(dir, "pack", "movie.mkv"), ps.data, 0o644)
		os.WriteFile(filepath.Join(dir, "pack", "other.bin"), ps.other(), 0o644)
		ps.confirm(dir, map[string]interface{}{"Cat": "Kept"})
		ti := ps.waitFor("seeding", nil)
		if ti.Category != "Kept" || ti.Dir != dir {
			t.Fatalf("settings after the check: %+v", ti)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "pack", "movie.mkv")); !bytes.Equal(b, ps.data) {
			t.Fatal("file changed")
		}
	})

	t.Run("a part file resumes", func(t *testing.T) {
		ps := newPlaceSwarm(t)
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
		os.WriteFile(filepath.Join(dir, "pack", "movie.mkv.part"), ps.data[:200<<10], 0o644)
		ps.confirm(dir, nil)
		got := filepath.Join(dir, "pack", "movie.mkv")
		ps.waitFor("seeding", func() bool {
			b, _ := os.ReadFile(got)
			return bytes.Equal(b, ps.data) && hasQuarantine(got) && hasQuarantine(filepath.Join(dir, "pack", "other.bin"))
		})
	})

	t.Run("marks while paused; Set location", func(t *testing.T) {
		ps := newPlaceSwarm(t)
		// A part file of a paused torrent is marked, and the mark stays when it gets its final name (same inode).
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
		part := filepath.Join(dir, "pack", "movie.mkv.part")
		os.WriteFile(part, ps.data[:100<<10], 0o644)
		ps.confirm(dir, map[string]interface{}{"Paused": true})
		ps.waitFor("paused", func() bool { return hasQuarantine(part) })
		os.Rename(part, filepath.Join(dir, "pack", "movie.mkv"))
		if !hasQuarantine(filepath.Join(dir, "pack", "movie.mkv")) {
			t.Fatal("the mark did not follow the rename")
		}
		os.Rename(filepath.Join(dir, "pack", "movie.mkv"), part)
		ps.post(map[string]interface{}{"Action": "start", "Hash": ps.hash})
		got := filepath.Join(dir, "pack", "movie.mkv")
		ps.waitFor("seeding", func() bool { b, _ := os.ReadFile(got); return bytes.Equal(b, ps.data) })
		// A finished file that lost its mark is marked again while the torrent is paused.
		os.Chmod(got, 0o644)
		unix.Removexattr(got, quarantineAttr)
		os.Chmod(got, 0o444)
		ps.e.mu.Lock()
		delete(ps.e.marked, ps.hash)
		ps.e.mu.Unlock()
		ps.post(map[string]interface{}{"Action": "stop", "Hash": ps.hash})
		ps.waitFor("paused", func() bool { return hasQuarantine(got) })
		ps.post(map[string]interface{}{"Action": "start", "Hash": ps.hash})
		ps.waitFor("seeding", nil)

		// Set location onto a same-size file with other content: refused before anything moves.
		other := t.TempDir()
		os.MkdirAll(filepath.Join(other, "pack"), 0o755)
		theirs := bytes.Repeat([]byte("t"), len(ps.data))
		os.WriteFile(filepath.Join(other, "pack", "movie.mkv"), theirs, 0o644)
		if err := ps.e.Relocate(ps.hash, other, true); err == nil || err.Error() != errTorrentFilesDiffer {
			t.Fatalf("Set location onto other content: %v", err)
		}
		// ... and onto a file of another size.
		small := t.TempDir()
		os.MkdirAll(filepath.Join(small, "pack"), 0o755)
		os.WriteFile(filepath.Join(small, "pack", "other.bin"), []byte("x"), 0o644)
		if err := ps.e.Relocate(ps.hash, small, true); err == nil || err.Error() != errTorrentNameTaken {
			t.Fatalf("Set location onto another size: %v", err)
		}
		if b, _ := os.ReadFile(filepath.Join(other, "pack", "movie.mkv")); !bytes.Equal(b, theirs) {
			t.Fatal("Set location replaced a file")
		}
		if b, _ := os.ReadFile(got); !bytes.Equal(b, ps.data) || ps.e.dirOf(ps.hash) != dir {
			t.Fatal("the torrent did not stay where it was")
		}
		// Onto a copy moved by hand: checked and used; the torrent's own copy stays behind.
		copyDir := t.TempDir()
		os.MkdirAll(filepath.Join(copyDir, "pack"), 0o755)
		os.WriteFile(filepath.Join(copyDir, "pack", "movie.mkv"), ps.data, 0o644)
		if err := ps.e.Relocate(ps.hash, copyDir, true); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(filepath.Join(copyDir, "pack", "other.bin")); !bytes.Equal(b, ps.other()) {
			t.Fatal("other.bin was not moved")
		}
		ps.waitFor("seeding", nil)
		// Into a free folder: everything moves and keeps its mark.
		moved := t.TempDir()
		if err := ps.e.Relocate(ps.hash, moved, true); err != nil {
			t.Fatal(err)
		}
		mm := filepath.Join(moved, "pack", "movie.mkv")
		if b, _ := os.ReadFile(mm); !bytes.Equal(b, ps.data) || !hasQuarantine(filepath.Join(moved, "pack", "other.bin")) {
			t.Fatal("moved file wrong or unmarked")
		}
	})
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

// holdVerify replaces *v with a check that waits until release is closed before running the real one; started gets
// one value per call.
func holdVerify(t *testing.T, v *func(*torrent.Torrent, map[int]bool, func(int) []string, func(int, int)) error) (started chan struct{}, release func()) {
	started = make(chan struct{}, 4)
	gate := make(chan struct{})
	old := *v
	*v = func(tt *torrent.Torrent, ex map[int]bool, where func(int) []string, p func(int, int)) error {
		started <- struct{}{}
		<-gate
		return old(tt, ex, where, p)
	}
	once := false
	release = func() {
		if !once {
			once = true
			close(gate)
		}
	}
	t.Cleanup(func() { release(); *v = old })
	return started, release
}

func waitStarted(t *testing.T, c chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(10 * time.Second):
		t.Fatal("the check did not start")
	}
}

// Set location checks a copy moved by hand without holding the engine lock: the list and the API go on, the torrent
// shows "checking" and allows only Remove, and a Remove during the check voids the move.
func TestRelocateCheckDoesNotBlockTheEngine(t *testing.T) {
	ps := newPlaceSwarm(t)
	dir := t.TempDir()
	ps.confirm(dir, nil)
	got := filepath.Join(dir, "pack", "movie.mkv")
	ps.waitFor("seeding", func() bool { b, _ := os.ReadFile(got); return bytes.Equal(b, ps.data) })
	copyTo := func() string {
		d := t.TempDir()
		os.MkdirAll(filepath.Join(d, "pack"), 0o755)
		os.WriteFile(filepath.Join(d, "pack", "movie.mkv"), ps.data, 0o644)
		return d
	}

	started, release := holdVerify(t, &relocateVerify)
	dest := copyTo()
	res := make(chan error, 1)
	go func() { res <- ps.e.Relocate(ps.hash, dest, true) }()
	waitStarted(t, started)
	quick := func(name string, f func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { f(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s blocked during the check", name)
		}
	}
	quick("list", func() {
		l := ps.e.List()
		if len(l) != 1 || l[0].Status != "checking" {
			t.Errorf("list during the check: %+v", l)
		}
	})
	quick("API list", func() {
		if w := ps.post(map[string]interface{}{"Action": "list"}); w.Code != 200 {
			t.Errorf("list: %d", w.Code)
		}
	})
	quick("API on the torrent", func() {
		if w := ps.post(map[string]interface{}{"Action": "stop", "Hash": ps.hash}); w.Code != 400 || !strings.Contains(w.Body.String(), errTorrentChecking) {
			t.Errorf("stop during the check: %d %s", w.Code, w.Body.String())
		}
	})
	release()
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	if ps.e.dirOf(ps.hash) != dest {
		t.Fatal("not relocated")
	}
	ps.waitFor("seeding", nil)

	// Remove during the check: the move is void and nothing moves.
	started, release = holdVerify(t, &relocateVerify)
	dest2 := copyTo()
	go func() { res <- ps.e.Relocate(ps.hash, dest2, true) }()
	waitStarted(t, started)
	if w := ps.post(map[string]interface{}{"Action": "remove", "Hash": ps.hash}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	release()
	if err := <-res; err == nil || err.Error() != errTorrentChanged {
		t.Fatalf("relocate after remove: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest2, "pack", "other.bin")); err == nil {
		t.Fatal("files moved after the torrent was removed")
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "pack", "other.bin")); !bytes.Equal(b, ps.other()) {
		t.Fatal("the torrent's files were touched")
	}
	if len(ps.e.List()) != 0 {
		t.Fatal("the removed torrent came back")
	}
}

// A check that ends after its torrent was removed and added again leaves the new torrent's state alone.
func TestPlaceCheckIgnoresAReAddedTorrent(t *testing.T) {
	ps := newPlaceSwarm(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
	os.WriteFile(filepath.Join(dir, "pack", "movie.mkv"), bytes.Repeat([]byte("m"), len(ps.data)), 0o644)
	mb, _, err := ps.e.Export(ps.hash)
	if err != nil {
		t.Fatal(err)
	}
	gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
	started, finished := make(chan int, 2), make(chan int, 2)
	calls := 0
	old := placeVerify
	placeVerify = func(tt *torrent.Torrent, ex map[int]bool, where func(int) []string, p func(int, int)) error {
		n := calls
		calls++
		started <- n
		<-gates[n]
		err := old(tt, ex, where, p)
		finished <- n
		return err
	}
	t.Cleanup(func() {
		placeVerify = old
		for _, g := range gates {
			select {
			case <-g:
			default:
				close(g)
			}
		}
	})
	ps.confirm(dir, nil)
	<-started
	ps.e.Remove(ps.hash)
	if _, err := ps.e.Inspect("", mb); err != nil {
		t.Fatal(err)
	}
	ps.confirm(dir, nil) // the new torrent's own check
	<-started
	ps.e.mu.Lock()
	ps.e.checkDone[ps.hash] = 7
	ps.e.mu.Unlock()
	close(gates[0]) // only the old check ends
	<-finished
	time.Sleep(300 * time.Millisecond)
	ps.e.mu.Lock()
	v, cd, d, f := ps.e.verifying[ps.hash], ps.e.checkDone[ps.hash], ps.e.dirs[ps.hash], ps.e.failed[ps.hash]
	ps.e.mu.Unlock()
	if !v || cd != 7 || d != dir || f != "" {
		t.Fatalf("the old check changed the new torrent: verifying %v checkDone %d dir %q failed %q", v, cd, d, f)
	}
	close(gates[1])
	if ti := ps.waitFor("error", nil); ti.Error != errTorrentFilesDiffer || ti.Dir != dir {
		t.Fatalf("new torrent state: %+v", ti)
	}
}

// leecher is a client with an empty folder that wants the whole torrent and asks only the engine for it.
func (ps *placeSwarm) leecher(mb []byte) *torrent.Torrent {
	ps.t.Helper()
	d := ps.t.TempDir()
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = d
	cfg.DefaultStorage = storage.NewFile(d)
	cfg.NoDHT, cfg.DisableTrackers, cfg.DisableIPv6 = true, true, true
	cfg.ListenPort = 0
	c, err := torrent.NewClient(cfg)
	if err != nil {
		ps.t.Fatal(err)
	}
	ps.t.Cleanup(func() { c.Close() })
	mi, err := metainfo.Load(bytes.NewReader(mb))
	if err != nil {
		ps.t.Fatal(err)
	}
	lt, err := c.AddTorrent(mi)
	if err != nil {
		ps.t.Fatal(err)
	}
	<-lt.GotInfo()
	lt.DownloadAll()
	return lt
}

// askEngine has the leecher ask the engine for pieces for a while; it fails when the engine sent any data.
func (ps *placeSwarm) askEngine(lt *torrent.Torrent, when string) {
	ps.t.Helper()
	for i := 0; i < 20; i++ {
		ps.e.mu.Lock()
		var addr torrent.PeerRemoteAddr
		if ps.e.client != nil && len(ps.e.client.ListenAddrs()) > 0 {
			addr = ps.e.client.ListenAddrs()[0]
		}
		et := ps.e.find(ps.hash)
		ps.e.mu.Unlock()
		if addr != nil {
			lt.AddPeers([]torrent.PeerInfo{{Addr: addr, Trusted: true}})
		}
		time.Sleep(200 * time.Millisecond)
		if et != nil {
			st := et.Stats()
			if n := st.BytesWrittenData.Int64(); n > 0 {
				ps.t.Fatalf("%s: the engine uploaded %d bytes", when, n)
			}
		}
		if n := lt.BytesCompleted(); n > 0 {
			ps.t.Fatalf("%s: a peer got %d bytes", when, n)
		}
	}
}

func (ps *placeSwarm) shown(when string) torrentInfo {
	ps.t.Helper()
	for _, ti := range ps.e.list(true) {
		if ti.Hash == ps.hash {
			if ti.Progress != 0 {
				ps.t.Fatalf("%s: progress %v", when, ti.Progress)
			}
			for _, f := range ti.Files {
				if f.Progress != 0 {
					ps.t.Fatalf("%s: file progress %+v", when, f)
				}
			}
			return ti
		}
	}
	ps.t.Fatalf("%s: not in the list", when)
	return torrentInfo{}
}

// A torrent looked at in the Add window, or whose folder holds a same-size file with other content, never uploads
// that file to peers and shows no progress: the file is the user's own, not the torrent's.
func TestHeldTorrentNeverUploads(t *testing.T) {
	ps := newPlaceSwarm(t)
	mb, _, err := ps.e.Export(ps.hash)
	if err != nil {
		t.Fatal(err)
	}
	ps.e.Remove(ps.hash)
	def := ps.e.dir
	os.MkdirAll(filepath.Join(def, "pack"), 0o755)
	mine := bytes.Repeat([]byte("mine"), len(ps.data)/4)
	user := filepath.Join(def, "pack", "movie.mkv")
	os.WriteFile(user, mine, 0o644)
	os.WriteFile(filepath.Join(def, "pack", "other.bin"), bytes.Repeat([]byte("o"), len(ps.other())), 0o644)
	if _, err := ps.e.Inspect("", mb); err != nil {
		t.Fatal(err)
	}
	lt := ps.leecher(mb)
	ps.shown("after Inspect")
	ps.askEngine(lt, "after Inspect")

	ps.confirm(def, nil)
	if ti := ps.waitFor("error", nil); ti.Error != errTorrentFilesDiffer {
		t.Fatalf("error %q", ti.Error)
	}
	ps.shown("after add-confirm")
	ps.askEngine(lt, "after add-confirm")
	ps.shown("later")
	if b, _ := os.ReadFile(user); !bytes.Equal(b, mine) {
		t.Fatal("the user's file changed")
	}
}

// Set location refuses a torrent whose files are being checked, whatever the move: the check and the refusal happen
// under one hold of the engine lock, also without a move and into a folder with nothing in it.
func TestRelocateRefusesAVerifyingTorrent(t *testing.T) {
	ps := newPlaceSwarm(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
	os.WriteFile(filepath.Join(dir, "pack", "movie.mkv"), ps.data, 0o644)
	started, release := holdVerify(t, &placeVerify)
	ps.confirm(dir, nil)
	waitStarted(t, started)
	for name, c := range map[string]struct {
		dir  string
		move bool
	}{
		"reannounce":   {"", false},
		"same folder":  {dir, true},
		"empty folder": {t.TempDir(), true},
		"no move":      {t.TempDir(), false},
	} {
		if err := ps.e.Relocate(ps.hash, c.dir, c.move); err == nil || err.Error() != errTorrentChecking {
			t.Fatalf("%s: %v", name, err)
		}
	}
	release()
	ps.waitFor("seeding", nil)
	if ps.e.dirOf(ps.hash) != dir {
		t.Fatal("the torrent moved")
	}
}

// Files that were already in the folder and matched are the user's own: they are used but never marked as downloaded.
// The files Sail downloads are marked, and the difference survives a restart.
func TestFoundFilesAreNotMarked(t *testing.T) {
	ps := newPlaceSwarm(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
	movie := filepath.Join(dir, "pack", "movie.mkv")
	other := filepath.Join(dir, "pack", "other.bin")
	os.WriteFile(movie, ps.data, 0o644)
	ps.confirm(dir, nil)
	ps.waitFor("seeding", func() bool {
		b, _ := os.ReadFile(other)
		return bytes.Equal(b, ps.other()) && hasQuarantine(other)
	})
	for i := 0; i < 3; i++ {
		ps.e.markStep()
	}
	if hasQuarantine(movie) {
		t.Fatal("the user's own file was marked as downloaded")
	}
	b, _ := os.ReadFile(ps.e.storePath())
	var saved []savedTorrent
	if err := json.Unmarshal(b, &saved); err != nil || len(saved) != 1 || len(saved[0].Found) != 1 || saved[0].Found[0] != movie {
		t.Fatalf("saved: %s", b)
	}
	// After a restart the file is still not marked.
	ps.e.Close()
	e2 := &torrentEngine{dir: t.TempDir(), stateDir: ps.e.stateDir, local: true}
	t.Cleanup(e2.Close)
	e2.Restore()
	for i := 0; i < 3; i++ {
		e2.markStep()
	}
	if hasQuarantine(movie) || !hasQuarantine(other) {
		t.Fatal("marks wrong after a restart")
	}
}
