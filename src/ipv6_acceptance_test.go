package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

func TestIPv6ActualDirectParallel(t *testing.T) {
	for _, connections := range []int{1, 4} {
		t.Run(string(rune('0'+connections)), func(t *testing.T) {
			ln, e := net.Listen("tcp6", "[::1]:0")
			if e != nil {
				t.Fatalf("IPv6 acceptance unavailable, do not count as pass: %v", e)
			}
			payload := bytes.Repeat([]byte("ipv6-payload"), 160000)
			var mu sync.Mutex
			ranges := 0
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				if r.Header.Get("Range") != "" {
					ranges++
				}
				mu.Unlock()
				w.Header().Set("ETag", `"ipv6"`)
				http.ServeContent(w, r, "ipv6.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
			}))
			srv.Listener = ln
			srv.Start()
			defer srv.Close()
			a := testApp(t)
			a.state.MaxConnections = connections
			j := &Job{ID: "ipv6", URL: srv.URL + "/ipv6.bin", Name: "ipv6.bin", Folder: t.TempDir(), Status: "downloading", Running: true}
			a.state.Jobs = []*Job{j}
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Status, j.Error)
			}
			final, _ := a.paths(j)
			got, e := os.ReadFile(final)
			if e != nil || !bytes.Equal(got, payload) {
				t.Fatal("IPv6 final mismatch", e)
			}
			mu.Lock()
			defer mu.Unlock()
			if connections == 4 && ranges != 4 {
				t.Fatal("parallel ranges", ranges)
			}
			if connections == 1 && ranges != 0 {
				t.Fatal("unexpected ranges", ranges)
			}
		})
	}
}
