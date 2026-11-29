package main

// Credential core for a future authenticated Site Grabber. NOT WIRED into any route, UI or fetch path.
// Design: drafts/GRABBER-CREDENTIALS-DESIGN.md.
//
// Guarantees (source level, Linux, fake protector in tests; DPAPI behaviour is NOT verified):
//   - A secret is sealed before it touches disk and is never returned by any API. It leaves this file only inside
//     an http.Client built by credentialStore.Client.
//   - The sealed payload carries its own record id, origin and user name and is rechecked on every open, so editing
//     the origin or user name in credentials.json cannot retarget a secret.
//   - The returned client adds Authorization per request, only when that request is https to exactly the saved
//     origin (scheme, host, port, Host header). Redirects are never followed. No other header path exists.
//   - The store is unavailable unless the protector is real (production: Windows only).
//   - A client reads its login from the store on every request, so Delete revokes existing clients immediately
//     (their next request is refused). Nothing caches the secret in the client; the redactor keeps its own copy of
//     the forms to hide, in memory only.
// Limits: another process running as the same Windows user can still use DPAPI to read the sealed blob. Short
// secrets (under 4 characters) are not removed from free text by the redactor. fsync of the directory is best effort.
// Client accepts any non-nil base transport: that it is the Grabber's address-guarded transport is the caller's
// responsibility and is NOT checked here. Response bodies and headers are returned unredacted; the caller must run
// anything it logs or shows through the redactor. Concurrency: updates are serialized per file path inside one
// process; two Sail processes on one data folder are not coordinated (no file lock) and can lose an update.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	errCredentialUnavailable = errors.New("Saved logins are not available on this system")
	errCredentialOrigin      = errors.New("Saved login does not match this origin")
	errCredentialScheme      = errors.New("Saved logins are sent over https only")
	errCredentialNotFound    = errors.New("Saved login not found")
	errCredentialDamaged     = errors.New("Saved login is damaged")
)

const credentialMagic = "sail-cred-v1\x00"
const credentialFileLimit = 1 << 20

type credentialProtector interface {
	Seal([]byte) ([]byte, error)
	Open([]byte) ([]byte, error)
	Real() bool // false for the identity protector: never store secrets with it
}

type osCredentialProtector struct{}

func (osCredentialProtector) Seal(b []byte) ([]byte, error) { return protectLocal(b) }
func (osCredentialProtector) Open(b []byte) ([]byte, error) { return unprotectLocal(b) }
func (osCredentialProtector) Real() bool                    { return runtime.GOOS == "windows" }

type credentialRecord struct {
	ID       string `json:"id"`
	Origin   string `json:"origin"`
	Kind     string `json:"kind"` // "basic" only
	Username string `json:"username"`
	Sealed   string `json:"sealed"` // base64 of protector output over sealedPayload
}

