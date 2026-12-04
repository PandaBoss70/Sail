//go:build darwin

package main

// bringPlayerToFront asks the host app to bring the player (by process id) to the front.
func bringPlayerToFront(pid int) {
	if pid > 0 && macHost() {
		hostEmit(hostOut, hostMessage{Op: "front", PID: pid})
	}
}
