package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type clipSrc struct {
	mu      sync.Mutex
	starts  atomic.Int32
	running atomic.Int32
	feed    func(string)
	ctx     context.Context
}

func (c *clipSrc) factory() clipSourceFactory {
	return func(ctx context.Context, on func(string)) {
		c.starts.Add(1)
		c.running.Add(1)
		defer c.running.Add(-1)
		c.mu.Lock()
		c.feed, c.ctx = on, ctx
		c.mu.Unlock()
		<-ctx.Done()
	}
}
func (c *clipSrc) send(s string) {
	c.mu.Lock()
	f := c.feed
	c.mu.Unlock()
	f(s)
}
func waitFor(t *testing.T, f func() bool) {
	for i := 0; i < 200; i++ {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timeout")
}

func clipCall(a *App, route string, body map[string]interface{}, origin string, tok bool) *httptest.ResponseRecorder {
	if tok {
		body["ExpectedSettingsToken"] = a.settingsTokens()[route]
	}
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "http://"+a.host+"/abc/"+route, bytes.NewReader(b))
	r.Header.Set("X-Sail", "1")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	a.handler(w, r)
	return w
}

func TestAuditClipLifecycleAndRollback(t *testing.T) {
	a := testApp(t)
	src := &clipSrc{}
	a.clipFactory = src.factory()
	for i := 0; i < 5; i++ { // off/on churn
		a.mu.Lock()
		if e := a.saveClipboardCapture(true); e != nil {
			t.Fatal(e)
		}
		a.mu.Unlock()
		waitFor(t, func() bool { return src.running.Load() == 1 })
		a.mu.Lock()
		a.saveClipboardCapture(false)
		a.mu.Unlock()
		waitFor(t, func() bool { return src.running.Load() == 0 })
	}
	// enable twice must not start twice
	a.mu.Lock()
	a.saveClipboardCapture(true)
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	if src.running.Load() != 1 {
		t.Fatal("running", src.running.Load())
	}
	// save failure on enable->disable keeps state and listener
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	a.mu.Lock()
	e := a.saveClipboardCapture(false)
	on := a.state.ClipboardCapture
	stop := a.clipStop != nil
	a.mu.Unlock()
	if e == nil || !on || !stop || src.running.Load() != 1 {
		t.Fatal("disable save failure not rolled back", e, on, stop)
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
	// late text from an old listener after off is dropped
	src.send("https://a.example.com/1.zip")
	a.mu.Lock()
	n := len(a.clip.list())
	oldCtx := src.ctx
	a.saveClipboardCapture(false)
	a.mu.Unlock()
	src.feed("https://late.example.com/x.zip")
	if n != 1 || len(a.clip.list()) != 0 || oldCtx.Err() == nil {
		t.Fatal("late/clear", n, len(a.clip.list()))
	}
	// failure on enable save: no listener
	b := testApp(t)
	b.clipFactory = src.factory()
	os.Mkdir(filepath.Join(b.dir, "state.tmp"), 0700)
	b.mu.Lock()
	e = b.saveClipboardCapture(true)
	b.mu.Unlock()
	if e == nil || b.state.ClipboardCapture || b.clipStop != nil {
		t.Fatal("enable failure", e)
	}
	// unavailable platform refuses
	c := testApp(t)
	if platformClipboardSource == nil {
		c.mu.Lock()
		e = c.saveClipboardCapture(true)
		c.mu.Unlock()
		if e == nil || c.state.ClipboardCapture {
			t.Fatal("unavailable accepted")
		}
	}
	// startup: persisted on restarts the listener once
	d := testApp(t)
	d.clipFactory = src.factory()
	d.mu.Lock()
	d.state.ClipboardCapture = true
	d.clipSync()
	d.clipSync()
	d.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	if src.running.Load() != 1 {
		t.Fatal("startup sync running", src.running.Load())
	}
}

func TestAuditClipRacesRace(t *testing.T) {
	a := testApp(t)
	src := &clipSrc{}
	a.clipFactory = src.factory()
	a.mu.Lock()
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	waitFor(t, func() bool { return src.running.Load() == 1 })
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				switch g {
				case 0:
					a.mu.Lock()
					a.saveClipboardCapture(i%2 == 0)
					a.mu.Unlock()
				case 1:
					src.mu.Lock()
					f := src.feed
					src.mu.Unlock()
					if f != nil {
						f(fmt.Sprintf("https://h%d.example.com/f.zip", i))
					}
				case 2:
					a.mu.Lock()
					a.clipboardRoute("clipboard-list", false, "", "")
					a.mu.Unlock()
				case 3:
					a.mu.Lock()
					a.clipboardRoute("clipboard-dismiss", false, "x", "y")
					a.mu.Unlock()
				}
			}
		}(g)
	}
	wg.Wait()
	a.mu.Lock()
	a.saveClipboardCapture(false)
	a.mu.Unlock()
	waitFor(t, func() bool { return src.running.Load() == 0 })
	if len(a.clip.list()) != 0 {
		t.Fatal("candidates after off")
	}
}

