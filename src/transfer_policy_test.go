package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionRuleValidationAndScope(t *testing.T) {
	a := testApp(t)
	a.state.MaxConnections = 4
	rules, e := normalizeConnectionRules([]ConnectionRule{{"*.Example.com.", 2}, {"cdn.example.com", 1}, {"2001:db8::1", 3}})
	if e != nil {
		t.Fatal(e)
	}
	a.state.ConnectionRules = rules
	for raw, want := range map[string]int{"https://example.com/a": 4, "https://cdn.example.com/a": 1, "https://other.example.com/a": 2, "https://example.com.attacker.test/a": 4, "https://notexample.com/a": 4, "https://[2001:db8::1]:8443/a": 3} {
		if n := a.connectionLimitForURL(raw); n != want {
			t.Fatalf("%s: %d != %d", raw, n, want)
		}
	}
	for _, h := range []string{"https://example.com", "example.com:443", "*example.com", "*.127.0.0.1", "a..b", "-bad.test", "bad.test/", "x\ny"} {
		if _, e := normalizeConnectionRules([]ConnectionRule{{h, 2}}); e == nil {
			t.Fatalf("accepted %q", h)
		}
	}
	if _, e := normalizeConnectionRules([]ConnectionRule{{"EXAMPLE.com", 2}, {"example.com.", 3}}); e == nil {
		t.Fatal("duplicate accepted")
	}
}
func TestTransferPolicyPersistenceAndRollback(t *testing.T) {
	a := testApp(t)
	a.state.Limit = 1024
	j := &Job{ID: "policy", URL: "https://example.com/a", Status: "paused"}
	a.state.Jobs = []*Job{j}
	zero := int64(0)
	if e := a.setJobSpeedLimit(j.ID, &zero); e != nil {
		t.Fatal(e)
	}
	if a.jobSpeedLimit(j) != 0 {
		t.Fatal("zero must mean unlimited")
	}
	n := int64(2048)
	if e := a.setJobSpeedLimit(j.ID, &n); e != nil {
		t.Fatal(e)
	}
	n = 4096
	if a.jobSpeedLimit(j) != 2048 {
		t.Fatal("caller retained mutable pointer")
	}
	if e := a.setConnectionRules([]ConnectionRule{{"example.com", 1}}); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if len(b.state.Jobs) != 1 || b.jobSpeedLimit(b.state.Jobs[0]) != 2048 || b.connectionLimitForURL(j.URL) != 1 {
		t.Fatal("policy not persistent")
	}
	if e := a.setJobSpeedLimit(j.ID, nil); e != nil || a.jobSpeedLimit(j) != 1024 {
		t.Fatal("inherit failed", e)
	}
	oldDir := a.dir
	a.dir = filepath.Join(a.dir, "block")
	if e := os.WriteFile(a.dir, []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := a.setJobSpeedLimit(j.ID, &zero); e == nil || j.SpeedLimitOverride != nil {
		t.Fatal("failed save changed limit")
	}
	if e := a.setConnectionRules([]ConnectionRule{{"example.com", 3}}); e == nil || a.connectionLimitForURL(j.URL) != 1 {
		t.Fatal("failed save changed server rules")
	}
	a.dir = oldDir
}
func TestVideoLimitChangeRequiresPausedState(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "video", IsVideo: true, Running: true, Status: "downloading"}
	a.state.Jobs = []*Job{j}
	n := int64(100)
	if a.setJobSpeedLimit(j.ID, &n) == nil {
		t.Fatal("running process cannot apply changed CLI limit")
	}
	j.Running = false
	j.Status = "paused"
	if e := a.setJobSpeedLimit(j.ID, &n); e != nil {
		t.Fatal(e)
	}
}

func TestServerRuleControlsActualRangeRequests(t *testing.T) {
	data := bytes.Repeat([]byte("policy-range"), 200000)
	var ranges int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"policy\"")
		if r.Header.Get("Range") != "" {
			atomic.AddInt32(&ranges, 1)
		}
		http.ServeContent(w, r, "p.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer srv.Close()
	a := testApp(t)
	a.state.MaxConnections = 4
	u, _ := url.Parse(srv.URL)
	a.state.ConnectionRules = []ConnectionRule{{u.Hostname(), 2}}
	j := &Job{ID: "policy-two", URL: srv.URL, Name: "two.bin", Status: "downloading"}
	a.download(context.Background(), j)
	if j.Status != "complete" || atomic.LoadInt32(&ranges) != 2 {
		t.Fatal("rule not used by engine", j.Status, j.Error, ranges)
	}
	atomic.StoreInt32(&ranges, 0)
	a.state.ConnectionRules[0].Connections = 1
	j = &Job{ID: "policy-one", URL: srv.URL, Name: "one.bin", Status: "downloading"}
	a.download(context.Background(), j)
	if j.Status != "complete" || atomic.LoadInt32(&ranges) != 0 {
		t.Fatal("one-connection rule not used", j.Status, j.Error, ranges)
	}
}
func TestPerJobLimitActuallyThrottlesTransfer(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 65536)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
	defer srv.Close()
	a := testApp(t)
	a.state.MaxConnections = 1
	a.state.Limit = 0
	limit := int64(131072)
	j := &Job{ID: "limited", URL: srv.URL, Name: "limited.bin", Status: "downloading", SpeedLimitOverride: &limit}
	start := time.Now()
	a.download(context.Background(), j)
	elapsed := time.Since(start)
	if j.Status != "complete" || elapsed < 450*time.Millisecond {
		t.Fatal("override failed to throttle", j.Status, j.Error, elapsed)
	}
}
