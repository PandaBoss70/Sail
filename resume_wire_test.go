package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func resumeGate(t *testing.T, on bool) {
	t.Helper()
	old := resumeExistingEnabled
	resumeExistingEnabled = on
	t.Cleanup(func() { resumeExistingEnabled = old })
}

// A removed entry with a full proof leaves an EarlierPartial; a second waiting job for the same link adopts a verified copy of
// the proven prefix, the original file stays byte for byte, and the download finishes through a range request.
func TestResumeExistingEndToEnd(t *testing.T) {
	data := bytes.Repeat([]byte("single-"), 90000)
	a, j, ss, part := pausedSingleStream(t, data)
	resumeGate(t, true)
	cp := *j.PartState
	before, _ := os.ReadFile(part)
	a.mu.Lock()
	j.Status = "canceled"
	e := a.removeEntries(j.ID, false)
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	if len(a.state.EarlierPartials) != 1 || a.state.EarlierPartials[0].Name != part || a.state.EarlierPartials[0].SHA256 != cp.SHA256 {
		t.Fatal("proof not recorded", a.state.EarlierPartials)
	}
	j2 := &Job{ID: "again", URL: j.URL, Name: "again.bin", Status: "queued"}
	a.mu.Lock()
	a.state.Jobs = []*Job{j2}
	a.mu.Unlock()
	if e := a.adoptEarlierPartial(context.Background(), "again", part); e != nil {
		t.Fatal(e)
	}
	if j2.PartState == nil || j2.PartState.Size != cp.Size || j2.Done != cp.Size || j2.ETag != cp.ETag || j2.PartState.Name == part {
		t.Fatal("adopted state wrong", j2.PartState, j2.Done, j2.ETag)
	}
	staged, e := os.ReadFile(j2.PartState.Name)
	if e != nil || !bytes.Equal(staged, before[:cp.Size]) {
		t.Fatal("staged copy is not the proven prefix", e)
	}
	if after, e := os.ReadFile(part); e != nil || !bytes.Equal(after, before) {
		t.Fatal("the original file changed")
	}
	ss.mu.Lock()
	ss.ranges = 0
	ss.mu.Unlock()
	j2.Status = "downloading"
	a.download(context.Background(), j2)
	f, _ := a.paths(j2)
	if got, e := os.ReadFile(f); e != nil || !bytes.Equal(got, data) || j2.Status != "complete" {
		t.Fatal("finished file wrong", e, j2.Status, j2.Error)
	}
	ss.mu.Lock()
	r := ss.ranges
	ss.mu.Unlock()
	if r == 0 {
		t.Fatal("no range request: the prefix was downloaded again")
	}
	if after, e := os.ReadFile(part); e != nil || !bytes.Equal(after, before) {
		t.Fatal("the original file changed during the download")
	}
}

func TestResumeExistingOffByDefaultRecordsAndAdoptsNothing(t *testing.T) {
	data := bytes.Repeat([]byte("single-"), 90000)
	a, j, _, part := pausedSingleStream(t, data)
	resumeGate(t, false)
	a.mu.Lock()
	j.Status = "canceled"
	e := a.removeEntries(j.ID, false)
	a.mu.Unlock()
	if e != nil || len(a.state.EarlierPartials) != 0 {
		t.Fatal("recorded while off", e, a.state.EarlierPartials)
	}
	if e := a.adoptEarlierPartial(context.Background(), "x", part); e == nil || !strings.Contains(e.Error(), "not available") {
		t.Fatal("adopt ran while off", e)
	}
	if resumeExistingEnabled {
		t.Fatal("gate must default to off")
	}
}

