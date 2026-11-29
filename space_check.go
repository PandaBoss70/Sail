package main

import (
	"errors"
	"strings"
)

// checkDownloadSpace stops a download early, with a clear message, when the destination drive cannot hold the rest of
// the file. A drive that does not report its free space passes.
func checkDownloadSpace(dir string, needed int64) error {
	if needed <= 0 {
		return nil
	}
	if e := ensureDynamicSpace(dir, uint64(needed)); e != nil && strings.HasPrefix(e.Error(), "Not enough free space") {
		return errors.New("Not enough free space on the destination drive. Free some space, then resume the download.")
	}
	return nil
}
