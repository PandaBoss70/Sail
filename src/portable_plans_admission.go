package main

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// One in-memory review, replaced by each preview, never a persisted grant.
// Callers hold App.mu. No network, mkdir, or transfer starts during review/apply.
type portablePlanReview struct {
	Token, Fingerprint, RequestID string
	Expires                       time.Time
}

func validPortablePlanTarget(raw string) bool {
	if ValidateSailListURL(raw) != nil {
		return false
	}
	u, _ := url.Parse(raw)
	if u.Port() != "" && u.Port() != "80" && u.Port() != "443" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if strings.IndexFunc(host, func(r rune) bool { return r > 127 || unicode.Is(unicode.Cf, r) }) >= 0 {
		return false
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		return publicGrabberAddress(ip)
	}
	for _, suffix := range []string{"localhost", "local", "internal", "lan", "home", "home.arpa", "localdomain", "intranet"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}
	// Numeric shorthand is not a DNS name. net/http must not reinterpret it.
	if net.ParseIP(host) == nil && strings.IndexFunc(host, func(r rune) bool { return (r < '0' || r > '9') && r != '.' }) < 0 {
		return false
	}
	return strings.Contains(host, ".")
}
func portablePlanClient() *http.Client {
	// Shared vetted dial policy checks every DNS answer at use, then pins the
	// numeric endpoint. No proxy, redirects, browser fallback, cookies or auth.
	c := newGuardedGrabberClient().client
	c.Timeout = 0
	c.Transport = portablePlanWire{c.Transport}
	return c
}

type portablePlanWire struct{ base http.RoundTripper }

func (t portablePlanWire) RoundTrip(r *http.Request) (*http.Response, error) {
	if r == nil || r.URL == nil || (r.Method != "GET" && r.Method != "HEAD") || (r.Host != "" && r.Host != r.URL.Host) || !validPortablePlanTarget(r.URL.String()) || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Proxy-Authorization") != "" {
		return nil, errors.New("Imported plans require public HTTP(S) sources on ports 80 or 443 without authentication")
	}
	for key := range r.Header {
		switch http.CanonicalHeaderKey(key) {
		case "User-Agent", "Accept-Encoding", "Range", "If-Match", "If-Range":
		default:
			return nil, errors.New("Imported plan request headers need review")
		}
	}
	return t.base.RoundTrip(r)
}
func (t portablePlanWire) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func (a *App) portablePlanFingerprint(v portableSailPlans, queue, folder string) string {
	// Progress bytes, speeds and transient states do not invalidate review.
	// Reservation/membership, selected queue configuration and inherited settings do.
	type member struct {
		ID, URL string
		Active  bool
		Paths   []string
	}
	members := make([]member, 0, len(a.state.Jobs))
	for _, j := range a.state.Jobs {
		members = append(members, member{j.ID, j.URL, j.Status != "canceled", a.jobReservedDestinations(j)})
	}
	return settingsToken([]interface{}{v, queue, folder, members, a.queueByID(queue), len(a.state.BatchReceipts), a.state.ManualUserAgent, a.state.PreserveServerDate, a.state.TemporaryFolder, a.state.CategoriesEnabled, a.state.Categories})
}

var errPortablePlanBad = errors.New("Review plans again with an existing absolute folder, queue and unused public URLs and filenames")

type portablePlanFSInput struct {
	Folder, Temp string
	Targets      []string
}

// portablePlanFSChecks touches only the filesystem and immutable inputs, so it
// can run without App.mu. It is a variable so tests can block it.
var portablePlanFSInspector = portablePlanFSChecks

func portablePlanFSChecks(in portablePlanFSInput) error {
	if validateDynamicPlainPath(in.Folder) != nil || (in.Temp != "" && validateDynamicPlainPath(in.Temp) != nil) {
		return errPortablePlanBad
	}
	st, e := os.Stat(in.Folder)
	if e != nil || !st.IsDir() {
		return errPortablePlanBad
	}
	for _, target := range in.Targets {
		if _, e := os.Lstat(target); !os.IsNotExist(e) {
			return errPortablePlanBad
		}
	}
	return nil
}

