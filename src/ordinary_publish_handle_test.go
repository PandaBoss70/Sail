package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func gatedHandlePublish(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("verified on Linux only")
	}
	ordinaryHandlePublish = true
	t.Cleanup(func() { ordinaryHandlePublish = false })
}

func openPart(t *testing.T, dir, name, body string) *os.File {
	t.Helper()
	f, e := openExclusiveStage(dir, name)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteString(body)
	t.Cleanup(func() { f.Close() })
	return f
}

func TestOrdinaryHandlePublishSwapAndReceipt(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	f := openPart(t, dir, ".sail-o.part", "real bytes")
	os.Rename(filepath.Join(dir, ".sail-o.part"), filepath.Join(dir, "aside"))
	os.WriteFile(filepath.Join(dir, ".sail-o.part"), []byte("foreign"), 0600)
	j := &Job{ID: "o", Status: "running", Total: 10}
	final := filepath.Join(dir, "out.bin")
	called := false
	if e := a.publishOrdinaryHandle(context.Background(), j, f, final, func(*FilePublishReceipt) { called = true }); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(final); string(b) != "real bytes" {
		t.Fatalf("%q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".sail-o.part")); string(b) != "foreign" {
		t.Fatal("foreign file touched")
	}
	if j.Status != "complete" || !called || j.PublishReceipt != nil {
		t.Fatal(j.Status, called, j.PublishReceipt)
	}
}

func TestOrdinaryHandlePublishExistingFinalAndCancelKeepData(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	f := openPart(t, dir, ".sail-e.part", "0123456789")
	final := filepath.Join(dir, "out.bin")
	os.WriteFile(final, []byte("owner"), 0600)
	j := &Job{ID: "e", Status: "running", Total: 10}
	if e := a.publishOrdinaryHandle(context.Background(), j, f, final); e == nil {
		t.Fatal("must refuse")
	}
	if b, _ := os.ReadFile(final); string(b) != "owner" {
		t.Fatal("owner file changed")
	}
	os.Remove(final)
	j2 := &Job{ID: "e2", Status: "canceled", Total: 10}
	if e := a.publishOrdinaryHandle(context.Background(), j2, f, final); e == nil {
		t.Fatal("canceled job must not publish")
	}
	if _, e := os.Lstat(final); e == nil {
		t.Fatal("published after cancel")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".sail-e.part")); string(b) != "0123456789" {
		t.Fatal("body not kept")
	}
}

func TestOrdinaryHandlePublishSaveFailureLeavesNoStaleReceipt(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	f := openPart(t, dir, ".sail-s.part", "0123456789")
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	j := &Job{ID: "s", Status: "running", Total: 10}
	final := filepath.Join(dir, "out.bin")
	if e := a.publishOrdinaryHandle(context.Background(), j, f, final); e == nil {
		t.Fatal("save failure must be an error")
	}
	if _, e := os.Lstat(final); e == nil {
		t.Fatal("nothing may be published when the receipt could not be saved")
	}
	if j.PublishReceipt != nil || j.Status == "complete" {
		t.Fatal(j.PublishReceipt, j.Status)
	}
}

func TestOrdinaryHandleCopyThenLinkVerifiesBytes(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	src, dst := t.TempDir(), t.TempDir()
	f := openPart(t, src, ".sail-c.part", "cross device body")
	sum, n, _ := handleDigest(context.Background(), f)
	final := filepath.Join(dst, "out.bin")
	if e := copyOnly(a, f, final, sum, n, false, ""); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(final); string(b) != "cross device body" {
		t.Fatalf("%q", b)
	}
	if e := copyOnly(a, f, final, sum, n, false, ""); e == nil {
		t.Fatal("must not replace")
	}
	if e := copyOnly(a, f, filepath.Join(dst, "o2.bin"), "bad", n, false, ""); e == nil {
		t.Fatal("hash mismatch must refuse")
	}
	if _, e := os.Lstat(filepath.Join(dst, "o2.bin")); e == nil {
		t.Fatal("mismatching copy was published")
	}
}

func TestOrdinaryHandleCrashReplayCompletesByHashOnly(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	final := filepath.Join(dir, "out.bin")
	os.WriteFile(final, []byte("published"), 0600)
	sum, n, _ := fileDigest(context.Background(), final)
	j := &Job{ID: "r", Status: "finalizing", PublishReceipt: &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n}}
	other := filepath.Join(dir, "keep.part")
	os.WriteFile(other, []byte("x"), 0600)
	ok, e := a.recoverPublished(context.Background(), j)
	if e != nil || !ok || j.Status != "complete" {
		t.Fatal(ok, e, j.Status)
	}
	if _, e := os.Lstat(final); e != nil {
		t.Fatal("final removed")
	}
	if _, e := os.Lstat(other); e != nil {
		t.Fatal("unrelated file removed")
	}
}

func TestOrdinaryDownloadThroughHandlePublish(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("ordinary-0123-"), 3000)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	}))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	j := credJob(a, srv.URL, "/o.bin", "od", "")
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	final, _ := a.paths(j)
	if b, _ := os.ReadFile(final); !bytes.Equal(b, data) {
		t.Fatal("published bytes differ")
	}
}

func TestOrdinaryHandleCrashBeforeLinkIsRecoverable(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	f := openPart(t, dir, ".sail-b.part", "0123456789")
	final := filepath.Join(dir, "out.bin")
	sum, n, _ := handleDigest(context.Background(), f)
	// The process died after the intent was saved and before the link.
	j := &Job{ID: "b", Status: "finalizing", Total: 10, PublishReceipt: &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n, Intent: true}}
	if e := a.publishOrdinaryHandle(context.Background(), j, f, final); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(final); string(b) != "0123456789" || j.Status != "complete" {
		t.Fatal(string(b), j.Status)
	}
}

func TestOrdinaryHandleCrashAfterLinkCompletesAndUnexpectedBytesFailClosed(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	final := filepath.Join(dir, "out.bin")
	os.WriteFile(final, []byte("published"), 0600)
	sum, n, _ := fileDigest(context.Background(), final)
	j := &Job{ID: "c", Status: "finalizing", PublishReceipt: &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n, Intent: true}}
	if done, e := a.settleIntentReceipt(context.Background(), j, final); !done || e != nil || j.Status != "complete" {
		t.Fatal(done, e, j.Status)
	}
	// Other bytes at the destination are never read as "absent".
	os.WriteFile(final, []byte("someone elses"), 0600)
	j2 := &Job{ID: "c2", Status: "finalizing", PublishReceipt: &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n, Intent: true}}
	if done, e := a.settleIntentReceipt(context.Background(), j2, final); done || e == nil || j2.Status == "complete" || j2.PublishReceipt == nil {
		t.Fatal(done, e, j2.Status)
	}
	if b, _ := os.ReadFile(final); string(b) != "someone elses" {
		t.Fatal("destination changed")
	}
}

func TestOrdinaryHandleRestartPublishesFinishedStageWithoutRequest(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("rs-0123456789-"), 2000)
	hits := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "must not be asked", 500)
	}))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	j := credJob(a, srv.URL, "/r.bin", "rs", "")
	final, part := a.paths(j)
	os.MkdirAll(filepath.Dir(part), 0700)
	os.WriteFile(part, data, 0600)
	sum, n, _ := fileDigest(context.Background(), part)
	j.Status, j.Total = "finalizing", n
	j.PublishReceipt = &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n, Intent: true}
	a.download(context.Background(), j)
	if j.Status != "complete" || hits != 0 {
		t.Fatal(j.Status, j.Error, hits)
	}
	if b, _ := os.ReadFile(final); !bytes.Equal(b, data) {
		t.Fatal("published bytes differ")
	}
}

func TestOrdinaryHandleRestartWithForeignPartNeverAdoptsIt(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("fresh-0123456789-"), 3000)
	var ranges []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	}))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	j := credJob(a, srv.URL, "/f.bin", "fp", "")
	final, part := a.paths(j)
	os.MkdirAll(filepath.Dir(part), 0700)
	os.WriteFile(part, []byte("foreign bytes at the part name"), 0600)
	j.Status = "finalizing"
	j.PublishReceipt = &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: "0000", Size: 99, Intent: true}
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	if b, _ := os.ReadFile(final); !bytes.Equal(b, data) {
		t.Fatal("published bytes are not the server's")
	}
	if b, _ := os.ReadFile(part); string(b) != "foreign bytes at the part name" {
		t.Fatal("the old file was changed")
	}
	for _, r := range ranges {
		if r != "" {
			t.Fatal("a Range was sent:", r)
		}
	}
}

func TestOrdinaryHandleReceiptForAnotherPathFailsClosed(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	other := filepath.Join(dir, "elsewhere.bin")
	os.WriteFile(other, []byte("x"), 0600)
	sum, n, _ := fileDigest(context.Background(), other)
	j := &Job{ID: "p", Status: "finalizing", PublishReceipt: &FilePublishReceipt{Source: other, Staged: other, Final: other, SHA256: sum, Size: n, Intent: true}}
	if done, e := a.settleIntentReceipt(context.Background(), j, filepath.Join(dir, "out.bin")); done || e == nil || j.Status == "complete" {
		t.Fatal(done, e)
	}
}

func TestOrdinaryHandleRestartSymlinkedPartIsNeverPublished(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("sym-0123456789-"), 3000)
	hits := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data)
	}))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	j := credJob(a, srv.URL, "/s.bin", "sy", "")
	final, part := a.paths(j)
	os.MkdirAll(filepath.Dir(part), 0700)
	elsewhere := filepath.Join(t.TempDir(), "foreign-inode")
	os.WriteFile(elsewhere, data, 0600) // content matches the receipt on purpose
	if e := os.Symlink(elsewhere, part); e != nil {
		t.Skip(e)
	}
	sum, n, _ := fileDigest(context.Background(), elsewhere)
	j.Status, j.Total = "finalizing", n
	j.PublishReceipt = &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n, Intent: true}
	a.download(context.Background(), j)
	if j.Status != "complete" || hits == 0 {
		t.Fatal(j.Status, j.Error, hits)
	}
	fs, _ := os.Stat(final)
	es, _ := os.Stat(elsewhere)
	if os.SameFile(fs, es) {
		t.Fatal("the final name is a link to a foreign inode")
	}
	if _, e := os.Lstat(part); e != nil {
		t.Fatal("the symlink was removed")
	}
}

func TestOpenPartForPublishRefusesSymlinkAndDirectory(t *testing.T) {
	gatedHandlePublish(t)
	d := t.TempDir()
	target := filepath.Join(d, "t")
	os.WriteFile(target, []byte("x"), 0600)
	os.Symlink(target, filepath.Join(d, "l"))
	if f, e := openPartForPublish(filepath.Join(d, "l"), os.O_CREATE|os.O_RDWR); e == nil {
		f.Close()
		t.Fatal("symlink followed")
	}
	if f, e := openPartForPublish(d, os.O_RDWR); e == nil {
		f.Close()
		t.Fatal("directory opened")
	}
}

func TestOrdinaryHandleParallelUsesOwnSegmentsAndEmptiesThemByHandle(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("parallel-0123456789-"), 300000) // 6 MB: ranges are used
	l := &authLog{}
	srv := authFileServer(l, data, wantAuth("bob", "s3cretPASS"))
	defer srv.Close()
	trustServers(t, srv)
	a := credTestApp(t)
	v, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
	j := credJob(a, srv.URL, "/p.bin", "pj", v.ID)
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	final, part := a.paths(j)
	if b, _ := os.ReadFile(final); !bytes.Equal(b, data) {
		t.Fatal("published bytes differ")
	}
	ranged := false
	for _, r := range l.all() {
		if strings.Contains(r, "bytes=") {
			ranged = true
		}
	}
	if !ranged {
		t.Skip("this job did not use parallel ranges, join path not exercised")
	}
	var segs []string
	ents, _ := os.ReadDir(filepath.Dir(part))
	for _, en := range ents {
		if strings.HasPrefix(en.Name(), filepath.Base(part)+".") && strings.Contains(en.Name(), ".segment-") {
			segs = append(segs, filepath.Join(filepath.Dir(part), en.Name()))
		}
	}
	if len(segs) == 0 {
		t.Fatal("segment names were removed by path on the handle-bound route")
	}
	for _, p := range segs {
		if st, e := os.Stat(p); e != nil || st.Size() != 0 {
			t.Fatal("segment was not emptied through its own handle", p)
		}
	}
}

func segmentFilesMust(t *testing.T, part string) []string {
	t.Helper()
	s, e := segmentFiles(part)
	if e != nil {
		t.Fatal(e)
	}
	return s
}

func TestOrdinaryHandlePublishAppliesServerDateThroughHandle(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	f := openPart(t, dir, ".sail-d.part", "dated body")
	j := &Job{ID: "d", Status: "running", Total: 10, PreserveServerDate: true, ServerDate: "Tue, 14 Nov 2023 22:13:20 GMT"}
	final := filepath.Join(dir, "out.bin")
	if e := a.publishOrdinaryHandle(context.Background(), j, f, final); e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(final)
	if got := st.ModTime().UTC().Format("2006-01-02 15:04:05"); got != "2023-11-14 22:13:20" || j.ServerDateWarning != "" {
		t.Fatal(got, j.ServerDateWarning)
	}
	// An unusable date keeps the file and says so.
	f2 := openPart(t, dir, ".sail-d2.part", "dated body")
	j2 := &Job{ID: "d2", Status: "running", Total: 10, PreserveServerDate: true, ServerDate: "nonsense"}
	if e := a.publishOrdinaryHandle(context.Background(), j2, f2, filepath.Join(dir, "out2.bin")); e != nil || j2.ServerDateWarning == "" {
		t.Fatal(e, j2.ServerDateWarning)
	}
}

