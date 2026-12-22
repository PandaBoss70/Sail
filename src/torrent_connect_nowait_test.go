package main

import (
	"testing"
	"time"
)

// The window asks for these on every state request. While the engine is starting or restoring, the lock is held, and
// waiting on it there leaves the whole page blank until the engine comes up. Both must answer at once instead.
func TestConnectabilityAndPortAnswerWhileTheEngineLockIsHeld(t *testing.T) {
	// The busy-lock answer comes from the last measurement any engine made, which an earlier test in the
	// same run may have filled in. Start from "nothing measured yet" and put it back afterwards.
	oldView, oldPort := lastConnView.Load(), lastListenPort.Load()
	lastConnView.Store(nil)
	lastListenPort.Store(0)
	defer func() { lastConnView.Store(oldView); lastListenPort.Store(oldPort) }()
	e := &torrentEngine{}
	e.mu.Lock()
	done := make(chan struct{})
	var st string
	var port int
	var listened int
	go func() {
		st, port = e.connectability()
		listened = e.listenPort()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		e.mu.Unlock()
		t.Fatal("the connection view waited on the engine lock instead of answering from the last known state")
	}
	e.mu.Unlock()
	if st != "offline" || port != 0 {
		t.Fatalf("busy engine: state %q port %d, want offline/0", st, port)
	}
	if listened != 0 {
		t.Fatalf("busy engine: listen port %d, want 0", listened)
	}
}

// The same through the call the state route makes.
func TestTorrentConnectViewAnswersWhileTheEngineLockIsHeld(t *testing.T) {
	oldView := lastConnView.Load()
	lastConnView.Store(nil)
	defer lastConnView.Store(oldView)
	e := &torrentEngine{}
	a := &App{torrents: e}
	e.mu.Lock()
	done := make(chan torrentConnectView, 1)
	go func() { done <- a.torrentConnect() }()
	select {
	case v := <-done:
		e.mu.Unlock()
		if v.State != "offline" || v.Port != 0 {
			t.Fatalf("busy engine view: %+v", v)
		}
	case <-time.After(250 * time.Millisecond):
		e.mu.Unlock()
		t.Fatal("torrentConnect waited on the engine lock")
	}
}
