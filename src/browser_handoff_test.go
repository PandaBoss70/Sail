package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestBrowserHintsSeparateFromEngine(t *testing.T) {
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://files.example.test/final.zip", "OriginalURL": "https://drive.example.test/initial", "Name": "folder.zip", "RequestID": "browser-7-123", "BrowserMIME": "application/zip", "BrowserTotal": 1234})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	if j.BrowserMetadata == nil || j.BrowserMetadata.TotalBytes != 1234 || j.BrowserMetadata.MIME != "application/zip" || j.Total != -1 || j.Done != 0 || j.Running || j.Status != "pending" {
		t.Fatalf("incorrect hints/state: %+v", j)
	}
	loaded, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if loaded.state.Jobs[0].BrowserMetadata.TotalBytes != 1234 {
		t.Fatal("hints not durable")
	}
}
func TestBrowserHintsUnknownAndUntrusted(t *testing.T) {
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/final.zip", "RequestID": "browser-1-123", "Name": "../bad.zip"})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	if j.BrowserMetadata.TotalBytes != -1 || j.Name != "bad.zip" {
		t.Fatal(j)
	}
	w = repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://example.test/a", "OriginalURL": "file:///private", "RequestID": "browser-2-123"})
	if w.Code == 200 || len(a.state.Jobs) != 1 {
		t.Fatal("accepted invalid origin")
	}
}
func TestBrowserFallbackGuardsAndCancel(t *testing.T) {
	for _, status := range []string{"pending", "error", "paused", "canceled", "queued", "scheduled", "downloading", "complete"} {
		t.Run(status, func(t *testing.T) {
			a := testApp(t)
			j := &Job{ID: "job", Name: "a.zip", Status: status, RequestID: "browser-1-123", Decision: "accepted"}
			a.state.Jobs = []*Job{j}
			w := repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID})
			allowed := status == "pending" || status == "error" || status == "paused" || status == "canceled"
			if (w.Code == 200) != allowed {
				t.Fatal(status, w.Code, w.Body.String())
			}
			if allowed && (j.Decision != "browser" || j.Status != "canceled") {
				t.Fatal(j)
			}
		})
	}
	a := testApp(t)
	j := &Job{ID: "job", Status: "error", RequestID: "browser-1-123", Running: true}
	a.state.Jobs = []*Job{j}
	if repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID}).Code == 200 {
		t.Fatal("running returned")
	}
	j.Running = false
	j.Status = "canceled"
	j.Decision = "cancel"
	if repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID}).Code == 200 {
		t.Fatal("explicit cancel undone")
	}
	j.RequestID = "manual"
	j.Decision = "accepted"
	j.Status = "error"
	if repairRequest(t, a, "browser-fallback", map[string]interface{}{"ID": j.ID}).Code == 200 {
		t.Fatal("manual job returned")
	}
}
func TestBrowserHintDoesNotMakeHTMLAFile(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>not a zip</html>"))
	}))
	defer s.Close()
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": s.URL, "Name": "folder.zip", "RequestID": "browser-1-123", "BrowserMIME": "application/zip", "BrowserTotal": 999})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	j.Running = true
	j.Status = "downloading"
	a.download(context.Background(), j)
	if j.Status != "error" || j.Done != 0 {
		t.Fatalf("false success: %+v", j)
	}
	if _, e := os.Stat(filepath.Join(a.state.Folder, j.Name)); !os.IsNotExist(e) {
		t.Fatal("HTML saved as ZIP")
	}
}
func TestBrowserFinalURLIndependentTransfer(t *testing.T) {
	payload := []byte("PK\x03\x04standalone Sail fixture")
	var browserCookie bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			browserCookie = true
		}
		if r.URL.Path == "/initial" {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("confirmation"))
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Write(payload)
	}))
	defer s.Close()
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": s.URL + "/final.zip", "OriginalURL": s.URL + "/initial", "Name": "folder.zip", "RequestID": "browser-1-123", "BrowserMIME": "application/zip", "BrowserTotal": 999})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	j.Running = true
	j.Status = "downloading"
	a.download(context.Background(), j)
	content, e := os.ReadFile(filepath.Join(a.state.Folder, j.Name))
	if e != nil || !bytes.Equal(content, payload) || j.Status != "complete" || browserCookie {
		b, _ := json.Marshal(j)
		t.Fatal(e, string(b))
	}
	if j.Total != int64(len(payload)) {
		t.Fatal("engine used browser hint as verified total")
	}
}

func runBrowserHandoff(t *testing.T, a *App, final, original, requestID string) *Job {
	t.Helper()
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": final, "OriginalURL": original, "Name": "pkg.zip", "RequestID": requestID, "BrowserMIME": "application/zip", "BrowserTotal": -1})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	j.Running = true
	j.Status = "downloading"
	a.download(context.Background(), j)
	return j
}

// A signed link taken after a redirect can expire before the download starts. Sail asks again from the address the browser
// started with and follows the redirect to a fresh link.
func TestBrowserHandoffRetriesFromOriginalAddressWhenSignedLinkRefused(t *testing.T) {
	for _, code := range []int{401, 403, 404, 410} {
		payload := []byte("PK\x03\x04fresh signed link payload")
		hits := map[string]int{}
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits[r.URL.Path]++
			switch r.URL.Path {
			case "/expired":
				http.Error(w, "expired", code)
			case "/asset":
				http.Redirect(w, r, "/fresh.zip", http.StatusFound)
			default:
				w.Header().Set("Content-Type", "application/zip")
				w.Write(payload)
			}
		}))
		a := testApp(t)
		j := runBrowserHandoff(t, a, s.URL+"/expired", s.URL+"/asset", "browser-5-1")
		content, e := os.ReadFile(filepath.Join(a.state.Folder, j.Name))
		s.Close()
		if e != nil || !bytes.Equal(content, payload) || j.Status != "complete" || j.AutoBrowserFallback {
			b, _ := json.Marshal(j)
			t.Fatal(code, e, string(b))
		}
		if hits["/expired"] < 1 || hits["/asset"] != 1 || hits["/fresh.zip"] != 1 {
			t.Fatal(code, hits)
		}
	}
}