// portablePlanMemoryChecks validates everything decidable from in-memory state.
// Caller holds App.mu. It returns the input for the filesystem checks.
func (a *App) portablePlanMemoryChecks(v portableSailPlans, queue, folder string) (portablePlanFSInput, error) {
	bad := errPortablePlanBad
	in := portablePlanFSInput{Folder: folder, Temp: a.state.TemporaryFolder}
	if a.closing || a.queueByID(queue) == nil || folder == "" || !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || strings.TrimSpace(folder) != folder || len(a.state.Jobs)+len(v.Plans) > 2000 {
		return in, bad
	}
	urls := map[string]bool{}
	paths := map[string]bool{}
	for _, j := range a.state.Jobs {
		if j.Status != "canceled" && ValidateSailListURL(j.URL) == nil {
			urls[portablePlanURLKey(j.URL)] = true
		}
		for _, p := range a.jobReservedDestinations(j) {
			paths[strings.ToLower(filepath.Clean(p))] = true
		}
	}
	for _, p := range v.Plans {
		if !validPortablePlanTarget(p.URL) {
			return in, bad
		}
		k := portablePlanURLKey(p.URL)
		target := filepath.Join(folder, p.Name)
		pk := strings.ToLower(target)
		if urls[k] || paths[pk] {
			return in, bad
		}
		urls[k] = true
		paths[pk] = true
		in.Targets = append(in.Targets, target)
	}
	return in, nil
}

func (a *App) validatePortablePlanAdmission(v portableSailPlans, queue, folder string) error {
	in, e := a.portablePlanMemoryChecks(v, queue, folder)
	if e != nil {
		return e
	}
	return portablePlanFSInspector(in)
}