func TestOrdinaryHandleRecoveryByHashNeverTouchesDatesAndSaysSo(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	final := filepath.Join(dir, "out.bin")
	os.WriteFile(final, []byte("published"), 0600)
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	os.Chtimes(final, old, old)
	sum, n, _ := fileDigest(context.Background(), final)
	j := &Job{ID: "dr", Status: "finalizing", PreserveServerDate: true, ServerDate: "Tue, 14 Nov 2023 22:13:20 GMT",
		PublishReceipt: &FilePublishReceipt{Source: final, Staged: final, Final: final, SHA256: sum, Size: n, Intent: true, DateRequested: true}}
	if done, e := a.settleIntentReceipt(context.Background(), j, final); !done || e != nil {
		t.Fatal(done, e)
	}
	st, _ := os.Stat(final)
	if !st.ModTime().Equal(old) {
		t.Fatal("recovery by hash changed the file's time")
	}
	if j.ServerDateWarning == "" {
		t.Fatal("the unconfirmed date must be reported")
	}
}

func copyOnly(a *App, f *os.File, final, sum string, n int64, dateOn bool, raw string) error {
	_, e := a.copyThenLink(context.Background(), f, final, sum, n, dateOn, raw)
	return e
}

// Drives the real caller: the first link attempt reports a cross-device error, so publishOrdinaryHandle (holding a.mu)
// takes the copy branch. A deadlock would hang here, so the call is bounded.
func crossDeviceThroughCaller(t *testing.T, serverDate string) (*Job, string, error) {
	t.Helper()
	calls := 0
	linkStage = func(f *os.File, final string) error {
		calls++
		if calls == 1 {
			return syscall.EXDEV
		}
		return linkStageNoReplace(f, final)
	}
	t.Cleanup(func() { linkStage = linkStageNoReplace })
	a := testApp(t)
	dir := t.TempDir()
	f := openPart(t, dir, ".sail-xd.part", "cross device body")
	j := &Job{ID: "xd", Status: "running", Total: 17, PreserveServerDate: true, ServerDate: serverDate}
	final := filepath.Join(dir, "out.bin")
	done := make(chan error, 1)
	go func() { done <- a.publishOrdinaryHandle(context.Background(), j, f, final) }()
	select {
	case e := <-done:
		return j, final, e
	case <-time.After(10 * time.Second):
		t.Fatal("publishOrdinaryHandle did not return (lock held across the cross-device branch?)")
		return nil, "", nil
	}
}

func TestOrdinaryHandleCrossDeviceThroughCallerCarriesDateOrWarnsWithoutDeadlock(t *testing.T) {
	gatedHandlePublish(t)
	j, final, e := crossDeviceThroughCaller(t, "Tue, 14 Nov 2023 22:13:20 GMT")
	if e != nil || j.Status != "complete" {
		t.Fatal(e, j.Status)
	}
	st, _ := os.Stat(final)
	if got := st.ModTime().UTC().Format("2006-01-02 15:04:05"); got != "2023-11-14 22:13:20" || j.ServerDateWarning != "" {
		t.Fatal(got, j.ServerDateWarning)
	}
	j2, final2, e := crossDeviceThroughCaller(t, "nonsense")
	if e != nil || j2.Status != "complete" || j2.ServerDateWarning == "" {
		t.Fatal(e, j2.Status, j2.ServerDateWarning)
	}
	if b, _ := os.ReadFile(final2); string(b) != "cross device body" {
		t.Fatal("copied bytes differ")
	}
}

// Pause, cancel or a new file at the destination during the unlocked copy must publish nothing and overwrite nothing.
func TestOrdinaryHandleCrossDeviceChangesDuringUnlockedCopy(t *testing.T) {
	gatedHandlePublish(t)
	for _, mode := range []string{"paused", "canceled", "destination"} {
		var a *App
		var j *Job
		var final string
		calls := 0
		linkStage = func(f *os.File, fin string) error {
			calls++
			if calls == 1 {
				switch mode { // a.mu is held here; the state changes before the copy, and is seen at the re-check
				case "destination":
					os.WriteFile(fin, []byte("someone else"), 0600)
				default:
					j.Status = mode
				}
				return syscall.EXDEV
			}
			return linkStageNoReplace(f, fin)
		}
		a = testApp(t)
		dir := t.TempDir()
		f := openPart(t, dir, ".sail-ch.part", "cross device body")
		j = &Job{ID: "ch", Status: "running", Total: 17}
		final = filepath.Join(dir, "out.bin")
		done := make(chan error, 1)
		go func() { done <- a.publishOrdinaryHandle(context.Background(), j, f, final) }()
		select {
		case e := <-done:
			if e == nil {
				t.Fatal(mode, "published")
			}
		case <-time.After(10 * time.Second):
			t.Fatal(mode, "did not return")
		}
		if mode == "destination" {
			if b, _ := os.ReadFile(final); string(b) != "someone else" {
				t.Fatal("existing destination was changed")
			}
		} else if _, e := os.Lstat(final); e == nil {
			t.Fatal(mode, "destination appeared")
		}
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			if strings.HasPrefix(en.Name(), ".sail-copy-") {
				if st, _ := os.Stat(filepath.Join(dir, en.Name())); st != nil && st.Size() != 0 {
					t.Fatal(mode, "copy stage kept its bytes")
				}
			}
		}
		linkStage = linkStageNoReplace
	}
}

func gatedParallelPausedJob(t *testing.T, tamper bool) (*App, *Job, []byte, func() []string, string) {
	t.Helper()
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("resume-"), 600000)
	var mu sync.Mutex
	var ranges []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rg := r.Header.Get("Range"); rg != "" {
			mu.Lock()
			ranges = append(ranges, rg)
			mu.Unlock()
		}
		w.Header().Set("ETag", "\"resume\"")
		http.ServeContent(w, r, "resume.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	t.Cleanup(s.Close)
	a := testApp(t)
	a.state.Limit = 200000
	j := &Job{ID: "gresume", URL: s.URL, Name: "resume.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(400 * time.Millisecond)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	<-done
	if j.Status != "paused" || j.Done == 0 || j.Done >= int64(len(data)) || len(j.SegmentState) == 0 {
		t.Fatal("pause failed", j.Status, j.Done, len(j.SegmentState))
	}
	mu.Lock()
	ranges = nil
	mu.Unlock()
	a.state.Limit = 0
	j.Status = "downloading"
	return a, j, data, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), ranges...) }, s.URL
}

func TestOrdinaryHandleParallelResumesVerifiedSegments(t *testing.T) {
	a, j, data, ranges, _ := gatedParallelPausedJob(t, false)
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("resume mismatch", e, j.Status, j.Error)
	}
	moved := 0
	for _, r := range ranges() { // a continued segment asks for a start past its segment boundary
		var s, e int64
		fmt.Sscanf(r, "bytes=%d-%d", &s, &e)
		isStart := false
		for i := 0; i < 4; i++ {
			if s == int64(i)*int64(len(data))/4 {
				isStart = true
			}
		}
		if !isStart {
			moved++
		}
	}
	if moved == 0 {
		t.Fatal("no segment was continued; everything was fetched again", ranges())
	}
	if len(j.SegmentState) != 0 {
		t.Fatal("checkpoint kept after the join")
	}
}

func TestOrdinaryHandleParallelTamperedSegmentIsNotAdopted(t *testing.T) {
	a, j, data, _, _ := gatedParallelPausedJob(t, true)
	victim := j.SegmentState[0]
	b, _ := os.ReadFile(victim.Name)
	b[0] ^= 0xff
	if e := os.WriteFile(victim.Name, b, 0600); e != nil {
		t.Fatal(e)
	}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("download wrong after a tampered segment", e, j.Status, j.Error)
	}
	listed := false
	for _, l := range j.Leftovers {
		listed = listed || l == victim.Name
	}
	if !listed {
		t.Fatal("rejected segment was not listed")
	}
	if after, _ := os.ReadFile(victim.Name); !bytes.Equal(after, b) {
		t.Fatal("rejected segment was modified")
	}
}

// Deterministic coordination inside the unlocked copy window (the global lock is free there, as in production).
func TestOrdinaryHandleUnlockedCopyLifecycleCoordination(t *testing.T) {
	gatedHandlePublish(t)
	body := strings.Repeat("0123456789abcdef", 16384) // 256 KB: several reads
	run := func(t *testing.T, act func(a *App, j *Job, cancel context.CancelFunc, read int64)) (*App, *Job, string, error, string) {
		calls := 0
		linkStage = func(f *os.File, fin string) error {
			calls++
			if calls == 1 {
				return syscall.EXDEV
			}
			return linkStageNoReplace(f, fin)
		}
		a := testApp(t)
		dir := t.TempDir()
		f := openPart(t, dir, ".sail-lc.part", body)
		j := &Job{ID: "lc", Status: "downloading", Running: true, Total: int64(len(body))}
		a.state.Jobs = []*Job{j}
		final := filepath.Join(dir, "out.bin")
		ctx, cancel := context.WithCancel(context.Background())
		copyReadHook = func(read int64) {
			if read >= 65536 { // mid-copy: at least one chunk has been written to the stage
				act(a, j, cancel, read)
			}
		}
		t.Cleanup(func() { copyReadHook = nil; linkStage = linkStageNoReplace; cancel() })
		done := make(chan error, 1)
		go func() { done <- a.publishOrdinaryHandle(ctx, j, f, final) }()
		select {
		case e := <-done:
			return a, j, final, e, dir
		case <-time.After(10 * time.Second):
			t.Fatal("did not return")
			return nil, nil, "", nil, ""
		}
	}
	noStageBytes := func(t *testing.T, dir string) {
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			if strings.HasPrefix(en.Name(), ".sail-copy-") {
				if st, _ := os.Stat(filepath.Join(dir, en.Name())); st != nil && st.Size() != 0 {
					t.Fatal("copy stage kept its bytes")
				}
			}
		}
	}
	t.Run("cancel mid copy", func(t *testing.T) {
		_, j, final, e, dir := run(t, func(a *App, j *Job, cancel context.CancelFunc, _ int64) { cancel() })
		if e == nil {
			t.Fatal("published")
		}
		if _, e := os.Lstat(final); e == nil {
			t.Fatal("destination appeared")
		}
		if j.Status == "complete" {
			t.Fatal(j.Status)
		}
		noStageBytes(t, dir)
	})
	t.Run("pause then cancel handler status during copy", func(t *testing.T) {
		for _, st := range []string{"paused", "canceled"} {
			_, j, final, e, dir := run(t, func(a *App, j *Job, _ context.CancelFunc, _ int64) {
				a.mu.Lock() // the handler takes the lock the copy released
				j.Status = st
				a.mu.Unlock()
			})
			if e == nil || j.Status == "complete" {
				t.Fatal(st, "published", e)
			}
			if _, e := os.Lstat(final); e == nil {
				t.Fatal(st, "destination appeared")
			}
			noStageBytes(t, dir)
		}
	})
	t.Run("remove and resume are refused while the copy runs", func(t *testing.T) {
		var removeErr error
		a, j, final, e, _ := run(t, func(a *App, j *Job, _ context.CancelFunc, _ int64) {
			a.mu.Lock()
			removeErr = a.removeEntries(j.ID, false)
			a.mu.Unlock()
		})
		if e != nil || j.Status != "complete" {
			t.Fatal(e, j.Status)
		}
		if removeErr == nil {
			t.Fatal("remove was accepted during the copy window")
		}
		if len(a.state.Jobs) != 1 {
			t.Fatal("entry was removed")
		}
		if b, _ := os.ReadFile(final); string(b) != body {
			t.Fatal("published bytes differ")
		}
	})
}

// Pause/cancel during the join, or a failed publish, must not lose the downloaded segments: they stay checkpointed and the
// next attempt finishes the file from them without fetching the bytes again.
func TestOrdinaryHandleParallelJoinInterruptedKeepsSegmentsAndResumes(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("join-"), 1200000)
	var mu sync.Mutex
	var ranges []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rg := r.Header.Get("Range"); rg != "" && r.Method == "GET" {
			mu.Lock()
			ranges = append(ranges, rg)
			mu.Unlock()
		}
		w.Header().Set("ETag", "\"join\"")
		http.ServeContent(w, r, "join.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "jj", URL: s.URL, Name: "join.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	joinHook = func(i int) {
		if i == 2 {
			cancel() // pause or cancel arrives after two segments were copied into the join
		}
	}
	t.Cleanup(func() { joinHook = nil })
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	a.download(ctx, j)
	joinHook = nil
	if len(j.SegmentState) != 4 {
		t.Fatal("segments were not kept and checkpointed", len(j.SegmentState), j.Status, j.Error)
	}
	for _, c := range j.SegmentState {
		if st, e := os.Stat(c.Name); e != nil || st.Size() != c.Size || c.Size == 0 {
			t.Fatal("segment data lost", c.Name)
		}
	}
	mu.Lock()
	before := len(ranges)
	mu.Unlock()
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("resume after interrupted join failed", e, j.Status, j.Error)
	}
	mu.Lock()
	extra := len(ranges) - before
	mu.Unlock()
	if extra != 0 {
		t.Fatal("complete segments were fetched again", extra)
	}
}

