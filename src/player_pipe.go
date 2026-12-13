package main

import (
	"strconv"
	"sync/atomic"
	"time"
)

// playerPipeName is the command pipe the current player listens on. It is only used on Windows, but it is declared
// here so the command line that mentions it compiles everywhere.
//
// The name is NOT fixed: a fixed name is a single slot for the whole machine, so one player left open (or one that
// was killed while its pipe handle was still alive) makes the next launch fail to bind and exit at once, which looks
// exactly like "the player does not open". Every launch takes a fresh name instead.
var playerPipeName atomic.Value

func init() { playerPipeName.Store(`\\.\pipe\sail-player`) }

// playerCommandFn writes one command to the running player's own command pipe. Only Windows has that pipe, so
// the Windows build points this at the pipe writer and every other build leaves it doing nothing.
var playerCommandFn = func(args ...string) {}

// newPlayerPipeName gives this launch its own command pipe and returns it.
func newPlayerPipeName() string {
	name := `\\.\pipe\sail-player-` + strconv.FormatInt(time.Now().UnixNano(), 36)
	playerPipeName.Store(name)
	return name
}

// currentPlayerPipeName is the pipe the running player listens on.
func currentPlayerPipeName() string {
	if v, ok := playerPipeName.Load().(string); ok {
		return v
	}
	return `\\.\pipe\sail-player`
}
