//go:build !windows

package main

// No clipboard source exists on this platform: capture is unavailable.
var platformClipboardSource clipSourceFactory
