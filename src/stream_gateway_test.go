package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func gwGet(t *testing.T, u string) (int, string) {
	t.Helper()
	r, e := http.Get(u)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

const gwMaster = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nmedia/v.m3u8\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",URI=\"audio/a.m3u8\"\n"

func gwMedia(extra string) string {
	return "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-KEY:METHOD=AES-128,URI=\"k.key\"\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:2,security title\nseg0.ts\n" + extra + "#EXTINF:2,\nhttps://other.example/seg1.ts?sig=1\n#EXT-X-ENDLIST\n"
}

func TestHLSRewriteLeavesNoOutsideAddress(t *testing.T) {
	streamGuardTestAllowLoopback = true
	defer func() { streamGuardTestAllowLoopback = false }()
	g, root, e := startStreamGateway("https://cdn.example/a/master.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	if !strings.HasPrefix(root, "http://"+g.Addr()+"/") {
		t.Fatal(root)
	}
	base, _ := url.Parse("https://cdn.example/a/master.m3u8")
	out, e := g.rewriteHLS([]byte(gwMaster), base)
	if e != nil {
		t.Fatal(e)
	}
	out2, e := g.rewriteHLS([]byte(gwMedia("")), base)
	if e != nil {
		t.Fatal(e)
	}
	for _, o := range []string{string(out), string(out2)} {
		if strings.Contains(o, "cdn.example") || strings.Contains(o, "other.example") || strings.Contains(o, "k.key") {
			t.Fatal("outside address left:", o)
		}
		for _, l := range strings.Split(o, "\n") {
			for _, f := range strings.Fields(strings.ReplaceAll(l, `"`, " ")) {
				if strings.Contains(f, "://") && !strings.HasPrefix(f, "http://"+g.Addr()+"/") {
					t.Fatal("address not rewritten:", l)
				}
			}
		}
	}
	// the variant line is a playlist entry (.m3u8), a segment line is a binary entry
	if !strings.Contains(string(out), ".m3u8") || !strings.Contains(out2String(out2), ".ts") {
		t.Fatal(string(out), string(out2))
	}
}

func out2String(b []byte) string { return string(b) }

func TestHLSRewriteRefusesWhatItCannotCheck(t *testing.T) {
	g, _, e := startStreamGateway("https://cdn.example/a/m.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	base, _ := url.Parse("https://cdn.example/a/m.m3u8")
	for name, body := range map[string]string{

		"session":     "#EXTM3U\n#EXT-X-SESSION-DATA:DATA-ID=\"x\",URI=\"https://a/b.json\"\n",
		"file scheme": "#EXTM3U\n#EXTINF:2,\nfile:///etc/passwd\n",
		"ftp":         "#EXTM3U\n#EXTINF:2,\nftp://h/x.ts\n",
		"userinfo":    "#EXTM3U\n#EXTINF:2,\nhttps://u:p@h/x.ts\n",
		"empty uri":   "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"\"\n",
		"lower uri":   "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,uri=\"https://h/k\"\n",
		"unquoted":    "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=https://h/k\n",
		"daterange":   "#EXTM3U\n#EXT-X-DATERANGE:ID=\"a\",X-ASSET-URI=\"https://h/ad\"\n",
	} {
		if _, e := g.rewriteHLS([]byte(body), base); e == nil {
			t.Fatal("accepted", name)
		}
	}
}

// End to end through the real gateway: the origin sees only the checked addresses, and every byte matches.
func TestGatewayServesPlaylistsAndBytesAndBlocksOutsideAddresses(t *testing.T) {
	var secretHits int32
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&secretHits, 1)
		w.Write([]byte("INTERNAL"))
	}))
	defer secret.Close()
	su, _ := url.Parse(secret.URL)
	mux := http.NewServeMux()
	var origin *httptest.Server
	mux.HandleFunc("/m.m3u8", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nv.m3u8\n")
	})
	mux.HandleFunc("/v.m3u8", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k.key\"\n#EXTINF:1,\nseg0.ts\n#EXTINF:1,\n"+secret.URL+"/seg1.ts\n#EXTINF:1,\nred.ts\n#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/k.key", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("0123456789abcdef")) })
	mux.HandleFunc("/seg0.ts", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("SEGMENT-ZERO")) })
	mux.HandleFunc("/red.ts", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, secret.URL+"/x", 302) })
	origin = httptest.NewServer(mux)
	defer origin.Close()
	ou, _ := url.Parse(origin.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, ou.Port()
	defer func() { streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, "" }()
	if su.Port() == ou.Port() {
		t.Fatal("ports must differ")
	}
	g, root, e := startStreamGateway(origin.URL+"/m.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	if e := g.precheck(context.Background()); e != nil {
		t.Fatal(e)
	}
	code, master := gwGet(t, root)
	if code != 200 || strings.Contains(master, origin.URL) {
		t.Fatal(code, master)
	}
	var media string
	for _, l := range strings.Split(master, "\n") {
		if strings.HasPrefix(l, "http://") {
			_, media = gwGet(t, l)
		}
	}
	if strings.Contains(media, origin.URL) || strings.Contains(media, secret.URL) {
		t.Fatal("origin address left", media)
	}
	got := map[string]string{}
	var codes []int
	for _, l := range strings.Split(media, "\n") {
		l = strings.TrimSpace(l)
		if i := strings.Index(l, `URI="`); i >= 0 {
			l = strings.TrimSuffix(l[i+5:], `"`)
		}
		if strings.HasPrefix(l, "http://") {
			c, b := gwGet(t, l)
			codes = append(codes, c)
			got[l[strings.LastIndex(l, "/")+1:]] = b
		}
	}
	if len(codes) != 4 {
		t.Fatal(codes, media)
	}
	seen := map[string]bool{}
	for _, b := range got {
		seen[b] = true
	}
	if !seen["SEGMENT-ZERO"] || !seen["0123456789abcdef"] {
		t.Fatal("bytes differ", got)
	}
	if atomic.LoadInt32(&secretHits) != 0 {
		t.Fatal("the gateway reached an address outside the checked set, by literal address or by redirect")
	}
	blocked := 0
	for _, c := range codes {
		if c == http.StatusBadGateway {
			blocked++
		}
	}
	if blocked != 2 {
		t.Fatal("literal-address segment and redirect must both be refused", codes)
	}
	// wrong secret, unknown token, wrong method
	if c, _ := gwGet(t, "http://"+g.Addr()+"/nope/1.m3u8"); c != 404 {
		t.Fatal(c)
	}
	if c, _ := gwGet(t, "http://"+g.Addr()+"/"+g.secret+"/999"); c != 404 {
		t.Fatal(c)
	}
	r, _ := http.Post(root, "text/plain", strings.NewReader("x"))
	if r.StatusCode != 405 {
		t.Fatal(r.StatusCode)
	}
	r.Body.Close()
}

