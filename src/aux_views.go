package main

import (
	"net/url"
	"strings"
	"sync"
)

// auxViewClosers lets Sail close an auxiliary window it opened itself. A window registers its own closer when it
// is created, keyed by the kind and the id in its address, and the code that opened it closes it again by the
// same pair. Windows are the only place a closer exists; elsewhere the map stays empty.
var auxViewClosers sync.Map

func auxViewKey(kind, id string) string { return kind + "\x00" + id }

// registerAuxViewCloser records how to close one auxiliary window. It returns the function that forgets it again,
// so a window that closes by itself leaves nothing behind.
func registerAuxViewCloser(kind, id string, close func()) func() {
	if kind == "" || id == "" || close == nil {
		return func() {}
	}
	key := auxViewKey(kind, id)
	auxViewClosers.Store(key, close)
	return func() { auxViewClosers.Delete(key) }
}

// closeAuxView closes the window of that kind and id if it is open. It reports whether there was one.
func closeAuxView(kind, id string) bool {
	if kind == "" || id == "" {
		return false
	}
	key := auxViewKey(kind, id)
	if f, ok := auxViewClosers.LoadAndDelete(key); ok {
		if close, ok := f.(func()); ok && close != nil {
			close()
		}
		return true
	}
	return false
}

// watchWindowID is the identity of the pre-player status window: the torrent, the file being played and the name
// it shows. The page and the Go side build it the same way, so one can close the other.
func watchWindowID(hash string, file int, name string) string {
	if hash == "" {
		return ""
	}
	return hash + "|" + itoa(file) + "|" + sanitizeWatchName(name)
}

// sanitizeWatchName keeps the id parseable: the separator is a single pipe.
func sanitizeWatchName(name string) string {
	out := make([]rune, 0, len(name))
	for _, r := range name {
		if r == '|' || r == '\n' || r == '\r' {
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}

// auxAddressParts reads the kind and the id out of an auxiliary window's address: the page opens it with the
// pair in the fragment (#watch=<id>), and the Go side closes it by the same pair. The id is percent-decoded,
// because a torrent name can carry any character and the fragment has to stay a legal address.
func auxAddressParts(address string) (kind, id string) {
	i := strings.IndexByte(address, '#')
	if i < 0 {
		return "", ""
	}
	frag := address[i+1:]
	j := strings.IndexByte(frag, '=')
	if j <= 0 {
		return "", ""
	}
	kind = frag[:j]
	raw := frag[j+1:]
	if un, err := url.PathUnescape(raw); err == nil {
		raw = un
	}
	return kind, raw
}
