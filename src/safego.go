package main

import "runtime/debug"

// safeGo runs fn in its own goroutine and writes down a panic instead of letting it end the process. A panic in a
// goroutine that nobody recovers takes the whole program down with no message: no dialog, no log line, the window just
// disappears. Every long-running job Sail starts on its own goes through here.
func safeGo(what string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				sailLogC("APP", "%s stopped by a panic: %v\n%s", what, r, debug.Stack())
			}
		}()
		fn()
	}()
}
