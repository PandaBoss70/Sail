package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func planFixture(t *testing.T) []byte {
	t.Helper()
	b, e := encodePortablePlans([]portableSailDownloadPlan{{"https://example.com/a?token=private", "a.bin", "note\nexact"}, {"https://example.org/b", "b.bin", ""}})
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestPortablePlansReviewedAtomicHeld(t *testing.T) {
	a := testApp(t)
	data := planFixture(t)
	folder := t.TempDir()
	q := a.queueByID("main")
	q.Running = true
	q.StartAt = 123
	a.state.QueuePaused = false
	_, token, e := a.reviewPortablePlanImport(data, "main", folder)
	if e != nil || len(a.state.Jobs) != 0 {
		t.Fatal(e)
	}
	ids, e := a.applyPortablePlanImport(data, "main", folder, token)
	if e != nil || len(ids) != 2 {
		t.Fatal(ids, e)
	}
	if !q.Running || q.StartAt != 123 || a.state.QueuePaused {
		t.Fatal("queue changed")
	}
	for _, j := range a.state.Jobs {
		if !j.BatchHeld || j.BatchReleaseScheduled || j.ScheduledAt != 0 || !j.PortablePublicOnly || j.Proxy.Mode != "direct" || j.Done != 0 || j.PublishReceipt != nil || j.SyncCaptureRequested || j.Dynamic != nil || j.Folder != folder || j.Referrer != "" {
			t.Fatal("unsafe imported job", j)
		}
	}
	if a.state.Jobs[0].Description != "note\nexact" {
		t.Fatal("description changed")
	}
	if _, e = a.applyPortablePlanImport(data, "main", folder, token); e == nil || len(a.state.Jobs) != 2 {
		t.Fatal("replay")
	}
	b, e := newApp(a.dir)
	if e != nil || !b.state.Jobs[0].PortablePublicOnly || b.state.Jobs[0].Description != "note\nexact" {
		t.Fatal("not durable", e)
	}
}
func TestPortablePlansReviewRefusalsAndRollback(t *testing.T) {
	for _, mode := range []string{"expired", "changed", "disk", "save", "folder", "url", "name"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp(t)
			data := planFixture(t)
			folder := t.TempDir()
			_, token, e := a.reviewPortablePlanImport(data, "main", folder)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "expired":
				a.portablePlanReview.Expires = time.Now().Add(-time.Second)
			case "changed":
				a.state.ManualUserAgent = "changed"
			case "disk":
				os.WriteFile(filepath.Join(folder, "b.bin"), []byte("keep"), 0600)
			case "save":
				a.dir = filepath.Join(a.dir, "block")
				os.WriteFile(a.dir, []byte("keep"), 0600)
			case "folder":
				folder = t.TempDir()
			case "url":
				data = []byte(string(data) + " ")
				v, _ := decodePortablePlans(data)
				v.Plans[0].URL = "http://127.0.0.1/a"
				data, _ = encodePortablePlans(v.Plans)
			case "name":
				v, _ := decodePortablePlans(data)
				v.Plans[0].Name = "changed.bin"
				data, _ = encodePortablePlans(v.Plans)
			}
			if _, e = a.applyPortablePlanImport(data, "main", folder, token); e == nil || len(a.state.Jobs) != 0 {
				t.Fatal("unsafe admission", e)
			}
		})
	}
	a := testApp(t)
	folder := t.TempDir()
	for _, ps := range [][]portableSailDownloadPlan{{{"https://example.com/a", "same.bin", ""}, {"https://EXAMPLE.COM/a#frag", "different.bin", ""}}, {{"https://example.com/a", "A.BIN", ""}, {"https://example.com/b", "a.bin", ""}}, {{"http://169.254.169.254/a", "a.bin", ""}}, {{"https://localhost/a", "a.bin", ""}}, {{"https://example.com:444/a", "a.bin", ""}}} {
		data, e := encodePortablePlans(ps)
		if e != nil {
			continue
		}
		if _, _, e = a.reviewPortablePlanImport(data, "main", folder); e == nil {
			t.Fatal("unsafe preview")
		}
	}
}
func TestPortablePlansGuardRefusesBeforeDial(t *testing.T) {
	var calls atomic.Int32
	tr := grabberGuardedTransport(func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("127.0.0.1")}, nil
	}, func(context.Context, string, string) (net.Conn, error) {
		calls.Add(1)
		return nil, errors.New("unexpected dial")
	})
	c := &http.Client{Transport: portablePlanWire{tr}}
	for _, raw := range []string{"http://127.0.0.1/f", "http://169.254.169.254/f", "https://example.com:444/f", "https://example.com/f"} {
		r, _ := http.NewRequest("GET", raw, nil)
		if _, e := c.Do(r); e == nil {
			t.Fatal("unsafe request")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("dial before policy validation")
	}
	r, _ := http.NewRequest("GET", "https://example.com/f", nil)
	r.Header.Set("Cookie", "x=y")
	if _, e := c.Do(r); e == nil {
		t.Fatal("cookie accepted")
	}
}

