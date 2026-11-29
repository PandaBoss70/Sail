package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func zipFixture(t *testing.T) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range []string{"readme.txt", "folder/a.bin", "<img src=x onerror=alert(1)>"} {
		w, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		w.Write([]byte("sample"))
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestZIPPreviewActualMetadataOnly(t *testing.T) {
	data := zipFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "PreviewClient/1" {
			t.Error(r.UserAgent())
		}
		w.Header().Set("ETag", `"zip"`)
		http.ServeContent(w, r, "file.zip", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer server.Close()
	p, e := previewRemoteZIP(context.Background(), server.URL, "", "PreviewClient/1")
	if e != nil || len(p.Entries) != 3 || p.Entries[0].Name != "readme.txt" || p.Entries[0].Size != 6 {
		t.Fatal(p, e)
	}
	if p.BytesRead > zipPreviewBudget {
		t.Fatal("budget")
	}
}
func TestZIPPreviewRejectNetworkAndMalformed(t *testing.T) {
	for _, mode := range []string{"rangeignored", "weak", "changed", "bad", "wrongrange", "short", "zip64"} {
		t.Run(mode, func(t *testing.T) {
			data := zipFixture(t)
			if mode == "bad" {
				data = bytes.Repeat([]byte("x"), 100)
			}
			if mode == "zip64" {
				data[len(data)-12] = 255
				data[len(data)-11] = 255
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				etag := `"zip"`
				if mode == "weak" {
					etag = `W/"zip"`
				}
				if mode == "changed" && r.Method == "GET" {
					etag = `"other"`
				}
				w.Header().Set("ETag", etag)
				if mode == "rangeignored" {
					w.Header().Set("Content-Length", fmt.Sprint(len(data)))
					if r.Method != "HEAD" {
						w.Write(data)
					}
					return
				}
				if mode == "wrongrange" && r.Method == "GET" {
					w.Header().Set("Content-Range", "bytes 0-1/2")
					w.WriteHeader(206)
					w.Write(data)
					return
				}
				if mode == "short" && r.Method == "GET" {
					w.Header().Set("Content-Length", fmt.Sprint(len(data)))
					w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(data)-1, len(data)))
					w.WriteHeader(206)
					w.Write(data[:5])
					return
				}
				http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
			}))
			defer s.Close()
			if _, e := previewRemoteZIP(context.Background(), s.URL, "", ""); e == nil {
				t.Fatal("accepted", mode)
			}
		})
	}
}
func TestZIPPreviewBudgetAndCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := previewRemoteZIP(ctx, "http://127.0.0.1:1", "", ""); e == nil {
		t.Fatal("canceled")
	}
	r := &remoteZIPReader{total: 100, used: zipPreviewBudget}
	if _, e := r.ReadAt(make([]byte, 1), 0); e == nil || !strings.Contains(e.Error(), "limit") {
		t.Fatal(e)
	}
}