type sealedPayload struct {
	ID       string `json:"id"`
	Origin   string `json:"origin"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
}

// credentialView is everything the UI or API may see. It has no secret field by construction.
type credentialView struct {
	ID       string `json:"id"`
	Origin   string `json:"origin"`
	Username string `json:"username"`
}

type credentialStore struct {
	mu   *sync.Mutex
	path string
	prot credentialProtector
}

var credentialPathLocks sync.Map

func newCredentialStore(dir string, p credentialProtector) *credentialStore {
	path := filepath.Join(dir, "credentials.json")
	m, _ := credentialPathLocks.LoadOrStore(path, &sync.Mutex{})
	return &credentialStore{mu: m.(*sync.Mutex), path: path, prot: p}
}

func (s *credentialStore) available() bool { return s.prot != nil && s.prot.Real() }

// credentialOrigin returns the canonical origin of an https URL: lower-case ASCII host without trailing dot,
// port 1..65535 without leading zeros, default 443 removed, IPv6 in brackets. Userinfo, escapes in the host and
// non-ASCII hosts (IDN must be given as punycode) are refused.
func credentialOrigin(raw string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.Opaque != "" {
		return "", errCredentialOrigin
	}
	if u.User != nil {
		return "", errors.New("Remove login details from the address")
	}
	if u.Scheme != "https" && !strings.EqualFold(u.Scheme, "https") {
		return "", errCredentialScheme
	}
	if strings.Contains(u.Host, "%") {
		return "", errCredentialOrigin
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimSuffix(host, ".")
	if host == "" || strings.ContainsAny(host, " \t\r\n\\/@") {
		return "", errCredentialOrigin
	}
	for i := 0; i < len(host); i++ {
		if host[i] >= 0x80 {
			return "", errors.New("Use the ASCII (punycode) form of the host name")
		}
	}
	if ip := net.ParseIP(host); ip != nil && strings.Contains(host, ":") {
		host = "[" + host + "]"
	} else if ip == nil {
		for _, label := range strings.Split(host, ".") {
			if label == "" || len(label) > 63 {
				return "", errCredentialOrigin
			}
			for i := 0; i < len(label); i++ {
				c := label[i]
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
					return "", errCredentialOrigin
				}
			}
		}
	}
	port := u.Port()
	if strings.HasSuffix(u.Host, ":") {
		return "", errCredentialOrigin
	}
	if port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return "", errCredentialOrigin
		}
		if n == 443 {
			port = ""
		}
	}
	if port != "" {
		return "https://" + host + ":" + port, nil
	}
	return "https://" + host, nil
}

func validCredentialText(v string, max int, allowColon bool) bool {
	if v == "" || len(v) > max || !utf8.ValidString(v) {
		return false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f || (!allowColon && r == ':') {
			return false
		}
	}
	return true
}

func (r credentialRecord) validate() error {
	if len(r.ID) != 24 {
		return errCredentialDamaged
	}
	if _, e := hex.DecodeString(r.ID); e != nil {
		return errCredentialDamaged
	}
	o, e := credentialOrigin(r.Origin)
	if e != nil || o != r.Origin || r.Kind != "basic" || !validCredentialText(r.Username, 256, false) || r.Sealed == "" {
		return errCredentialDamaged
	}
	return nil
}

func (s *credentialStore) load() ([]credentialRecord, error) {
	f, e := os.Open(s.path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || fi.Size() > credentialFileLimit {
		return nil, errors.New("Saved logins file is damaged")
	}
	b := make([]byte, fi.Size())
	if _, e = readFull(f, b); e != nil {
		return nil, errors.New("Saved logins file is damaged")
	}
	var recs []credentialRecord
	if e = json.Unmarshal(b, &recs); e != nil {
		return nil, errors.New("Saved logins file is damaged")
	}
	return recs, nil
}

func readFull(f *os.File, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, e := f.Read(b[n:])
		n += m
		if e != nil {
			if n == len(b) {
				return n, nil
			}
			return n, e
		}
	}
	return n, nil
}

// save writes a new unique temp file in the same folder, syncs it, and renames it over the old file. A leftover
// temp file from a crash never blocks later saves. Directory sync is best effort.
func (s *credentialStore) save(recs []credentialRecord) error {
	b, e := json.Marshal(recs)
	if e != nil {
		return e
	}
	if len(b) > credentialFileLimit {
		return errors.New("Too many saved logins")
	}
	dir := filepath.Dir(s.path)
	// Leftover credentials-*.tmp files from a crash are NOT deleted automatically: ownership by name and age is not proof.
	// OrphanTemps lists them; the user removes them explicitly.
	f, e := os.CreateTemp(dir, "credentials-*.tmp")
	if e != nil {
		return e
	}
	tmp := f.Name()
	_ = f.Chmod(0o600)
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		os.Remove(tmp)
		return e
	}
	if e = os.Rename(tmp, s.path); e != nil {
		os.Remove(tmp)
		return e
	}
	if d, de := os.Open(dir); de == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// Add stores one login for one https origin. The secret is sealed with its id, origin and user name.
func (s *credentialStore) Add(originURL, username string, secret []byte) (credentialView, error) {
	if !s.available() {
		return credentialView{}, errCredentialUnavailable
	}
	origin, e := credentialOrigin(originURL)
	if e != nil {
		return credentialView{}, e
	}
	if !validCredentialText(username, 256, false) {
		return credentialView{}, errors.New("Invalid user name")
	}
	if !validCredentialText(string(secret), 1024, true) {
		return credentialView{}, errors.New("Invalid password")
	}
	idb := make([]byte, 12)
	if _, e = rand.Read(idb); e != nil {
		return credentialView{}, e
	}
	id := hex.EncodeToString(idb)
	pl, e := json.Marshal(sealedPayload{ID: id, Origin: origin, Username: username, Secret: string(secret)})
	if e != nil {
		return credentialView{}, e
	}
	sealed, e := s.prot.Seal(append([]byte(credentialMagic), pl...))
	if e != nil || len(sealed) == 0 {
		return credentialView{}, errors.New("Could not protect the password")
	}
	rec := credentialRecord{ID: id, Origin: origin, Kind: "basic", Username: username, Sealed: base64.StdEncoding.EncodeToString(sealed)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e = os.MkdirAll(filepath.Dir(s.path), 0o700); e != nil {
		return credentialView{}, errors.New("Could not save the login")
	}
	recs, e := s.load()
	if e != nil {
		return credentialView{}, e
	}
	valid := 0
	for _, r := range recs {
		if r.validate() == nil {
			valid++
		}
		if r.Origin == origin && r.Username == username {
			return credentialView{}, errors.New("A saved login for this site and user already exists. Delete it first")
		}
	}
	if valid >= 100 {
		return credentialView{}, errors.New("Too many saved logins")
	}
	if e = s.save(append(recs, rec)); e != nil {
		return credentialView{}, errors.New("Could not save the login")
	}
	return credentialView{ID: rec.ID, Origin: rec.Origin, Username: rec.Username}, nil
}

func (s *credentialStore) List() ([]credentialView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, e := s.load()
	if e != nil {
		return nil, e
	}
	out := make([]credentialView, 0, len(recs))
	for _, r := range recs {
		if r.validate() != nil {
			continue
		}
		out = append(out, credentialView{ID: r.ID, Origin: r.Origin, Username: r.Username})
	}
	return out, nil
}

// Damaged counts records that fail validation. They are never listed or used.
func (s *credentialStore) Damaged() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, e := s.load()
	n := 0
	for _, r := range recs {
		if r.validate() != nil {
			n++
		}
	}
	return n, e
}

// RemoveDamaged deletes only records that fail validation, on explicit request. Valid logins are untouched.
func (s *credentialStore) RemoveDamaged() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, e := s.load()
	if e != nil {
		return 0, e
	}
	keep := recs[:0:0]
	for _, r := range recs {
		if r.validate() == nil {
			keep = append(keep, r)
		}
	}
	if len(keep) == len(recs) {
		return 0, nil
	}
	return len(recs) - len(keep), s.save(keep)
}

func (s *credentialStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, e := s.load()
	if e != nil {
		return e
	}
	keep := recs[:0:0]
	found := false
	for _, r := range recs {
		if r.ID == id {
			found = true
			continue
		}
		keep = append(keep, r)
	}
	if !found {
		return errCredentialNotFound
	}
	return s.save(keep)
}

// open validates the record, opens its sealed payload and checks that the payload names this record.
func (s *credentialStore) open(id string) (credentialRecord, string, error) {
	s.mu.Lock()
	recs, e := s.load()
	s.mu.Unlock()
	if e != nil {
		return credentialRecord{}, "", e
	}
	for _, r := range recs {
		if r.ID != id {
			continue
		}
		if r.validate() != nil {
			return credentialRecord{}, "", errCredentialDamaged
		}
		raw, e := base64.StdEncoding.DecodeString(r.Sealed)
		if e != nil {
			return credentialRecord{}, "", errCredentialDamaged
		}
		plain, e := s.prot.Open(raw)
		if e != nil || !strings.HasPrefix(string(plain), credentialMagic) {
			return credentialRecord{}, "", errors.New("Could not read the saved password")
		}
		var p sealedPayload
		if json.Unmarshal(plain[len(credentialMagic):], &p) != nil || p.ID != r.ID || p.Origin != r.Origin || p.Username != r.Username || !validCredentialText(p.Secret, 1024, true) {
			return credentialRecord{}, "", errCredentialDamaged
		}
		return r, p.Secret, nil
	}
	return credentialRecord{}, "", errCredentialNotFound
}

type credentialTransport struct {
	base   http.RoundTripper
	store  *credentialStore
	id     string
	origin string
	redact func(string) string
}

// redactedError hides secrets from Error() but keeps cancellation and timeout kinds for errors.Is and net.Error.
type redactedError struct {
	msg  string
	orig error
}

func (e *redactedError) Error() string        { return e.msg }
func (e *redactedError) Is(target error) bool { return errors.Is(e.orig, target) }
func (e *redactedError) Timeout() bool {
	var ne net.Error
	return errors.As(e.orig, &ne) && ne.Timeout()
}

func credentialHostOnly(h string) bool {
	return h != "" && !strings.ContainsAny(h, "/?#@\\ \t\r\n%")
}

// RoundTrip adds Authorization to a clone of the request only for https to exactly the saved origin. Any
// Authorization header the caller set is removed first. A mismatching request is refused before any network use.
func (t *credentialTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errCredentialOrigin
	}
	o, e := credentialOrigin(req.URL.String())
	if e != nil {
		return nil, e
	}
	if o != t.origin {
		return nil, errCredentialOrigin
	}
	if req.Host != "" {
		ho, e := "", error(errCredentialOrigin)
		if credentialHostOnly(req.Host) {
			ho, e = credentialOrigin("https://" + req.Host)
		}
		if e != nil || ho != t.origin {
			return nil, errCredentialOrigin
		}
	}
	// read the login again on every request: Delete revokes this client, and a changed record is refused
	r, secret, e := t.store.open(t.id)
	if e != nil {
		return nil, e
	}
	if r.Origin != t.origin {
		return nil, errCredentialOrigin
	}
	c := req.Clone(req.Context())
	c.Header = http.Header{}
	for k, v := range req.Header {
		switch strings.ToLower(k) {
		case "authorization", "proxy-authorization", "cookie":
			continue
		}
		c.Header[k] = append([]string(nil), v...)
	}
	c.SetBasicAuth(r.Username, secret)
	resp, e := t.base.RoundTrip(c)
	if e != nil {
		return nil, &redactedError{msg: t.redact(e.Error()), orig: e}
	}
	if value := answerDigest(resp, c, r.Username, secret); value != "" && (req.Body == nil || req.Body == http.NoBody) {
		// The server offered Digest and not Basic: answer once on the same origin. Only the digest leaves, never a
		// reusable form of the password.
		resp.Body.Close()
		d := req.Clone(req.Context())
		d.Header = c.Header.Clone()
		d.Header.Set("Authorization", value)
		resp, e = t.base.RoundTrip(d)
		if e != nil {
			return nil, &redactedError{msg: t.redact(e.Error()), orig: e}
		}
	}
	return resp, nil
}

// Client returns an http.Client for one saved login plus a redactor for any text that might carry the secret.
// The client never follows redirects and has no cookie jar; base supplies the transport (use the guarded one).
func (s *credentialStore) Client(id string, base *http.Client) (*http.Client, func(string) string, error) {
	if !s.available() {
		return nil, nil, errCredentialUnavailable
	}
	if base == nil || base.Transport == nil {
		return nil, nil, errors.New("A transport is required")
	}
	r, secret, e := s.open(id)
	if e != nil {
		return nil, nil, e
	}
	red := credentialRedactor(r.Username, secret)
	cl := *base
	cl.Jar = nil
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cl.Transport = &credentialTransport{base: base.Transport, store: s, id: r.ID, origin: r.Origin, redact: red}
	return &cl, red, nil
}

// credentialRedactor replaces the secret and its common encodings with [hidden]. Secrets shorter than 4
// characters are only removed in their base64 header forms, because replacing them in free text would rewrite
// unrelated words.
func credentialRedactor(user, secret string) func(string) string {
	jb, _ := json.Marshal(secret)
	inner := strings.Trim(string(jb), `"`)
	pair := user + ":" + secret
	forms := []string{
		base64.StdEncoding.EncodeToString([]byte(pair)), base64.URLEncoding.EncodeToString([]byte(pair)),
		base64.RawStdEncoding.EncodeToString([]byte(pair)), base64.RawURLEncoding.EncodeToString([]byte(pair)),
	}
	if len(secret) >= 4 {
		forms = append(forms, secret, url.QueryEscape(secret), url.PathEscape(secret), inner, html.EscapeString(secret), strings.ReplaceAll(secret, " ", "+"), hex.EncodeToString([]byte(secret)),
			base64.StdEncoding.EncodeToString([]byte(secret)), base64.URLEncoding.EncodeToString([]byte(secret)),
			base64.RawStdEncoding.EncodeToString([]byte(secret)), base64.RawURLEncoding.EncodeToString([]byte(secret)))
	}
	return func(text string) string {
		for _, v := range forms {
			if v != "" {
				text = strings.ReplaceAll(text, v, "[hidden]")
			}
		}
		return text
	}
}