type switchServer struct {
	mu      sync.Mutex
	data    []byte
	etag    string
	failAll bool
	failGet int // number of range GETs to answer with 500 before serving
	ranges  int
}

func (s *switchServer) set(data []byte, etag string, fail int) {
	s.mu.Lock()
	s.data, s.etag, s.failGet = data, etag, fail
	s.mu.Unlock()
}

func (s *switchServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		data, etag := s.data, s.etag
		fail := false
		if r.Method == "GET" && s.failAll {
			fail = true
		}
		if r.Method == "GET" && r.Header.Get("Range") != "" {
			s.ranges++
			if s.failGet > 0 {
				s.failGet--
				fail = true
			}
		}
		s.mu.Unlock()
		if fail {
			http.Error(w, "busy", 500)
			return
		}
		w.Header().Set("ETag", etag)
		http.ServeContent(w, r, "s.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	})
}

func pausedGatedParallel(t *testing.T, ss *switchServer, data []byte) (*App, *Job) {
	t.Helper()
	ss.set(data, "\"a\"", 0)
	srv := httptest.NewServer(ss.handler())
	t.Cleanup(srv.Close)
	a := testApp(t)
	a.state.Limit = 200000
	j := &Job{ID: "sw", URL: srv.URL, Name: "s.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(400 * time.Millisecond)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	<-done
	if len(j.SegmentState) == 0 || j.Done == 0 || j.Done >= int64(len(data)) {
		t.Fatal("pause did not leave checkpoints", j.Status, j.Done, len(j.SegmentState))
	}
	a.state.Limit = 0
	return a, j
}

// A's checkpoints must never be adopted into B, even when a B attempt fails before it opens any handle.
func TestOrdinaryHandleCheckpointBoundToRepresentation(t *testing.T) {
	gatedHandlePublish(t)
	dataA := bytes.Repeat([]byte("AAAAAAA"), 600000)
	dataB := bytes.Repeat([]byte("BBBBBBB"), 600000)
	ss := &switchServer{}
	a, j := pausedGatedParallel(t, ss, dataA)
	oldNames := []string{}
	for _, c := range j.SegmentState {
		oldNames = append(oldNames, c.Name)
	}
	ss.set(dataB, "\"b\"", 0)
	ss.mu.Lock()
	ss.failAll = true // B: every GET fails, so this attempt opens no segment handle
	ss.mu.Unlock()
	j.Status = "downloading"
	a.download(context.Background(), j)
	for _, c := range j.SegmentState {
		if c.ETag != "\"b\"" {
			t.Fatal("A checkpoint survived into a B attempt", c.ETag)
		}
	}
	ss.mu.Lock()
	ss.failAll = false
	ss.mu.Unlock()
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, dataB) || j.Status != "complete" {
		t.Fatal("B retry mixed in A bytes or failed", e, j.Status, j.Error)
	}
	for _, n := range oldNames {
		found := false
		for _, l := range j.Leftovers {
			found = found || l == n
		}
		if !found {
			t.Fatal("A segment not listed", n)
		}
		if st, e := os.Stat(n); e != nil || st.Size() == 0 {
			t.Fatal("A segment was touched", n)
		}
	}
}

// A transient refusal falls back to one stream without erasing the verified segments.
func TestOrdinaryHandleTransientRangeRefusalKeepsSegments(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("CCCCCCC"), 600000)
	ss := &switchServer{}
	a, j := pausedGatedParallel(t, ss, data)
	n := len(j.SegmentState)
	srv := j.URL
	_ = srv
	// 200 instead of 206 on a range request: mimic with a server that ignores Range
	ign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"a\"")
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == "HEAD" {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			return
		}
		w.Write(data)
	}))
	defer ign.Close()
	j.URL = ign.URL
	j.Status = "downloading"
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatal(j.Status, j.Error)
	}
	if n == 0 {
		t.Fatal("no checkpoints to keep")
	}
	listed := 0
	for _, l := range j.Leftovers {
		if st, e := os.Stat(l); e == nil && st.Size() > 0 {
			listed++
		}
	}
	if listed == 0 {
		t.Fatal("verified segments were erased or lost on a transient refusal", j.Leftovers)
	}
}

// A failed publish keeps the join and the segments; the next attempt rejoins without fetching again.
func TestOrdinaryHandleFailedPublishRejoinsFromSegments(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("DDDDDDD"), 600000)
	ss := &switchServer{}
	ss.set(data, "\"d\"", 0)
	srv := httptest.NewServer(ss.handler())
	defer srv.Close()
	a := testApp(t)
	j := &Job{ID: "fp", URL: srv.URL, Name: "fp.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	linkStage = func(f *os.File, final string) error { return syscall.EACCES }
	t.Cleanup(func() { linkStage = linkStageNoReplace })
	a.download(context.Background(), j)
	if j.Status == "complete" {
		t.Fatal("published despite the failure")
	}
	if len(j.SegmentState) == 0 {
		t.Fatal("segments not kept after a failed publish")
	}
	joinListed := false
	for _, l := range j.Leftovers {
		if strings.Contains(l, ".sail-") && !strings.Contains(l, ".segment-") {
			joinListed = true
		}
	}
	if !joinListed {
		t.Fatal("retained join is not listed", j.Leftovers)
	}
	ss.mu.Lock()
	before := ss.ranges
	ss.mu.Unlock()
	linkStage = linkStageNoReplace
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("rejoin failed", e, j.Status, j.Error)
	}
	ss.mu.Lock()
	extra := ss.ranges - before
	ss.mu.Unlock()
	if extra != 0 {
		t.Fatal("segments were fetched again", extra)
	}
}

func pausedSingleStream(t *testing.T, data []byte) (*App, *Job, *switchServer, string) {
	t.Helper()
	gatedHandlePublish(t)
	ss := &switchServer{}
	ss.set(data, "\"s1\"", 0)
	srv := httptest.NewServer(ss.handler())
	t.Cleanup(srv.Close)
	a := testApp(t)
	a.state.Limit = 150000
	j := &Job{ID: "ps", URL: srv.URL, Name: "ps.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(700 * time.Millisecond)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	<-done
	_, part := a.paths(j)
	if j.PartState == nil || j.PartState.Size == 0 || j.PartState.Size >= int64(len(data)) {
		t.Fatal("pause left no usable checkpoint", j.PartState, j.Done)
	}
	a.state.Limit = 0
	return a, j, ss, part
}

func TestOrdinaryHandleSingleStreamResumesVerifiedPart(t *testing.T) {
	data := bytes.Repeat([]byte("single-"), 90000) // 630 KB: below the parallel threshold
	a, j, ss, _ := pausedSingleStream(t, data)
	ss.mu.Lock()
	ss.ranges = 0
	ss.mu.Unlock()
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("resume mismatch", e, j.Status, j.Error)
	}
	if j.LoginRetryGuard {
		t.Fatal("verified part was abandoned instead of continued")
	}
	ss.mu.Lock()
	r := ss.ranges
	ss.mu.Unlock()
	if r == 0 {
		t.Fatal("the part was not continued with a range request")
	}
	if j.PartState != nil {
		t.Fatal("checkpoint kept after completion")
	}
}

// Bytes after the checkpoint (a restart, or a substituted file with the same prefix) are nobody's proven data: the file
// stays exactly as found, is listed, and the download continues from a verified copy of the prefix on a fresh stage.
func TestOrdinaryHandleSingleStreamForeignTailIsPreserved(t *testing.T) {
	data := bytes.Repeat([]byte("single-"), 90000)
	a, j, _, part := pausedSingleStream(t, data)
	fh, e := os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		t.Fatal(e)
	}
	fh.WriteString("FOREIGN-TAIL-AFTER-CHECKPOINT")
	fh.Close()
	before, _ := os.ReadFile(part)
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("download wrong", e, j.Status, j.Error)
	}
	if after, e := os.ReadFile(part); e != nil || !bytes.Equal(after, before) {
		t.Fatal("the file with a foreign tail was modified or removed")
	}
	listed := false
	for _, l := range j.Leftovers {
		listed = listed || l == part
	}
	if !listed {
		t.Fatal("original not listed", j.Leftovers)
	}
	if j.LoginRetryGuard {
		t.Fatal("verified prefix was not reused")
	}
}

// The same ETag on another address is another resource.
func TestOrdinaryHandleSingleStreamAndSegmentsRefuseOtherResourceWithSameETag(t *testing.T) {
	for _, parallel := range []bool{false, true} {
		var a *App
		var j *Job
		var data, other []byte
		if parallel {
			data = bytes.Repeat([]byte("AAAAAAA"), 600000)
			other = bytes.Repeat([]byte("ZZZZZZZ"), 600000)
			a, j = pausedGatedParallel(t, &switchServer{}, data)
		} else {
			data = bytes.Repeat([]byte("single-"), 90000)
			other = bytes.Repeat([]byte("OTHER--"), 90000)
			a, j, _, _ = pausedSingleStream(t, data)
		}
		etag := "\"s1\""
		if parallel {
			etag = "\"a\""
		}
		oss := &switchServer{}
		oss.set(other, etag, 0)
		osrv := httptest.NewServer(oss.handler())
		defer osrv.Close()
		j.URL = osrv.URL + "/different-resource"
		j.Status = "downloading"
		a.download(context.Background(), j)
		f, _ := a.paths(j)
		if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, other) || j.Status != "complete" {
			t.Fatal("parallel", parallel, "mixed bytes of two resources", e, j.Status, j.Error)
		}
	}
}

// Quit and start again: the state file carries the checkpoints, and the same proof rules apply to the new process.
func TestOrdinaryHandleRestartContinuesVerifiedAndRefusesChanged(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("restart"), 90000)
	ss := &switchServer{}
	ss.set(data, "\"r1\"", 0)
	srv := httptest.NewServer(ss.handler())
	defer srv.Close()
	dir := t.TempDir()
	folder := filepath.Join(t.TempDir(), "files")
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Folder, a.state.Limit = folder, 150000
	a.host, a.token = "127.0.0.1:12345", "abc"
	j := &Job{ID: "rs", URL: srv.URL, Name: "rs.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(700 * time.Millisecond)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	<-done
	if j.PartState == nil {
		t.Fatal("no checkpoint")
	}
	a2, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	a2.state.Folder = folder
	a2.host, a2.token = "127.0.0.1:12345", "abc"
	if len(a2.state.Jobs) != 1 || a2.state.Jobs[0].PartState == nil {
		t.Fatal("checkpoint was not persisted")
	}
	j2 := a2.state.Jobs[0]
	j2.Status = "downloading"
	a2.download(context.Background(), j2)
	f, _ := a2.paths(j2)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j2.Status != "complete" || j2.LoginRetryGuard {
		t.Fatal("restart did not continue", e, j2.Status, j2.Error, j2.LoginRetryGuard)
	}
}

func TestOrdinaryHandleSingleStreamRefusesTamperedForeignAndLinkedPart(t *testing.T) {
	data := bytes.Repeat([]byte("single-"), 90000)
	for _, mode := range []string{"tampered", "foreign", "symlink"} {
		a, j, _, part := pausedSingleStream(t, data)
		var want []byte
		switch mode {
		case "tampered":
			b, _ := os.ReadFile(part)
			b[3] ^= 0xff
			os.WriteFile(part, b, 0600)
			want = b
		case "foreign":
			j.PartState = nil // no proof the file at this name is ours
			b, _ := os.ReadFile(part)
			want = b
		case "symlink":
			target := filepath.Join(t.TempDir(), "victim")
			os.WriteFile(target, []byte("victim"), 0600)
			os.Remove(part)
			os.Symlink(target, part)
			want = []byte("victim")
			part = target
		}
		j.Status = "downloading"
		a.download(context.Background(), j)
		f, _ := a.paths(j)
		if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
			t.Fatal(mode, "download wrong", e, j.Status, j.Error)
		}
		if after, _ := os.ReadFile(part); !bytes.Equal(after, want) {
			t.Fatal(mode, "the existing file was modified")
		}
		if mode != "symlink" {
			listed := false
			for _, l := range j.Leftovers {
				listed = listed || strings.HasSuffix(l, ".part")
			}
			if !listed {
				t.Fatal(mode, "existing file not listed", j.Leftovers)
			}
		}
	}
}

// A crash leaves no stop record, so the 2-second periodic checkpoint must already exist while the transfer runs.
func TestOrdinaryHandlePeriodicPartCheckpointWhileRunning(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("periodic"), 90000)
	ss := &switchServer{}
	ss.set(data, "\"p1\"", 0)
	srv := httptest.NewServer(ss.handler())
	defer srv.Close()
	a := testApp(t)
	a.state.Limit = 100000
	j := &Job{ID: "pp", URL: srv.URL, Name: "pp.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(3200 * time.Millisecond)
	a.mu.Lock()
	cp := j.PartState
	a.mu.Unlock()
	if cp == nil || cp.Size == 0 || cp.URL != srv.URL || cp.ETag != "\"p1\"" {
		t.Fatal("no periodic checkpoint while running", cp)
	}
	cancel()
	<-done
}

