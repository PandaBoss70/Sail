//go:build windows

package main

// Windows replacement uses the existing write-through MoveFileEx path. Native
// power-loss behavior remains unvalidated; no directory-fsync claim is made.
func syncDynamicDirectory(path string) error { return nil }
