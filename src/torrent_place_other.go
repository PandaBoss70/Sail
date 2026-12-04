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

// markTorrentDownloaded does nothing here (macOS only).
func markTorrentDownloaded(paths []string) bool { return true }
