//go:build !windows

package main

import "time"

// startPlayerIdleWatch is Windows-only: elsewhere the skin's own clock is the only one that decides the hide.
func startPlayerIdleWatch(done <-chan struct{}, idle time.Duration) {}
