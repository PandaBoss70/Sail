package main

import (
	"encoding/json"
	"net"
	"os"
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
	b, e := os.ReadFile(connectionFile(dir))
	if e != nil || json.Unmarshal(b, &c) != nil || !connectionTokenPattern.MatchString(c.Token) || c.Port < 1024 || c.Port > 65535 {
		return savedConnection{}
	}
	return c
}

func saveConnection(dir string, c savedConnection) {
	b, e := json.Marshal(c)
	if e != nil {
		return
	}
	tmp := connectionFile(dir) + ".tmp"
	if os.WriteFile(tmp, b, 0600) == nil {
		if os.Rename(tmp, connectionFile(dir)) != nil {
			os.Remove(tmp)
		}
	}
}

// listenWithSavedConnection returns the listener and the token to use. It reuses the saved token and port when it can.
func listenWithSavedConnection(dir string, newToken func() string) (net.Listener, string, error) {
	saved := loadSavedConnection(dir)
	token := saved.Token
	if token == "" {
		token = newToken()
	}
	var ln net.Listener
	var e error
	if saved.Port != 0 {
		ln, e = net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(saved.Port))
	}
	if ln == nil {
		ln, e = net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return nil, "", e
		}
	}
	if port := ln.Addr().(*net.TCPAddr).Port; port != saved.Port || token != saved.Token {
		saveConnection(dir, savedConnection{Token: token, Port: port})
	}
	return ln, token, nil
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
	if !x.lastSeen.IsZero() {
		v["lastSeen"] = x.lastSeen.UnixMilli()
	}
	if !x.staleSeen.IsZero() {
		v["staleSeen"] = x.staleSeen.UnixMilli()
	}
	return v
}