func TestAuditClipCandidateRules(t *testing.T) {
	now := time.Unix(1000, 0)
	s := &clipStore{now: func() time.Time { return now }}
	s.offer([]string{"https://a.example.com/x.zip"}, nil)
	c := s.list()[0]
	if _, ok := s.take(c.ID, "https://a.example.com/y.zip"); ok {
		t.Fatal("changed address accepted")
	}
	if _, ok := s.take("clipX", c.URL); ok {
		t.Fatal("wrong id accepted")
	}
	if u, ok := s.take(c.ID, c.URL); !ok || u != c.URL {
		t.Fatal("take")
	}
	if _, ok := s.take(c.ID, c.URL); ok {
		t.Fatal("replay")
	}
	s.offer([]string{"https://b.example.com/x.zip"}, nil)
	c = s.list()[0]
	now = now.Add(clipTTL + time.Second)
	if _, ok := s.take(c.ID, c.URL); ok || len(s.list()) != 0 {
		t.Fatal("expired accepted")
	}
	// dedupe with pending and with known jobs
	s.offer([]string{"https://c.example.com/x", "https://c.example.com/x"}, nil)
	s.offer([]string{"https://c.example.com/x", "https://d.example.com/x"}, func(u string) bool { return strings.Contains(u, "d.example") })
	if len(s.list()) != 1 {
		t.Fatal("dedupe", len(s.list()))
	}
}

func TestAuditClipPendingCapREPRO(t *testing.T) {
	s2 := &clipStore{}
	for i := 0; i < 500; i++ {
		var l []string
		for k := 0; k < clipMaxLinks; k++ {
			l = append(l, fmt.Sprintf("https://h%d-%d.example.com/f.zip", i, k))
		}
		s2.offer(l, nil)
	}
	if n := len(s2.list()); n > 50 {
		t.Errorf("DEFECT: pending candidates unbounded: %d after 500 copies", n)
	}
}

func TestAuditClipExtraction(t *testing.T) {
	big := "https://a.example.com/" + strings.Repeat("a", 3000)
	for in, want := range map[string]int{
		"see https://a.example.com/x.zip, ok": 1, "ftp://a.example.com/x": 0, "https://u:p@a.example.com/x": 0, "javascript:alert(1)": 0, "file:///etc/passwd": 0, big: 0,
		"http://a.example.com/a http://a.example.com/a": 1, "(https://en.wikipedia.org/wiki/Foo_(bar))": 1, "": 0,
	} {
		got := extractClipboardLinks(in)
		if len(got) != want {
			t.Errorf("%.40q -> %v want %d", in, got, want)
		}
	}
	// huge text bounded, no panic
	h := strings.Repeat("https://a.example.com/x ", 100000)
	if len(extractClipboardLinks(h)) > clipMaxLinks {
		t.Error("link cap")
	}
	t.Logf("wikipedia paren URL -> %v", extractClipboardLinks("https://en.wikipedia.org/wiki/Foo_(bar)"))
}