// credentialRedirectAllowed reports whether a credentialed request may follow a redirect. Clients from Client never
// follow redirects at all; this is kept for policy tests and for future code that must decide per hop.
func credentialRedirectAllowed(from, to *url.URL) bool {
	a, e1 := credentialOrigin(from.String())
	b, e2 := credentialOrigin(to.String())
	return e1 == nil && e2 == nil && a == b
}

var errCredentialFileDamaged = errors.New("Saved logins file is damaged")

// FileDamaged reports whether the whole saved-logins file cannot be read
// (corrupt JSON, over the size limit, or not a regular file).
func (s *credentialStore) FileDamaged() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, e := s.load()
	return e != nil && e.Error() == errCredentialFileDamaged.Error()
}

// ResetDamagedFile moves an unreadable saved-logins file aside (renamed, not
// deleted) so new logins can be saved. It refuses when the file is readable,
// so it never discards usable logins. The caller must have the user's
// explicit confirmation. Logins in the moved file are no longer used.
func (s *credentialStore) ResetDamagedFile() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.load(); e == nil || e.Error() != errCredentialFileDamaged.Error() {
		return "", errors.New("Saved logins file is not damaged")
	}
	if fi, e := os.Lstat(s.path); e != nil || !fi.Mode().IsRegular() {
		return "", errCredentialManualRecovery
	}
	// Reserve a name that does not exist yet (O_EXCL), so an earlier backup is never overwritten.
	base := s.path + ".damaged-" + time.Now().UTC().Format("20060102T150405")
	dest := ""
	for n := 0; n < 1000; n++ {
		cand := base
		if n > 0 {
			cand = base + "-" + strconv.Itoa(n)
		}
		f, e := os.OpenFile(cand, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if e == nil {
			f.Close()
			dest = cand
			break
		}
		if !os.IsExist(e) {
			return "", e
		}
	}
	if dest == "" {
		return "", errors.New("Could not reserve a backup name")
	}
	if e := os.Rename(s.path, dest); e != nil {
		os.Remove(dest)
		return "", e
	}
	return filepath.Base(dest), nil
}

