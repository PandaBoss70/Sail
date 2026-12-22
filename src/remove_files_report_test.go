package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// partialFile writes part of one file of the torrent, the way an unfinished download leaves it on disk.
func partialFile(t *testing.T, base, rel string, n int) string {
	t.Helper()
	p := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Removing an unfinished torrent with the delete option must remove the partial files it already wrote.
func TestRemoveUnfinishedTorrentDeletesPartialFiles(t *testing.T) {
	save := t.TempDir()
	data := makeTestTorrent(t, t.TempDir())
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.dirs = map[string]string{h: save}
	f := partialFile(t, save, "Show/Season 1/a.bin", 9000)
	left := e.RemoveWithReport(h, true, false)
	if len(left) != 0 {
		t.Fatalf("the removal reported problems: %v", left)
	}
	if _, err := os.Stat(f); err == nil {
		t.Fatal("the partial file was left on disk")
	}
	if _, err := os.Stat(filepath.Join(save, "Show")); err == nil {
		t.Fatal("the folders the torrent made were left behind")
	}
}

// Without the delete option every file stays, which is what "remove from the list only" promises.
func TestRemoveWithoutDeleteKeepsPartialFiles(t *testing.T) {
	save := t.TempDir()
	data := makeTestTorrent(t, t.TempDir())
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.dirs = map[string]string{h: save}
	f := partialFile(t, save, "Show/Season 1/a.bin", 500)
	if left := e.RemoveWithReport(h, false, false); len(left) != 0 {
		t.Fatalf("a list-only removal reported file problems: %v", left)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal("a list-only removal deleted the data")
	}
}

// Two torrents in one folder: removing one with delete must not touch the other's files or the folder itself.
func TestRemoveWithDeleteLeavesTheSharedFolderAlone(t *testing.T) {
	save := t.TempDir()
	data := makeTestTorrent(t, t.TempDir())
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.dirs = map[string]string{h: save}
	mine := partialFile(t, save, "Show/Season 1/a.bin", 4000)
	theirs := partialFile(t, save, "Other/keep.bin", 4000)
	if left := e.RemoveWithReport(h, true, false); len(left) != 0 {
		t.Fatalf("the removal reported problems: %v", left)
	}
	if _, err := os.Stat(mine); err == nil {
		t.Fatal("the removed torrent's file was left behind")
	}
	if _, err := os.Stat(theirs); err != nil {
		t.Fatal("the removal deleted another torrent's file")
	}
	if _, err := os.Stat(save); err != nil {
		t.Fatal("the removal deleted the shared save folder")
	}
}

// A file that cannot be deleted has to be reported with its path and the reason, not dropped silently.
func TestRemoveReportsFilesItCannotDelete(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for the super user, so the delete cannot be made to fail")
	}
	save := t.TempDir()
	data := makeTestTorrent(t, t.TempDir())
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.dirs = map[string]string{h: save}
	f := partialFile(t, save, "Show/Season 1/a.bin", 400)
	// A folder that cannot be written to makes the delete fail the way a locked or read-only file does.
	locked := filepath.Dir(f)
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	left := e.RemoveWithReport(h, true, false)
	if len(left) == 0 {
		t.Fatal("a file that could not be deleted was not reported")
	}
	if !strings.Contains(left[0], "a.bin") || !strings.Contains(left[0], ":") {
		t.Fatalf("the report does not name the file and the reason: %q", left[0])
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal("the test did not leave the file in place to prove the report")
	}
}

// An unfinished file lives on disk as name.part. Removing the torrent with delete has to remove that too, which is
// the case that left all the data behind.
func TestRemoveDeletesUnfinishedPartFiles(t *testing.T) {
	save := t.TempDir()
	data := makeTestTorrent(t, t.TempDir())
	e := &torrentEngine{dir: t.TempDir(), local: true}
	defer e.Close()
	h, err := e.AddFile(data)
	if err != nil {
		t.Fatal(err)
	}
	e.dirs = map[string]string{h: save}
	part := partialFile(t, save, "Show/Season 1/a.bin.part", 7000)
	if left := e.RemoveWithReport(h, true, false); len(left) != 0 {
		t.Fatalf("the removal reported problems: %v", left)
	}
	if _, err := os.Stat(part); err == nil {
		t.Fatal("the unfinished .part file was left on disk")
	}
	if _, err := os.Stat(filepath.Join(save, "Show")); err == nil {
		t.Fatal("the folders the torrent made were left behind")
	}
}