func TestGatewayRefusesDashAndPrivateRootEarly(t *testing.T) {
	o := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html></html>") }))
	defer o.Close()
	ou, _ := url.Parse(o.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, ou.Port()
	g, _, e := startStreamGateway(o.URL+"/m.mpd", "")
	if e != nil {
		t.Fatal(e)
	}
	if e := g.precheck(context.Background()); e != errGatewayNotHLS {
		t.Fatal("a page that is not a playlist was not refused with its own message", e)
	}
	g.Close()
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, ""
	g, _, _ = startStreamGateway(o.URL+"/m.m3u8", "")
	defer g.Close()
	if e := g.precheck(context.Background()); e == nil {
		t.Fatal("a loopback root must be refused in production")
	}
}

func TestGatewayBytesAreCountedByTheDownloadQuota(t *testing.T) {
	payload := strings.Repeat("S", 5000)
	mux := http.NewServeMux()
	mux.HandleFunc("/m.m3u8", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "#EXTM3U\n#EXTINF:1,\ns.ts\n#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/s.ts", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, payload) })
	o := httptest.NewServer(mux)
	defer o.Close()
	ou, _ := url.Parse(o.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, ou.Port()
	defer func() { streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, "" }()
	a := testApp(t)
	if e := a.configureDownloadQuota(true, 1<<30, 3600, false); e != nil {
		t.Fatal(e)
	}
	defer a.downloadQuotaRelease()
	j := &Job{ID: "q1", IsVideo: true, Extractor: streamExtractor}
	g, root, e := startStreamGateway(o.URL+"/m.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	g.client = a.attachDownloadQuota(g.client, j)
	before := a.downloadQuota.snapshot().Charged
	_, pl := gwGet(t, root)
	var seg string
	for _, l := range strings.Split(pl, "\n") {
		if strings.HasPrefix(l, "http://") {
			seg = l
		}
	}
	if c, b := gwGet(t, seg); c != 200 || len(b) != len(payload) {
		t.Fatal(c, len(b))
	}
	if got := a.downloadQuota.snapshot().Charged - before; got < int64(len(payload)) || got > int64(len(payload))+400 {
		t.Fatal("quota charged", got, "for", len(payload), "segment bytes plus a small playlist")
	}
}

// Stream jobs are counted by the quota, so stream-add is not refused as "cannot be bounded"; other video routes still are.
func TestStreamAddIsNotRefusedByTheQuotaButOtherVideoStillIs(t *testing.T) {
	a := testApp(t)
	if e := a.configureDownloadQuota(true, 1<<30, 3600, false); e != nil {
		t.Fatal(e)
	}
	defer a.downloadQuotaRelease()
	for path, refused := range map[string]bool{"/" + a.token + "/video": true, "/" + a.token + "/stream-add": false} {
		req := httptest.NewRequest("POST", "http://"+a.host+path, strings.NewReader(`{"URL":"https://example.test/v.m3u8"}`))
		req.Header.Set("X-Sail", "1")
		rec := httptest.NewRecorder()
		a.videoAPI(rec, req)
		if got := strings.Contains(rec.Body.String(), "cannot be bounded"); got != refused {
			t.Fatal(path, "refused by quota:", got, rec.Code, rec.Body.String())
		}
	}
}

const mpdHead = `<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:mpeg:dash:schema:mpd:2011 http://standards.iso.org/ittf/PubliclyAvailableStandards/MPEG-DASH_schema_files/DASH-MPD.xsd" type="static" mediaPresentationDuration="PT4S" profiles="urn:mpeg:dash:profile:isoff-live:2011">`

func TestMPDRewriteLeavesNoOutsideAddress(t *testing.T) {
	g, _, e := startStreamGateway("https://cdn.example/d/m.mpd", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	base, _ := url.Parse("https://cdn.example/d/m.mpd")
	body := mpdHead + `<Period><AdaptationSet><SegmentTemplate initialization="init-$RepresentationID$.m4s" media="https://other.example/s/seg-$Number$.m4s?t=1" startNumber="1" duration="2"/><Representation id="v" bandwidth="1"><BaseURL>v/</BaseURL></Representation></AdaptationSet></Period></MPD>`
	out, e := g.rewriteMPD(body, base)
	if e != nil {
		t.Fatal(e)
	}
	s := string(out)
	if strings.Contains(s, "cdn.example") || strings.Contains(s, "other.example") {
		t.Fatal("outside address left:", s)
	}
	if !strings.Contains(s, "<MPD xmlns=\"urn:mpeg:dash:schema:mpd:2011\" xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\"") || !strings.Contains(s, "http://standards.iso.org") {
		t.Fatal("schema declarations must stay as they were", s)
	}
	if strings.Index(s, "<BaseURL>http://"+g.Addr()+"/") < 0 || !strings.Contains(s, "seg-$Number$.m4s") {
		t.Fatal("no gateway base or template lost", s)
	}
	for name, mpd := range map[string]string{
		"utc timing":   mpdHead + `<UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-xsdate:2014" value="http://time.example/?iso"/><Period/></MPD>`,
		"root media":   mpdHead + `<Period><SegmentTemplate media="/abs/seg-$Number$.m4s"/></Period></MPD>`,
		"location":     mpdHead + `<Location>https://other.example/m.mpd</Location><Period/></MPD>`,
		"xlink":        mpdHead + `<Period xlink:href="https://other.example/p.xml"/></MPD>`,
		"entity":       `<!DOCTYPE x [<!ENTITY a SYSTEM "file:///etc/passwd">]>` + mpdHead + `</MPD>`,
		"other attr":   mpdHead + `<Period><Foo url="https://other.example/x"/></Period></MPD>`,
		"cdata":        mpdHead + `<Period><![CDATA[x]]></Period></MPD>`,
		"prefixed":     `<dash:MPD xmlns:dash="urn:mpeg:dash:schema:mpd:2011"></dash:MPD>`,
		"text address": mpdHead + `<Period><Label>https://other.example/x</Label></Period></MPD>`,
	} {
		if _, e := g.rewriteMPD(mpd, base); e == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestGatewayServesDashTemplatesAndRefusesEscapes(t *testing.T) {
	var secretHits int32
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&secretHits, 1) }))
	defer secret.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/d/m.mpd", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, mpdHead+`<Period><AdaptationSet><SegmentTemplate initialization="init.m4s" media="seg-$Number$.m4s" startNumber="1" duration="2"/><Representation id="v" bandwidth="1"/></AdaptationSet></Period></MPD>`)
	})
	mux.HandleFunc("/d/seg-2.m4s", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "TWO?"+r.URL.RawQuery) })
	mux.HandleFunc("/secret", func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&secretHits, 1) })
	o := httptest.NewServer(mux)
	defer o.Close()
	ou, _ := url.Parse(o.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, ou.Port()
	defer func() { streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, "" }()
	g, root, e := startStreamGateway(o.URL+"/d/m.mpd", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	c, mpd := gwGet(t, root)
	if c != 200 || strings.Contains(mpd, o.URL) {
		t.Fatal(c, mpd)
	}
	i := strings.Index(mpd, "<BaseURL>")
	j := strings.Index(mpd, "</BaseURL>")
	if i < 0 {
		t.Fatal(mpd)
	}
	baseGW := mpd[i+9 : j]
	if c, b := gwGet(t, baseGW+"seg-2.m4s?x=1"); c != 200 || b != "TWO?x=1" {
		t.Fatal(c, b)
	}
	for _, bad := range []string{"../secret", "%2e%2e/secret", "a/../../secret", "..%2fsecret", "a%5c..%5csecret"} {
		if c, _ := gwGet(t, baseGW+bad); c < 400 {
			t.Fatal("escape accepted", bad, c)
		}
	}
	if c, _ := gwGet(t, strings.TrimSuffix(baseGW, "/")); c != 404 {
		t.Fatal("bare prefix must be 404", c)
	}
	if atomic.LoadInt32(&secretHits) != 0 {
		t.Fatal("an address outside the prefix was reached")
	}
}

func TestHLSParserRefusesAmbiguousSyntaxAndNormalizesBOM(t *testing.T) {
	g, _, e := startStreamGateway("https://cdn.example/a/m.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	base, _ := url.Parse("https://cdn.example/a/m.m3u8")
	hdr := "#EXTM3U\n"
	for name, body := range map[string]string{
		"lone CR inside a tag":  hdr + "#EXT-X-KEY:METHOD=AES-128\r,URI=\"https://o.example/k\"\n",
		"lone CR in a segment":  hdr + "#EXTINF:2,\nseg.ts\rhttps://o.example/x.ts\n",
		"NUL":                   hdr + "#EXTINF:2,\nseg\x00.ts\n",
		"BOM later":             hdr + "\ufeff#EXTINF:2,\nseg.ts\n",
		"line separator":        hdr + "#EXTINF:2,\nseg\u2028.ts\n",
		"spaced URI":            hdr + "#EXT-X-KEY:METHOD=AES-128,URI = \"https://o.example/k\"\n",
		"spaced URI on a map":   hdr + "#EXT-X-MAP:URI  =  \"https://o.example/i.mp4\"\n",
		"lower case uri":        hdr + "#EXT-X-MAP:uri=\"https://o.example/i.mp4\"\n",
		"unquoted":              hdr + "#EXT-X-MAP:URI=https://o.example/i.mp4\n",
		"extra address attr":    hdr + "#EXT-X-KEY:METHOD=AES-128,URI=\"k.key\",KEYFORMAT=\"https://o.example/f\"\n",
		"server uri":            hdr + "#EXT-X-CONTENT-STEERING:SERVER-URI=\"https://o.example/s\"\n",
		"inside another word":   hdr + "#EXT-X-MAP:XURI=\"a\",URI=\"i.mp4\"\n",
		"define":                hdr + "#EXT-X-DEFINE:NAME=\"h\",VALUE=\"https://o.example\"\n#EXTINF:2,\n{$h}/s.ts\n",
		"variable":              hdr + "#EXTINF:2,\n{$h}/s.ts\n",
		"daterange asset":       hdr + "#EXT-X-DATERANGE:ID=\"a\",X-ASSET-URI=\"https://o.example/a\"\n",
		"address in a title":    hdr + "#EXTINF:2,see https://o.example/x\nseg.ts\n",
		"address in an unknown": hdr + "#EXT-X-FOO:BAR=\"https://o.example/x\"\n",
	} {
		if _, e := g.rewriteHLS([]byte(body), base); e == nil {
			t.Fatal("accepted", name)
		}
	}
	// A BOM at the start is dropped, and the first line is the header, not a segment address.
	out, e := g.rewriteHLS([]byte("\ufeff#EXTM3U\r\n#EXTINF:2,security title\r\nseg.ts\r\n# note https://o.example/c\r\n"), base)
	if e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(string(out), "\n")
	if lines[0] != "#EXTM3U" || strings.Contains(string(out), "o.example") || strings.Contains(string(out), "\ufeff") || strings.Contains(string(out), "\r") {
		t.Fatal(string(out))
	}
	if !strings.HasPrefix(lines[2], "http://"+g.Addr()+"/") || lines[3] != "#" {
		t.Fatal("segment not rewritten or comment kept:", string(out))
	}
	// A data: key address carries no fetch and passes unchanged next to a real map.
	if _, e := g.rewriteHLS([]byte(hdr+"#EXT-X-KEY:METHOD=AES-128,URI=\"data:text/plain;base64,AAAA//8=\"\n#EXTINF:2,\nseg.ts\n"), base); e != nil {
		t.Fatal(e)
	}
}

func TestGatewayForwardsRangeToBinariesOnlyAndRelativeBaseFollowsRedirect(t *testing.T) {
	var segRange, plRange atomic.Value
	segRange.Store("")
	plRange.Store("")
	mux := http.NewServeMux()
	mux.HandleFunc("/old/m.m3u8", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/new/dir/m.m3u8", 302) })
	mux.HandleFunc("/new/dir/m.m3u8", func(w http.ResponseWriter, r *http.Request) {
		plRange.Store(r.Header.Get("Range"))
		io.WriteString(w, "#EXTM3U\n#EXTINF:1,\nseg.ts\n")
	})
	mux.HandleFunc("/new/dir/seg.ts", func(w http.ResponseWriter, r *http.Request) {
		segRange.Store(r.Header.Get("Range"))
		w.Header().Set("Content-Range", "bytes 2-5/10")
		w.Header().Set("Set-Cookie", "a=b")
		w.WriteHeader(206)
		io.WriteString(w, "cdef")
	})
	o := httptest.NewServer(mux)
	defer o.Close()
	ou, _ := url.Parse(o.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, ou.Port()
	defer func() { streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, "" }()
	g, root, e := startStreamGateway(o.URL+"/old/m.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	req, _ := http.NewRequest("GET", root, nil)
	req.Header.Set("Range", "bytes=0-1")
	req.Header.Set("Cookie", "x=y")
	req.Header.Set("Authorization", "Bearer z")
	r, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 200 || plRange.Load().(string) != "" {
		t.Fatal("range reached a playlist or it failed", r.StatusCode, plRange.Load())
	}
	var seg string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "http://") {
			seg = l
		}
	}
	if seg == "" {
		t.Fatal("the relative segment did not resolve against the redirected playlist address", string(b))
	}
	req, _ = http.NewRequest("GET", seg, nil)
	req.Header.Set("Range", "bytes=2-5")
	r, e = http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	b, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 206 || string(b) != "cdef" || r.Header.Get("Content-Range") != "bytes 2-5/10" || segRange.Load().(string) != "bytes=2-5" {
		t.Fatal(r.StatusCode, string(b), r.Header, segRange.Load())
	}
	if r.Header.Get("Set-Cookie") != "" {
		t.Fatal("upstream cookies must not reach the tool")
	}
}

func TestGatewayCapsEntriesAndPlaylistSize(t *testing.T) {
	old := gwMaxEntries
	gwMaxEntries = 3
	defer func() { gwMaxEntries = old }()
	g, _, e := startStreamGateway("https://cdn.example/m.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	base, _ := url.Parse("https://cdn.example/m.m3u8")
	if _, e := g.rewriteHLS([]byte("#EXTM3U\n#EXTINF:1,\na.ts\n#EXTINF:1,\nb.ts\n"), base); e != nil {
		t.Fatal(e)
	}
	if _, e := g.rewriteHLS([]byte("#EXTM3U\n#EXTINF:1,\nc.ts\n"), base); e == nil {
		t.Fatal("entry cap not enforced")
	}
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "#EXTM3U\n#"+strings.Repeat("x", gwMaxPlaylist)+"\n")
	}))
	defer big.Close()
	bu, _ := url.Parse(big.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, bu.Port()
	defer func() { streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, "" }()
	g2, root, _ := startStreamGateway(big.URL+"/m.m3u8", "")
	defer g2.Close()
	if c, _ := gwGet(t, root); c != http.StatusBadGateway {
		t.Fatal("oversize playlist served", c)
	}
}

func TestGatewayBoundsConcurrencyAndCutsStalledBodies(t *testing.T) {
	oldC, oldI := gwMaxConcurrent, gwIdleTimeout
	gwMaxConcurrent, gwIdleTimeout = 2, 300*time.Millisecond
	defer func() { gwMaxConcurrent, gwIdleTimeout = oldC, oldI }()
	var cur, peak int32
	cancelled := make(chan struct{}, 8)
	mux := http.NewServeMux()
	mux.HandleFunc("/m.m3u8", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "#EXTM3U\n#EXTINF:1,\na.ts\n#EXTINF:1,\nb.ts\n#EXTINF:1,\nc.ts\n#EXTINF:1,\nd.ts\n#EXTINF:1,\ne.ts\n#EXTINF:1,\nf.ts\n#EXTINF:1,\nstall.ts\n")
	})
	mux.HandleFunc("/stall.ts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte("x"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		cancelled <- struct{}{}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.m3u8" {
			return
		}
		n := atomic.AddInt32(&cur, 1)
		for {
			p := atomic.LoadInt32(&peak)
			if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
		atomic.AddInt32(&cur, -1)
		io.WriteString(w, "ok")
	})
	o := httptest.NewServer(mux)
	defer o.Close()
	ou, _ := url.Parse(o.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, ou.Port()
	defer func() { streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, "" }()
	g, root, e := startStreamGateway(o.URL+"/m.m3u8", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	_, pl := gwGet(t, root)
	var segs []string
	for _, l := range strings.Split(pl, "\n") {
		if strings.HasPrefix(l, "http://") {
			segs = append(segs, l)
		}
	}
	if len(segs) != 7 {
		t.Fatal(pl)
	}
	var wg sync.WaitGroup
	for _, sg := range segs[:6] {
		wg.Add(1)
		go func(u string) { defer wg.Done(); gwGet(t, u) }(sg)
	}
	wg.Wait()
	if p := atomic.LoadInt32(&peak); p > 2 || p < 1 {
		t.Fatal("upstream concurrency", p)
	}
	start := time.Now()
	r, e := http.Get(segs[6])
	if e == nil {
		_, e = io.ReadAll(r.Body)
		r.Body.Close()
	}
	if e == nil {
		t.Fatal("a stalled body must end as a truncated read")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("stalled body was not cut in time")
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the upstream request was not cancelled")
	}
}

func TestMPDRefusesAmbiguousAddressForms(t *testing.T) {
	g, _, e := startStreamGateway("https://cdn.example/d/m.mpd", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	base, _ := url.Parse("https://cdn.example/d/m.mpd")
	wrap := func(inner string) string { return mpdHead + "<Period>" + inner + "</Period></MPD>" }
	for name, mpd := range map[string]string{
		"leading space":     wrap(`<SegmentTemplate media=" https://o.example/s-$Number$.m4s"/>`),
		"trailing space":    wrap(`<SegmentTemplate media="s-$Number$.m4s "/>`),
		"backslash":         wrap(`<SegmentTemplate media="..\\s-$Number$.m4s"/>`),
		"unc":               wrap(`<SegmentTemplate media="\\\\o.example\\share\\s.m4s"/>`),
		"scheme no slashes": wrap(`<SegmentTemplate media="http:o.example/s.m4s"/>`),
		"other scheme":      wrap(`<SegmentTemplate media="ftp://o.example/s.m4s"/>`),
		"javascript":        wrap(`<SegmentTemplate media="javascript:x"/>`),
		"drive":             wrap(`<SegmentTemplate media="C:/x/s.m4s"/>`),
		"climbing":          wrap(`<SegmentTemplate media="../x/s-$Number$.m4s"/>`),
		"alias href":        wrap(`<Foo xmlns:q="http://www.w3.org/1999/xlink" q:href="n/p.xml"/>`),
		"plain href":        wrap(`<Foo href="n/p.xml"/>`),
		"url attr":          wrap(`<Foo url="n/p.xml"/>`),
		"unquoted":          wrap(`<SegmentTemplate media=https://o.example/s.m4s/>`),
		"nested abs scheme": wrap(`<Representation><BaseURL>ftp://o.example/</BaseURL></Representation>`),
		"nested root":       wrap(`<Representation><BaseURL>/x/</BaseURL></Representation>`),
		"nested climbing":   wrap(`<Representation><BaseURL>../x/</BaseURL></Representation>`),
		"nested backslash":  wrap(`<Representation><BaseURL>a\b/</BaseURL></Representation>`),
		"control":           wrap("<SegmentTemplate media=\"s\x01.m4s\"/>"),
		"lone cr":           wrap("<SegmentTemplate media=\"s\r.m4s\"/>"),
	} {
		if _, e := g.rewriteMPD(mpd, base); e == nil {
			t.Fatal("accepted", name)
		}
	}
}

// A nested relative BaseURL continues from its parent: the resource the tool asks for is the one the manifest means.
func TestMPDNestedBaseURLResolvesAgainstItsParent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/d/m.mpd", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, mpdHead+`<BaseURL>base/</BaseURL><Period><AdaptationSet><Representation id="v" bandwidth="1"><BaseURL>v/</BaseURL><SegmentTemplate media="s-$Number$.m4s" startNumber="1" duration="2"/></Representation></AdaptationSet></Period></MPD>`)
	})
	mux.HandleFunc("/d/base/v/s-1.m4s", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "RIGHT") })
	mux.HandleFunc("/d/v/s-1.m4s", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "WRONG") })
	o := httptest.NewServer(mux)
	defer o.Close()
	ou, _ := url.Parse(o.URL)
	streamGuardTestAllowLoopback, streamGuardTestOnlyPort = true, ou.Port()
	defer func() { streamGuardTestAllowLoopback, streamGuardTestOnlyPort = false, "" }()
	g, root, e := startStreamGateway(o.URL+"/d/m.mpd", "")
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	_, mpd := gwGet(t, root)
	i := strings.Index(mpd, "<BaseURL>")
	topBase := mpd[i+9 : strings.Index(mpd, "</BaseURL>")]
	if !strings.HasPrefix(topBase, "http://"+g.Addr()+"/") || !strings.Contains(mpd, "<BaseURL>v/</BaseURL>") {
		t.Fatal(mpd)
	}
	// what the tool does: the nested relative BaseURL continues from the parent, the template from that
	if c, b := gwGet(t, topBase+"v/s-1.m4s"); c != 200 || b != "RIGHT" {
		t.Fatal(c, b)
	}
}
