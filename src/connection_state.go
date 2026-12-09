package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// The connection link (address, port and private token) is kept between runs so the browser extension stays paired
// after Sail restarts. If the saved port is busy a new port is chosen and the link changes.
type savedConnection struct {
	Token string
	Port  int
}

var connectionTokenPattern = regexp.MustCompile(`^[a-f0-9]{48}$`)

func connectionFile(dir string) string { return filepath.Join(dir, "connection.json") }

func loadSavedConnection(dir string) savedConnection {
	var c savedConnection
	found, _ := readStateFileJSON(connectionFile(dir), "PORT", "the saved browser connection", &c)
	if !found {
		return savedConnection{}
	}
	if !connectionTokenPattern.MatchString(c.Token) || c.Port < 1024 || c.Port > 65535 {
		// The file parsed but holds no usable link. It is moved aside so the next save starts from a clean file, and
		// Sail opens on a fresh port and token instead of failing to start.
		quarantineStateFile(connectionFile(dir), "PORT", "the saved browser connection", errors.New("the saved port or private link is not usable"))
		return savedConnection{}
	}
	return c
}

func saveConnection(dir string, c savedConnection) {
	if e := writeStateFileJSON(connectionFile(dir), c, ""); e != nil {
		sailLogC("PORT", "the browser connection could not be saved: %v", e)
	}
}

// Sail looks for a free port in this small block when its saved port is busy (or on the first run). The browser extension
// looks in the same block when its saved link stops answering, so a port change does not need a new link. The block has no
// IANA assignment (47806 and 47808 to 47812, which BACnet uses, are left outside) and lies below the operating system's own
// dynamic ports.
const (
	portRangeFirst = 47720
	portRangeLast  = 47739
)

// connectionInfo says how the port was chosen, so the app can tell the user when the extension may need a new link.
type connectionInfo struct {
	Port       int
	SavedPort  int
	Moved      bool // a saved port existed but could not be used
	OutOfRange bool // the port lies outside the block the extension searches
}

// portNotice is what the Browser connection tab shows after a start that changed the port; nil when nothing needs saying.
func (c connectionInfo) portNotice() map[string]interface{} {
	switch {
	case c.OutOfRange && (c.Moved || c.SavedPort == 0):
		return map[string]interface{}{"kind": "outside", "port": c.Port, "old": c.SavedPort}
	case c.Moved:
		return map[string]interface{}{"kind": "moved", "port": c.Port, "old": c.SavedPort}
	}
	return nil
}

// linkFingerprint lets the extension recognise Sail on a port without sending the private token to whatever answers there.
func linkFingerprint(token string) string {
	h := sha256.Sum256([]byte("sail-link-v1:" + token))
	return hex.EncodeToString(h[:16])
}

// listenWithSavedConnection returns the listener and the token to use. It reuses the saved token and port when it can. If
// the saved port is busy it takes the first free port of the block, and only then any free port.
func listenWithSavedConnection(dir string, newToken func() string) (net.Listener, string, connectionInfo, error) {
	saved := loadSavedConnection(dir)
	token := saved.Token
	if token == "" {
		token = newToken()
	}
	var ln net.Listener
	var e error
	if saved.Port != 0 {
		ln, e = net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(saved.Port))
		if e != nil {
			ln = nil
		}
	}
	if ln == nil {
		for p := portRangeFirst; p <= portRangeLast && ln == nil; p++ {
			if l, e := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p)); e == nil {
				ln = l
			}
		}
	}
	if ln == nil {
		ln, e = net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return nil, "", connectionInfo{}, e
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port
	info := connectionInfo{Port: port, SavedPort: saved.Port, Moved: saved.Port != 0 && port != saved.Port, OutOfRange: port < portRangeFirst || port > portRangeLast}
	if port != saved.Port || token != saved.Token {
		saveConnection(dir, savedConnection{Token: token, Port: port})
	}
	return ln, token, info, nil
}

// extensionActivity records what the browser extension did, so the Browser connection tab can show where a connection breaks.
type extensionActivity struct {
	mu        sync.Mutex
	lastSeen  time.Time
	lastRoute string
	staleSeen time.Time
	staleTry  int
}

var extActivity extensionActivity

// connPortNotice is set once at start, before the server runs.
var connPortNotice map[string]interface{}

func (x *extensionActivity) seen(route string) {
	x.mu.Lock()
	x.lastSeen, x.lastRoute = time.Now(), route
	x.mu.Unlock()
}
func (x *extensionActivity) stale() {
	x.mu.Lock()
	x.staleSeen = time.Now()
	x.staleTry++
	x.mu.Unlock()
}
func (x *extensionActivity) view() map[string]interface{} {
	x.mu.Lock()
	defer x.mu.Unlock()
	v := map[string]interface{}{"lastRoute": x.lastRoute, "staleCount": x.staleTry}
	if connPortNotice != nil {
		v["portNotice"] = connPortNotice
	}
	if !x.lastSeen.IsZero() {
		v["lastSeen"] = x.lastSeen.UnixMilli()
	}
	if !x.staleSeen.IsZero() {
		v["staleSeen"] = x.staleSeen.UnixMilli()
	}
	return v
}
