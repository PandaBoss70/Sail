package main

import (
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
)

// auxViewClosers lets Sail close an auxiliary window it opened itself. A window registers its own closer when it
// is created, keyed by the kind and the id in its address, and the code that opened it closes it again by the
// same pair. Windows are the only place a closer exists; elsewhere the map stays empty.
var auxViewClosers sync.Map

// auxViewHandles holds the native window of each auxiliary view. Closing through the window itself works even
// when the page inside it is too busy to run the code that would close it.
var auxViewHandles sync.Map

func auxViewKey(kind, id string) string { return kind + "\x00" + id }

// registerAuxViewCloser records how to close one auxiliary window. It returns the function that forgets it again,
// so a window that closes by itself leaves nothing behind.
// rememberAuxViewHandle records the native window of an auxiliary view, so it can be closed from the outside.
func rememberAuxViewHandle(kind, id string, hwnd uintptr) func() {
	if kind == "" || id == "" || hwnd == 0 {
		return func() {}
	}
	key := auxViewKey(kind, id)
	auxViewHandles.Store(key, hwnd)
	return func() { auxViewHandles.Delete(key) }
}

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

// closeAuxViewsOfKind closes every open window of that kind and reports how many it closed. The player uses it so
// the pre-player card goes away the moment playback starts, whatever the page is doing.
func closeAuxViewsOfKind(kind string) int {
	if kind == "" {
		return 0
	}
	n, seen := 0, 0
	prefix := kind + "\x00"
	auxViewClosers.Range(func(k, v any) bool {
		key, ok := k.(string)
		if !ok || !strings.HasPrefix(key, prefix) {
			return true
		}
		seen++
		closed := false
		if f, ok := auxViewClosers.LoadAndDelete(key); ok {
			if close, ok := f.(func()); ok && close != nil {
				close()
				closed = true
			}
		}
		if h, ok := auxViewHandles.LoadAndDelete(key); ok {
			if hwnd, ok := h.(uintptr); ok && hwnd != 0 {
				postCloseWindow(hwnd)
				closed = true
			}
		}
		if closed {
			n++
		}
		return true
	})
	sailLogC("WINDOW", "closing every %s window: %d of %d registered closers ran", kind, n, seen)
	return n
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

// watchCardShown is closed when the pre-player card window has actually been shown on screen. The player is launched
// only after that: launching first meant the player asked for the video's bytes half a second before the card
// existed, and the card then opened onto a playback that was already running.
var watchCardShown atomic.Value // chan struct{}

func resetWatchCardShown() chan struct{} {
	ch := make(chan struct{})
	watchCardShown.Store(ch)
	return ch
}

func currentWatchCardShown() chan struct{} {
	if v, ok := watchCardShown.Load().(chan struct{}); ok {
		return v
	}
	return nil
}

func signalWatchCardShown() {
	ch := currentWatchCardShown()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	default:
		close(ch)
	}
}