// When the site refuses both addresses, the file goes back to the browser on its own.
func TestBrowserHandoffHandsBackToBrowserWhenSiteRefuses(t *testing.T) {
	for _, code := range []int{401, 403, 404, 410} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "no", code)
		}))
		a := testApp(t)
		j := runBrowserHandoff(t, a, s.URL+"/signed", s.URL+"/asset", "browser-6-1")
		s.Close()
		if j.Status != "canceled" || j.Decision != "browser" || !j.AutoBrowserFallback || j.Error != "" {
			b, _ := json.Marshal(j)
			t.Fatal(code, string(b))
		}
		if _, e := os.Stat(filepath.Join(a.state.Folder, j.Name)); !os.IsNotExist(e) {
			t.Fatal("file saved from a refused response")
		}
	}
}

// Other failures and other kinds of jobs keep their normal error. Nothing is handed back.
func TestBrowserHandoffFallbackIsLimited(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/server-error" {
			http.Error(w, "no", 500)
			return
		}
		http.Error(w, "no", 404)
	}))
	defer s.Close()
	a := testApp(t)
	j := runBrowserHandoff(t, a, s.URL+"/server-error", s.URL+"/asset", "browser-7-1")
	if j.Status != "error" || j.AutoBrowserFallback || j.Decision == "browser" {
		b, _ := json.Marshal(j)
		t.Fatal(string(b))
	}
	b := testApp(t)
	// A link sent for review is a browser handoff too: when the site refuses Sail it goes back to the browser.
	l := runBrowserHandoff(t, b, s.URL+"/gone", "", "link-abcdefgh-1")
	if l.Status != "canceled" || !l.AutoBrowserFallback || l.Decision != "browser" {
		x, _ := json.Marshal(l)
		t.Fatal(string(x))
	}
	// A job with no browser request id keeps its normal error.
	c := testApp(t)
	m := runBrowserHandoff(t, c, s.URL+"/gone", "", "")
	if m.Status != "error" || m.AutoBrowserFallback || m.Decision == "browser" {
		x, _ := json.Marshal(m)
		t.Fatal(string(x))
	}
}

// The cookies for the original address are kept in memory for that exact host only.
func TestBrowserOriginalCookiesStayWithTheirHost(t *testing.T) {
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": "https://objects.example.test/signed.zip", "OriginalURL": "https://orig-cookie.example.test/asset", "OriginalCookies": "session=abc", "Name": "pkg.zip", "RequestID": "browser-8-1", "BrowserTotal": -1})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	first, _ := http.NewRequest("GET", "https://objects.example.test/signed.zip", nil)
	req, e := newOriginalRequest(context.Background(), first, "https://orig-cookie.example.test/asset", "", "")
	if e != nil || req.Header.Get("Cookie") != "session=abc" {
		t.Fatal(e, req.Header)
	}
	signed, _ := http.NewRequest("GET", "https://objects.example.test/signed.zip", nil)
	applyBrowserCookies(signed)
	if signed.Header.Get("Cookie") != "" {
		t.Fatal("original-address cookies reached another host")
	}
}

// The extension hands over the cookies of the original address and restarts the browser download from that address.
func TestBrowserFallbackExtensionSide(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	if out, e := exec.Command(node, "browser_fallback_extension_test.cjs").CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}

// A link sent for review that needs the sign-in: the cookies reach the first site only, the redirect to the signed address
// on another host carries none, and the file is saved by Sail. Without the cookies the site refuses and the link is handed back.
func TestLinkHandoffUsesSignInCookiesOnlyForItsHost(t *testing.T) {
	payload := []byte("PK\x03\x04private release asset")
	var objectsCookie string
	objects := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		objectsCookie += r.Header.Get("Cookie")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.Write(payload)
	}))
	defer objects.Close()
	private := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Cookie"), "user_session=s3cret") {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, objects.URL+"/signed?sig=1", 302)
	}))
	defer private.Close()
	transferTestTLS = private.Client().Transport.(*http.Transport).TLSClientConfig
	defer func() { transferTestTLS = nil }()
	link := private.URL + "/o/r/releases/download/v1/pkg.zip"

	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": link, "Name": "pkg.zip", "RequestID": "link-abcdefgh-1", "BrowserCookies": "user_session=s3cret"})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	j.Running = true
	j.Status = "downloading"
	a.download(context.Background(), j)
	got, e := os.ReadFile(filepath.Join(a.state.Folder, j.Name))
	if e != nil || !bytes.Equal(got, payload) || j.Status != "complete" {
		b, _ := json.Marshal(j)
		t.Fatal(e, string(b))
	}
	if objectsCookie != "" {
		t.Fatal("sign-in cookies reached the redirect host")
	}

	// No cookies (for example none were available): the site says 404 and the link goes back to the browser.
	browserCookies.Lock()
	browserCookies.m = map[string]browserCookieEntry{}
	browserCookies.Unlock()
	b := testApp(t)
	l := runBrowserHandoff(t, b, link, "", "link-abcdefgh-2")
	if l.Status != "canceled" || l.Decision != "browser" || !l.AutoBrowserFallback {
		x, _ := json.Marshal(l)
		t.Fatal(string(x))
	}
}
