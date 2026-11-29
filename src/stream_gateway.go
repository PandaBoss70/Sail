package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The stream gateway is Sail's own loopback server for one stream job. The stream tool is given only the gateway's
// address. Sail fetches every playlist, key, map and segment itself through the guarded client (public addresses
// only) and rewrites every address inside a playlist to a gateway address, so the tool has no outside address to
// reach, literal IP or not. A playlist that holds anything Sail cannot rewrite with certainty is refused whole.

type gwKind int

const (
	gwPlaylist gwKind = iota
	gwBinary
	gwPrefix // a directory address; any relative path below it is fetched (DASH templates)
)

const gwMaxPlaylist = 4 << 20

// gwMaxEntries bounds the entry map of one job (a variable only so a test can lower it).
var gwMaxEntries = 20000

// gwMaxConcurrent bounds simultaneous upstream fetches of one job; gwIdleTimeout aborts a body that stops sending;
// gwPlaylistTimeout bounds a whole playlist fetch. Variables only so tests can lower them.
var gwMaxConcurrent = 8
var gwIdleTimeout = 60 * time.Second
var gwPlaylistTimeout = 60 * time.Second

var errGatewayPlaylist = errors.New("This stream playlist holds something Sail cannot check, so it was not downloaded. Nothing was saved.")
var errGatewayNotHLS = errors.New("This stream is not an HLS (.m3u8) or DASH (.mpd) playlist, or Sail cannot check it. Nothing was saved.")

type gwEntry struct {
	kind gwKind
	abs  string
}

type streamGateway struct {
	mu      sync.Mutex
	ln      net.Listener
	srv     *http.Server
	secret  string
	ent     map[string]gwEntry
	byKey   map[string]string
	client  *http.Client
	referer string
	once    sync.Once
	sem     chan struct{}
}

var hlsURIAttr = regexp.MustCompile(`[:,]URI="([^"]*)"`)
var hlsAnyURI = regexp.MustCompile(`(?i)uri\s*=`)

func gwSecret() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func safeExt(p string) string {
	e := strings.ToLower(path.Ext(p))
	if len(e) < 2 || len(e) > 6 {
		return ""
	}
	for _, c := range e[1:] {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return ""
		}
	}
	return e
}

// register returns the gateway address for an absolute http(s) address, creating an entry once per (kind, address).
func (g *streamGateway) register(kind gwKind, abs string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := fmt.Sprintf("%d|%s", kind, abs)
	tok, ok := g.byKey[key]
	if !ok {
		if len(g.ent) >= gwMaxEntries {
			return "", errGatewayPlaylist
		}
		tok = fmt.Sprintf("%d", len(g.ent)+1)
		if kind == gwPrefix {
			tok = "d" + tok
		} else if kind == gwPlaylist {
			tok += ".m3u8"
		} else if u, e := url.Parse(abs); e == nil {
			tok += safeExt(u.Path)
		}
		g.ent[tok] = gwEntry{kind, abs}
		g.byKey[key] = tok
	}
	return "http://" + g.ln.Addr().String() + "/" + g.secret + "/" + tok, nil
}

func resolveHLSRef(base *url.URL, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errGatewayPlaylist
	}
	u, e := base.Parse(ref)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errGatewayPlaylist
	}
	u.Fragment = ""
	return u.String(), nil
}