func TestAuditClipRoutesOriginTokenPrivacy(t *testing.T) {
	a := testApp(t)
	src := &clipSrc{}
	a.clipFactory = src.factory()
	var logbuf bytes.Buffer
	log.SetOutput(&logbuf)
	defer log.SetOutput(os.Stderr)
	secret := "https://files.example.com/a.zip?marker=CLIPSECRETMARK"
	if w := clipCall(a, "clipboard-capture", map[string]interface{}{"ClipboardCapture": true}, "http://"+a.host, false); w.Code != 409 {
		t.Fatal("no token", w.Code)
	}
	if w := clipCall(a, "clipboard-capture", map[string]interface{}{"ClipboardCapture": true}, "chrome-extension://x", true); w.Code != 403 {
		t.Fatal("ext origin", w.Code)
	}
	if w := clipCall(a, "clipboard-capture", map[string]interface{}{"ClipboardCapture": true}, "https://evil.example", true); w.Code != 403 {
		t.Fatal("foreign origin", w.Code)
	}
	old := a.settingsTokens()["clipboard-capture"]
	if w := clipCall(a, "clipboard-capture", map[string]interface{}{"ClipboardCapture": true}, "http://"+a.host, true); w.Code != 200 {
		t.Fatal("enable", w.Code, w.Body.String())
	}
	if a.settingsTokens()["clipboard-capture"] == old {
		t.Fatal("token did not change after edit (replay)")
	}
	waitFor(t, func() bool { return src.running.Load() == 1 })
	src.send("copied: " + secret)
	var id string
	w := clipCall(a, "clipboard-list", map[string]interface{}{}, "http://"+a.host, false)
	var lr struct{ Items []struct{ ID, URL string } }
	json.Unmarshal(w.Body.Bytes(), &lr)
	if len(lr.Items) != 1 {
		t.Fatal("list", w.Body.String())
	}
	id = lr.Items[0].ID
	for _, route := range []string{"clipboard-list", "clipboard-use", "clipboard-dismiss"} {
		if w := clipCall(a, route, map[string]interface{}{"ClipboardID": id, "ClipboardURL": secret}, "chrome-extension://x", false); w.Code != 403 || strings.Contains(w.Body.String(), "CLIPSECRETMARK") {
			t.Error("ext origin", route, w.Code)
		}
		if w := clipCall(a, route, map[string]interface{}{"ClipboardID": id, "ClipboardURL": secret}, "https://evil.example", false); w.Code != 403 {
			t.Error("foreign", route, w.Code)
		}
	}
	// leak scan: state route, state.json, other routes, logs, error text
	a.mu.Lock()
	a.save()
	a.mu.Unlock()
	st, _ := os.ReadFile(filepath.Join(a.dir, "state.json"))
	sr := httptest.NewRecorder()
	rq := httptest.NewRequest("GET", "http://"+a.host+"/abc/state", nil)
	rq.Header.Set("X-Sail", "1")
	a.handler(sr, rq)
	if bytes.Contains(st, []byte("CLIPSECRETMARK")) || strings.Contains(sr.Body.String(), "CLIPSECRETMARK") || strings.Contains(logbuf.String(), "CLIPSECRETMARK") {
		t.Fatal("clipboard text leaked into state/log")
	}
	t.Logf("state route code=%d len=%d", sr.Code, sr.Body.Len())
	// use with wrong shown address fails, error has no URL
	w = clipCall(a, "clipboard-use", map[string]interface{}{"ClipboardID": id, "ClipboardURL": "https://other.example.com/"}, "http://"+a.host, false)
	if w.Code == 200 || strings.Contains(w.Body.String(), "CLIPSECRETMARK") {
		t.Fatal("wrong shown", w.Code)
	}
	w = clipCall(a, "clipboard-use", map[string]interface{}{"ClipboardID": id, "ClipboardURL": lr.Items[0].URL}, "http://"+a.host, false)
	if w.Code != 200 || len(a.state.Jobs) != 0 {
		t.Fatal("use", w.Code, len(a.state.Jobs))
	}
	if w = clipCall(a, "clipboard-use", map[string]interface{}{"ClipboardID": id, "ClipboardURL": lr.Items[0].URL}, "http://"+a.host, false); w.Code == 200 {
		t.Fatal("replay")
	}
	// off: list empty, text ignored
	clipCall(a, "clipboard-capture", map[string]interface{}{"ClipboardCapture": false}, "http://"+a.host, true)
	w = clipCall(a, "clipboard-list", map[string]interface{}{}, "http://"+a.host, false)
	if !strings.Contains(w.Body.String(), `"Items":[]`) {
		t.Fatal("off list", w.Body.String())
	}
	_ = runtime.NumGoroutine
}

func TestAuditClipNoAutoAddNoNetwork(t *testing.T) {
	a := testApp(t)
	src := &clipSrc{}
	a.clipFactory = src.factory()
	var hits atomic.Int32
	srv := httptest.NewServer(nil)
	srv.Config.Handler = http_HandlerFunc(func() { hits.Add(1) })
	defer srv.Close()
	a.mu.Lock()
	a.saveClipboardCapture(true)
	a.mu.Unlock()
	waitFor(t, func() bool { return src.running.Load() == 1 })
	src.send(srv.URL + "/f.zip")
	time.Sleep(50 * time.Millisecond)
	a.mu.Lock()
	jobs := len(a.state.Jobs)
	a.mu.Unlock()
	if hits.Load() != 0 || jobs != 0 {
		t.Fatal("auto network/add", hits.Load(), jobs)
	}
}

type http_HandlerFunc func()

func (f http_HandlerFunc) ServeHTTP(w http.ResponseWriter, r *http.Request) { f() }
