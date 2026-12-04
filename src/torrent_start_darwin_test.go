//go:build darwin

package main

import (
	"reflect"
	"testing"
	"unsafe"

	"github.com/anacrolix/torrent"
)

// netState reads what the torrent is allowed to do (the library has no getters for it).
func netState(t *torrent.Torrent) (conns int, downOff, upOff bool) {
	v := reflect.ValueOf(t).Elem()
	field := func(n string) reflect.Value {
		f := v.FieldByName(n)
		return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr()))
	}
	conns = int(field("maxEstablishedConns").Elem().Int())
	downOff = field("dataDownloadDisallowed").MethodByName("IsSet").Call(nil)[0].Bool()
	upOff = field("dataUploadDisallowed").Elem().Bool()
	return
}

// A torrent that is already in the list and paused stays held when Start runs for it again (the watch folder's
// "known" path, or adding it again without the paused option): no connections, no download, no upload, still paused.
func TestStartKeepsAPausedListedTorrentHeld(t *testing.T) {
	ps := newPlaceSwarm(t)
	e := ps.e
	e.mu.Lock()
	tt := e.find(ps.hash)
	delete(e.pending, ps.hash) // in the list, not pending
	if e.paused == nil {
		e.paused = map[string]bool{}
	}
	e.paused[ps.hash] = true
	e.applyPauseNetLocked(ps.hash, tt, true)
	e.mu.Unlock()

	if err := e.Start(ps.hash, nil, e.dir); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	conns, downOff, upOff := netState(tt)
	e.mu.Unlock()
	if conns != 0 || !downOff || !upOff {
		t.Fatalf("paused torrent released by Start: conns %d, download off %v, upload off %v", conns, downOff, upOff)
	}
	for _, ti := range e.list(true) {
		if ti.Hash == ps.hash && ti.Status != "paused" {
			t.Fatalf("status %q", ti.Status)
		}
	}
}

// The normal path: a pending (held) torrent is released by Start, and uploading stays off when the user switched it
// off for the torrent.
func TestStartReleasesAPendingTorrent(t *testing.T) {
	for _, noUp := range []bool{false, true} {
		ps := newPlaceSwarm(t)
		e := ps.e
		e.mu.Lock()
		if !e.pending[ps.hash] {
			e.mu.Unlock()
			t.Fatal("not pending after Inspect")
		}
		if noUp {
			if e.noUpload == nil {
				e.noUpload = map[string]bool{}
			}
			e.noUpload[ps.hash] = true
		}
		e.mu.Unlock()
		if err := e.Start(ps.hash, nil, e.dir); err != nil {
			t.Fatal(err)
		}
		e.mu.Lock()
		conns, downOff, upOff := netState(e.find(ps.hash))
		e.mu.Unlock()
		if conns == 0 || downOff || upOff != noUp {
			t.Fatalf("noUpload %v: conns %d, download off %v, upload off %v", noUp, conns, downOff, upOff)
		}
	}
}