// A segment longer than its checkpoint (bytes after the last record) keeps its original untouched; the verified prefix is
// copied to a fresh segment and the download continues from it.
func TestOrdinaryHandleSegmentForeignTailPreservedAndPrefixReused(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("AAAAAAA"), 600000)
	ss := &switchServer{}
	a, j := pausedGatedParallel(t, ss, data)
	victim := j.SegmentState[0]
	fh, e := os.OpenFile(victim.Name, os.O_WRONLY|os.O_APPEND, 0600)
	if e != nil {
		t.Fatal(e)
	}
	fh.WriteString("TAIL-NOBODY-PROVED")
	fh.Close()
	before, _ := os.ReadFile(victim.Name)
	ss.mu.Lock()
	ss.ranges = 0
	ss.mu.Unlock()
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("download wrong", e, j.Status, j.Error)
	}
	if after, e := os.ReadFile(victim.Name); e != nil || !bytes.Equal(after, before) {
		t.Fatal("segment with a tail was modified or removed")
	}
	listed := false
	for _, l := range j.Leftovers {
		listed = listed || l == victim.Name
	}
	if !listed {
		t.Fatal("original not listed")
	}
}

func TestOrdinaryHandlePeriodicSegmentCheckpointWhileRunning(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("seg-per"), 600000)
	ss := &switchServer{}
	ss.set(data, "\"sp\"", 0)
	srv := httptest.NewServer(ss.handler())
	defer srv.Close()
	a := testApp(t)
	a.state.Limit = 400000
	j := &Job{ID: "sp", URL: srv.URL, Name: "sp.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(3500 * time.Millisecond)
	a.mu.Lock()
	n := len(j.SegmentState)
	a.mu.Unlock()
	if n == 0 {
		t.Fatal("no periodic segment checkpoint while running")
	}
	cancel()
	<-done
}

// ctxServer serves different bytes (same size, same ETag) depending on the redirect target, the Referer or the login, so a
// checkpoint taken under one context must never be continued under another.
type ctxServer struct {
	mu     sync.Mutex
	target string
	byKey  map[string][]byte
}

func (c *ctxServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		target := c.target
		c.mu.Unlock()
		if r.URL.Path == "/file" && target != "" {
			http.Redirect(w, r, target, 302)
			return
		}
		key := r.URL.Path
		if strings.HasPrefix(key, "/blob") {
			key = r.URL.RequestURI()
		} else if u, _, ok := r.BasicAuth(); ok {
			key = "user:" + u
		} else if strings.HasPrefix(r.Referer(), "http://a.") {
			key = "ref:a"
		} else {
			key = "ref:other"
		}
		data := c.byKey[key]
		w.Header().Set("ETag", "\"same\"")
		http.ServeContent(w, r, "x.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	})
}

func pauseAfter(a *App, j *Job, d time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	time.Sleep(d)
	a.mu.Lock()
	j.Status = "paused"
	a.mu.Unlock()
	cancel()
	<-done
}

func ctxChangeCase(t *testing.T, parallel bool, setup func(c *ctxServer, a *App, srvURL string) *Job, change func(c *ctxServer, j *Job), want string, dataFor func(string) []byte) {
	t.Helper()
	gatedHandlePublish(t)
	size := 90000
	limit := int64(150000)
	if parallel {
		size, limit = 600000, 200000
	}
	mk := func(b string) []byte { return bytes.Repeat([]byte(b), size) }
	_ = mk
	c := &ctxServer{byKey: map[string][]byte{
		"/blob1": mk("ONE-AAA"), "/blob2": mk("TWO-BBB"), "ref:a": mk("REF-AAA"), "ref:other": mk("REF-BBB"),
		"user:bob": mk("BOB-AAA"), "user:alice": mk("ALI-BBB"),
		"/blob?v=1": mk("QRY-111"), "/blob?v=2": mk("QRY-222"),
	}}
	srv := httptest.NewServer(c.handler())
	defer srv.Close()
	a := testApp(t)
	a.state.Limit = limit
	j := setup(c, a, srv.URL)
	a.state.Jobs = []*Job{j}
	pauseAfter(a, j, 700*time.Millisecond)
	if j.PartState == nil && len(j.SegmentState) == 0 {
		t.Fatal("pause left no checkpoint", j.Done)
	}
	a.state.Limit = 0
	change(c, j)
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	got, e := os.ReadFile(f)
	if e != nil || j.Status != "complete" || !bytes.Equal(got, c.byKey[want]) {
		t.Fatal("bytes of two contexts were mixed or download failed", parallel, e, j.Status, j.Error)
	}
}

func TestOrdinaryHandleRedirectTargetChangeIsNotContinued(t *testing.T) {
	for _, par := range []bool{false, true} {
		ctxChangeCase(t, par, func(c *ctxServer, a *App, u string) *Job {
			c.target = "/blob1"
			return &Job{ID: "rd", URL: u + "/file", Name: "rd.bin", Status: "downloading"}
		}, func(c *ctxServer, j *Job) { c.mu.Lock(); c.target = "/blob2"; c.mu.Unlock() }, "/blob2", nil)
	}
}

func TestOrdinaryHandleRequestContextChangeIsNotContinued(t *testing.T) {
	for _, par := range []bool{false, true} {
		ctxChangeCase(t, par, func(c *ctxServer, a *App, u string) *Job {
			return &Job{ID: "rf", URL: u + "/plain", Name: "rf.bin", Status: "downloading", Referrer: "http://a.example/page"}
		}, func(c *ctxServer, j *Job) { j.Referrer = "http://b.example/page" }, "ref:other", nil)
	}
}

func TestOrdinaryHandleCredentialChangeIsNotContinued(t *testing.T) {
	gatedHandlePublish(t)
	for _, par := range []bool{false, true} {
		size, limit := 90000, int64(150000)
		if par {
			size, limit = 600000, 200000
		}
		c := &ctxServer{byKey: map[string][]byte{
			"user:bob": bytes.Repeat([]byte("BOB-AAA"), size), "user:alice": bytes.Repeat([]byte("ALI-BBB"), size),
		}}
		srv := httptest.NewTLSServer(c.handler())
		trustServers(t, srv)
		a := credTestApp(t)
		a.state.Limit = limit
		bob, _ := a.credentialStore().Add(srv.URL, "bob", []byte("s3cretPASS"))
		alice, _ := a.credentialStore().Add(srv.URL, "alice", []byte("otherPASS1"))
		j := credJob(a, srv.URL, "/plain", "cr", bob.ID)
		pauseAfter(a, j, 700*time.Millisecond)
		if j.PartState == nil && len(j.SegmentState) == 0 {
			t.Fatal("pause left no checkpoint", j.Done)
		}
		a.state.Limit = 0
		j.CredentialID = alice.ID
		j.Status = "downloading"
		a.download(context.Background(), j)
		f, _ := a.paths(j)
		got, e := os.ReadFile(f)
		if e != nil || j.Status != "complete" || !bytes.Equal(got, c.byKey["user:alice"]) {
			t.Fatal("bytes of two logins were mixed or download failed", par, e, j.Status, j.Error)
		}
		srv.Close()
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	filepath.WalkDir(from, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return nil
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0700)
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return nil
		}
		return os.WriteFile(dst, b, 0600)
	})
}

// Crash model without sleeps in the assertions: the server sends bytes in steps and waits, the test polls for the
// persisted checkpoint, snapshots the state file and the files exactly as they are on disk (the part is longer than its
// checkpoint, as after a real crash), and a new App continues from that snapshot.
func TestOrdinaryHandleCrashSnapshotRecoversVerifiedPrefixAndKeepsTail(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("crash-!"), 90000) // 630 KB
	var mu sync.Mutex
	stage := "stream" // stream: stalled body; normal: ordinary ranged service
	release := make(chan struct{})
	reached := make(chan int, 4)
	proceed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		mode := stage
		mu.Unlock()
		w.Header().Set("ETag", "\"crash\"")
		if mode == "normal" || r.Header.Get("Range") != "" || r.Method == "HEAD" {
			http.ServeContent(w, r, "c.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Accept-Ranges", "bytes")
		fl := w.(http.Flusher)
		w.Write(data[:100000])
		fl.Flush()
		time.Sleep(2300 * time.Millisecond) // makes the next write find a checkpoint due
		w.Write(data[100000:105000])
		fl.Flush()
		reached <- 1
		<-proceed // test: the checkpoint is persisted
		w.Write(data[105000:108000])
		fl.Flush()
		reached <- 2
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	dir, folder := t.TempDir(), filepath.Join(t.TempDir(), "files")
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Folder = folder
	a.host, a.token = "127.0.0.1:12345", "abc"
	j := &Job{ID: "cr", URL: srv.URL, Name: "cr.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	defer func() { close(release); cancel(); <-done }()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 400; i++ {
			if ok() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		a.mu.Lock()
		t.Fatal("timed out waiting for", what, j.Status, j.Done, j.PartState, j.Error)
	}
	if v := <-reached; v != 1 {
		t.Fatal(v)
	}
	waitFor("checkpoint of the first 105000 bytes", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return j.PartState != nil && j.PartState.Size == 105000
	})
	close(proceed)
	if v := <-reached; v != 2 {
		t.Fatal(v)
	}
	waitFor("the unrecorded tail on disk", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return j.Done == 108000 })
	// Crash: capture exactly what is persisted.
	stateBytes, e := os.ReadFile(filepath.Join(dir, "state.json"))
	if e != nil {
		t.Fatal(e)
	}
	dir2, folder2 := t.TempDir(), filepath.Join(t.TempDir(), "files")
	copyTree(t, folder, folder2)
	os.WriteFile(filepath.Join(dir2, "state.json"), stateBytes, 0600)
	mu.Lock()
	stage = "normal"
	mu.Unlock()
	a2, e := newApp(dir2)
	if e != nil {
		t.Fatal(e)
	}
	a2.state.Folder = folder2
	a2.host, a2.token = "127.0.0.1:12345", "abc"
	j2 := a2.state.Jobs[0]
	cp := j2.PartState
	if cp == nil || cp.Size != 105000 {
		t.Fatal("persisted checkpoint missing or not the verified 105000 bytes", cp)
	}
	_, part2 := a2.paths(j2)
	snap, e := os.ReadFile(part2)
	if e != nil || int64(len(snap)) <= cp.Size {
		t.Fatal("snapshot has no unrecorded tail", e, len(snap))
	}
	if fmt.Sprintf("%x", sha256.Sum256(snap[:cp.Size])) != cp.SHA256 {
		t.Fatal("persisted prefix does not match its own checkpoint hash")
	}
	j2.Status = "downloading"
	a2.download(context.Background(), j2)
	f, _ := a2.paths(j2)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j2.Status != "complete" || j2.LoginRetryGuard {
		t.Fatal("recovery failed", e, j2.Status, j2.Error, j2.LoginRetryGuard)
	}
	if after, e := os.ReadFile(part2); e != nil || !bytes.Equal(after, snap) {
		t.Fatal("the crashed part (with its tail) was modified")
	}
	listed := false
	for _, l := range j2.Leftovers {
		listed = listed || l == part2
	}
	if !listed {
		t.Fatal("crashed part not listed", j2.Leftovers)
	}
}

// The query names content: the same path with another query is another resource.
func TestOrdinaryHandleRedirectQueryChangeIsNotContinued(t *testing.T) {
	for _, par := range []bool{false, true} {
		ctxChangeCase(t, par, func(c *ctxServer, a *App, u string) *Job {
			c.target = "/blob?v=1"
			return &Job{ID: "rq", URL: u + "/file", Name: "rq.bin", Status: "downloading"}
		}, func(c *ctxServer, j *Job) { c.mu.Lock(); c.target = "/blob?v=2"; c.mu.Unlock() }, "/blob?v=2", nil)
	}
}

// A credential record replaced under the same reference changes the bind; no secret is stored in it. Saved logins cannot
// be edited in place (a duplicate origin and user is refused), so a changed password means a new reference.
func TestCredentialFingerprintChangesWhenRecordChangesAndHoldsNoSecret(t *testing.T) {
	a := credTestApp(t)
	one, e := a.credentialStore().Add("https://example.test", "bob", []byte("firstSECRET1"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e := a.credentialStore().Add("https://example.test", "bob", []byte("secondSECRET")); e == nil {
		t.Fatal("a saved login was replaced in place")
	}
	s := a.credentialStore()
	fp := s.Fingerprint(one.ID)
	if fp == "" || fp == "missing" || strings.Contains(fp, "firstSECRET1") {
		t.Fatal(fp)
	}
	if s.Fingerprint(one.ID) != fp {
		t.Fatal("fingerprint is not stable")
	}
	recs, e := s.load()
	if e != nil || len(recs) != 1 {
		t.Fatal(e)
	}
	recs[0].Sealed = recs[0].Sealed[:len(recs[0].Sealed)-4] + "AAAA" // the protected blob changed under the same id
	if e := s.save(recs); e != nil {
		t.Fatal(e)
	}
	if s.Fingerprint(one.ID) == fp {
		t.Fatal("fingerprint did not change with the record")
	}
	if s.Fingerprint("nope") != "missing" {
		t.Fatal("missing record not distinct")
	}
	u, _ := url.Parse("https://example.test/f")
	j := &Job{CredentialID: one.ID}
	b2 := a.requestBind(j, u)
	recs[0].Sealed = "AAAA"
	s.save(recs)
	if a.requestBind(j, u) == b2 {
		t.Fatal("bind did not follow the credential record")
	}
}

// HEAD is answered in place, but the ranged GETs are redirected to other content with the same ETag and size. The bind
// taken from the HEAD must be checked on every segment response, or those bytes would be joined into the file.
func TestOrdinaryHandleSegmentResponseFromOtherTargetThanHeadIsRefused(t *testing.T) {
	gatedHandlePublish(t)
	size := 600000
	main := bytes.Repeat([]byte("HEAD-OK"), size)
	other := bytes.Repeat([]byte("SWAPPED"), size)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", "\"same\"")
		switch {
		case r.URL.Path == "/other":
			http.ServeContent(w, r, "o.bin", time.Unix(1700000000, 0), bytes.NewReader(other))
		case r.Method == "GET" && r.Header.Get("Range") != "":
			http.Redirect(w, r, "/other", 302)
		default:
			http.ServeContent(w, r, "m.bin", time.Unix(1700000000, 0), bytes.NewReader(main))
		}
	}))
	defer srv.Close()
	a := testApp(t)
	j := &Job{ID: "hm", URL: srv.URL + "/file", Name: "hm.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e == nil && bytes.Contains(got, []byte("SWAPPED")) {
		t.Fatal("bytes from another target were published")
	}
	// Identity could not be established across ranges, so the transfer falls back to one stream. It may finish, but only
	// with the bytes of the address that was asked for, never with the redirected ones.
	if j.Status == "complete" {
		if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, main) {
			t.Fatal("completed with bytes that are not the requested resource's", e)
		}
	}
}

