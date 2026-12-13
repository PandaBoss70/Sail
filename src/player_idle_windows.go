//go:build windows

package main

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

// The skin hides its controls 2.5 s after the mouse stops, but on his machine they stayed. This is the second,
// independent way of deciding it: Sail watches the real cursor itself and tells the player over mpv's own command
// pipe, so the hide does not depend on anything the player reports about the mouse.

func init() { playerCommandFn = playerCommand }

func startPlayerIdleWatch(done <-chan struct{}, idle time.Duration) {
	go func() {
		user := syscall.NewLazyDLL("user32.dll")
		var last struct{ X, Y int32 }
		got := false
		hidden := false
		lastMove := time.Now()
		for {
			select {
			case <-done:
				return
			default:
			}
			var pt struct{ X, Y int32 }
			if r, _, _ := user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt))); r != 0 {
				if !got || absInt32(pt.X-last.X) >= 3 || absInt32(pt.Y-last.Y) >= 3 {
					last, got, lastMove, hidden = pt, true, time.Now(), false
					playerCommand(`script-message`, `sail-osc-show`)
				} else if !hidden && time.Since(lastMove) >= idle {
					hidden = true
					playerCommand(`script-message`, `sail-osc-hide`)
					sailLogC("PLAYER", "controls hidden after %.1f s without the cursor moving", time.Since(lastMove).Seconds())
				}
			}
			time.Sleep(250 * time.Millisecond)
		}
	}()
}

// playerCommand writes one command to the player's command pipe. Best effort: a player that is not listening simply
// ignores it.
func playerCommand(args ...string) {
	f, err := os.OpenFile(currentPlayerPipeName(), os.O_WRONLY, 0)
	if err != nil {
		return
	}
	defer f.Close()
	line := `{"command":[`
	for i, a := range args {
		if i > 0 {
			line += ","
		}
		line += `"` + a + `"`
	}
	line += "]}" + "\n"
	_, _ = f.WriteString(line)
}

func absInt32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}