func TestResumeExistingRefusals(t *testing.T) {
	data := bytes.Repeat([]byte("single-"), 90000)
	a, j, _, part := pausedSingleStream(t, data)
	resumeGate(t, true)
	cp := *j.PartState
	a.mu.Lock()
	j.Status = "canceled"
	a.removeEntries(j.ID, false)
	other := &Job{ID: "o", URL: "https://example.com/other", Name: "o.bin", Status: "queued"}
	running := &Job{ID: "r", URL: j.URL, Name: "r.bin", Status: "queued", Running: true}
	started := &Job{ID: "s", URL: j.URL, Name: "s.bin", Status: "queued", Done: 5}
	video := &Job{ID: "v", URL: j.URL, Name: "v.bin", Status: "queued", IsVideo: true}
	done := &Job{ID: "d", URL: j.URL, Name: "d.bin", Status: "complete"}
	a.state.Jobs = []*Job{other, running, started, video, done}
	a.mu.Unlock()
	for _, id := range []string{"o", "r", "s", "v", "d", "missing"} {
		if e := a.adoptEarlierPartial(context.Background(), id, part); e == nil {
			t.Fatal("adopted into a job that must refuse:", id)
		}
		if id != "missing" && (a.state.Jobs[0].PartState != nil) {
			t.Fatal("state changed")
		}
	}
	good := &Job{ID: "g", URL: j.URL, Name: "g.bin", Status: "queued"}
	a.mu.Lock()
	a.state.Jobs = append(a.state.Jobs, good)
	a.mu.Unlock()
	if e := a.adoptEarlierPartial(context.Background(), "g", filepath.Join(filepath.Dir(part), "not-recorded.part")); e == nil {
		t.Fatal("an unrecorded path was accepted")
	}
	// The earlier file changed inside the proven prefix: refused, target untouched, original untouched.
	fh, _ := os.OpenFile(part, os.O_WRONLY, 0600)
	fh.WriteAt([]byte("X"), cp.Size/2)
	fh.Close()
	tampered, _ := os.ReadFile(part)
	if e := a.adoptEarlierPartial(context.Background(), "g", part); e == nil {
		t.Fatal("a changed earlier file was adopted")
	}
	if good.PartState != nil || good.Done != 0 || good.ETag != "" || good.StageSalt != "" {
		t.Fatal("refused adoption changed the job", good.PartState, good.StageSalt)
	}
	if after, _ := os.ReadFile(part); !bytes.Equal(after, tampered) {
		t.Fatal("the original was touched")
	}
}

func TestResumeExistingOnlyFullProofIsRecorded(t *testing.T) {
	resumeGate(t, true)
	a := testApp(t)
	dir := t.TempDir()
	mk := func(name string, n int) (string, string) {
		p := filepath.Join(dir, name)
		b := bytes.Repeat([]byte("a"), n)
		os.WriteFile(p, b, 0600)
		s := sha256.Sum256(b)
		return p, strings.ToLower(hexOf(s[:]))
	}
	p1, h1 := mk("full.part", 100)
	p2, h2 := mk("weak.part", 100)
	p3, h3 := mk("nobind.part", 100)
	p4, h4 := mk("short.part", 50)
	link := filepath.Join(dir, "link.part")
	os.Symlink(p1, link)
	jobs := []*Job{
		{ID: "1", URL: "https://e/x", PartState: &PartCheckpoint{Name: p1, Size: 100, SHA256: h1, ETag: "\"v1\"", URL: "https://e/x", Bind: "b"}},
		{ID: "2", URL: "https://e/x", PartState: &PartCheckpoint{Name: p2, Size: 100, SHA256: h2, ETag: "W/\"v1\"", URL: "https://e/x", Bind: "b"}},
		{ID: "3", URL: "https://e/x", PartState: &PartCheckpoint{Name: p3, Size: 100, SHA256: h3, ETag: "\"v1\"", URL: "https://e/x"}},
		{ID: "4", URL: "https://e/x", PartState: &PartCheckpoint{Name: p4, Size: 100, SHA256: h4, ETag: "\"v1\"", URL: "https://e/x", Bind: "b"}},
		{ID: "5", URL: "https://e/x", PartState: &PartCheckpoint{Name: link, Size: 100, SHA256: h1, ETag: "\"v1\"", URL: "https://e/x", Bind: "b"}},
	}
	a.recordEarlierPartials(jobs)
	if len(a.state.EarlierPartials) != 1 || a.state.EarlierPartials[0].Name != p1 {
		t.Fatal("recorded the wrong set:", a.state.EarlierPartials)
	}
	a.recordEarlierPartials(jobs[:1])
	if len(a.state.EarlierPartials) != 1 {
		t.Fatal("duplicate record")
	}
}