// rewriteHLS rewrites every address in a playlist to a gateway address, or refuses the playlist.
func (g *streamGateway) rewriteHLS(body []byte, base *url.URL) ([]byte, error) {
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	text = strings.TrimPrefix(text, "\ufeff") // one BOM at the very start is normalized away; any other is refused below
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || r == '\ufeff' || r == '\u2028' || r == '\u2029' {
			return nil, errGatewayPlaylist // a lone CR, NUL or another line separator could split a line differently in the tool
		}
	}
	if strings.Contains(text, "{$") && strings.HasPrefix(text, "#EXTM3U") {
		return nil, errGatewayPlaylist // variable substitution could build an address Sail never saw
	}
	if !strings.HasPrefix(text, "#EXTM3U") {
		if strings.Contains(text, "<MPD") {
			return g.rewriteMPD(text, base)
		}
		return nil, errGatewayNotHLS
	}
	lines := strings.Split(text, "\n")
	nextIsPlaylist := false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
		case strings.HasPrefix(t, "#EXT"):
			name := t[1:]
			if k := strings.IndexByte(name, ':'); k >= 0 {
				name = name[:k]
			}
			if name == "EXT-X-STREAM-INF" {
				nextIsPlaylist = true
			}
			if name == "EXT-X-DEFINE" || strings.Contains(t, "{$") {
				return nil, errGatewayPlaylist // variable substitution could build an address Sail never saw
			}
			if !hlsAnyURI.MatchString(t) && !strings.Contains(t, "://") {
				continue
			}
			var kind gwKind
			switch name {
			case "EXT-X-MEDIA", "EXT-X-I-FRAME-STREAM-INF", "EXT-X-RENDITION-REPORT":
				kind = gwPlaylist
			case "EXT-X-KEY", "EXT-X-SESSION-KEY", "EXT-X-MAP", "EXT-X-PART", "EXT-X-PRELOAD-HINT":
				kind = gwBinary
			default:
				return nil, errGatewayPlaylist
			}
			// Only the exact form ,URI="..." or :URI="..." is understood. Any other URI-looking syntax (spaces, lower case,
			// unquoted, SERVER-URI, X-ASSET-URI) or any other address in the line refuses the playlist.
			if len(hlsAnyURI.FindAllString(t, -1)) != len(hlsURIAttr.FindAllString(t, -1)) {
				return nil, errGatewayPlaylist
			}
			var rerr error
			lines[i] = hlsURIAttr.ReplaceAllStringFunc(t, func(m string) string {
				ref := hlsURIAttr.FindStringSubmatch(m)[1]
				if strings.HasPrefix(strings.ToLower(ref), "data:") && name == "EXT-X-KEY" {
					return m
				}
				abs, e := resolveHLSRef(base, ref)
				if e != nil {
					rerr = e
					return m
				}
				gw, e := g.register(kind, abs)
				if e != nil {
					rerr = e
					return m
				}
				return m[:1] + `URI="` + gw + `"`
			})
			if rerr != nil {
				return nil, rerr
			}
			if strings.Contains(strings.ReplaceAll(lines[i], "http://"+g.ln.Addr().String()+"/", ""), "://") {
				return nil, errGatewayPlaylist
			}
		case strings.HasPrefix(t, "#"):
			lines[i] = "#" // comments are not passed on at all
		default:
			kind := gwBinary
			if nextIsPlaylist {
				kind = gwPlaylist
			}
			nextIsPlaylist = false
			abs, e := resolveHLSRef(base, t)
			if e != nil {
				return nil, e
			}
			gw, e := g.register(kind, abs)
			if e != nil {
				return nil, e
			}
			lines[i] = gw
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

func guardedStreamClient() *http.Client {
	c := guardedHTTPClient()
	c.Timeout = 0
	c.Transport.(*http.Transport).ResponseHeaderTimeout = 60 * time.Second
	return c
}

// startStreamGateway returns the gateway and the address of the root playlist the tool must be given.
func startStreamGateway(rawURL, referer string) (*streamGateway, string, error) {
	abs, e := resolveHLSRef(&url.URL{}, rawURL)
	if e != nil {
		return nil, "", e
	}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, "", e
	}
	g := &streamGateway{ln: ln, secret: gwSecret(), ent: map[string]gwEntry{}, byKey: map[string]string{}, client: guardedStreamClient(), referer: referer, sem: make(chan struct{}, gwMaxConcurrent)}
	root, e := g.register(gwPlaylist, abs)
	if e != nil {
		ln.Close()
		return nil, "", e
	}
	g.srv = &http.Server{ReadHeaderTimeout: 20 * time.Second, Handler: http.HandlerFunc(g.serve)}
	go g.srv.Serve(ln)
	return g, root, nil
}

func (g *streamGateway) Addr() string { return g.ln.Addr().String() }

func (g *streamGateway) Close() {
	g.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		g.srv.Shutdown(ctx)
		g.srv.Close()
		g.ln.Close()
	})
}