// Segment crash model without sleeps in the assertions (see the part version): every range stalls after a step, the
// test polls for the persisted checkpoints, lets unrecorded bytes land, snapshots disk and state, and a new App recovers.
func TestOrdinaryHandleSegmentCrashSnapshotRecoversVerifiedPrefixes(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("segcrash"), 600000) // 4.8 MB, 4 segments
	var mu sync.Mutex
	normal := false
	release := make(chan struct{})
	reached := make(chan int, 16)
	proceed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n := normal
		mu.Unlock()
		w.Header().Set("ETag", "\"sc\"")
		rg := r.Header.Get("Range")
		if n || rg == "" || r.Method == "HEAD" {
			http.ServeContent(w, r, "s.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
			return
		}
		var s, e int64
		fmt.Sscanf(rg, "bytes=%d-%d", &s, &e)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s, e, len(data)))
		w.Header().Set("Content-Length", strconv.FormatInt(e-s+1, 10))
		w.WriteHeader(206)
		fl := w.(http.Flusher)
		w.Write(data[s : s+50000])
		fl.Flush()
		time.Sleep(2300 * time.Millisecond)
		w.Write(data[s+50000 : s+51000])
		fl.Flush()
		reached <- 1
		<-proceed
		w.Write(data[s+51000 : s+51700])
		fl.Flush()
		reached <- 2
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	dir, folder := t.TempDir(), filepath.Join(t.TempDir(), "files")
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Folder = folder
	a.host, a.token = "127.0.0.1:12345", "abc"
	j := &Job{ID: "sc", URL: srv.URL, Name: "sc.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.download(ctx, j); done <- true }()
	defer func() { close(release); cancel(); <-done }()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 400; i++ {
			if ok() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("timed out waiting for", what)
	}
	for i := 0; i < 4; i++ {
		if v := <-reached; v != 1 {
			t.Fatal(v)
		}
	}
	waitFor("four persisted segment checkpoints of 51000 bytes", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		if len(j.SegmentState) != 4 {
			return false
		}
		for _, c := range j.SegmentState {
			if c.Size != 51000 {
				return false
			}
		}
		return true
	})
	close(proceed)
	for i := 0; i < 4; i++ {
		if v := <-reached; v != 2 {
			t.Fatal(v)
		}
	}
	waitFor("unrecorded tails on disk", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return j.Done == 4*51700 })
	stateBytes, e := os.ReadFile(filepath.Join(dir, "state.json"))
	if e != nil {
		t.Fatal(e)
	}
	dir2, folder2 := t.TempDir(), filepath.Join(t.TempDir(), "files")
	copyTree(t, folder, folder2)
	os.WriteFile(filepath.Join(dir2, "state.json"), stateBytes, 0600)
	mu.Lock()
	normal = true
	mu.Unlock()
	a2, e := newApp(dir2)
	if e != nil {
		t.Fatal(e)
	}
	a2.state.Folder = folder2
	a2.host, a2.token = "127.0.0.1:12345", "abc"
	j2 := a2.state.Jobs[0]
	if len(j2.SegmentState) != 4 {
		t.Fatal("persisted segment checkpoints missing", len(j2.SegmentState))
	}
	snaps := map[string][]byte{}
	for _, c := range j2.SegmentState {
		b, e := os.ReadFile(c.Name)
		if e != nil || int64(len(b)) <= c.Size || fmt.Sprintf("%x", sha256.Sum256(b[:c.Size])) != c.SHA256 {
			t.Fatal("persisted prefix does not match its checkpoint, or no unrecorded tail", c.Name, e, len(b))
		}
		snaps[c.Name] = b
	}
	j2.Status = "downloading"
	a2.download(context.Background(), j2)
	f, _ := a2.paths(j2)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j2.Status != "complete" {
		t.Fatal("recovery failed", e, j2.Status, j2.Error)
	}
	for name, b := range snaps {
		if after, e := os.ReadFile(name); e != nil || !bytes.Equal(after, b) {
			t.Fatal("crashed segment was modified", name)
		}
	}
}

// A checkpoint that cannot be written must not be presented as resumable.
func TestOrdinaryHandleCheckpointSaveFailureIsReportedOnTheJob(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("single-"), 90000)
	ss := &switchServer{}
	ss.set(data, "\"w1\"", 0)
	srv := httptest.NewServer(ss.handler())
	defer srv.Close()
	a := testApp(t)
	a.dir = filepath.Join(t.TempDir(), "missing", "nested") // every state save fails from here on
	a.state.Limit = 150000
	j := &Job{ID: "sf", URL: srv.URL, Name: "sf.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	pauseAfter(a, j, 700*time.Millisecond)
	if j.ResumeWarning == "" {
		t.Fatal("a failed checkpoint save was not reported")
	}
}

// If saving fails while a longer-than-checkpoint part is being recovered, nothing may point at the new stage and the job
// record must be exactly as before; the original file stays as found and the new stage is left empty.
func TestOrdinaryHandleAdoptionSaveFailureRollsBackCompletely(t *testing.T) {
	data := bytes.Repeat([]byte("single-"), 90000)
	a, j, _, part := pausedSingleStream(t, data)
	fh, _ := os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0600)
	fh.WriteString("TAIL")
	fh.Close()
	before, _ := os.ReadFile(part)
	salt, state, left := j.StageSalt, *j.PartState, append([]string(nil), j.Leftovers...)
	a.dir = filepath.Join(t.TempDir(), "missing", "nested")
	j.Status = "downloading"
	a.download(context.Background(), j)
	if j.Status == "complete" {
		t.Fatal("completed although the recovery could not be recorded")
	}
	if j.StageSalt != salt || j.PartState == nil || *j.PartState != state || len(j.Leftovers) != len(left) {
		t.Fatal("job record was not rolled back", j.StageSalt, j.PartState, j.Leftovers)
	}
	if after, _ := os.ReadFile(part); !bytes.Equal(after, before) {
		t.Fatal("original changed")
	}
	ents, _ := os.ReadDir(filepath.Dir(part))
	for _, en := range ents {
		if strings.HasPrefix(en.Name(), ".sail-") && en.Name() != filepath.Base(part) {
			if st, _ := os.Stat(filepath.Join(filepath.Dir(part), en.Name())); st != nil && st.Size() != 0 {
				t.Fatal("a non-empty stage was left behind", en.Name())
			}
		}
	}
}

// Every request gets a new signed redirect: ranges cannot prove one identity, so the transfer must fall back to a single
// stream and finish with the right bytes. A later resume cannot prove identity either: data is kept, listed, and the
// transfer restarts on a fresh stage. These limits are explicit.
func rotatingServer(data []byte) (*httptest.Server, *int32) {
	var n int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			http.Redirect(w, r, fmt.Sprintf("/blob?sig=%d", atomic.AddInt32(&n, 1)), 302)
			return
		}
		w.Header().Set("ETag", "\"rot\"")
		http.ServeContent(w, r, "r.bin", time.Unix(1700000000, 0), bytes.NewReader(data))
	})), &n
}

func TestOrdinaryHandleRotatingSignedRedirectFallsBackToSingleStreamAndKeepsData(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("rotate-"), 700000) // 4.9 MB: parallel is attempted
	srv, _ := rotatingServer(data)
	defer srv.Close()
	a := testApp(t)
	j := &Job{ID: "ro", URL: srv.URL + "/file", Name: "ro.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("no functional fallback", e, j.Status, j.Error)
	}
}

func TestOrdinaryHandleRotatingSignedRedirectResumeRestartsAndKeepsData(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("rotate-"), 90000) // 630 KB: single stream
	srv, _ := rotatingServer(data)
	defer srv.Close()
	a := testApp(t)
	a.state.Limit = 150000
	j := &Job{ID: "rr", URL: srv.URL + "/file", Name: "rr.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	pauseAfter(a, j, 700*time.Millisecond)
	_, part := a.paths(j)
	before, e := os.ReadFile(part)
	if e != nil || len(before) == 0 || j.PartState == nil {
		t.Fatal("no kept part", e)
	}
	a.state.Limit = 0
	j.Status = "downloading"
	a.download(context.Background(), j)
	f, _ := a.paths(j)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j.Status != "complete" {
		t.Fatal("restart failed", e, j.Status, j.Error)
	}
	if after, e := os.ReadFile(part); e != nil || !bytes.Equal(after, before) {
		t.Fatal("kept data was modified")
	}
	listed := false
	for _, l := range j.Leftovers {
		listed = listed || l == part
	}
	if !listed || !j.LoginRetryGuard {
		t.Fatal("the limitation is not explicit in the record", listed, j.LoginRetryGuard)
	}
}

// ResumeWarning: one save, no stale warning on disk after a later success, none after completion or restart.
func TestOrdinaryHandleResumeWarningLifecycle(t *testing.T) {
	gatedHandlePublish(t)
	data := bytes.Repeat([]byte("single-"), 90000)
	ss := &switchServer{}
	ss.set(data, "\"wl\"", 0)
	srv := httptest.NewServer(ss.handler())
	defer srv.Close()
	dir := t.TempDir()
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	a.state.Folder = filepath.Join(t.TempDir(), "files")
	a.host, a.token = "127.0.0.1:12345", "abc"
	a.state.Limit = 150000
	j := &Job{ID: "wl", URL: srv.URL, Name: "wl.bin", Status: "downloading"}
	a.state.Jobs = []*Job{j}
	a.dir = filepath.Join(t.TempDir(), "missing", "nested")
	pauseAfter(a, j, 700*time.Millisecond)
	if j.ResumeWarning == "" {
		t.Fatal("no warning after a failed save")
	}
	a.dir = dir // saving works again
	a.state.Limit = 0
	j.Status = "downloading"
	a.download(context.Background(), j)
	if j.Status != "complete" || j.ResumeWarning != "" || j.PartState != nil {
		t.Fatal("stale resume data after completion", j.Status, j.ResumeWarning, j.PartState)
	}
	b, e := os.ReadFile(filepath.Join(dir, "state.json"))
	if e != nil || strings.Contains(string(b), "\"ResumeWarning\"") || strings.Contains(string(b), "\"PartState\"") {
		t.Fatal("stale warning or checkpoint on disk", e, string(b))
	}
	a2, e := newApp(dir)
	if e != nil || len(a2.state.Jobs) != 1 || a2.state.Jobs[0].ResumeWarning != "" {
		t.Fatal("warning came back after restart", e)
	}
}

// What the UI reads must not carry resume proof (hashes, binding digests, local file names); the saved state does.
func TestResumeProofStaysOutOfTheUIStateAndHasNoCredentialMaterial(t *testing.T) {
	a := credTestApp(t)
	v, _ := a.credentialStore().Add("https://example.test", "bob", []byte("hunter2-SECRET"))
	j := &Job{ID: "sv", URL: "https://example.test/f", Name: "f.bin", Status: "paused", CredentialID: v.ID}
	u, _ := url.Parse("https://example.test/f")
	bind := a.requestBind(j, u)
	j.PartState = &PartCheckpoint{Name: "/x/.sail-sv.part", Size: 10, SHA256: strings.Repeat("ab", 32), URL: j.URL, Bind: bind}
	j.SegmentState = []SegmentCheckpoint{{Index: 0, Name: "/x/seg", Size: 1, SHA256: strings.Repeat("cd", 32), Bind: bind}}
	a.state.Jobs = []*Job{j}
	ui, _ := json.Marshal(a.syncSafeState())
	for _, bad := range []string{bind, strings.Repeat("ab", 32), strings.Repeat("cd", 32), "hunter2", a.credentialStore().Fingerprint(v.ID), "PartState", "SegmentState"} {
		if strings.Contains(string(ui), bad) {
			t.Fatal("UI state carries resume proof or credential-derived material", bad[:8])
		}
	}
	if a.state.Jobs[0].PartState == nil {
		t.Fatal("the saved state lost its checkpoint")
	}
	saved, _ := json.Marshal(a.state)
	if strings.Contains(string(saved), "hunter2") || strings.Contains(string(saved), a.credentialStore().Fingerprint(v.ID)) {
		t.Fatal("saved state carries a secret or the raw fingerprint")
	}
}

