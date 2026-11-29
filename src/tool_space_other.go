//go:build !windows

package main

// Managed downloads are exposed only on Windows x64. Non-Windows builds retain
// their bundled runtime and exercise the pure validation tests.
func ensureToolDiskSpace(path string, needed uint64) error { return nil }
