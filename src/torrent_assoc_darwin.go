//go:build darwin

package main

import (
	"sync"
	"time"
)

// On macOS the host app sets who opens magnet links and .torrent files (NSWorkspace) and reports who does. The engine
// asks for a change with the host op "assoc" and shows the host's last report, or the requested value while the
// change is pending.

type macAssoc struct {
	mu              sync.Mutex
	magnet, torrent string // last report: "sail", "other", "none" ("" before the first one)
	pending         *bool  // requested by Set and not yet answered by a report
	pendingAt       time.Time
	now             func() time.Time // a test replaces it
}

// assocPendingFor is how long a requested change is shown before the last report is shown again. The host waits up to
// 60 s for each of its two steps (magnet links, then .torrent files) while macOS may ask the user, so this is longer.
const assocPendingFor = 130 * time.Second

func (m *macAssoc) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// pendingLocked is the requested value while it is still fresh, else nil. m.mu is held.
func (m *macAssoc) pendingLocked() *bool {
	if m.pending != nil && m.clock().Sub(m.pendingAt) >= assocPendingFor {
		m.pending = nil
	}
	return m.pending
}

var theMacAssoc = &macAssoc{}

func init() {
	// Running bare (not started by the host app) nothing can set the handlers, so there is no switch.
	platformAssoc = func() assocBackend {
		if !macHost() {
			return nil
		}
		return theMacAssoc
	}
	hostAssocReport = theMacAssoc.report
}

// report records the host's report; it ends any pending change.
func (m *macAssoc) report(magnet, torrent string) {
	m.mu.Lock()
	m.magnet, m.torrent, m.pending = magnet, torrent, nil
	m.mu.Unlock()
}

func (m *macAssoc) Get(exe string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.pendingLocked(); p != nil {
		if *p {
			return "on", nil
		}
		return "off", nil
	}
	switch {
	case m.magnet == "sail" && m.torrent == "sail":
		return "on", nil
	case m.magnet == "other" || m.torrent == "other":
		return "other", nil
	}
	return "off", nil
}

// Pending reports whether a change was asked for and the host has not reported since.
func (m *macAssoc) Pending() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pendingLocked() != nil
}

func (m *macAssoc) Set(exe string, on bool) error {
	m.mu.Lock()
	m.pending, m.pendingAt = &on, m.clock()
	m.mu.Unlock()
	if e := hostEmit(hostOut, hostMessage{Op: "assoc", On: &on}); e != nil {
		m.mu.Lock()
		m.pending = nil // the host did not get the request, so it will not answer
		m.mu.Unlock()
		return e
	}
	return nil
}
