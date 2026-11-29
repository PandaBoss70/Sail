package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSyncBaselineVerifiesExactBytesAndRejectsChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	os.WriteFile(path, []byte("exact"), 0400)
	sum, n, _ := fileDigest(context.Background(), path)
	v := sailSyncBaseline{Version: 1, Final: path, SHA256: sum, Identity: sailSyncIdentity{ETag: `"v1"`, Size: n}}
	if e := verifySailSyncBaseline(context.Background(), v); e != nil {
		t.Fatal(e)
	}
	os.Chmod(path, 0600)
	os.WriteFile(path, []byte("other"), 0600)
	if verifySailSyncBaseline(context.Background(), v) == nil {
		t.Fatal("same-size change accepted")
	}
	os.Remove(path)
	if verifySailSyncBaseline(context.Background(), v) == nil {
		t.Fatal("missing accepted")
	}
	target := path + ".target"
	os.WriteFile(target, []byte("exact"), 0600)
	os.Symlink(target, path)
	if verifySailSyncBaseline(context.Background(), v) == nil {
		t.Fatal("symlink accepted")
	}
	v.Final = target
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if verifySailSyncBaseline(ctx, v) == nil {
		t.Fatal("cancel ignored")
	}
	v.SHA256 = strings.ToUpper(sum)
	if validSyncBaseline(v) && v.SHA256 != sum {
		t.Fatal("noncanonical hash accepted")
	}
}

func TestSyncCheckNoNetworkForChangedLocalAndDetectsDuringProbe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	os.WriteFile(path, []byte("exact"), 0600)
	sum, n, _ := fileDigest(context.Background(), path)
	v := sailSyncBaseline{Version: 1, Final: path, SHA256: sum, Identity: sailSyncIdentity{ETag: `"v1"`, Size: n}}
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		os.WriteFile(path, []byte("other"), 0600)
		w.Header().Set("Content-Length", "5")
		w.Header().Set("ETag", `"v1"`)
	}))
	defer s.Close()
	client := transferClientForProxy(DownloadProxy{Mode: "direct"})
	defer client.CloseIdleConnections()
	if _, e := checkSailSyncBaseline(context.Background(), client, v, s.URL, "", ""); e == nil || hits.Load() != 1 {
		t.Fatal("local race ignored", e, hits.Load())
	}
	if _, e := checkSailSyncBaseline(context.Background(), client, v, s.URL, "", ""); e == nil || hits.Load() != 1 {
		t.Fatal("network before local validation", e, hits.Load())
	}
}