func TestUIStateShowsLeftoverCountNotPathsOrSalt(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "lo", URL: "https://example.test/f", Name: "f.bin", Status: "complete", Leftovers: []string{"/secret/dir/.sail-x.segment-0", "/secret/dir/b"}, StageSalt: "-saltsaltsalt"}
	a.state.Jobs = []*Job{j}
	ui, _ := json.Marshal(a.syncSafeState())
	for _, bad := range []string{"/secret/dir", "saltsaltsalt", "Leftovers\""} {
		if strings.Contains(string(ui), bad) {
			t.Fatal("UI state carries", bad)
		}
	}
	if !strings.Contains(string(ui), "\"LeftoverCount\":2") || len(j.Leftovers) != 2 || j.StageSalt == "" {
		t.Fatal("count missing or the saved record was changed")
	}
}

func TestLeftoversRouteGivesPathsLocallyAndRefusesExtensions(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "lr", Name: "f.bin", Status: "complete", Leftovers: []string{"/secret/dir/seg"}}}
	get := func(origin, id string) (int, string) {
		r := httptest.NewRequest("GET", "http://"+a.host+"/"+a.token+"/leftovers?id="+id, nil)
		r.Header.Set("X-Sail", "1")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w.Code, w.Body.String()
	}
	if c, b := get("", "lr"); c != 200 || !strings.Contains(b, "/secret/dir/seg") {
		t.Fatal("local review broken", c, b)
	}
	for _, o := range []string{"chrome-extension://abc", "moz-extension://abc"} {
		if c, b := get(o, "lr"); c == 200 || strings.Contains(b, "secret") {
			t.Fatal("extension got paths", o, c)
		}
	}
	if c, _ := get("", "nope"); c != 404 {
		t.Fatal("unknown id", c)
	}
}

func TestProducedHandlePublishDoesNotReplaceAndKeepsTheToolOutput(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	dir := t.TempDir()
	produced := filepath.Join(dir, "out", "v.mp4")
	os.MkdirAll(filepath.Dir(produced), 0700)
	os.WriteFile(produced, []byte("video-bytes"), 0600)
	dest := filepath.Join(dir, "final", "v.mp4")
	j := &Job{ID: "pv", Status: "downloading", Total: -1}
	a.state.Jobs = []*Job{j}
	if e := a.publishProducedHandle(context.Background(), j, produced, dest, nil); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(dest); string(b) != "video-bytes" || j.Status != "complete" {
		t.Fatal("not published", j.Status)
	}
	if b, _ := os.ReadFile(produced); string(b) != "video-bytes" || len(j.Leftovers) < 1 || j.Leftovers[0] != produced {
		t.Fatal("tool output was removed or not listed", j.Leftovers)
	}
	// An existing destination (also one created after any earlier check) is never replaced.
	other := filepath.Join(dir, "out", "w.mp4")
	os.WriteFile(other, []byte("new"), 0600)
	os.WriteFile(filepath.Join(dir, "final", "w.mp4"), []byte("existing"), 0600)
	j2 := &Job{ID: "pw", Status: "downloading", Total: -1}
	a.state.Jobs = append(a.state.Jobs, j2)
	if e := a.publishProducedHandle(context.Background(), j2, other, filepath.Join(dir, "final", "w.mp4"), nil); e == nil || j2.Status == "complete" {
		t.Fatal("replaced or reported success", e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "final", "w.mp4")); string(b) != "existing" {
		t.Fatal("existing file changed")
	}
	if b, _ := os.ReadFile(other); string(b) != "new" {
		t.Fatal("tool output lost on failure")
	}
}

func streamFixture(t *testing.T) (a *App, rt *VideoToolRuntime, j *Job, outDir, finalFolder string) {
	t.Helper()
	ff, e1 := exec.LookPath("ffmpeg")
	fp, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("needs ffmpeg and ffprobe")
	}
	gatedHandlePublish(t)
	tools := t.TempDir()
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	rt = &VideoToolRuntime{FFmpeg: tools}
	root := t.TempDir()
	outDir = filepath.Join(root, "work")
	finalFolder = filepath.Join(root, "final", "Video-sv")
	os.MkdirAll(outDir, 0700)
	if out, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=2:size=160x120:rate=25", "-c:v", "libx264", filepath.Join(outDir, "clip.mkv")).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
	a = testApp(t)
	j = &Job{ID: "sv", Status: "downloading", Total: -1, IsVideo: true, TempFolder: root}
	a.state.Jobs = []*Job{j}
	return
}

func TestStreamFinishPublishesVerifiedOutputThroughTheHandleRoute(t *testing.T) {
	a, rt, j, out, final := streamFixture(t)
	want, _ := os.ReadFile(filepath.Join(out, "clip.mkv"))
	if e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final); e != nil {
		t.Fatal(e)
	}
	if got, _ := os.ReadFile(filepath.Join(final, "clip.mkv")); !bytes.Equal(got, want) || j.Status != "complete" {
		t.Fatal("not published", j.Status, j.Error)
	}
	if _, e := os.Stat(filepath.Join(out, "clip.mkv")); e != nil || len(j.Leftovers) < 1 {
		t.Fatal("tool output removed or not listed")
	}
}

func TestStreamFinishPublishesTheVerifiedCopyWhateverHappensToTheToolOutputName(t *testing.T) {
	for _, mode := range []string{"rename-over", "modify-in-place"} {
		a, rt, j, out, final := streamFixture(t)
		want, _ := os.ReadFile(filepath.Join(out, "clip.mkv"))
		streamAfterVerifyHook = func(stage *os.File) {
			p := filepath.Join(out, "clip.mkv")
			if mode == "rename-over" {
				os.WriteFile(p+".swap", []byte("not the verified bytes"), 0600)
				os.Rename(p+".swap", p)
			} else {
				f, _ := os.OpenFile(p, os.O_WRONLY, 0)
				f.WriteAt([]byte("XXXXXXXXXXXXXXXX"), 100)
				f.Close()
			}
		}
		e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final)
		streamAfterVerifyHook = nil
		got, _ := os.ReadFile(filepath.Join(final, "clip.mkv"))
		if e != nil || !bytes.Equal(got, want) || j.Status != "complete" {
			t.Fatal(mode, "the published bytes are not the verified bytes", e)
		}
	}
}

// The stage (the verified copy) changing in place is caught twice: by the hash after verification, and, after that,
// by the digest bound into the publish. Both windows are driven deterministically.
func TestStreamFinishRefusesAStageChangedAfterVerificationOrBeforeThePublish(t *testing.T) {
	for _, window := range []string{"after-verify", "before-publish"} {
		a, rt, j, out, final := streamFixture(t)
		mutate := func(stage *os.File) { stage.WriteAt([]byte("XXXXXXXXXXXXXXXX"), 100) } // any writable handle
		if window == "after-verify" {
			streamAfterVerifyHook = mutate
		} else {
			streamBeforePublishHook = mutate
		}
		e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final)
		streamAfterVerifyHook, streamBeforePublishHook = nil, nil
		if e == nil || j.Status == "complete" {
			t.Fatal(window, "published bytes that were not the verified ones")
		}
		if _, se := os.Stat(filepath.Join(final, "clip.mkv")); se == nil {
			t.Fatal(window, "something was published")
		}
	}
}

func TestStreamVerificationWorksForAnMP4WithATrailingIndex(t *testing.T) {
	_, rt, _, out, _ := streamFixture(t)
	ff, _ := exec.LookPath("ffmpeg")
	mp4 := filepath.Join(out, "clip.mp4")
	if o, e := exec.Command(ff, "-loglevel", "error", "-y", "-i", filepath.Join(out, "clip.mkv"), "-c", "copy", mp4).CombinedOutput(); e != nil {
		t.Fatal(string(o))
	}
	f, e := os.Open(mp4)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e := verifyStreamOutputHandle(context.Background(), rt, f, true); e != nil {
		t.Fatal("a playable mp4 was refused:", e)
	}
	junk, _ := os.Create(filepath.Join(out, "junk.mp4"))
	junk.WriteString(strings.Repeat("not media ", 500))
	junk.Seek(0, 0)
	if verifyStreamOutputHandle(context.Background(), rt, junk, true) == nil {
		t.Fatal("junk accepted")
	}
}

func TestStreamFinishRefusesALinkSwappedInBeforeOpen(t *testing.T) {
	a, rt, j, out, final := streamFixture(t)
	private := filepath.Join(t.TempDir(), "private.mkv")
	raw, _ := os.ReadFile(filepath.Join(out, "clip.mkv")) // a playable private file: only the no-follow open can refuse it
	os.WriteFile(private, raw, 0600)
	streamBeforeOpenHook = func(p string) { os.Remove(p); os.Symlink(private, p) }
	e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final)
	streamBeforeOpenHook = nil
	if e == nil || j.Status == "complete" {
		t.Fatal("followed a link", e)
	}
	if _, se := os.Stat(filepath.Join(final, "clip.mkv")); se == nil {
		t.Fatal("published through a link")
	}
	if b, _ := os.ReadFile(private); !bytes.Equal(b, raw) {
		t.Fatal("private target changed")
	}
}

func TestStreamFinishUsesTheOpenedFileNotTheNameAfterOpen(t *testing.T) {
	a, rt, j, out, final := streamFixture(t)
	want, _ := os.ReadFile(filepath.Join(out, "clip.mkv"))
	streamAfterOpenHook = func(p string) {
		os.WriteFile(p+".swap", []byte("junk, not media"), 0600)
		os.Rename(p+".swap", p)
	}
	e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final)
	streamAfterOpenHook = nil
	got, _ := os.ReadFile(filepath.Join(final, "clip.mkv"))
	if e != nil || !bytes.Equal(got, want) {
		t.Fatal("the name swapped after open changed what was verified or published", e)
	}
}

func TestStreamStageIsKeptAndListedWhenTheRouteIsOn(t *testing.T) {
	gatedHandlePublish(t)
	a := testApp(t)
	stage := filepath.Join(t.TempDir(), ".sail-stream-x")
	os.MkdirAll(filepath.Join(stage, "out"), 0700)
	os.WriteFile(filepath.Join(stage, "out", "v.mkv"), []byte("kept"), 0600)
	j := &Job{ID: "ks"}
	a.state.Jobs = []*Job{j}
	a.releaseStreamStage(j, stage)
	if b, _ := os.ReadFile(filepath.Join(stage, "out", "v.mkv")); string(b) != "kept" || len(j.Leftovers) != 1 || j.Leftovers[0] != stage {
		t.Fatal("stage removed or not listed")
	}
	ordinaryHandlePublish = false
	a.releaseStreamStage(j, stage)
	if _, e := os.Stat(stage); e == nil {
		t.Fatal("the legacy route no longer cleans its own stage")
	}
}

func TestStreamFinishCrossVolumeKeepsTheSourceAndCopiesThroughTheHandle(t *testing.T) {
	a, rt, j, out, final := streamFixture(t)
	want, _ := os.ReadFile(filepath.Join(out, "clip.mkv"))
	calls := 0
	linkStage = func(f *os.File, dest string) error {
		calls++
		if calls == 1 {
			return syscall.EXDEV
		}
		return linkStageNoReplace(f, dest)
	}
	defer func() { linkStage = linkStageNoReplace }()
	if e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final); e != nil {
		t.Fatal(e)
	}
	if got, _ := os.ReadFile(filepath.Join(final, "clip.mkv")); !bytes.Equal(got, want) || j.Status != "complete" || calls != 2 {
		t.Fatal("cross-volume publish failed", calls)
	}
	if src, _ := os.ReadFile(filepath.Join(out, "clip.mkv")); !bytes.Equal(src, want) {
		t.Fatal("source was removed (a second full copy is expected, and kept)")
	}
}

