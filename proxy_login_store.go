package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Proxy logins live in their own sealed file, proxy-logins.json, never in credentials.json. The site-login file, its
// listing, its damaged-record handling and the site-login client therefore cannot see or touch a proxy login, and a file
// written by an older version is read exactly as before. A record is bound to the proxy scheme, host and port it was
// saved for and is sealed with its id, endpoint, user name and the remote flag, so a record cannot be copied to another
// proxy, another kind or another id. Nothing here is reachable until proxyLoginEnabled is turned on.

// proxyLoginEnabled gates every use of a proxy login: saving a CredentialID in the proxy settings and resolving one at
// transfer time. Off, so shipped behavior is unchanged.
var proxyLoginEnabled = false

const proxyLoginMagic = "sail-proxycred-v1\x00"

var (
	errProxyLoginEndpoint = errors.New("Enter the proxy as http://, socks5:// or socks5h:// with a host name and port, without login details")
	errProxyLoginRemote   = errors.New("A proxy login is sent without encryption to an http or SOCKS5 proxy. It is allowed only for a proxy on this computer or on a private network")
	errProxyLoginMismatch = errors.New("The saved proxy login belongs to a different proxy")
	errProxyLoginMissing  = errors.New("The saved proxy login was not found")
	errProxyLoginDamaged  = errors.New("The saved proxy login is damaged")
	errProxyLoginOff      = errors.New("Proxy logins are not available yet")
)

type proxyLoginRecord struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // "proxy" only
	Endpoint string `json:"endpoint"`
	Username string `json:"username"`
	Remote   bool   `json:"remote,omitempty"`
	Sealed   string `json:"sealed"`
}

type proxyLoginPayload struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Endpoint string `json:"endpoint"`
	Username string `json:"username"`
	Remote   bool   `json:"remote"`
	Secret   string `json:"secret"`
}

// proxyLoginView is everything the UI may see. No secret field exists.
type proxyLoginView struct {
	ID       string `json:"id"`
	Endpoint string `json:"endpoint"`
	Username string `json:"username"`
}

type proxyLoginStore struct {
	mu   *sync.Mutex
	path string
	prot credentialProtector
}

var proxyLoginPathLocks sync.Map

func newProxyLoginStore(dir string, p credentialProtector) *proxyLoginStore {
	path := filepath.Join(dir, "proxy-logins.json")
	m, _ := proxyLoginPathLocks.LoadOrStore(path, &sync.Mutex{})
	return &proxyLoginStore{mu: m.(*sync.Mutex), path: path, prot: p}
}

func (s *proxyLoginStore) available() bool { return s.prot != nil && s.prot.Real() }

// canonicalProxyEndpoint returns scheme://host:port in lower case for an http, socks5 or socks5h proxy address. A port is
// required. Login details, a path, a query, a fragment, escapes and non-ASCII host names are refused.
func canonicalProxyEndpoint(raw string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.Opaque != "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", errProxyLoginEndpoint
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "socks5" && scheme != "socks5h" {
		return "", errProxyLoginEndpoint
	}
	if strings.Contains(u.Host, "%") || strings.HasSuffix(u.Host, ":") {
		return "", errProxyLoginEndpoint
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || strings.ContainsAny(host, " \t\r\n\\/@") {
		return "", errProxyLoginEndpoint
	}
	for i := 0; i < len(host); i++ {
		if host[i] >= 0x80 {
			return "", errProxyLoginEndpoint
		}
	}
	ip := net.ParseIP(host)
	if ip != nil && strings.Contains(host, ":") {
		host = "[" + host + "]"
	} else if ip == nil {
		for _, label := range strings.Split(host, ".") {
			if label == "" || len(label) > 63 {
				return "", errProxyLoginEndpoint
			}
			for i := 0; i < len(label); i++ {
				c := label[i]
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
					return "", errProxyLoginEndpoint
				}
			}
		}
	}
	port := u.Port()
	n, e := strconv.Atoi(port)
	if port == "" || e != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", errProxyLoginEndpoint
	}
	return scheme + "://" + host + ":" + port, nil
}

// proxyEndpointIsLocal is true for localhost and for loopback, private and link-local address literals. A host name other
// than localhost is not local: its address is not known here and could change.
func proxyEndpointIsLocal(endpoint string) bool {
	u, e := url.Parse(endpoint)
	if e != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func (r proxyLoginRecord) validate() error {
	if len(r.ID) != 24 {
		return errProxyLoginDamaged
	}
	if _, e := hex.DecodeString(r.ID); e != nil {
		return errProxyLoginDamaged
	}
	ep, e := canonicalProxyEndpoint(r.Endpoint)
	if e != nil || ep != r.Endpoint || r.Kind != "proxy" || !validCredentialText(r.Username, 255, false) || r.Sealed == "" {
		return errProxyLoginDamaged
	}
	if !r.Remote && !proxyEndpointIsLocal(r.Endpoint) {
		return errProxyLoginDamaged
	}
	return nil
}

func (s *proxyLoginStore) load() ([]proxyLoginRecord, error) {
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
		return nil, errProxyLoginDamaged
	}
	b := make([]byte, fi.Size())
	if _, e = readFull(f, b); e != nil {
		return nil, errProxyLoginDamaged
	}
	var recs []proxyLoginRecord
	if json.Unmarshal(b, &recs) != nil {
		return nil, errProxyLoginDamaged
	}
	return recs, nil
}