func TestZIPPreviewPinsRedirectAndEscapesLabels(t *testing.T) {
	data := zipFixture(t)
	original := 0
	gets := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			gets++
		}
		w.Header().Set("ETag", `"zip"`)
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		original++
		http.Redirect(w, r, target.URL+"/final", 302)
	}))
	defer redirect.Close()
	if _, e := previewRemoteZIP(context.Background(), redirect.URL, "", ""); e != nil {
		t.Fatal(e)
	}
	if original != 1 || gets != 2 {
		t.Fatal(original, gets)
	}
	if got := safeZIPLabel("a\x00\n\u202eb"); got != `a\u{0000}\u{000A}\u{202E}b` {
		t.Fatal(got)
	}
}
func TestZIPPreviewCommentEOCDAndHTMLRejected(t *testing.T) {
	for _, mode := range []string{"comment-eocd", "get-html", "multidisk"} {
		t.Run(mode, func(t *testing.T) {
			data := zipFixture(t)
			if mode == "comment-eocd" {
				pos := len(data) - 22
				binary.LittleEndian.PutUint16(data[pos+20:], 22)
				fake := make([]byte, 22)
				copy(fake, []byte{0x50, 0x4b, 5, 6})
				data = append(data, fake...)
			}
			if mode == "multidisk" {
				binary.LittleEndian.PutUint16(data[len(data)-18:], 1)
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"zip"`)
				if mode == "get-html" && r.Method == "GET" {
					w.Header().Set("Content-Type", "text/html")
				}
				http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
			}))
			defer s.Close()
			if _, e := previewRemoteZIP(context.Background(), s.URL, "", ""); e == nil {
				t.Fatal("accepted", mode)
			}
		})
	}
}
func TestZIPPreviewRouteSingleflightIdentityAndNoMutation(t *testing.T) {
	data := zipFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			close(entered)
			<-release
		}
		w.Header().Set("ETag", `"zip"`)
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "preview", URL: s.URL, Name: "a.zip", Status: "pending"}
	a.state.Jobs = []*Job{j}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		a.zipPreview(w, httptest.NewRequest("POST", "http://test", nil), j.ID)
		done <- w
	}()
	<-entered
	other := httptest.NewRecorder()
	a.zipPreview(other, httptest.NewRequest("POST", "http://test", nil), j.ID)
	if other.Code != 409 {
		t.Fatal(other.Code)
	}
	a.mu.Lock()
	j.Status = "canceled"
	a.mu.Unlock()
	close(release)
	w := <-done
	if w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if j.Done != 0 || j.Total != 0 || j.Folder != "" {
		t.Fatal("preview mutated job")
	}
	a.mu.Lock()
	busy := a.zipPreviewBusy
	a.mu.Unlock()
	if busy {
		t.Fatal("busy leaked")
	}
}

func TestZIPPreviewEscapedLabelAmplification(t *testing.T) {
	for _, name := range []string{strings.Repeat("\x00", 4000), strings.Repeat("a", 4000)} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for i := 0; i < 100; i++ {
			w, e := z.Create(name)
			if e != nil {
				t.Fatal(e)
			}
			w.Write(nil)
		}
		z.Close()
		data := b.Bytes()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"zip"`)
			http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
		}))
		_, e := previewRemoteZIP(context.Background(), srv.URL, "", "")
		srv.Close()
		if e == nil {
			t.Fatal("unbounded labels accepted")
		}
	}
	if safeZIPLabel("a\u2028b") != `a\u{2028}b` {
		t.Fatal("separator not visible")
	}
}

func TestZIPPreviewRouteBodyLimit(t *testing.T) {
	a := testApp(t)
	w := repairRequest(t, a, "zip-preview", map[string]interface{}{"ID": strings.Repeat("x", 5000)})
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
}
func TestZIPPreviewEntryCountLimits(t *testing.T) {
	for _, count := range []int{10000, 10001} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for i := 0; i < count; i++ {
			if _, e := z.Create("a"); e != nil {
				t.Fatal(e)
			}
		}
		z.Close()
		data := b.Bytes()
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"count"`)
			http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
		}))
		p, e := previewRemoteZIP(context.Background(), s.URL, "", "")
		s.Close()
		if count == 10000 && (e != nil || len(p.Entries) != count) {
			t.Fatal(e)
		}
		if count == 10001 && e == nil {
			t.Fatal("entry count not bounded")
		}
	}
}

// Canceling the preview request (the client aborting) must stop Sail's own request to the download server and free the preview slot.
func TestZIPPreviewCancelStopsRemoteRequestAndFreesSlot(t *testing.T) {
	entered := make(chan struct{})
	remoteDone := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-r.Context().Done()
		select {
		case <-remoteDone:
		default:
			close(remoteDone)
		}
	}))
	defer s.Close()
	a := testApp(t)
	j := &Job{ID: "cancelprev", URL: s.URL, Name: "a.zip", Status: "pending"}
	a.state.Jobs = []*Job{j}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		a.zipPreview(w, httptest.NewRequest("POST", "http://test", nil).WithContext(ctx), j.ID)
		done <- w
	}()
	<-entered
	cancel()
	select {
	case <-remoteDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the download server's request was not stopped by the cancel")
	}
	select {
	case w := <-done:
		if w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("preview did not return after cancel")
	}
	a.mu.Lock()
	busy := a.zipPreviewBusy
	a.mu.Unlock()
	if busy {
		t.Fatal("preview slot not freed")
	}
}
