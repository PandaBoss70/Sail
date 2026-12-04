package main

import (
	"bytes"
	"crypto/sha1"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

// The torrent library writes each file as name.part and renames it to name when the file is complete, with a rename
// that never replaces (renamex_np RENAME_EXCL on macOS). What is already in the folder still matters: the library
// takes a file that is already at a torrent file's name as finished without checking it, and when one of its checks
// fails it renames that file to name.part and writes into it. On macOS (torrentNoReplace) Sail therefore looks at the
// folder before a torrent starts there or moves there:
//   - a symlink or anything that is not a regular file at a name or at name.part, a symlinked folder (or a file where
//     a folder is needed) on the way, or a regular file of another size at a name: refused (errTorrentNameTaken);
//   - a regular name.part: the torrent's own unfinished data, used as it is;
//   - a regular file of exactly the right size at a name (seeding files already on disk, a copy moved by hand): every
//     piece that touches it is checked first, reading the files without following links and without changing them.
//     Only when all of them match does the torrent start; otherwise nothing is changed (errTorrentFilesDiffer).
// Windows keeps its behaviour.

const (
	errTorrentNameTaken   = "That folder already has a file with the same name as a file in this torrent. Sail does not replace files, so choose another folder."
	errTorrentFilesDiffer = "Files already in that folder have the names of files in this torrent, but their contents are different. Sail did not change them. Choose another folder."
	errTorrentChecking    = "Sail is checking the files that are already in the folder. Try again when the check is done."
	errTorrentChanged     = "The torrent changed while its files were being checked, so nothing was moved. Try again."
)

// torrentPlacement looks at the folder for the files of t that are not skipped. It returns the files whose final name
// already holds a regular file of the right size (to be checked), or errTorrentNameTaken. e.mu is held.
func torrentPlacement(t *torrent.Torrent, dir string, skip map[int]bool) (map[int]bool, error) {
	existing := map[int]bool{}
	for i, f := range t.Files() {
		if skip[i] {
			continue
		}
		p, err := safeTorrentPath(dir, f.Path())
		if err != nil {
			return nil, err
		}
		if !torrentFoldersSafe(dir, p) {
			return nil, errors.New(errTorrentNameTaken)
		}
		final, ferr := os.Lstat(p)
		part, perr := os.Lstat(p + ".part")
		if (ferr != nil && !errors.Is(ferr, fs.ErrNotExist)) || (perr != nil && !errors.Is(perr, fs.ErrNotExist)) {
			return nil, errors.New(errTorrentNameTaken)
		}
		if perr == nil && (!part.Mode().IsRegular() || ferr == nil) {
			return nil, errors.New(errTorrentNameTaken) // not a plain part, or both names at once
		}
		if ferr == nil {
			if !final.Mode().IsRegular() || final.Size() != f.Length() {
				return nil, errors.New(errTorrentNameTaken)
			}
			existing[i] = true
		}
	}
	return existing, nil
}

// torrentFoldersSafe reports whether every folder between dir and p that exists is a real folder (not a symlink).
func torrentFoldersSafe(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	cur := dir
	for _, c := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, c)
		st, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if err != nil || st.Mode()&fs.ModeSymlink != 0 || !st.IsDir() {
			return false
		}
	}
	return true
}

// verifyTorrentFiles hashes every piece that touches a file in existing. where(i) lists the places file i may be read
// from, in order; the first regular file of the right size (opened without following a link) is used. A piece that
// also covers a file that cannot be read in full (not downloaded yet) cannot be checked and is left to the download.
// progress is called after each piece. The files are only read.
func verifyTorrentFiles(t *torrent.Torrent, existing map[int]bool, where func(i int) []string, progress func(done, total int)) error {
	info := t.Info()
	files := t.Files()
	open := map[int]*os.File{}
	defer func() {
		for _, f := range open {
			f.Close()
		}
	}()
	reader := func(i int) *os.File {
		if f, ok := open[i]; ok {
			return f
		}
		var got *os.File
		for _, p := range where(i) {
			f, err := openReadNoFollow(p)
			if err != nil {
				continue
			}
			if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && st.Size() >= files[i].Length() {
				got = f
				break
			}
			f.Close()
		}
		open[i] = got
		return got
	}
	want := map[int]bool{}
	for i := range existing {
		for k := files[i].BeginPieceIndex(); k < files[i].EndPieceIndex(); k++ {
			want[k] = true
		}
	}
	done := 0
	for k := 0; k < info.NumPieces(); k++ {
		if !want[k] {
			continue
		}
		pc := info.Piece(k)
		hv := pc.V1Hash()
		h := hv.Value
		if !hv.Ok {
			return errors.New(errTorrentNameTaken) // no SHA-1 piece hashes (BitTorrent v2 only): cannot be checked
		}
		start, end := pc.Offset(), pc.Offset()+pc.Length()
		buf := make([]byte, 0, pc.Length())
		readable := true
		for i, f := range files {
			fs, fe := f.Offset(), f.Offset()+f.Length()
			if fe <= start || fs >= end || f.Length() == 0 {
				continue
			}
			lo, hi := max(start, fs), min(end, fe)
			if strings.ContainsRune(f.FileInfo().Attr, 'p') {
				buf = append(buf, make([]byte, hi-lo)...) // padding file: zeros
				continue
			}
			r := reader(i)
			if r == nil {
				readable = false
				break
			}
			part := make([]byte, hi-lo)
			if _, err := r.ReadAt(part, lo-fs); err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			buf = append(buf, part...)
		}
		if readable {
			sum := sha1.Sum(buf)
			if !bytes.Equal(sum[:], h[:]) {
				return errors.New(errTorrentFilesDiffer)
			}
		}
		done++
		if progress != nil {
			progress(done, len(want))
		}
	}
	return nil
}

