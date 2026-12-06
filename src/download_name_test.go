package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// nameServer answers like the real link in the report: /download/windows redirects to a file path, and the
// final response carries a bare "Content-Disposition: attachment" with no file name.
func nameServer(payload []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/windows":
			http.Redirect(w, r, "/downloads/TokShare-Setup-2.2.1-x64.exe", http.StatusFound)
		case "/downloads/TokShare-Setup-2.2.1-x64.exe":
			w.Header().Set("Content-Type", "application/vnd.microsoft.portable-executable")
			w.Header().Set("Content-Disposition", "attachment")
			w.Header().Set("ETag", `"abc"`)
			http.ServeContent(w, r, "", time.Unix(1700000000, 0), bytes.NewReader(payload))
		case "/get":
			w.Header().Set("Content-Type", "application/pdf")
			http.ServeContent(w, r, "", time.Unix(1700000000, 0), bytes.NewReader(payload))
		case "/blob":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(payload)
		case "/named":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="Real Name 3.1.msi"`)
			w.Write(payload)
		case "/plain.exe":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(payload)
		}
	}))
}

func runNamed(t *testing.T, a *App, link, typed string) *Job {
	t.Helper()
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": link, "Name": typed})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[len(a.state.Jobs)-1]
	j.Running = true
	j.Status = "downloading"
	a.download(context.Background(), j)
	if j.Status != "complete" {
		t.Fatalf("not complete: %s %s", j.Status, j.Error)
	}
	return j
}

func TestRedirectLinkWithBareDispositionGetsFileNameAndExtension(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 4096)
	s := nameServer(payload)
	defer s.Close()
	a := testApp(t)
	j := runNamed(t, a, s.URL+"/download/windows", "")
	t.Logf("saved as %q", j.Name)
	if j.Name != "TokShare-Setup-2.2.1-x64.exe" {
		t.Fatalf("name %q", j.Name)
	}
	if _, e := os.Stat(filepath.Join(a.state.Folder, j.Name)); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(a.state.Folder, "windows")); !os.IsNotExist(e) {
		t.Fatal("a file called windows exists")
	}
}

func TestRedirectLinkLargeParallelPathKeepsName(t *testing.T) {
	payload := bytes.Repeat([]byte("y"), 3<<20)
	s := nameServer(payload)
	defer s.Close()
	a := testApp(t)
	j := runNamed(t, a, s.URL+"/download/windows", "")
	t.Logf("saved as %q", j.Name)
	if j.Name != "TokShare-Setup-2.2.1-x64.exe" {
		t.Fatalf("name %q", j.Name)
	}
	b, e := os.ReadFile(filepath.Join(a.state.Folder, j.Name))
	if e != nil || !bytes.Equal(b, payload) {
		t.Fatalf("file wrong: %v", e)
	}
}

func TestNoExtensionNoFilenameLinkUsesContentType(t *testing.T) {
	payload := bytes.Repeat([]byte("z"), 2048)
	s := nameServer(payload)
	defer s.Close()
	a := testApp(t)
	j := runNamed(t, a, s.URL+"/get", "")
	t.Logf("/get (application/pdf) saved as %q", j.Name)
	if j.Name != "get.pdf" {
		t.Fatalf("name %q", j.Name)
	}
	j2 := runNamed(t, a, s.URL+"/blob", "")
	t.Logf("/blob (octet-stream, nothing else) saved as %q", j2.Name)
	if j2.Name != "blob" {
		t.Fatalf("name %q", j2.Name)
	}
	j3 := runNamed(t, a, s.URL+"/", "")
	t.Logf("bare host saved as %q", j3.Name)
}

func TestDispositionNameWinsOverLinkName(t *testing.T) {
	s := nameServer([]byte("data"))
	defer s.Close()
	a := testApp(t)
	j := runNamed(t, a, s.URL+"/named", "")
	t.Logf("saved as %q", j.Name)
	if j.Name != "Real Name 3.1.msi" {
		t.Fatalf("name %q", j.Name)
	}
}

func TestTypedOrExtensionNamesAreNeverChanged(t *testing.T) {
	s := nameServer([]byte("data"))
	defer s.Close()
	a := testApp(t)
	if j := runNamed(t, a, s.URL+"/download/windows", "my-installer"); j.Name != "my-installer" {
		t.Fatalf("typed name changed to %q", j.Name)
	}
	if j := runNamed(t, a, s.URL+"/plain.exe", ""); j.Name != "plain.exe" {
		t.Fatalf("link name with extension changed to %q", j.Name)
	}
}

func TestSameNameAlreadyThereGetsNumbered(t *testing.T) {
	s := nameServer([]byte("data"))
	defer s.Close()
	a := testApp(t)
	os.MkdirAll(a.state.Folder, 0o755)
	os.WriteFile(filepath.Join(a.state.Folder, "TokShare-Setup-2.2.1-x64.exe"), []byte("old"), 0o644)
	j := runNamed(t, a, s.URL+"/download/windows", "")
	t.Logf("saved as %q", j.Name)
	if j.Name != "TokShare-Setup-2.2.1-x64 (2).exe" {
		t.Fatalf("name %q", j.Name)
	}
}

func TestReviewDialogSuggestsResolvedName(t *testing.T) {
	s := nameServer([]byte("data"))
	defer s.Close()
	a := testApp(t)
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": s.URL + "/download/windows", "Name": ""})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	mw := repairRequest(t, a, "metadata", map[string]interface{}{"ID": j.ID})
	t.Logf("review metadata: %s", mw.Body.String())
	if !bytes.Contains(mw.Body.Bytes(), []byte(`"name":"TokShare-Setup-2.2.1-x64.exe"`)) {
		t.Fatal(mw.Body.String())
	}
}

func TestBrowserHandoffNameWithoutExtensionGetsOne(t *testing.T) {
	s := nameServer([]byte("data"))
	defer s.Close()
	a := testApp(t)
	final := s.URL + "/downloads/TokShare-Setup-2.2.1-x64.exe"
	w := repairRequest(t, a, "prepare", map[string]interface{}{"URL": final, "Name": "windows", "RequestID": "browser-1-9", "BrowserMIME": "application/vnd.microsoft.portable-executable", "BrowserTotal": 4})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	j := a.state.Jobs[0]
	mw := repairRequest(t, a, "metadata", map[string]interface{}{"ID": j.ID})
	t.Logf("handoff review metadata: %s", mw.Body.String())
	if !bytes.Contains(mw.Body.Bytes(), []byte(`"name":"TokShare-Setup-2.2.1-x64.exe"`)) {
		t.Fatal(mw.Body.String())
	}
	// A handoff whose name has no extension and whose link says nothing either gets one from the type.
	w = repairRequest(t, a, "prepare", map[string]interface{}{"URL": s.URL + "/blob2", "Name": "windows", "RequestID": "browser-1-10", "BrowserMIME": "application/vnd.microsoft.portable-executable", "BrowserTotal": 4})
	j2 := a.state.Jobs[1]
	mw = repairRequest(t, a, "metadata", map[string]interface{}{"ID": j2.ID})
	t.Logf("handoff (type only) review metadata: %s", mw.Body.String())
	if !bytes.Contains(mw.Body.Bytes(), []byte(`"name":"windows.exe"`)) {
		t.Fatal(mw.Body.String())
	}
}

func TestResolveDownloadNameOrder(t *testing.T) {
	u := func(s string) *url.URL { x, _ := url.Parse(s); return x }
	cases := []struct{ cur, disp, kind, final, want string }{
		{"windows", `attachment; filename="A B.exe"`, "", "https://h/x/y.bin", "A B.exe"},
		{"windows", "attachment", "application/pdf", "https://h/x/Report.pdf", "Report.pdf"},
		{"windows", "attachment", "application/vnd.microsoft.portable-executable", "https://h/x/windows", "windows.exe"},
		{"get.php", "", "application/zip", "https://h/x/get.php", "get.zip"},
		{"download.bin", "", "application/octet-stream", "https://h/", "download.bin"},
	}
	for _, c := range cases {
		d := ""
		if c.disp != "" {
			d = dispositionName(c.disp)
			if c.disp == "attachment" {
				d = ""
			}
		}
		if got := resolveDownloadName(c.cur, u(c.final), d, c.kind); got != c.want {
			t.Errorf("%+v got %q", c, got)
		}
	}
}