func hexOf(b []byte) string {
	const d = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, d[c>>4], d[c&15])
	}
	return string(out)
}

func TestResumeExistingRoutesRefuseExtensionAndWhenOff(t *testing.T) {
	a := testApp(t)
	for _, on := range []bool{false, true} {
		resumeGate(t, on)
		for _, route := range []string{"resume-candidates", "resume-adopt"} {
			for _, origin := range []string{"chrome-extension://abc", "moz-extension://abc"} {
				if code := postRoute(t, a, route, origin, map[string]interface{}{"ID": "x", "Source": "y"}); code == 200 {
					t.Fatal("extension origin was served", route, on)
				}
			}
			w := repairRequest(t, a, route, map[string]interface{}{"ID": "x", "Source": "y"})
			if !on && (w.Code != 400 || !strings.Contains(w.Body.String(), "not available")) {
				t.Fatal("route answered while off", route, w.Code, w.Body.String())
			}
		}
	}
}

// The review window adopts into a job that is still pending. Accepting the review afterwards must keep the adopted proof.
func TestResumeExistingAdoptIntoPendingSurvivesReviewAccept(t *testing.T) {
	resumeGate(t, true)
	a := testApp(t)
	dir := t.TempDir()
	body := bytes.Repeat([]byte("p"), 4096)
	src := filepath.Join(dir, "old.part")
	os.WriteFile(src, body, 0600)
	sum := sha256.Sum256(body)
	url := "https://example.test/pending.zip"
	a.state.EarlierPartials = []EarlierPartial{{Name: src, Size: 4096, SHA256: hexOf(sum[:]), ETag: "\"v1\"", URL: url, Bind: "b"}}
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": url, "Name": "pending.zip", "RequestID": "rq-pend"})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	j := a.state.Jobs[len(a.state.Jobs)-1]
	c := repairRequest(t, a, "resume-candidates", map[string]interface{}{"ID": j.ID})
	if c.Code != 200 || !strings.Contains(c.Body.String(), src) {
		t.Fatal("candidate not listed", c.Code, c.Body.String())
	}
	if r := repairRequest(t, a, "resume-adopt", map[string]interface{}{"ID": j.ID, "Source": src}); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	d := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Name": "pending.zip", "Folder": filepath.Join(dir, "out"), "QueueID": "main", "Action": "queue"})
	if d.Code != 200 || j.Status != "queued" || j.PartState == nil || j.PartState.Size != 4096 || j.Done != 4096 || j.ETag != "\"v1\"" {
		t.Fatal("accept lost the adopted proof", d.Code, d.Body.String(), j.Status, j.PartState, j.Done)
	}
	if b, e := os.ReadFile(j.PartState.Name); e != nil || !bytes.Equal(b, body) {
		t.Fatal("staged bytes wrong", e)
	}
}

func TestResumeExistingProofStaysOutOfTheUIState(t *testing.T) {
	a := testApp(t)
	hash := strings.Repeat("ef", 32)
	a.state.EarlierPartials = []EarlierPartial{{Name: "/secret/dir/.sail-old.part", Size: 10, SHA256: hash, ETag: "\"v\"", URL: "https://example.test/f", Bind: "bind-digest-xyz"}}
	ui, _ := json.Marshal(a.syncSafeState())
	for _, bad := range []string{"/secret/dir", hash, "bind-digest-xyz", "EarlierPartials"} {
		if strings.Contains(string(ui), bad) {
			t.Fatal("UI state carries earlier-partial proof", bad)
		}
	}
	if len(a.state.EarlierPartials) != 1 {
		t.Fatal("the saved state lost its record")
	}
}