// placeVerify and relocateVerify are verifyTorrentFiles; a test replaces them to hold a check open.
var placeVerify, relocateVerify = verifyTorrentFiles, verifyTorrentFiles

// NamesFree checks, on macOS, that the torrent's files that are not skipped can be saved in dir: nothing unsafe is in
// the way (files of the right size that are already there are checked when the torrent starts). Elsewhere it does
// nothing.
func (e *torrentEngine) NamesFree(hash, dir string, skip map[int]bool) error {
	if !torrentNoReplace {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return errors.New("torrent not ready")
	}
	_, err := torrentPlacement(t, dir, skip)
	return err
}

// StartPlaced starts the torrent in dir and then runs after. Elsewhere than macOS this is Start followed by after, as
// before. On macOS an unsafe folder is refused; when files of the right size are already at the torrent's names, the
// torrent shows as "checking" while those files are checked, and only when they match does it start (and after run);
// when they do not, it stays in the list as an error, is never started, and nothing on disk is changed.
func (e *torrentEngine) StartPlaced(hash string, skip map[int]bool, dir string, after func()) error {
	if !torrentNoReplace {
		if err := e.Start(hash, skip, dir); err != nil {
			return err
		}
		after()
		return nil
	}
	e.mu.Lock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		e.mu.Unlock()
		return errors.New("torrent not ready")
	}
	if err := e.blockedLocked(hash); err != nil {
		e.mu.Unlock()
		return err
	}
	existing, err := torrentPlacement(t, dir, skip)
	if err != nil || len(existing) == 0 {
		e.mu.Unlock()
		if err != nil {
			return err
		}
		if err := e.Start(hash, skip, dir); err != nil {
			return err
		}
		after()
		return nil
	}
	if e.verifying == nil {
		e.verifying = map[string]bool{}
	}
	if e.checkDone == nil {
		e.checkDone = map[string]int{}
	}
	e.verifying[hash] = true
	e.checkDone[hash] = 0
	// Nothing is downloaded or written while the files are checked, and the torrent is not saved in the list yet.
	if e.pending == nil {
		e.pending = map[string]bool{}
	}
	e.pending[hash] = true
	for _, f := range t.Files() {
		f.SetPriority(torrent.PiecePriorityNone)
	}
	// Nothing is served either: the files at its names (here or in the default folder) are not proven to be its own.
	// It also keeps no peer connections, so it tells no peer which pieces it has.
	holdTorrentData(t)
	t.SetMaxEstablishedConns(0)
	if e.dirs == nil {
		e.dirs = map[string]string{}
	}
	shownDir, hadDir := e.dirs[hash]
	e.dirs[hash] = dir // shown in the list while checking; the torrent's storage is not moved yet
	e.mu.Unlock()
	go func() {
		where := func(i int) []string {
			p, _ := safeTorrentPath(dir, t.Files()[i].Path())
			return []string{p, p + ".part"}
		}
		verr := placeVerify(t, existing, where, func(done, total int) {
			e.mu.Lock()
			if e.verifying[hash] && e.find(hash) == t {
				e.checkDone[hash] = done * t.NumPieces() / max(total, 1)
			}
			e.mu.Unlock()
		})
		e.mu.Lock()
		// Removed during the check (and maybe added again, with its own state): leave everything as it is now.
		still := e.verifying[hash] && e.find(hash) == t
		if still {
			delete(e.verifying, hash)
			delete(e.checkDone, hash)
			if hadDir {
				e.dirs[hash] = shownDir
			} else {
				delete(e.dirs, hash)
			}
		}
		if still && verr != nil {
			if e.failed == nil {
				e.failed = map[string]string{}
			}
			e.failed[hash] = verr.Error()
			e.dirs[hash] = dir
		}
		if still && verr == nil {
			// The files that were already there are the user's own: they are used, but never marked as downloaded.
			if e.found == nil {
				e.found = map[string]map[string]bool{}
			}
			e.found[hash] = map[string]bool{}
			for i := range existing {
				if p, err := safeTorrentPath(dir, t.Files()[i].Path()); err == nil {
					e.found[hash][p] = true
				}
			}
		}
		e.mu.Unlock()
		if !still || verr != nil {
			return
		}
		if err := e.Start(hash, skip, dir); err != nil {
			sailLogC("TORRENT", "could not start %s after checking: %v", hash, err)
			return
		}
		after()
	}()
	return nil
}