// OrphanTemps counts credentials-*.tmp files left by an interrupted save. They may hold sealed blobs of logins since
// deleted. Nothing is removed automatically.
func (s *credentialStore) OrphanTemps() int {
	old, e := filepath.Glob(filepath.Join(filepath.Dir(s.path), "credentials-*.tmp"))
	if e != nil {
		return 0
	}
	n := 0
	for _, o := range old {
		if fi, se := os.Lstat(o); se == nil && fi.Mode().IsRegular() {
			n++
		}
	}
	return n
}

var errCredentialManualRecovery = errors.New("Saved logins path is not a regular file; move or remove it yourself")

// NeedsManualRecovery is true when the saved-logins path exists but is not a regular file (for example a folder or a
// link). Sail does not move such items; the file-reset action is refused and the original is left as it is.
func (s *credentialStore) NeedsManualRecovery() bool {
	fi, e := os.Lstat(s.path)
	return e == nil && !fi.Mode().IsRegular()
}

// Fingerprint identifies the saved record behind id without exposing anything secret: a SHA-256 over the id and the
// record's protected blob (ciphertext already on disk). If the record is replaced, restored or edited under the same id
// the fingerprint changes. A missing or damaged record gives a distinct value, never an empty one.
func (s *credentialStore) Fingerprint(id string) string {
	s.mu.Lock()
	recs, e := s.load()
	s.mu.Unlock()
	if e != nil {
		return "unreadable"
	}
	for _, r := range recs {
		if r.ID == id {
			return fmt.Sprintf("%x", sha256.Sum256([]byte(r.ID+"\x00"+r.Origin+"\x00"+r.Username+"\x00"+r.Sealed)))
		}
	}
	return "missing"
}
