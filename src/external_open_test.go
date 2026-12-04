package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCleanExternalURL(t *testing.T) {
	for _, ok := range []string{"https://subdl.com/panel/api", "http://example.com/a?b=c", "https://www.opensubtitles.com/en/consumers"} {
		if _, e := cleanExternalURL(ok); e != nil {
			t.Fatal(ok, e)
		}
	}
	for _, bad := range []string{"", "file:///C:/Windows/system32/calc.exe", "javascript:alert(1)", "ms-msdt:/x", "https://user:pw@example.com/", "C:\\Windows\\a.exe", "https://a.com/ b", "//example.com", "https:///x", "https://a.com/\r\nX: y", "\\\\host\\share"} {
		if _, e := cleanExternalURL(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestOpenExternalRoute(t *testing.T) {
	a, e := newApp(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var got []string
	old := openBrowserFn
	openBrowserFn = func(s string) error { got = append(got, s); return nil }
	defer func() { openBrowserFn = old }()
	do := func(hdr bool, body string) int {
		r := httptest.NewRequest("POST", "/"+a.token+"/open-external", strings.NewReader(body))
		r.Host = a.host
		if hdr {
			r.Header.Set("X-Sail", "1")
		}
		w := httptest.NewRecorder()
		a.handler(w, r)
		return w.Code
	}
	if do(true, `{"Url":"https://subdl.com/panel/api"}`) != http.StatusOK || len(got) != 1 || got[0] != "https://subdl.com/panel/api" {
		t.Fatal("good link not opened", got)
	}
	if do(false, `{"Url":"https://subdl.com/"}`) == 200 || do(true, `{"Url":"file:///etc/passwd"}`) == 200 || len(got) != 1 {
		t.Fatal("bad request opened", got)
	}
}

func TestPlayerStatusOnlyWarnsWhenMissing(t *testing.T) {
	a, e := newApp(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	old := torrentPlayerAvailable
	defer func() { torrentPlayerAvailable = old }()
	for _, have := range []bool{false, true} {
		torrentPlayerAvailable = func() bool { return have }
		r := httptest.NewRequest("POST", "/"+a.token+"/torrents", strings.NewReader(`{"Action":"player-status"}`))
		r.Host = a.host
		r.Header.Set("X-Sail", "1")
		w := httptest.NewRecorder()
		a.handler(w, r)
		want := `{"installed":false}`
		if have {
			want = `{"installed":true}`
		}
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != want {
			t.Fatal(have, w.Code, w.Body.String())
		}
	}
}