func (g *streamGateway) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "blocked", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/", 3)
	if len(parts) < 2 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(g.secret)) != 1 {
		http.Error(w, "blocked", http.StatusNotFound)
		return
	}
	g.mu.Lock()
	en, ok := g.ent[parts[1]]
	g.mu.Unlock()
	if !ok || (en.kind != gwPrefix && len(parts) != 2) || (en.kind == gwPrefix && len(parts) != 3) {
		http.Error(w, "blocked", http.StatusNotFound)
		return
	}
	target := en.abs
	if en.kind == gwPrefix {
		raw := parts[2]
		if raw == "" {
			http.Error(w, "blocked", http.StatusNotFound)
			return
		}
		for _, seg := range strings.Split(raw, "/") {
			d, e := url.PathUnescape(seg)
			if e != nil || d == "." || d == ".." || strings.ContainsAny(d, "/\\") || strings.ContainsRune(d, 0) {
				http.Error(w, "blocked", http.StatusBadRequest)
				return
			}
		}
		target = en.abs + raw
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		en.kind = gwBinary
	}
	select {
	case g.sem <- struct{}{}:
		defer func() { <-g.sem }()
	case <-r.Context().Done():
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	limit := gwIdleTimeout
	if en.kind == gwPlaylist {
		limit = gwPlaylistTimeout
	}
	idle := time.AfterFunc(limit, cancel)
	defer idle.Stop()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if e != nil {
		http.Error(w, "blocked", http.StatusBadGateway)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if g.referer != "" && validateURL(g.referer) == nil {
		req.Header.Set("Referer", g.referer)
	}
	if rg := r.Header.Get("Range"); rg != "" && en.kind == gwBinary {
		req.Header.Set("Range", rg)
	}
	resp, e := g.client.Do(req)
	if e != nil {
		http.Error(w, "blocked or unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if en.kind == gwPlaylist {
		if resp.StatusCode != http.StatusOK {
			http.Error(w, "playlist unavailable", resp.StatusCode)
			return
		}
		body, e := io.ReadAll(io.LimitReader(resp.Body, gwMaxPlaylist+1))
		if e != nil || len(body) > gwMaxPlaylist {
			http.Error(w, "blocked", http.StatusBadGateway)
			return
		}
		out, e := g.rewriteHLS(body, resp.Request.URL)
		if e != nil {
			http.Error(w, "blocked", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Content-Length", fmt.Sprint(len(out)))
		if r.Method == http.MethodGet {
			w.Write(out)
		}
		return
	}
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodGet {
		// A body that stops sending for gwIdleTimeout is cut (the timer restarts with every chunk that arrives).
		buf := make([]byte, 32<<10)
		for {
			n, e := resp.Body.Read(buf)
			if n > 0 {
				idle.Reset(gwIdleTimeout)
				if _, we := w.Write(buf[:n]); we != nil {
					return
				}
			}
			if e != nil {
				return
			}
		}
	}
}

// precheck fetches the root playlist the way the tool will and refuses early, with a clear reason, a stream the gateway
// cannot serve (DASH, a playlist with an address Sail cannot rewrite, an address that is not public).
func (g *streamGateway) precheck(ctx context.Context) error {
	g.mu.Lock()
	var root gwEntry
	for _, en := range g.ent {
		root = en
		break
	}
	g.mu.Unlock()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, root.abs, nil)
	if e != nil {
		return errGatewayPlaylist
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if g.referer != "" && validateURL(g.referer) == nil {
		req.Header.Set("Referer", g.referer)
	}
	resp, e := g.client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("The stream playlist could not be reached or is not a public address. Nothing was saved.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("The source denied access. Nothing was saved.")
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, gwMaxPlaylist+1))
	if e != nil || len(body) > gwMaxPlaylist {
		return errGatewayPlaylist
	}
	_, e = g.rewriteHLS(body, resp.Request.URL)
	return e
}

var (
	mpdBaseURL   = regexp.MustCompile(`(<BaseURL[^>]*>)([^<]*)(</BaseURL>)`)
	mpdAttr      = regexp.MustCompile(`([A-Za-z_:][-A-Za-z0-9_:.]*)\s*=\s*("([^"]*)"|'([^']*)')`)
	mpdTag       = regexp.MustCompile(`<[A-Za-z][^>]*>`)
	mpdQuoted    = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	mpdUnquoted  = regexp.MustCompile(`=\s*[^\s"'>/]`)
	mpdTextNode  = regexp.MustCompile(`>([^<]+)<`)
	mpdComment   = regexp.MustCompile(`(?s)<!--.*?-->`)
	mpdOpenTag   = regexp.MustCompile(`<MPD[\s>]`)
	mpdURLAttrs  = map[string]bool{"initialization": true, "media": true, "index": true, "sourceURL": true, "bitstreamSwitching": true}
	mpdKeepAttrs = map[string]bool{"schemaLocation": true, "xsi:schemaLocation": true, "schemeIdUri": true, "profiles": true}
)

func xmlEscape(v string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(v))
	return b.String()
}

// splitDirPrefix cuts an absolute address into its directory (kept with the trailing slash) and the rest.
func splitDirPrefix(abs string) (string, string, bool) {
	u, e := url.Parse(abs)
	if e != nil || u.Host == "" {
		return "", "", false
	}
	i := strings.LastIndex(u.EscapedPath(), "/")
	if i < 0 {
		return "", "", false
	}
	dir := u.Scheme + "://" + u.Host + u.EscapedPath()[:i+1]
	rest := u.EscapedPath()[i+1:]
	if u.RawQuery != "" {
		rest += "?" + u.RawQuery
	}
	return dir, rest, true
}

// rewriteMPD rewrites a static DASH manifest. Every BaseURL becomes a gateway directory address; the MPD gets one if it
// has none; absolute template and segment addresses become gateway paths below a registered directory. Anything else
// that holds an address (other attributes, text, entities, xlink, CDATA) refuses the manifest.
func (g *streamGateway) rewriteMPD(text string, base *url.URL) ([]byte, error) {
	if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\r") {
		return nil, errGatewayPlaylist
	}
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r') || r == '\ufeff' || r == '\u2028' || r == '\u2029' {
			return nil, errGatewayPlaylist
		}
	}
	if !mpdOpenTag.MatchString(text) || strings.Contains(text, "<!DOCTYPE") || strings.Contains(text, "<!ENTITY") || strings.Contains(text, "<![CDATA[") {
		return nil, errGatewayPlaylist
	}
	text = mpdComment.ReplaceAllString(text, "")
	gwDir := func(abs string) (string, string, error) {
		dir, rest, ok := splitDirPrefix(abs)
		if !ok {
			return "", "", errGatewayPlaylist
		}
		gw, e := g.register(gwPrefix, dir)
		return gw, rest, e
	}
	for _, tag := range mpdTag.FindAllString(text, -1) {
		if mpdUnquoted.MatchString(mpdQuoted.ReplaceAllString(tag, `""`)) {
			return nil, errGatewayPlaylist // an attribute value without quotes is not a form Sail parses
		}
	}
	var rerr error
	hasBase := false
	firstPeriod := strings.Index(text, "<Period")
	var sb strings.Builder
	last := 0
	for _, loc := range mpdBaseURL.FindAllStringSubmatchIndex(text, -1) {
		sb.WriteString(text[last:loc[0]])
		last = loc[1]
		open, val, closeTag := text[loc[2]:loc[3]], html.UnescapeString(text[loc[4]:loc[5]]), text[loc[6]:loc[7]]
		nested := firstPeriod >= 0 && loc[0] > firstPeriod
		if nested && mpdPlainRelative(val) {
			// A relative BaseURL below the MPD level continues from its parent, which is already a gateway address.
			sb.WriteString(text[loc[0]:loc[1]])
			continue
		}
		if !nested {
			hasBase = true
		}
		if nested && !strings.HasPrefix(strings.ToLower(val), "http://") && !strings.HasPrefix(strings.ToLower(val), "https://") {
			rerr = errGatewayPlaylist // inheritance Sail cannot follow: refuse instead of guessing the resource
			break
		}
		abs, e := resolveHLSRef(base, val)
		if e != nil {
			rerr = e
			break
		}
		gw, rest, e := gwDir(abs)
		if e != nil {
			rerr = e
			break
		}
		sb.WriteString(open + xmlEscape(gw+"/"+rest) + closeTag)
	}
	sb.WriteString(text[last:])
	text = sb.String()
	if rerr != nil {
		return nil, rerr
	}
	if !hasBase {
		abs, e := resolveHLSRef(base, "./")
		if e != nil {
			return nil, e
		}
		gw, _, e := gwDir(abs + "x")
		if e != nil {
			return nil, e
		}
		loc := mpdOpenTag.FindStringIndex(text)
		end := -1
		var q byte
		for k := loc[0]; k < len(text); k++ {
			c := text[k]
			if q != 0 {
				if c == q {
					q = 0
				}
			} else if c == '"' || c == '\'' {
				q = c
			} else if c == '>' {
				end = k
				break
			}
		}
		if end < 0 || text[end-1] == '/' {
			return nil, errGatewayPlaylist
		}
		text = text[:end+1] + "<BaseURL>" + xmlEscape(gw+"/") + "</BaseURL>" + text[end+1:]
	}
	text = mpdAttr.ReplaceAllStringFunc(text, func(m string) string {
		sm := mpdAttr.FindStringSubmatch(m)
		name, val := sm[1], sm[3]
		quote := m[strings.IndexAny(m, `"'`)]
		if sm[3] == "" && sm[4] != "" {
			val = sm[4]
		}
		val = html.UnescapeString(val)
		hasAddr := strings.Contains(val, "://") || strings.HasPrefix(val, "//")
		local := name
		if k := strings.LastIndexByte(name, ':'); k >= 0 {
			local = name[k+1:]
		}
		switch {
		case strings.EqualFold(local, "href") || strings.EqualFold(local, "url") || strings.EqualFold(local, "src"):
			rerr = errGatewayPlaylist // whatever namespace prefix it wears, a link attribute can load another document
			return m
		case name == "xlink:href":
			rerr = errGatewayPlaylist
			return m
		case strings.HasPrefix(val, "http://"+g.ln.Addr().String()+"/"):
			return m
		case name == "xmlns" || strings.HasPrefix(name, "xmlns:") || mpdKeepAttrs[name]:
			return m
		case mpdURLAttrs[name]:
			if val != strings.TrimSpace(val) || strings.ContainsAny(val, "\\") || (strings.HasPrefix(val, "/") && !strings.HasPrefix(val, "//")) {
				rerr = errGatewayPlaylist
				return m
			}
			if !hasAddr {
				if !mpdPlainRelative(val) {
					rerr = errGatewayPlaylist // a scheme without slashes, a drive or UNC form, or a path that climbs
				}
				return m
			}
			if !strings.HasPrefix(strings.ToLower(val), "http://") && !strings.HasPrefix(strings.ToLower(val), "https://") && !strings.HasPrefix(val, "//") {
				rerr = errGatewayPlaylist
				return m
			}
			cut := val
			if k := strings.Index(cut, "$"); k >= 0 {
				cut = cut[:k]
			}
			dirEnd := strings.LastIndex(cut, "/")
			if dirEnd < 0 {
				rerr = errGatewayPlaylist
				return m
			}
			abs, e := resolveHLSRef(base, val[:dirEnd+1]+"x")
			if e != nil {
				rerr = e
				return m
			}
			gw, _, e := gwDir(abs)
			if e != nil {
				rerr = e
				return m
			}
			return name + "=" + string(quote) + xmlEscape(gw+"/"+val[dirEnd+1:]) + string(quote)
		case hasAddr:
			rerr = errGatewayPlaylist
		}
		return m
	})
	if rerr != nil {
		return nil, rerr
	}
	for _, m := range mpdTextNode.FindAllStringSubmatch(text, -1) {
		v := html.UnescapeString(m[1])
		if (strings.Contains(v, "://") || strings.Contains(v, "//")) && !strings.HasPrefix(strings.TrimSpace(v), "http://"+g.ln.Addr().String()+"/") {
			return nil, errGatewayPlaylist
		}
	}
	return []byte(text), nil
}

// mpdPlainRelative is true for a plain relative reference: no scheme or drive colon before the first slash, no leading
// slash or backslash, no whitespace or control characters at the edges, and no climbing segment.
func mpdPlainRelative(v string) bool {
	if v == "" || v != strings.TrimSpace(v) || strings.ContainsAny(v, "\\") || strings.HasPrefix(v, "/") {
		return false
	}
	first := v
	if k := strings.IndexAny(first, "/?$"); k >= 0 {
		first = first[:k]
	}
	if strings.Contains(first, ":") {
		return false
	}
	for _, seg := range strings.Split(strings.SplitN(v, "?", 2)[0], "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	return true
}
