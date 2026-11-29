package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseStreamReviewHLSMaster(t *testing.T) {
	base, _ := url.Parse("https://cdn.example.org/v/master.m3u8")
	body := "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"English\",LANGUAGE=\"en\",URI=\"audio/en.m3u8\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.4d401e,mp4a.40.2\"\nlow/index.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=2400000,AVERAGE-BANDWIDTH=2000000,RESOLUTION=1280x720\nhttps://other.example.org/hi.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1,RESOLUTION=1x1\nhttp://insecure.example.org/x.m3u8\n"
	r, e := parseStreamReview(body, base)
	if e != nil || r.Format != "hls-master" || len(r.Variants) != 4 {
		t.Fatal(r, e)
	}
	if r.Variants[0].Resolution != "1280x720" || r.Variants[0].Bandwidth != 2000000 || r.Variants[0].URL != "https://other.example.org/hi.m3u8" {
		t.Fatal(r.Variants[0])
	}
	for _, v := range r.Variants {
		if v.URL != "" && !strings.HasPrefix(v.URL, "https://") {
			t.Fatal("non-https variant address kept", v)
		}
	}
	var audio, insecure bool
	for _, v := range r.Variants {
		audio = audio || (v.Kind == "audio" && v.URL == "https://cdn.example.org/v/audio/en.m3u8" && v.Language == "en")
		insecure = insecure || (v.Bandwidth == 1 && v.URL == "")
	}
	if !audio || !insecure {
		t.Fatal(r.Variants)
	}
}

func TestParseStreamReviewMediaDashProtectedAndLimits(t *testing.T) {
	base, _ := url.Parse("https://cdn.example.org/v/media.m3u8")
	r, e := parseStreamReview("#EXTM3U\n#EXTINF:4,\nseg1.ts\n#EXT-X-ENDLIST\n", base)
	if e != nil || r.Format != "hls-media" || len(r.Variants) != 1 {
		t.Fatal(r, e)
	}
	if _, e = parseStreamReview("#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,KEYFORMAT=\"com.apple.streamingkeydelivery\",URI=\"skd://x\"\n#EXTINF:4,\ns.ts\n", base); e != errStreamProtected {
		t.Fatal("protected HLS listed", e)
	}
	dash := `<MPD><Period><AdaptationSet contentType="video" mimeType="video/mp4"><Representation id="v1" bandwidth="900000" width="854" height="480" codecs="avc1"/><Representation id="v2" bandwidth="3000000" width="1920" height="1080"/></AdaptationSet><AdaptationSet contentType="audio" lang="en" mimeType="audio/mp4"><Representation id="a1" bandwidth="128000" codecs="mp4a"/></AdaptationSet></Period></MPD>`
	r, e = parseStreamReview(dash, base)
	if e != nil || r.Format != "dash" || len(r.Variants) != 3 || r.Variants[0].Resolution != "1920x1080" {
		t.Fatal(r, e)
	}
	if _, e = parseStreamReview(strings.Replace(dash, "<Period>", "<Period><ContentProtection schemeIdUri=\"urn:x\"/>", 1), base); e != errStreamProtected {
		t.Fatal("protected DASH listed", e)
	}
	if _, e = parseStreamReview(`<!DOCTYPE x [<!ENTITY a "b">]><MPD>&a;</MPD>`, base); e == nil {
		t.Fatal("entity manifest accepted")
	}
	big := "#EXTM3U\n" + strings.Repeat("#EXT-X-STREAM-INF:BANDWIDTH=1\nv.m3u8\n", 500)
	r, e = parseStreamReview(big, base)
	if e != nil || len(r.Variants) != streamReviewMaxVariants || !r.Capped {
		t.Fatal(len(r.Variants), r.Capped, e)
	}
	if _, e = parseStreamReview("hello", base); e == nil {
		t.Fatal("garbage accepted")
	}
}

func TestReviewStreamManifestNeedsHTTPSAndPublicAddress(t *testing.T) {
	for _, u := range []string{"http://cdn.example.org/a.m3u8", "https://user:pw@cdn.example.org/a.m3u8", "ftp://x/a.m3u8", "https://127.0.0.1/a.m3u8", "https://localhost/a.m3u8"} {
		if _, e := reviewStreamManifest(context.Background(), httpsOnlyReviewClient(), u); e == nil {
			t.Fatal("accepted", u)
		}
	}
}

func TestManifestReviewRefusedWhileProxyApplies(t *testing.T) {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(k, "")
	}
	if !manifestReviewDirectAllowed(DownloadProxy{Mode: "direct"}) || !manifestReviewDirectAllowed(DownloadProxy{Mode: "environment"}) {
		t.Fatal("direct or clean environment refused")
	}
	if manifestReviewDirectAllowed(DownloadProxy{Mode: "manual", URL: "http://127.0.0.1:8080"}) || manifestReviewDirectAllowed(DownloadProxy{Mode: "system"}) {
		t.Fatal("manual or system proxy allowed")
	}
	t.Setenv("HTTPS_PROXY", "http://proxy.example.org:3128")
	if manifestReviewDirectAllowed(DownloadProxy{Mode: "environment"}) || !manifestReviewDirectAllowed(DownloadProxy{Mode: "direct"}) {
		t.Fatal("environment proxy variable ignored")
	}
}

