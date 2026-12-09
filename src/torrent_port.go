package main

import (
	"sync/atomic"

	"github.com/anacrolix/torrent"
)

// The listen port the torrent engine uses, and how Settings shows it.
//
// PortMode "auto" asks the system for a new port at every start, which is what Sail did before this option
// existed. "keep" asks the system once, saves that number and uses it at every start. "fixed" uses the number
// the user typed. In every mode Settings shows the port the engine really opened, so the router can be pointed
// at it, and a port that cannot be opened falls back to one from the system instead of stopping torrents.

// torrentPort is the live listen port for the UI, 0 when the engine is not running.
func (a *App) torrentPort() int {
	a.torrentMu.Lock()
	e := a.torrents
	a.torrentMu.Unlock()
	if e == nil {
		return 0
	}
	return e.listenPort()
}

// ensureTorrentPort fills in the port for the "keep" mode the first time, so the number Sail shows is the number
// it keeps using. Caller must not hold a.mu.
func (a *App) ensureTorrentPort() {
	a.mu.Lock()
	c := a.state.TorrentCfg
	if c.PortMode != "keep" || c.Port > 0 {
		a.mu.Unlock()
		return
	}
	p := freeTorrentPort()
	if p <= 0 {
		a.mu.Unlock()
		sailLogC("TORRENT", "could not find a free listen port to keep, the system will pick one at every start")
		return
	}
	c.Port = p
	a.state.TorrentCfg = c
	e := a.save()
	a.mu.Unlock()
	if e != nil {
		sailLogC("TORRENT", "kept listen port %d could not be saved: %v", p, e)
		return
	}
	sailLogC("TORRENT", "kept listen port %d picked once and saved", p)
}

// torrentConnectView is what the window shows about incoming connections. It is measured on this machine only:
// Sail reports a peer connection it really received, and nothing else.
type torrentConnectView struct {
	State string `json:"state"` // online, firewalled or offline
	Port  int    `json:"port"`
	Local bool   `json:"local"` // always true: Sail never claims more than it can see
}

// connectability reports whether other peers can reach this client, using only what the torrent client itself
// knows: whether it is listening on a port, and whether a peer has ever connected to it from outside.
//   - offline: no port is open (the engine is not running, or it failed to listen).
//   - online: a port is open and an incoming peer connection has arrived, so the port is reachable.
//   - firewalled: a port is open but no peer has connected in yet. This is not a diagnosis: a quiet swarm, no
//     active torrent or a port that just opened reads the same. A router that does not forward the port, or a
//     firewall, may also be the reason, which is why the window offers it as a possibility and not a verdict.
//
// The online state is sticky for the session, like other clients: once a peer reached us, the port worked.
// lastConnView is the most recent answer connectability worked out. A busy engine lock answers from it, so the
// window can be told what is known without waiting for an engine that is starting or restoring.
var lastConnView atomic.Pointer[torrentConnectView]

// rememberConnView keeps the last measurement for the next call that finds the engine busy.
func rememberConnView(state string, port int) {
	v := torrentConnectView{State: state, Port: port, Local: true}
	lastConnView.Store(&v)
}

func (e *torrentEngine) connectability() (state string, port int) {
	// The engine lock is held while the client is created and while a saved torrent is restored, and the window asks
	// for this on every state request. Waiting there holds up the whole page, so a busy lock answers at once from the
	// last measurement instead of blocking behind an engine that is still coming up.
	if !e.mu.TryLock() {
		if v := lastConnView.Load(); v != nil {
			return v.State, v.Port
		}
		return "offline", 0
	}
	c := e.client
	seen := e.incomingSeen
	e.mu.Unlock()
	if c == nil {
		rememberConnView("offline", 0)
		return "offline", 0
	}
	port = c.LocalPort()
	if port == 0 {
		rememberConnView("offline", 0)
		return "offline", 0
	}
	if seen && port != e.incomingPort {
		// The listener changed, so what was seen on the old port says nothing about this one.
		seen = false
		e.mu.Lock()
		e.incomingSeen, e.incomingPort = false, 0
		e.mu.Unlock()
	}
	if !seen {
		for _, t := range c.Torrents() {
			for _, pc := range t.PeerConns() {
				if pc.Discovery == torrent.PeerSourceIncoming {
					seen = true
					break
				}
			}
			if seen {
				break
			}
		}
		if seen {
			e.mu.Lock()
			e.incomingSeen, e.incomingPort = true, port
			e.mu.Unlock()
			sailLogC("TORRENT", "a peer connected in on port %d: the port is reachable from outside", port)
		}
	}
	if seen {
		rememberConnView("online", port)
		return "online", port
	}
	rememberConnView("firewalled", port)
	return "firewalled", port
}

// torrentConnect is the same measurement for the window, taken without holding the engine lock long.
func (a *App) torrentConnect() torrentConnectView {
	a.torrentMu.Lock()
	e := a.torrents
	a.torrentMu.Unlock()
	if e == nil {
		return torrentConnectView{State: "offline", Local: true}
	}
	st, port := e.connectability()
	return torrentConnectView{State: st, Port: port, Local: true}
}
