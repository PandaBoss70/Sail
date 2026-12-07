//go:build !windows

package main

// watchPlayerPlayback has nothing to watch outside Windows: the player and its command pipe are Windows-only.
func watchPlayerPlayback(pipe, hash string, stop <-chan struct{}) {}