func TestStreamProtectionFixturesNamespacesNestingAndLineEndings(t *testing.T) {
	protectedDash := []string{
		`<d:MPD xmlns:d="urn:mpeg:dash:schema:mpd:2011"><d:Period><d:AdaptationSet><d:ContentProtection schemeIdUri="urn:x"/><d:Representation id="a" bandwidth="1"/></d:AdaptationSet></d:Period></d:MPD>`,
		`<MPD xmlns:cenc="urn:mpeg:cenc:2013"><Period><AdaptationSet><Representation id="a" bandwidth="1"><x:ContentProtection xmlns:x="urn:x" schemeIdUri="u"/></Representation></AdaptationSet></Period></MPD>`,
		`<?xml version="1.0"?><MPD><Period><AdaptationSet><contentprotection schemeIdUri="u"/></AdaptationSet></Period></MPD>`,
		`<MPD><Period><AdaptationSet><A><B><C><ContentProtection schemeIdUri="u"/></C></B></A></AdaptationSet></Period></MPD>`,
	}
	for _, d := range protectedDash {
		if _, e := scanStreamManifest(d); e != errStreamProtected {
			t.Fatal("protected DASH not refused:", d, e)
		}
	}
	if _, e := scanStreamManifest(`<MPD><Period><AdaptationSet><Representation id="a" bandwidth="1"/></AdaptationSet></Period>`); e == nil {
		t.Fatal("truncated XML accepted")
	}
	if _, e := scanStreamManifest(`<html><body>hi</body></html>`); e == nil {
		t.Fatal("non-DASH XML accepted")
	}
	if _, e := scanStreamManifest(`<d:MPD xmlns:d="u"><d:Period><d:AdaptationSet><d:Representation id="a" bandwidth="1"/></d:AdaptationSet></d:Period></d:MPD>`); e != nil {
		t.Fatal("clean prefixed DASH refused:", e)
	}
	base, _ := url.Parse("https://cdn.example.org/v/media.m3u8")
	for _, nl := range []string{"\r", "\r\n", "\n"} {
		body := strings.Join([]string{"#EXTM3U", "#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"k\"", "#EXTINF:4,", "s.ts"}, nl)
		if _, e := parseStreamReview(body, base); e != errStreamProtected {
			t.Fatalf("SAMPLE-AES with %q line ends not refused: %v", nl, e)
		}
		clean := strings.Join([]string{"#EXTM3U", "#EXT-X-STREAM-INF:BANDWIDTH=5,RESOLUTION=2x2", "v.m3u8"}, nl)
		if r, e := parseStreamReview(clean, base); e != nil || len(r.Variants) != 1 {
			t.Fatalf("clean master with %q line ends: %v %v", nl, r, e)
		}
	}
}

func TestReviewStreamManifestChecksChildPlaylistsBounded(t *testing.T) {
	var hits int32
	mux := http.NewServeMux()
	media := "#EXTM3U\n#EXTINF:4,\ns.ts\n#EXT-X-ENDLIST\n"
	prot := "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,KEYFORMAT=\"com.apple.streamingkeydelivery\",URI=\"skd://x\"\n#EXTINF:4,\ns.ts\n"
	mux.HandleFunc("/clear.m3u8", func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1); w.Write([]byte(media)) })
	mux.HandleFunc("/prot.m3u8", func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1); w.Write([]byte(prot)) })
	var master strings.Builder
	master.WriteString("#EXTM3U\n")
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(master.String())) })
	s := httptest.NewTLSServer(mux)
	defer s.Close()
	add := func(ref string) { master.WriteString("#EXT-X-STREAM-INF:BANDWIDTH=1000\n" + ref + "\n") }
	add("clear.m3u8")
	add("prot.m3u8")
	add("missing.m3u8")
	add("http://insecure.example.org/x.m3u8")
	add("https://other.example.org/y.m3u8") // another host is counted but never contacted
	add("clear.m3u8")                       // duplicate is not counted twice
	r, e := reviewStreamManifest(context.Background(), s.Client(), s.URL+"/master.m3u8")
	if e != nil || r.ChildTotal != 5 || r.ChildChecked != 2 || r.ChildProtected != 1 || atomic.LoadInt32(&hits) != 2 {
		t.Fatal(r.ChildTotal, r.ChildChecked, r.ChildProtected, hits, e)
	}
	master.Reset()
	master.WriteString("#EXTM3U\n")
	atomic.StoreInt32(&hits, 0)
	for i := 0; i < 12; i++ {
		add("clear.m3u8?v=" + strconv.Itoa(i))
	}
	r, e = reviewStreamManifest(context.Background(), s.Client(), s.URL+"/master.m3u8")
	if e != nil || r.ChildTotal != 12 || r.ChildChecked != streamReviewMaxChildChecks || atomic.LoadInt32(&hits) != int32(streamReviewMaxChildChecks) {
		t.Fatal(r.ChildTotal, r.ChildChecked, hits, e)
	}
}

func TestReviewStreamManifestChildRedirectCannotLeaveOrigin(t *testing.T) {
	var offHits int32
	off := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&offHits, 1)
		w.Write([]byte("#EXTM3U\n#EXTINF:4,\ns.ts\n"))
	}))
	defer off.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nhop.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=900\nsame.m3u8\n"))
	})
	mux.HandleFunc("/hop.m3u8", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, off.URL+"/x.m3u8", 302) })
	mux.HandleFunc("/same.m3u8", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/real.m3u8", 302) })
	mux.HandleFunc("/real.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,KEYFORMAT=\"com.apple.streamingkeydelivery\",URI=\"skd://x\"\n#EXTINF:4,\ns.ts\n"))
	})
	s := httptest.NewTLSServer(mux)
	defer s.Close()
	c := s.Client()
	c.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify = true
	r, e := reviewStreamManifest(context.Background(), c, s.URL+"/master.m3u8")
	if e != nil || r.ChildTotal != 2 || r.ChildChecked != 1 || r.ChildProtected != 1 || atomic.LoadInt32(&offHits) != 0 {
		t.Fatal(r.ChildTotal, r.ChildChecked, offHits, e)
	}
}