func TestStreamAndVideoInterruptedPublishIsSettledByHashBeforeAnyToolRuns(t *testing.T) {
	for _, extractor := range []string{streamExtractor, "youtube"} {
		gatedHandlePublish(t)
		a := testApp(t)
		folder := t.TempDir()
		j := &Job{ID: "ci", Folder: folder, Status: "downloading", Total: -1, IsVideo: true, Extractor: extractor, Name: "x"}
		a.state.Jobs = []*Job{j}
		dir := folder
		os.MkdirAll(dir, 0700)
		dest := filepath.Join(dir, "clip.mkv")
		body := []byte("finished video bytes")
		os.WriteFile(dest, body, 0600)
		sum := fmt.Sprintf("%x", sha256.Sum256(body))
		j.PublishReceipt = &FilePublishReceipt{Source: dest, Staged: dest, Final: dest, SHA256: sum, Size: int64(len(body)), Intent: true}
		a.download(context.Background(), j)
		if j.Status != "complete" || j.PublishReceipt != nil {
			t.Fatal(extractor, "not settled from the receipt", j.Status, j.Error)
		}
		// Different bytes at the destination: fail closed, both kept, tool not run.
		j2 := &Job{ID: "ci", Folder: folder, Status: "downloading", Total: -1, IsVideo: true, Extractor: extractor, Name: "x"}
		os.WriteFile(dest, []byte("someone else's file"), 0600)
		j2.PublishReceipt = &FilePublishReceipt{Source: dest, Staged: dest, Final: dest, SHA256: sum, Size: int64(len(body)), Intent: true}
		a.state.Jobs = []*Job{j2}
		a.download(context.Background(), j2)
		if j2.Status == "complete" {
			t.Fatal(extractor, "accepted other bytes")
		}
		if b, _ := os.ReadFile(dest); string(b) != "someone else's file" {
			t.Fatal("destination changed")
		}
		// Nothing at the destination: the intent record is dropped so the tool can run again.
		os.Remove(dest)
		j4 := &Job{ID: "ci", Folder: folder, Status: "downloading", Total: -1, IsVideo: true, Extractor: extractor, Name: "x"}
		j4.PublishReceipt = &FilePublishReceipt{Source: dest, Staged: dest, Final: dest, SHA256: sum, Size: int64(len(body)), Intent: true}
		a.state.Jobs = []*Job{j4}
		a.download(context.Background(), j4)
		if j4.PublishReceipt != nil || j4.Status == "complete" {
			t.Fatal(extractor, "stale intent record kept or job wrongly completed", j4.Status)
		}
		// A receipt that names a place outside this job's folder is refused.
		j3 := &Job{ID: "ci", Folder: folder, Status: "downloading", Total: -1, IsVideo: true, Extractor: extractor, Name: "x"}
		j3.PublishReceipt = &FilePublishReceipt{Source: "/etc/x", Staged: "/etc/x", Final: "/etc/x", SHA256: sum, Size: 1, Intent: true}
		a.state.Jobs = []*Job{j3}
		a.download(context.Background(), j3)
		if j3.Status == "complete" || j3.Error == "" {
			t.Fatal("receipt outside the job folder accepted")
		}
		ordinaryHandlePublish = false
	}
}

func videoFixture(t *testing.T, withTemp bool) (a *App, j *Job, folder, finalFolder string) {
	t.Helper()
	gatedHandlePublish(t)
	a = testApp(t)
	root := t.TempDir()
	finalFolder = filepath.Join(root, "final", "Video-vf")
	j = &Job{ID: "vf", Status: "downloading", Total: -1, IsVideo: true}
	folder = finalFolder
	if withTemp {
		j.TempFolder = filepath.Join(root, "temp")
		folder = filepath.Join(j.TempFolder, "Video-vf")
	}
	os.MkdirAll(folder, 0700)
	os.MkdirAll(finalFolder, 0700)
	a.state.Jobs = []*Job{j}
	return
}

func TestVideoFinishWithTempFolderPublishesAndWithoutItAcceptsTheOutputInPlace(t *testing.T) {
	a, j, folder, final := videoFixture(t, true)
	out := filepath.Join(folder, "v.mkv")
	os.WriteFile(out, []byte("video body"), 0600)
	if e := a.finishVideoOutput(context.Background(), j, folder, final, out, nil); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(filepath.Join(final, "v.mkv")); string(b) != "video body" || j.Status != "complete" {
		t.Fatal("temp-folder publish failed", j.Status)
	}
	if _, e := os.Stat(out); e != nil || len(j.Leftovers) < 1 {
		t.Fatal("kept output missing or not listed")
	}
	ordinaryHandlePublish = false
	a2, j2, folder2, final2 := videoFixture(t, false)
	out2 := filepath.Join(folder2, "v.mkv")
	os.WriteFile(out2, []byte("video body"), 0600)
	if e := a2.finishVideoOutput(context.Background(), j2, folder2, final2, out2, nil); e != nil {
		t.Fatal("output already at its destination was rejected:", e)
	}
	if b, _ := os.ReadFile(out2); string(b) != "video body" || len(j2.Leftovers) != 0 {
		t.Fatal("in-place output changed")
	}
}

func TestVideoFinishRefusesALinkAndKeepsTheConflictingFile(t *testing.T) {
	a, j, folder, final := videoFixture(t, true)
	private := filepath.Join(t.TempDir(), "private.mkv")
	os.WriteFile(private, []byte("private target"), 0600)
	link := filepath.Join(folder, "v.mkv")
	os.Symlink(private, link)
	if e := a.finishVideoOutput(context.Background(), j, folder, final, link, nil); e == nil || j.Status == "complete" {
		t.Fatal("followed a link", e)
	}
	if _, e := os.Stat(filepath.Join(final, "v.mkv")); e == nil {
		t.Fatal("published through a link")
	}
	os.Remove(link)
	os.WriteFile(link, []byte("new"), 0600)
	os.WriteFile(filepath.Join(final, "v.mkv"), []byte("existing"), 0600)
	if e := a.finishVideoOutput(context.Background(), j, folder, final, link, nil); e != nil {
		t.Fatal("a free name was not used", e)
	}
	if b, _ := os.ReadFile(filepath.Join(final, "v (2).mkv")); string(b) != "new" {
		t.Fatal("new video not saved under a free name")
	}
	if b, _ := os.ReadFile(filepath.Join(final, "v.mkv")); string(b) != "existing" {
		t.Fatal("existing file changed")
	}
	if b, _ := os.ReadFile(link); string(b) != "new" {
		t.Fatal("tool output lost")
	}
}

// Fake stream tool: a shell script standing in for N_m3u8DL-RE (it parses --save-dir and --save-name and makes a real
// mkv with ffmpeg, or misbehaves on request). streamDownload runs for real: the guard, the playlist check, the tool
// process, the output collection, verification and the publish.
func fakeStreamEnv(t *testing.T, mode string) (a *App, j *Job, srvURL string) {
	t.Helper()
	ff, e1 := exec.LookPath("ffmpeg")
	fp, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("needs ffmpeg and ffprobe")
	}
	gatedHandlePublish(t)
	tools := t.TempDir()
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	script := `#!/bin/sh
dir=""; name="x"; FIRSTARG="$1"
while [ $# -gt 0 ]; do
  case "$1" in --save-dir) dir="$2"; shift;; --save-name) name="$2"; shift;; esac
  shift
done
[ -n "$FAKE_ARGS_FILE" ] && printf '%s' "$FIRSTARG" > "$FAKE_ARGS_FILE"
case "$FAKE_STREAM_MODE" in
  hang) sleep 30; exit 0;;
  fail) echo "boom" >&2; exit 3;;
esac
` + ff + ` -loglevel error -y -f lavfi -i testsrc=duration=2:size=160x120:rate=25 -c:v libx264 "$dir/$name.mkv" || exit 4
`
	os.WriteFile(filepath.Join(tools, "N_m3u8DL-RE"), []byte(script), 0700)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nseg.ts\n#EXT-X-ENDLIST\n"))
	}))
	t.Cleanup(srv.Close)
	streamGuardTestAllowLoopback, streamBoundaryEnforced = true, true
	t.Cleanup(func() { streamGuardTestAllowLoopback, streamBoundaryEnforced = false, false })
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	t.Setenv("FAKE_STREAM_MODE", mode)
	a = testApp(t)
	temp := t.TempDir()
	a.mu.Lock()
	j = &Job{ID: "fs", URL: srv.URL + "/index.m3u8", Name: "Stream", Status: "downloading", QueueID: "main", Total: -1, IsVideo: true, Extractor: streamExtractor, VideoName: "clip", Folder: a.state.Folder, TempFolder: temp}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Unlock()
	return a, j, srv.URL
}

func TestFakeStreamToolEndToEndPublishesKeepsTheStageAndNeverOverwrites(t *testing.T) {
	a, j, _ := fakeStreamEnv(t, "ok")
	if e := a.streamDownload(context.Background(), j); e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(a.jobFolder(j), "clip.mkv")
	if st, e := os.Stat(dest); e != nil || st.Size() < 1000 || j.Status != "complete" {
		t.Fatal("not published", e, j.Status)
	}
	if len(j.Leftovers) == 0 {
		t.Fatal("kept files not listed")
	}
	for _, l := range j.Leftovers {
		if _, e := os.Lstat(l); e != nil {
			t.Fatal("a Leftovers entry names a file that is not there:", l)
		}
	}
	// Second run into the same folder: the first result is never replaced, the new one gets a free name.
	before, _ := os.ReadFile(dest)
	j.Status, j.Leftovers = "downloading", nil
	if e := a.streamDownload(context.Background(), j); e != nil || j.Status != "complete" {
		t.Fatal("second run failed", e)
	}
	if after, _ := os.ReadFile(dest); !bytes.Equal(before, after) {
		t.Fatal("existing result was changed")
	}
	if st, e := os.Stat(filepath.Join(a.jobFolder(j), "clip (2).mkv")); e != nil || st.Size() < 1000 || j.Name != "clip (2).mkv" {
		t.Fatal("second result not saved under a free name", e, j.Name)
	}
	if e := filepath.WalkDir(a.jobFolder(j), func(p string, d os.DirEntry, e error) error {
		if e == nil && d.IsDir() && strings.HasPrefix(d.Name(), "Video-") {
			t.Fatal("an extra Video- folder was created:", p)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestFakeStreamToolFailureAndCancelPublishNothing(t *testing.T) {
	a, j, _ := fakeStreamEnv(t, "fail")
	if e := a.streamDownload(context.Background(), j); e == nil || j.Status == "complete" {
		t.Fatal("tool failure not reported", e)
	}
	if _, e := os.Stat(filepath.Join(a.jobFolder(j), "clip.mkv")); e == nil {
		t.Fatal("published after a tool failure")
	}
	a2, j2, _ := fakeStreamEnv(t, "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	if e := a2.streamDownload(ctx, j2); e == nil || j2.Status == "complete" {
		t.Fatal("cancel not honored", e)
	}
	if _, e := os.Stat(filepath.Join(a2.jobFolder(j2), "clip.mkv")); e == nil {
		t.Fatal("published after cancel")
	}
}

// A verifier process (or a child it leaves behind) must not be able to write the file it is checking: not through the
// descriptor it inherits, and not by reopening it through /dev/fd.
func TestStreamVerifierCannotWriteTheFileItChecks(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for the super user, so the verifier can write regardless")
	}
	a, rt, j, out, final := streamFixture(t)
	want, _ := os.ReadFile(filepath.Join(out, "clip.mkv"))
	log := filepath.Join(t.TempDir(), "writes.log")
	for _, name := range []string{"ffprobe", "ffmpeg"} {
		real, _ := os.Readlink(filepath.Join(rt.FFmpeg, name))
		os.Remove(filepath.Join(rt.FFmpeg, name))
		script := "#!/bin/sh\n(echo X >&3) 2>/dev/null && echo fd-write-ok >> " + log + "\n(echo X >> /dev/fd/3) 2>/dev/null && echo reopen-write-ok >> " + log + "\nexec " + real + " \"$@\"\n"
		os.WriteFile(filepath.Join(rt.FFmpeg, name), []byte(script), 0700)
	}
	if e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final); e != nil {
		t.Fatal(e)
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatal("a verifier could write the file:", string(b))
	}
	if got, _ := os.ReadFile(filepath.Join(final, "clip.mkv")); !bytes.Equal(got, want) {
		t.Fatal("published bytes differ")
	}
	if st, e := os.Stat(filepath.Join(final, "clip.mkv")); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("owner mode was not restored", st)
	}
	// The verified copy has no second name: the finished file is the only link.
	if st, e := os.Stat(filepath.Join(final, "clip.mkv")); e == nil {
		if n := nlinkOf(st); n != 1 {
			t.Fatal("alias names remain", n)
		}
	}
}

// Fake yt-dlp: a shell script that answers the metadata request and then writes a real mkv the way the real tool reports
// it (SAIL_FILE_JSON and the output list). videoDownload runs for real: runtime, metadata check, process, output
// confirmation and the publish.
func fakeVideoEnv(t *testing.T, withTemp bool) (a *App, j *Job) {
	t.Helper()
	ff, e1 := exec.LookPath("ffmpeg")
	fp, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("needs ffmpeg and ffprobe")
	}
	gatedHandlePublish(t)
	tools := t.TempDir()
	os.Symlink(ff, filepath.Join(tools, "ffmpeg"))
	os.Symlink(fp, filepath.Join(tools, "ffprobe"))
	script := `#!/bin/sh
for x in "$@"; do [ "$x" = "--dump-single-json" ] && { echo '{"title":"t","formats":[{"format_id":"f1","url":"https://example.com/v.mp4","ext":"mp4","vcodec":"avc1","acodec":"mp4a"}]}'; exit 0; }; done
dir=""; list=""
while [ $# -gt 0 ]; do
  case "$1" in --paths) dir="$2"; shift;; --print-to-file) list="$3"; shift; shift;; esac
  shift
done
case "$FAKE_VIDEO_MODE" in fail) echo "ERROR: boom" >&2; exit 2;; esac
` + ff + ` -loglevel error -y -f lavfi -i testsrc=duration=2:size=160x120:rate=25 -c:v libx264 "$dir/clip.mkv" || exit 4
echo "SAIL_FILE_JSON:\"$dir/clip.mkv\""
echo "\"$dir/clip.mkv\"" >> "$list"
`
	os.WriteFile(filepath.Join(tools, "yt-dlp"), []byte(script), 0700)
	t.Setenv("SAIL_VIDEO_TOOLS", tools)
	a = testApp(t)
	a.mu.Lock()
	j = &Job{ID: "fv", URL: "https://example.com/watch", Name: "Video", Status: "downloading", QueueID: "main", Total: -1, IsVideo: true, Extractor: "youtube", VideoName: "clip", VideoFormat: "all[format_id=\"f1\"]", VideoFormatIDs: []string{"f1"}, Folder: a.state.Folder}
	if withTemp {
		j.TempFolder = t.TempDir()
	}
	a.state.Jobs = append(a.state.Jobs, j)
	a.mu.Unlock()
	return a, j
}