// holdTorrentData stops a torrent that was not added (macOS) from downloading or uploading any data.
func holdTorrentData(t *torrent.Torrent) {
	t.DisallowDataDownload()
	t.DisallowDataUpload()
}

// releaseTorrentDataLocked lets a torrent that was held (holdTorrentData) transfer again when it is added: download,
// peer connections, and upload unless the user switched uploading off for it. e.mu is held.
func (e *torrentEngine) releaseTorrentDataLocked(hash string, t *torrent.Torrent) {
	n := e.set.MaxConns
	if n <= 0 {
		n = 50
	}
	t.SetMaxEstablishedConns(n)
	t.AllowDataDownload()
	if e.noUpload[hash] {
		t.DisallowDataUpload()
	} else {
		t.AllowDataUpload()
	}
}

// blockedLocked is the reason nothing but Remove may be done with a torrent: it is being checked, or its folder holds
// different files. e.mu is held.
func (e *torrentEngine) blockedLocked(hash string) error {
	if e.verifying[hash] || e.relocating[hash] {
		return errors.New(errTorrentChecking)
	}
	if _, ok := e.failed[hash]; ok {
		return errors.New(errTorrentFilesDiffer)
	}
	return nil
}

// Blocked is blockedLocked for the API.
func (e *torrentEngine) Blocked(hash string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.blockedLocked(hash)
}

// HasTorrentFile reports whether the torrent in the .torrent data is already in the list.
func (e *torrentEngine) HasTorrentFile(data []byte) bool {
	mi, err := metainfo.Load(bytesReader(data))
	if err != nil {
		return false
	}
	h := mi.HashInfoBytes().HexString()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client != nil && e.find(h) != nil
}

// markStep (macOS) marks the files of every torrent in the list as downloaded: a file's name.part as soon as it
// exists, and its final name whenever it exists, whatever the torrent's state. A final name that carries the mark is
// not looked at again; the others are tried at every sample (every 5 s).
func (e *torrentEngine) markStep() {
	type job struct{ hash, final string }
	var jobs []job
	e.mu.Lock()
	if e.client != nil {
		for _, t := range e.client.Torrents() {
			h := t.InfoHash().HexString()
			if t.Info() == nil || e.pending[h] {
				continue
			}
			skip := map[int]bool{}
			if e.paused[h] {
				for _, i := range e.skipSaved[h] {
					skip[i] = true
				}
			} else if e.queued[h] {
				for _, i := range e.qSkip[h] {
					skip[i] = true
				}
			}
			dir := e.dirOf(h)
			for i, f := range t.Files() {
				if skip[i] || (!e.paused[h] && !e.queued[h] && f.Priority() == torrent.PiecePriorityNone) {
					continue
				}
				p, err := safeTorrentPath(dir, f.Path())
				if err != nil || e.marked[h][p] || e.found[h][p] {
					continue
				}
				jobs = append(jobs, job{h, p})
			}
		}
	}
	e.mu.Unlock()
	for _, j := range jobs {
		if markDownloadedPath(j.final) {
			e.mu.Lock()
			if e.find(j.hash) != nil {
				if e.marked == nil {
					e.marked = map[string]map[string]bool{}
				}
				if e.marked[j.hash] == nil {
					e.marked[j.hash] = map[string]bool{}
				}
				e.marked[j.hash][j.final] = true
			}
			e.mu.Unlock()
		} else {
			markDownloadedPath(j.final + ".part")
		}
	}
}
