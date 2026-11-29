package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPortablePlansRestartRetainsBytesAtomicNewID(t *testing.T) {
	for _, kind := range []string{"part", "segment", "symlink", "savefail"} {
		t.Run(kind, func(t *testing.T) {
			a := testApp(t)
			folder := t.TempDir()
			raw := planFixture(t)
			_, tok, _ := a.reviewPortablePlanImport(raw, "main", folder)
			ids, e := a.applyPortablePlanImport(raw, "main", folder, tok)
			if e != nil {
				t.Fatal(e)
			}
			old := a.state.Jobs[0]
			old.Status = "error"
			_, part := a.paths(old)
			path := part
			if kind == "segment" {
				path += ".segment-0"
			}
			if kind == "symlink" {
				target := filepath.Join(t.TempDir(), "foreign")
				os.WriteFile(target, []byte("keep"), 0600)
				os.Symlink(target, path)
			} else {
				os.WriteFile(path, []byte("keep"), 0600)
			}
			_, paths, token, e := a.reviewPortableRestart(ids[0])
			if e != nil || len(paths) == 0 {
				t.Fatal(e)
			}
			if kind == "savefail" {
				a.dir = filepath.Join(a.dir, "block")
				os.WriteFile(a.dir, []byte("x"), 0600)
			}
			fresh, e := a.applyPortableRestart(ids[0], token)
			if kind == "savefail" {
				if e == nil || old.Status != "error" || len(a.state.Jobs) != 2 {
					t.Fatal("rollback", e, old.Status)
				}
				return
			}
			if e != nil || len(fresh) != 1 || fresh[0] == ids[0] || old.Status != "canceled" || len(a.state.Jobs) != 3 || !a.state.Jobs[2].BatchHeld {
				t.Fatal("restart", e)
			}
			got, _ := os.ReadFile(path)
			if string(got) != "keep" {
				t.Fatal("prior bytes changed")
			}
			if _, e = a.applyPortableRestart(ids[0], token); e == nil {
				t.Fatal("replay")
			}
		})
	}
}
func TestPortablePlansReplacementTargetDedupe(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "imp", URL: "https://example.com/a", Name: "a.bin", Folder: folder, Status: "paused", PortablePublicOnly: true}
	a.state.Jobs = []*Job{j, {ID: "other", URL: "https://example.org/b", Name: "b.bin", Folder: folder, Status: "paused"}}
	for _, raw := range []string{"http://localhost/a", "http://intranet/a", "http://127.0.0.1/f", "https://example.org.:443/b"} {
		if e := a.replaceDownloadAddress(context.Background(), j.ID, raw); e == nil || j.URL != "https://example.com/a" {
			t.Fatal("invalid replacement accepted", raw, e)
		}
	}
	if e := a.replaceDownloadAddress(context.Background(), j.ID, "https://example.com/new"); e != nil || j.URL != "https://example.com/new" {
		t.Fatal(e)
	}
}
func TestPortablePlansValidation1000LocalTiming(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	var plans []portableSailDownloadPlan
	for i := 0; i < 1000; i++ {
		plans = append(plans, portableSailDownloadPlan{fmt.Sprintf("https://example.com/%d", i), fmt.Sprintf("%d.bin", i), ""})
	}
	raw, e := encodePortablePlans(plans)
	if e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	_, token, e := a.reviewPortablePlanImport(raw, "main", folder)
	if e != nil {
		t.Fatal(e)
	}
	t.Log("1000 review local duration", time.Since(start))
	start = time.Now()
	if _, e = a.applyPortablePlanImport(raw, "main", folder, token); e != nil {
		t.Fatal(e)
	}
	t.Log("1000 apply local duration", time.Since(start))
}
func TestPortablePlansRestartMeaningfulAndRetainedLifecycle(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	raw := planFixture(t)
	_, tok, _ := a.reviewPortablePlanImport(raw, "main", folder)
	ids, _ := a.applyPortablePlanImport(raw, "main", folder, tok)
	j := a.state.Jobs[0]
	if _, _, _, e := a.reviewPortableRestart(ids[0]); e == nil {
		t.Fatal("empty held chain")
	}
	j.Status = "error"
	_, part := a.paths(j)
	os.WriteFile(part, []byte("keep"), 0600)
	_, _, token, _ := a.reviewPortableRestart(j.ID)
	if _, e := a.applyPortableRestart(j.ID, token); e != nil {
		t.Fatal(e)
	}
	if !j.PortableRetained || validateDynamicEntryRemoval(j) == nil {
		t.Fatal("retained pointer lost")
	}
	paths, e := a.inspectPortableRetained(j)
	if e != nil || paths[0].Kind != "regular" || paths[0].Size != 4 {
		t.Fatal(paths, e)
	}
	fp := settingsToken([]interface{}{j, paths})
	if e = a.forgetPortableRetained(j.ID, fp); e != nil || j.PortableRetained {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(part)
	if string(got) != "keep" {
		t.Fatal("forget changed file")
	}
	if validateDynamicEntryRemoval(j) != nil {
		t.Fatal("explicit forget didn't permit removal")
	}
}

func TestPortablePlansSafeErrorTruth(t *testing.T) {
	for _, e := range []error{io.ErrUnexpectedEOF, errors.New("server sent an invalid resume range"), errors.New("downloaded size does not match")} {
		if !strings.Contains(portablePlanSafeError(e), "incomplete or invalid") {
			t.Fatal(e, portablePlanSafeError(e))
		}
	}
	if !strings.Contains(portablePlanSafeError(errors.New("Download quota exhausted")), "quota") {
		t.Fatal("quota category")
	}
	if !strings.Contains(portablePlanSafeError(errors.New("server returned HTTP 404; retry with a fresh direct link")), "HTTP error") {
		t.Fatal("HTTP category")
	}
	for _, e := range []error{x509.UnknownAuthorityError{}, errors.New("tls: handshake failure"), errors.New("Get x: x509: certificate has expired")} {
		if !strings.Contains(portablePlanSafeError(e), "secure connection") {
			t.Fatal("TLS category", e)
		}
	}
	for _, e := range []error{errors.New("unknown"), context.Canceled, io.ErrUnexpectedEOF} {
		if !strings.Contains(portablePlanSafeError(e), "may remain") {
			t.Fatal("untrue retained claim")
		}
	}
}
func TestPortablePlansRetainedFlagDurableAndForgetRollback(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	j := &Job{ID: "retained", URL: "https://example.com/f", Name: "f", Folder: folder, Status: "canceled", PortablePublicOnly: true, PortableRetained: true}
	a.state.Jobs = []*Job{j}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	b, e := newApp(a.dir)
	if e != nil || !b.state.Jobs[0].PortableRetained {
		t.Fatal("not durable", e)
	}
	if e = b.bulkJobs([]string{j.ID}, "remove"); e == nil {
		t.Fatal("bulk lost pointer")
	}
	if e = b.removeEntries(j.ID, false); e == nil {
		t.Fatal("single lost pointer")
	}
	paths, _ := b.inspectPortableRetained(b.state.Jobs[0])
	tok := settingsToken([]interface{}{b.state.Jobs[0], paths})
	b.dir = filepath.Join(b.dir, "block")
	os.WriteFile(b.dir, []byte("x"), 0600)
	if e = b.forgetPortableRetained(j.ID, tok); e == nil || !b.state.Jobs[0].PortableRetained {
		t.Fatal("forget rollback", e)
	}
}
