package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

// The torrent library writes each file as name.part and renames it to name when the file is complete, with a rename
// that never replaces (renamex_np RENAME_EXCL on macOS). A name that is already taken is still a problem: the library
// takes a file that is already at a torrent file's name as finished without checking it, so the torrent shows as
// complete while the folder holds the other file, and it would share that file with peers. On macOS Sail therefore
// refuses to start a torrent, or to move one with Set location or Keep, into a folder where one of its file names (or
// that name with .part) is already used, a symlink included; Windows keeps its behaviour (torrentNoReplace is false).

const errTorrentNameTaken = "That folder already has a file with the same name as a file in this torrent. Sail does not replace files, so choose another folder."

// torrentNamesFree reports errTorrentNameTaken when a file of t that is not skipped already has its name, or its
// .part name, in dir. e.mu is held.
func torrentNamesFree(t *torrent.Torrent, dir string, skip map[int]bool) error {
	for i, f := range t.Files() {
		if skip[i] {
			continue
		}
		p, err := safeTorrentPath(dir, f.Path())
		if err != nil {
			return err
		}
		if torrentPathTaken(dir, p) || torrentPathTaken(dir, p+".part") {
			return errors.New(errTorrentNameTaken)
		}
	}
	return nil
}

// torrentPathTaken reports whether p (inside dir) exists, or a folder on the way to it is a symlink or not a folder.
// Any error other than "does not exist" counts as taken, so an unreadable place is never written to.
func torrentPathTaken(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return true
	}
	cur := dir
	parts := strings.Split(rel, string(filepath.Separator))
	for i, c := range parts {
		cur = filepath.Join(cur, c)
		st, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return false
		}
		if err != nil || i == len(parts)-1 || st.Mode()&fs.ModeSymlink != 0 || !st.IsDir() {
			return true
		}
	}
	return true
}

// NamesFree checks, on macOS, that the torrent's files that are not skipped can be saved in dir without taking a
// name that is already used there. Elsewhere it does nothing.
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
	return torrentNamesFree(t, dir, skip)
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
