package main

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"net/http"
	"strings"
	"sync/atomic"
)

// Digest authentication (RFC 7616 and RFC 2617), used only for saved logins and only when the user turned the
// setting on. It answers one challenge (MD5 or SHA-256, qop auth or none); the password never leaves the process
// except as the digest response.
var digestAuthEnabled atomic.Bool

type digestChallenge struct {
	realm, nonce, opaque, algorithm string
	qopAuth, userhash               bool
}

func parseDigestChallenge(header string) (digestChallenge, bool) {
	var c digestChallenge
	h := strings.TrimSpace(header)
	if len(h) < 7 || !strings.EqualFold(h[:6], "digest") || (h[6] != ' ' && h[6] != '\t') {
		return c, false
	}
	rest := h[7:]
	for len(rest) > 0 {
		rest = strings.TrimLeft(rest, " ,\t")
		eq := strings.IndexByte(rest, '=')
		if eq < 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		rest = rest[eq+1:]
		var val string
		if strings.HasPrefix(rest, "\"") {
			i, b := 1, strings.Builder{}
			for i < len(rest) && rest[i] != '"' {
				if rest[i] == '\\' && i+1 < len(rest) {
					i++
				}
				b.WriteByte(rest[i])
				i++
			}
			val = b.String()
			if i < len(rest) {
				i++
			}
			rest = rest[i:]
		} else {
			end := strings.IndexByte(rest, ',')
			if end < 0 {
				end = len(rest)
			}
			val = strings.TrimSpace(rest[:end])
			rest = rest[end:]
		}
		switch key {
		case "realm":
			c.realm = val
		case "nonce":
			c.nonce = val
		case "opaque":
			c.opaque = val
		case "algorithm":
			c.algorithm = val
		case "userhash":
			c.userhash = strings.EqualFold(val, "true")
		case "qop":
			for _, q := range strings.Split(val, ",") {
				if strings.EqualFold(strings.TrimSpace(q), "auth") {
					c.qopAuth = true
				}
			}
		}
	}
	if c.nonce == "" {
		return c, false
	}
	return c, true
}

func digestHasher(algorithm string) (func() hash.Hash, string, bool) {
	switch strings.ToUpper(algorithm) {
	case "", "MD5":
		return md5.New, "MD5", true
	case "SHA-256":
		return sha256.New, "SHA-256", true
	}
	return nil, "", false // MD5-sess, SHA-512-256 and others are not supported: the request is left unanswered
}

// digestAuthorization builds the Authorization header value for one request.
func digestAuthorization(c digestChallenge, method, uri, user, password, cnonce string, nc int) (string, bool) {
	newHash, name, ok := digestHasher(c.algorithm)
	if !ok {
		return "", false
	}
	sum := func(s string) string {
		h := newHash()
		h.Write([]byte(s))
		return hex.EncodeToString(h.Sum(nil))
	}
	ha1 := sum(user + ":" + c.realm + ":" + password)
	ha2 := sum(method + ":" + uri)
	ncText := fmt.Sprintf("%08x", nc)
	var response string
	if c.qopAuth {
		response = sum(ha1 + ":" + c.nonce + ":" + ncText + ":" + cnonce + ":auth:" + ha2)
	} else {
		response = sum(ha1 + ":" + c.nonce + ":" + ha2)
	}
	quote := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	parts := []string{"username=" + quote(user), "realm=" + quote(c.realm), "nonce=" + quote(c.nonce), "uri=" + quote(uri), "response=" + quote(response)}
	if c.algorithm != "" {
		parts = append(parts, "algorithm="+name)
	}
	if c.qopAuth {
		parts = append(parts, "qop=auth", "nc="+ncText, "cnonce="+quote(cnonce))
	}
	if c.opaque != "" {
		parts = append(parts, "opaque="+quote(c.opaque))
	}
	return "Digest " + strings.Join(parts, ", "), true
}

func newDigestNonce() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// answerDigest returns the Authorization header that answers a 401 response, or "" when Sail should not answer
// (setting off, no Digest offer, Basic offered, or an unsupported algorithm).
func answerDigest(resp *http.Response, req *http.Request, user, password string) string {
	if !digestAuthEnabled.Load() || resp == nil || resp.StatusCode != 401 {
		return ""
	}
	var found digestChallenge
	have := false
	for _, h := range resp.Header.Values("WWW-Authenticate") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(h)), "basic") {
			return "" // a server that accepts Basic already got it
		}
		if c, ok := parseDigestChallenge(h); ok && !have {
			if _, _, supported := digestHasher(c.algorithm); supported {
				found, have = c, true
			}
		}
	}
	if !have || found.userhash {
		return ""
	}
	value, ok := digestAuthorization(found, req.Method, req.URL.RequestURI(), user, password, newDigestNonce(), 1)
	if !ok {
		return ""
	}
	return value
}
