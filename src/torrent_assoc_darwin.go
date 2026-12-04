//go:build darwin

package main

import "sync"

// On macOS the host app sets who opens magnet links and .torrent files (NSWorkspace) and reports who does. The engine
// asks for a change with the host op "assoc" and shows the host's last report, or the requested value while the
// change is pending.

type macAssoc struct {
	mu              sync.Mutex
	magnet, torrent string // last report: "sail", "other", "none" ("" before the first one)
	pending         *bool  // requested by Set and not yet answered by a report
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
	if m.pending != nil {
		if *m.pending {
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
	return m.pending != nil
}

func (m *macAssoc) Set(exe string, on bool) error {
	m.mu.Lock()
	m.pending = &on
	m.mu.Unlock()
	return hostEmit(hostOut, hostMessage{Op: "assoc", On: &on})
}
