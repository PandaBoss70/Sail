//go:build !darwin

package main

import "os"

// torrentNoReplace is false here: torrents keep the behaviour they have always had on Windows.
const torrentNoReplace = false

// torrentMoveFile moves one file of a torrent for Set location: a rename, or a copy across volumes.
func torrentMoveFile(from, to string) {
	if os.Rename(from, to) != nil {
		if copyFile(from, to) == nil {
			os.Remove(from)
		}
	}
}

// markDownloadedPath does nothing here (macOS only).
func markDownloadedPath(p string) bool { return true }

// openReadNoFollow is only used on macOS; elsewhere it is a plain open.
func openReadNoFollow(p string) (*os.File, error) { return os.Open(p) }
