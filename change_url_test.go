package main

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func rangedServer(size int, etag string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", "bytes 0-0/"+strconv.Itoa(size))
			w.WriteHeader(206)
			w.Write([]byte{0})
			return
		}
		w.WriteHeader(404)
	}))
}

func TestMirrorsSwitchOnlyToSameFile(t *testing.T) {
	a := testApp(t)
	bad, good := rangedServer(7000, ""), rangedServer(5000, "")
	defer bad.Close()
	defer good.Close()
	a.closing = true // do not start transfers in this test
	j := &Job{ID: "j2", URL: "https://old.invalid/a.bin", Name: "a.bin", Status: "error", Total: 5000, Folder: a.state.Folder, QueueID: "main"}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Lock()
	if e := a.saveMirrors("j2", []string{bad.URL + "/a.bin", good.URL + "/a.bin", "ftp://x/y"}); e == nil {
		t.Fatal("bad mirror scheme accepted")
	}
	if e := a.saveMirrors("j2", []string{bad.URL + "/a.bin", good.URL + "/a.bin"}); e != nil {
		t.Fatal(e)
	}
	a.mu.Unlock()
	a.tryMirrors("j2")
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.URL != good.URL+"/a.bin" || j.Status != "queued" {
		t.Fatalf("mirror not used: %s %s", j.URL, j.Status)
	}
}