// reviewPortablePlanImportOffLock: caller holds App.mu and holds it on return.
// Memory checks and the fingerprint are taken under the lock, filesystem checks
// run with it released, then the lock is re-taken and the exact fingerprint
// (membership, reservations, queue config, inherited settings, receipts) must be
// unchanged before the review is stored. Any change means a fresh review.
func (a *App) reviewPortablePlanImportOffLock(data []byte, queue, folder string) (portableSailPlans, string, error) {
	a.portablePlanReview = portablePlanReview{}
	v, e := decodePortablePlans(data)
	if e != nil {
		return v, "", e
	}
	in, e := a.portablePlanMemoryChecks(v, queue, folder)
	if e != nil {
		return v, "", e
	}
	before := a.portablePlanFingerprint(v, queue, folder)
	e = a.withoutLock(func() error { return portablePlanFSInspector(in) })
	if e != nil {
		return v, "", e
	}
	if a.portablePlanFingerprint(v, queue, folder) != before {
		return v, "", errors.New("Plan review expired or changed; review again")
	}
	if _, e = a.portablePlanMemoryChecks(v, queue, folder); e != nil {
		return v, "", e
	}
	token := randomID(24)
	a.portablePlanReview = portablePlanReview{token, before, "plans-" + randomID(24), time.Now().Add(10 * time.Minute)}
	return v, token, nil
}
func (a *App) reviewPortablePlanImport(data []byte, queue, folder string) (portableSailPlans, string, error) {
	a.portablePlanReview = portablePlanReview{}
	v, e := decodePortablePlans(data)
	if e != nil {
		return v, "", e
	}
	if e = a.validatePortablePlanAdmission(v, queue, folder); e != nil {
		return v, "", e
	}
	token := randomID(24)
	a.portablePlanReview = portablePlanReview{token, a.portablePlanFingerprint(v, queue, folder), "plans-" + randomID(24), time.Now().Add(10 * time.Minute)}
	return v, token, nil
}
func (a *App) applyPortablePlanImport(data []byte, queue, folder, token string) ([]string, error) {
	review := a.portablePlanReview
	if token == "" || review.Token != token {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	a.portablePlanReview = portablePlanReview{}
	v, e := decodePortablePlans(data)
	if e != nil {
		return nil, e
	}
	if time.Now().After(review.Expires) || a.portablePlanFingerprint(v, queue, folder) != review.Fingerprint {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	if e = a.validatePortablePlanAdmission(v, queue, folder); e != nil {
		return nil, e
	}
	es := make([]BatchAdmissionEntry, len(v.Plans))
	ds := make([]string, len(v.Plans))
	for i, p := range v.Plans {
		es[i] = BatchAdmissionEntry{p.URL, p.Name}
		ds[i] = p.Description
	}
	return a.admitBatchInternal(es, queue, folder, review.RequestID, ds, true)
}

func portablePlanURLKey(raw string) string {
	u, _ := url.Parse(raw)
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	u.Fragment = ""
	if u.Port() == "80" && u.Scheme == "http" || u.Port() == "443" && u.Scheme == "https" {
		if strings.Contains(host, ":") {
			u.Host = "[" + host + "]"
		} else {
			u.Host = host
		}
	}
	return u.String()
}

// portableAdmitPermit is private to the off-lock import apply. It carries IDs
// picked before inspection and proves the filesystem checks for exactly these
// inputs ran off-lock against the reviewed fingerprint. It is set only under
// App.mu for one admit call and cleared immediately after.
type portableAdmitPermit struct {
	RequestID, Queue, Folder string
	PlansHash                string
	Count                    int
	IDs                      []string
}

func (p *portableAdmitPermit) matches(requestID, queue, folder string, n int, plansHash string) bool {
	return p != nil && p.PlansHash == plansHash && p.RequestID == requestID && p.Queue == queue && p.Folder == folder && p.Count == n && len(p.IDs) == n
}

// applyPortablePlanImportOffLock: caller holds App.mu and holds it on return.
// The review token is consumed, filesystem checks (folder, targets, and the
// partial paths of the pre-picked IDs) run with the lock released, then the
// reviewed fingerprint must still match before the serialized commit/save.
// Final no-overwrite publication and exclusive partial creation still protect
// a namespace change after inspection.
func (a *App) applyPortablePlanImportOffLock(data []byte, queue, folder, token string) ([]string, error) {
	review := a.portablePlanReview
	if token == "" || review.Token != token {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	a.portablePlanReview = portablePlanReview{}
	v, e := decodePortablePlans(data)
	if e != nil {
		return nil, e
	}
	if time.Now().After(review.Expires) || a.portablePlanFingerprint(v, queue, folder) != review.Fingerprint {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	for _, r := range a.state.BatchReceipts {
		if r.RequestID == review.RequestID {
			return a.applyPortablePlanImport0(v, queue, folder, review)
		}
	}
	in, e := a.portablePlanMemoryChecks(v, queue, folder)
	if e != nil {
		return nil, e
	}
	ids := make([]string, len(v.Plans))
	taken := map[string]bool{}
	for _, j := range a.state.Jobs {
		taken[j.ID] = true
	}
	var parts []string
	for i := range ids {
		for ids[i] = randomID(8); taken[ids[i]]; ids[i] = randomID(8) {
		}
		taken[ids[i]] = true
		t := &Job{ID: ids[i], Folder: folder, Name: v.Plans[i].Name, QueueID: queue, TempFolder: a.state.TemporaryFolder}
		_, part := a.paths(t)
		parts = append(parts, part)
	}
	before := review.Fingerprint
	e = a.withoutLock(func() error {
		if e := portablePlanFSInspector(in); e != nil {
			return e
		}
		for _, part := range parts {
			if _, e := os.Lstat(part); !os.IsNotExist(e) {
				return errors.New("Imported plan partial path already exists; review destination")
			}
			if m, e := segmentFiles(part); e != nil || len(m) > 0 {
				return errors.New("Imported plan partial path already exists; review destination")
			}
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	if a.portablePlanFingerprint(v, queue, folder) != before {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	for _, j := range a.state.Jobs {
		for _, id := range ids {
			if j.ID == id {
				return nil, errors.New("Plan review expired or changed; review again")
			}
		}
	}
	a.portableAdmitPermit = &portableAdmitPermit{review.RequestID, queue, folder, settingsToken(v.Plans), len(ids), ids}
	defer func() { a.portableAdmitPermit = nil }()
	return a.applyPortablePlanImport0(v, queue, folder, review)
}

func (a *App) applyPortablePlanImport0(v portableSailPlans, queue, folder string, review portablePlanReview) ([]string, error) {
	es := make([]BatchAdmissionEntry, len(v.Plans))
	ds := make([]string, len(v.Plans))
	for i, p := range v.Plans {
		es[i] = BatchAdmissionEntry{p.URL, p.Name}
		ds[i] = p.Description
	}
	return a.admitBatchInternal(es, queue, folder, review.RequestID, ds, true)
}