func TestPortablePlansExportLockedSelectionAndOneUse(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "run", URL: "https://example.com/a?private=token", Name: "a.bin", Description: "private note", Status: "downloading", Running: true}, {ID: "error", URL: "https://example.org/b", Name: "b.bin", Status: "error"}}
	plans, token, e := a.reviewPortablePlanExport([]string{"run", "error"})
	if e != nil || len(plans) != 2 {
		t.Fatal(e)
	}
	a.state.Jobs[0].Description = "changed"
	if _, e = a.confirmPortablePlanExport(token); e == nil {
		t.Fatal("stale export")
	}
	_, token, e = a.reviewPortablePlanExport([]string{"error"})
	if e != nil {
		t.Fatal(e)
	}
	a.state.Jobs[0].Done = 100
	raw, e := a.confirmPortablePlanExport(token)
	if e != nil {
		t.Fatal(e)
	}
	v, e := decodePortablePlans(raw)
	if e != nil || len(v.Plans) != 1 || v.Plans[0].URL != "https://example.org/b" {
		t.Fatal("selection drift", e)
	}
	if _, e = a.confirmPortablePlanExport(token); e == nil {
		t.Fatal("export replay")
	}
}
func TestPortablePlansProgressDoesNotInvalidateReview(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "other", URL: "https://example.org/other", Name: "other", Folder: t.TempDir(), Status: "downloading", Running: true}}
	folder := t.TempDir()
	raw := planFixture(t)
	_, token, e := a.reviewPortablePlanImport(raw, "main", folder)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Jobs[0].Done = 150
	a.state.Jobs[0].Speed = 99
	if _, e = a.applyPortablePlanImport(raw, "main", folder, token); e != nil {
		t.Fatal(e)
	}
}
func TestPortablePlansAdmissionSecondLineAndGuardPersists(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	if _, e := a.admitBatchInternal([]BatchAdmissionEntry{{"http://127.0.0.1/f", "f.bin"}}, "main", folder, "unsafe", []string{""}, true); e == nil || len(a.state.Jobs) != 0 {
		t.Fatal("shared admission bypass")
	}
	raw := planFixture(t)
	_, token, e := a.reviewPortablePlanImport(raw, "main", folder)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.applyPortablePlanImport(raw, "main", folder, token); e != nil {
		t.Fatal(e)
	}
	j := a.state.Jobs[0]
	if a.prepareDynamicJob(j) == nil {
		t.Fatal("dynamic guard bypass")
	}
	c := a.downloadClientForProxy(DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:1"}, j)
	r, _ := http.NewRequest("GET", "http://127.0.0.1/f", nil)
	if _, e = c.Do(r); e == nil {
		t.Fatal("guard lost after import")
	}
	c.CloseIdleConnections()
}
func TestPortablePlansNoForeignPartialAdoption(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "imported", URL: "https://example.com/a", Name: "a.bin", Folder: folder, Status: "queued", PortablePublicOnly: true}
	a.state.Jobs = []*Job{j}
	_, part := a.paths(j)
	os.WriteFile(part, []byte("foreign"), 0600)
	a.download(context.Background(), j)
	got, _ := os.ReadFile(part)
	if string(got) != "foreign" || j.Status != "error" {
		t.Fatal("foreign partial adopted", j.Status, string(got))
	}
}
func TestPortablePlansNoSymlinkDestinationAndAlias(t *testing.T) {
	a := testApp(t)
	raw := planFixture(t)
	folder := t.TempDir()
	alias := filepath.Join(t.TempDir(), "link")
	if e := os.Symlink(folder, alias); e == nil {
		if _, _, e = a.reviewPortablePlanImport(raw, "main", alias); e == nil {
			t.Fatal("symlink directory accepted")
		}
	}
	a.state.Jobs = []*Job{{ID: "old", URL: "https://example.com/a?token=private", Name: "old", Folder: folder, Status: "complete"}}
	v, _ := decodePortablePlans(raw)
	v.Plans[0].URL = "https://example.com.:443/a?token=private"
	raw, _ = encodePortablePlans(v.Plans)
	if _, _, e := a.reviewPortablePlanImport(raw, "main", folder); e == nil {
		t.Fatal("trailing-dot alias accepted")
	}
	for _, s := range []string{"internal", "lan", "local", "home.arpa", "localdomain"} {
		if validPortablePlanTarget("https://server." + s + "/f") {
			t.Fatal("internal host accepted", s)
		}
	}
}

func TestPortablePlansHeaderAllowlist(t *testing.T) {
	c := &http.Client{Transport: portablePlanWire{syncCandidateRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unsafe header reached transport")
		return nil, errors.New("unexpected")
	})}}
	for _, key := range []string{"X-Api-Key", "Referer", "X-Auth-Token", "Proxy-Authorization"} {
		r, _ := http.NewRequest("GET", "https://example.com/f", nil)
		r.Header.Set(key, "secret")
		if _, e := c.Do(r); e == nil {
			t.Fatal("header permitted", key)
		}
	}
}
func TestPortablePlansWireMethodAndHost(t *testing.T) {
	c := &http.Client{Transport: portablePlanWire{syncCandidateRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unsafe request reached wire")
		return nil, errors.New("unexpected")
	})}}
	for _, method := range []string{"POST", "PUT", "DELETE", "CONNECT"} {
		r, _ := http.NewRequest(method, "https://example.com/f", nil)
		if _, e := c.Do(r); e == nil {
			t.Fatal("method allowed")
		}
	}
	r, _ := http.NewRequest("GET", "https://example.com/f", nil)
	r.Host = "internal.local"
	if _, e := c.Do(r); e == nil {
		t.Fatal("host override allowed")
	}
}