func TestFakeYtDlpVideoEndToEndWithAndWithoutTempFolder(t *testing.T) {
	for _, withTemp := range []bool{true, false} {
		a, j := fakeVideoEnv(t, withTemp)
		if e := a.videoDownload(context.Background(), j); e != nil {
			t.Fatal("withTemp", withTemp, e)
		}
		dest := filepath.Join(a.jobFolder(j), "clip.mkv")
		if st, e := os.Lstat(dest); e != nil || st.Size() < 1000 || !st.Mode().IsRegular() {
			t.Fatal("no output at the destination", withTemp, e)
		}
		if entries, _ := os.ReadDir(a.jobFolder(j)); len(entries) != 1 || entries[0].Name() != "clip.mkv" {
			t.Fatal("the chosen folder holds more than the video", withTemp, entries)
		}
		ordinaryHandlePublish = false
	}
}

func TestFakeYtDlpVideoToolFailureAndConflict(t *testing.T) {
	a, j := fakeVideoEnv(t, true)
	t.Setenv("FAKE_VIDEO_MODE", "fail")
	if e := a.videoDownload(context.Background(), j); e == nil {
		t.Fatal("tool failure not reported")
	}
	if _, e := os.Stat(filepath.Join(a.jobFolder(j), "clip.mkv")); e == nil {
		t.Fatal("published after failure")
	}
	t.Setenv("FAKE_VIDEO_MODE", "")
	dest := a.jobFolder(j)
	os.MkdirAll(dest, 0700)
	os.WriteFile(filepath.Join(dest, "clip.mkv"), []byte("existing"), 0600)
	if e := a.videoDownload(context.Background(), j); e != nil || j.Status != "complete" {
		t.Fatal("download next to an existing file failed", e)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "clip.mkv")); string(b) != "existing" {
		t.Fatal("existing file changed")
	}
	if st, e := os.Stat(filepath.Join(dest, "clip (2).mkv")); e != nil || st.Size() < 1000 || j.Name != "clip (2).mkv" {
		t.Fatal("new video not saved under a free name", e, j.Name)
	}
}

// When the read-only mode cannot be set (or does not stick), the verifier gets no file at all: the bytes arrive on
// standard input. It still verifies an mkv, cannot write anything, and a trailing-index mp4 is refused (documented).
func TestStreamVerifierFallsBackToStdinWhenTheModeCannotBeEnforced(t *testing.T) {
	for _, kind := range []string{"error", "silently-ineffective"} {
		a, rt, j, out, final := streamFixture(t)
		want, _ := os.ReadFile(filepath.Join(out, "clip.mkv"))
		stageChmod = func(f *os.File, m os.FileMode) error {
			if kind == "error" {
				return errors.New("not supported here")
			}
			return nil // reports success, changes nothing
		}
		defer func() { stageChmod = func(f *os.File, m os.FileMode) error { return f.Chmod(m) } }()
		log := filepath.Join(t.TempDir(), "writes.log")
		for _, name := range []string{"ffprobe", "ffmpeg"} {
			real, _ := os.Readlink(filepath.Join(rt.FFmpeg, name))
			os.Remove(filepath.Join(rt.FFmpeg, name))
			script := "#!/bin/sh\nreadlink /proc/self/fd/3 >> " + log + " 2>/dev/null; echo\nexec " + real + " \"$@\"\n"
			os.WriteFile(filepath.Join(rt.FFmpeg, name), []byte(script), 0700)
		}
		if e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final); e != nil {
			t.Fatal(e)
		}
		if b, _ := os.ReadFile(log); strings.Contains(string(b), "/final/") || strings.Contains(string(b), "unnamed") || strings.Contains(string(b), ".part") {
			t.Fatal("the verifier was given a file it could reopen:", string(b))
		}
		if got, _ := os.ReadFile(filepath.Join(final, "clip.mkv")); !bytes.Equal(got, want) {
			t.Fatal("published bytes differ")
		}
	}
}

func TestVideoFinishChecksPlaybackWithAndWithoutATempFolder(t *testing.T) {
	_, rt, _, good, _ := streamFixture(t)
	real, _ := os.ReadFile(filepath.Join(good, "clip.mkv"))
	for _, withTemp := range []bool{false, true} {
		a, j, folder, final := videoFixture(t, withTemp)
		ok := filepath.Join(folder, "ok.mkv")
		os.WriteFile(ok, real, 0600)
		if e := a.finishVideoOutput(context.Background(), j, folder, final, ok, rt); e != nil {
			t.Fatal("a playable video was refused", withTemp, e)
		}
		a, j, folder, final = videoFixture(t, withTemp)
		bad := filepath.Join(folder, "bad.mkv")
		junk := []byte("this is not a video at all")
		os.WriteFile(bad, junk, 0600)
		e := a.finishVideoOutput(context.Background(), j, folder, final, bad, rt)
		if e == nil || j.Status == "complete" {
			t.Fatal("an unplayable file was accepted", withTemp)
		}
		if b, _ := os.ReadFile(bad); !bytes.Equal(b, junk) {
			t.Fatal("the checked file was changed or removed", withTemp)
		}
		if _, se := os.Stat(filepath.Join(final, "bad.mkv")); withTemp && se == nil {
			t.Fatal("an unplayable file was published")
		}
	}
}

// The Windows route (named stage, tools read a separate held copy by name) is exercised here with a Linux stand-in for the
// exclusive open. It proves the copy, hash, by-name verification and cleanup logic, not Windows share-mode behavior.
func TestStreamVerifiesThroughAHeldCopyAndAcceptsATrailingIndexMp4(t *testing.T) {
	oldC, oldN, oldF := verifyByCopy, verifyByName, forceNamedStage
	verifyByCopy, verifyByName, forceNamedStage = true, true, true
	defer func() { verifyByCopy, verifyByName, forceNamedStage = oldC, oldN, oldF }()
	a, rt, j, out, final := streamFixture(t)
	ff, _ := os.Readlink(filepath.Join(rt.FFmpeg, "ffmpeg"))
	mp4 := filepath.Join(out, "tail.mp4")
	if o, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=2:size=160x120:rate=25", "-c:v", "libx264", mp4).CombinedOutput(); e != nil {
		t.Fatal(string(o))
	}
	os.Remove(filepath.Join(out, "clip.mkv"))
	want, _ := os.ReadFile(mp4)
	if e := a.finishStreamOutput(context.Background(), rt, j, out, filepath.Join(out, ".."), final); e != nil {
		t.Fatal(e)
	}
	if got, _ := os.ReadFile(filepath.Join(final, "tail.mp4")); !bytes.Equal(got, want) || j.Status != "complete" {
		t.Fatal("not published", j.Status, j.Error)
	}
	listed := strings.Join(j.Leftovers, "\n")
	if !strings.Contains(listed, ".sail-verify-") {
		t.Fatal("the verification copy is not listed", listed)
	}
	entries, _ := os.ReadDir(final)
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), ".sail-verify-") {
			if i, _ := en.Info(); i.Size() != 0 {
				t.Fatal("the verification copy kept its bytes")
			}
		}
	}
	// A file that is not media is refused and never published.
	a2, rt2, j2, out2, final2 := streamFixture(t)
	os.Remove(filepath.Join(out2, "clip.mkv"))
	os.WriteFile(filepath.Join(out2, "junk.mp4"), []byte("not a video"), 0600)
	if e := a2.finishStreamOutput(context.Background(), rt2, j2, out2, filepath.Join(out2, ".."), final2); e == nil || j2.Status == "complete" {
		t.Fatal("junk accepted")
	}
	if _, e := os.Stat(filepath.Join(final2, "junk.mp4")); e == nil {
		t.Fatal("junk published")
	}
}

func TestNoTempVideoCheckThroughAHeldCopyAndCopyFailureIsNotCalledPlayback(t *testing.T) {
	oldC, oldN, oldO := verifyByCopy, verifyByName, openVerifyCopy
	verifyByCopy, verifyByName = true, true
	defer func() { verifyByCopy, verifyByName, openVerifyCopy = oldC, oldN, oldO }()
	_, rt, _, good, _ := streamFixture(t)
	ff, _ := os.Readlink(filepath.Join(rt.FFmpeg, "ffmpeg"))
	a, j, folder, final := videoFixture(t, false)
	mp4 := filepath.Join(folder, "tail.mp4")
	if o, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=2:size=160x120:rate=25", "-c:v", "libx264", mp4).CombinedOutput(); e != nil {
		t.Fatal(string(o), good)
	}
	want, _ := os.ReadFile(mp4)
	if e := a.finishVideoOutput(context.Background(), j, folder, final, mp4, rt); e != nil {
		t.Fatal("trailing-index mp4 refused", e)
	}
	if b, _ := os.ReadFile(mp4); !bytes.Equal(b, want) {
		t.Fatal("the checked file changed")
	}
	if !strings.Contains(strings.Join(j.Leftovers, "\n"), ".sail-verify-") {
		t.Fatal("copy not listed", j.Leftovers)
	}
	// Junk is refused as unplayable; the file stays.
	a, j, folder, final = videoFixture(t, false)
	bad := filepath.Join(folder, "bad.mp4")
	os.WriteFile(bad, []byte("not a video"), 0600)
	if e := a.finishVideoOutput(context.Background(), j, folder, final, bad, rt); e == nil || e.Error() != videoUnplayableInPlace {
		t.Fatal("junk not reported as unplayable", e)
	}
	// A copy that cannot be created is a different failure, not "could not be played back".
	openVerifyCopy = func(dir, name string) (*os.File, error) { return nil, errors.New("disk full") }
	a, j, folder, final = videoFixture(t, false)
	os.WriteFile(filepath.Join(folder, "ok.mp4"), want, 0600)
	e := a.finishVideoOutput(context.Background(), j, folder, final, filepath.Join(folder, "ok.mp4"), rt)
	if e == nil || e.Error() != videoCheckCopyFailed {
		t.Fatal("copy failure mislabeled", e)
	}
	if b, _ := os.ReadFile(filepath.Join(folder, "ok.mp4")); !bytes.Equal(b, want) {
		t.Fatal("file changed")
	}
}

func TestNoTempVideoCheckPassesCancellationAndNamesChange(t *testing.T) {
	for _, copyRoute := range []bool{true, false} {
		oldC, oldN, oldO := verifyByCopy, verifyByName, openVerifyCopy
		verifyByCopy, verifyByName = copyRoute, copyRoute
		_, rt, _, good, _ := streamFixture(t)
		ff, _ := os.Readlink(filepath.Join(rt.FFmpeg, "ffmpeg"))
		a, j, folder, final := videoFixture(t, false)
		mp4 := filepath.Join(folder, "c.mp4")
		if o, e := exec.Command(ff, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=duration=1:size=160x120:rate=25", "-c:v", "libx264", mp4).CombinedOutput(); e != nil {
			t.Fatal(string(o), good)
		}
		want, _ := os.ReadFile(mp4)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		e := a.finishVideoOutput(ctx, j, folder, final, mp4, rt)
		if e == nil || e.Error() == videoUnplayableInPlace || e.Error() == videoCheckCopyFailed {
			t.Fatal("cancellation flattened", copyRoute, e)
		}
		if !errors.Is(e, context.Canceled) {
			t.Fatal("cancellation not passed through", copyRoute, e)
		}
		if b, _ := os.ReadFile(mp4); !bytes.Equal(b, want) {
			t.Fatal("file changed")
		}
		if copyRoute {
			// The file grows while the copy is made: that is a change, not a playback failure.
			openVerifyCopy = func(dir, name string) (*os.File, error) {
				g, _ := os.OpenFile(mp4, os.O_APPEND|os.O_WRONLY, 0)
				g.Write([]byte("x"))
				g.Close()
				return oldO(dir, name)
			}
			a, j, folder, final = videoFixture(t, false)
			os.WriteFile(filepath.Join(folder, "g.mp4"), want, 0600)
			mp4 = filepath.Join(folder, "g.mp4")
			e = a.finishVideoOutput(context.Background(), j, folder, final, mp4, rt)
			if e == nil || e.Error() != videoChangedInPlace {
				t.Fatal("change not named", e)
			}
		}
		verifyByCopy, verifyByName, openVerifyCopy = oldC, oldN, oldO
	}
}

// The tool is handed only the gateway address as its positional URL, never the origin address.
func TestStreamToolIsGivenOnlyTheGatewayAddress(t *testing.T) {
	a, j, origin := fakeStreamEnv(t, "ok")
	rec := filepath.Join(t.TempDir(), "arg")
	t.Setenv("FAKE_ARGS_FILE", rec)
	if e := a.streamDownload(context.Background(), j); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(rec)
	got := string(b)
	if !strings.HasPrefix(got, "http://127.0.0.1:") || strings.Contains(got, strings.TrimPrefix(origin, "http://")) || !strings.HasSuffix(got, ".m3u8") {
		t.Fatal("tool was given", got, "origin", origin)
	}
	if j.URL != origin+"/index.m3u8" {
		t.Fatal("the job's own address changed", j.URL)
	}
}
