package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// errSailRunning is what a second start shows while a live Sail owns this machine's single-instance name.
var errSailRunning = errors.New("Sail is already running. Use its existing window, or close it before restarting.")

// instanceOwnerSettle is how long a start that found the single-instance name taken waits for the Sail that may be
// starting at that moment to write its record, before deciding the name was left behind.
const instanceOwnerSettle = 300 * time.Millisecond

// instanceOwnerPath is the record of the running Sail's process id, kept in the data folder.
func instanceOwnerPath(dir string) string { return filepath.Join(dir, "instance-owner.txt") }

// instanceOwnerPID returns the process id the record names, and false when there is no readable record.
func instanceOwnerPID(dir string) (int, bool) {
	if dir == "" {
		return 0, false
	}
	b, e := os.ReadFile(instanceOwnerPath(dir))
	if e != nil {
		return 0, false
	}
	pid, e := strconv.Atoi(strings.TrimSpace(string(b)))
	if e != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// instanceOwnerGone reports whether the record names a process that is no longer running. A record that cannot be
// read is not gone: the start is refused instead of guessing that nothing is running.
func instanceOwnerGone(dir string, alive func(int) bool) bool {
	pid, ok := instanceOwnerPID(dir)
	return ok && !alive(pid)
}

// takeInstanceOwner records pid as the running Sail in dir. held says the single-instance name already exists. A
// live Sail, or a name that cannot be attributed to a process, keeps the start out with errSailRunning; a name left
// behind by a process that is gone is taken over, so closing, crashing or killing Sail never blocks the next start.
// It returns the function that gives the record up.
func takeInstanceOwner(dir string, pid int, held bool, alive func(int) bool) (func(), error) {
	if held && !instanceOwnerGone(dir, alive) {
		time.Sleep(instanceOwnerSettle)
		if !instanceOwnerGone(dir, alive) {
			return nil, errSailRunning
		}
	}
	if dir == "" {
		return func() {}, nil
	}
	if e := os.MkdirAll(dir, 0o700); e != nil {
		return func() {}, nil
	}
	if e := os.WriteFile(instanceOwnerPath(dir), []byte(fmt.Sprintf("%d\n", pid)), 0o600); e != nil {
		return func() {}, nil
	}
	return func() { os.Remove(instanceOwnerPath(dir)) }, nil
}