func (s *proxyLoginStore) save(recs []proxyLoginRecord) error {
	b, e := json.Marshal(recs)
	if e != nil || len(b) > credentialFileLimit {
		return errors.New("Too many saved proxy logins")
	}
	dir := filepath.Dir(s.path)
	f, e := os.CreateTemp(dir, "proxy-logins-*.tmp")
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
	return nil
}

// Add saves one login for one proxy endpoint. allowRemote is the owner's explicit choice to send the login without
// encryption to a proxy that is not on this computer or a private network; every caller today passes false.
func (s *proxyLoginStore) Add(proxyURL, username string, secret []byte, allowRemote bool) (proxyLoginView, error) {
	if !proxyLoginEnabled {
		return proxyLoginView{}, errProxyLoginOff
	}
	if !s.available() {
		return proxyLoginView{}, errCredentialUnavailable
	}
	endpoint, e := canonicalProxyEndpoint(proxyURL)
	if e != nil {
		return proxyLoginView{}, e
	}
	if !allowRemote && !proxyEndpointIsLocal(endpoint) {
		return proxyLoginView{}, errProxyLoginRemote
	}
	if !validCredentialText(username, 255, false) {
		return proxyLoginView{}, errors.New("Invalid user name")
	}
	if !validCredentialText(string(secret), 255, true) {
		return proxyLoginView{}, errors.New("Invalid password")
	}
	idb := make([]byte, 12)
	if _, e = rand.Read(idb); e != nil {
		return proxyLoginView{}, e
	}
	id := hex.EncodeToString(idb)
	pl, e := json.Marshal(proxyLoginPayload{ID: id, Kind: "proxy", Endpoint: endpoint, Username: username, Remote: allowRemote, Secret: string(secret)})
	if e != nil {
		return proxyLoginView{}, e
	}
	sealed, e := s.prot.Seal(append([]byte(proxyLoginMagic), pl...))
	if e != nil || len(sealed) == 0 {
		return proxyLoginView{}, errors.New("Could not protect the password")
	}
	rec := proxyLoginRecord{ID: id, Kind: "proxy", Endpoint: endpoint, Username: username, Remote: allowRemote, Sealed: base64.StdEncoding.EncodeToString(sealed)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e = os.MkdirAll(filepath.Dir(s.path), 0o700); e != nil {
		return proxyLoginView{}, errors.New("Could not save the login")
	}
	recs, e := s.load()
	if e != nil {
		return proxyLoginView{}, e
	}
	valid := 0
	for _, r := range recs {
		if r.validate() == nil {
			valid++
		}
		if r.Endpoint == endpoint && r.Username == username {
			return proxyLoginView{}, errors.New("A saved login for this proxy and user already exists. Delete it first")
		}
	}
	if valid >= 20 {
		return proxyLoginView{}, errors.New("Too many saved proxy logins")
	}
	if e = s.save(append(recs, rec)); e != nil {
		return proxyLoginView{}, errors.New("Could not save the login")
	}
	return proxyLoginView{ID: rec.ID, Endpoint: rec.Endpoint, Username: rec.Username}, nil
}

func (s *proxyLoginStore) List() ([]proxyLoginView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, e := s.load()
	if e != nil {
		return nil, e
	}
	out := make([]proxyLoginView, 0, len(recs))
	for _, r := range recs {
		if r.validate() == nil {
			out = append(out, proxyLoginView{ID: r.ID, Endpoint: r.Endpoint, Username: r.Username})
		}
	}
	return out, nil
}

func (s *proxyLoginStore) Delete(id string) error {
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
		return errProxyLoginMissing
	}
	return s.save(keep)
}

// Resolve returns the login for a record only when the record is for exactly this proxy address. A missing, damaged,
// unreadable or mismatched record is an error; the caller must not send the request.
func (s *proxyLoginStore) Resolve(id, proxyURL string) (user, pass string, err error) {
	if !proxyLoginEnabled {
		return "", "", errProxyLoginOff
	}
	if !s.available() {
		return "", "", errCredentialUnavailable
	}
	endpoint, e := canonicalProxyEndpoint(proxyURL)
	if e != nil {
		return "", "", e
	}
	s.mu.Lock()
	recs, e := s.load()
	s.mu.Unlock()
	if e != nil {
		return "", "", e
	}
	for _, r := range recs {
		if r.ID != id {
			continue
		}
		if r.validate() != nil {
			return "", "", errProxyLoginDamaged
		}
		if r.Endpoint != endpoint {
			return "", "", errProxyLoginMismatch
		}
		raw, e := base64.StdEncoding.DecodeString(r.Sealed)
		if e != nil {
			return "", "", errProxyLoginDamaged
		}
		plain, e := s.prot.Open(raw)
		if e != nil || !strings.HasPrefix(string(plain), proxyLoginMagic) {
			return "", "", errProxyLoginDamaged
		}
		var p proxyLoginPayload
		if json.Unmarshal(plain[len(proxyLoginMagic):], &p) != nil || p.ID != r.ID || p.Kind != "proxy" || p.Endpoint != r.Endpoint || p.Username != r.Username || p.Remote != r.Remote || !validCredentialText(p.Secret, 255, true) {
			return "", "", errProxyLoginDamaged
		}
		return r.Username, p.Secret, nil
	}
	return "", "", errProxyLoginMissing
}
