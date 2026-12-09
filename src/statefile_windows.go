//go:build windows

package main

// replaceStateFile puts the freshly written temporary file in place of the real one. On Windows the rename is done with
// MOVEFILE_REPLACE_EXISTING|MOVEFILE_WRITE_THROUGH, which also flushes the directory entry, so the replacement is
// durable even if the machine loses power right after it.
func replaceStateFile(from, to string) error { return replaceLicenseFile(from, to) }

// syncStateFolder needs nothing on Windows: the replace above already went through the disk.
func syncStateFolder(dir string) {}
