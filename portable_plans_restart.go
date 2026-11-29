package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type portableRestartReview struct {
	Token, ID, Member, RequestID, Environment string
	Expires                                   time.Time
}

func (a *App) portableRestartMember(j *Job) string { return settingsToken(j) }
func (a *App) findPortableRestartMember(id string) *Job {
	for _, j := range a.state.Jobs {
		if j.ID == id && j.PortablePublicOnly && !j.Running && j.Status != "complete" && j.Status != "canceled" && j.PublishReceipt == nil && (j.Status == "error" || j.Done > 0 || j.SegmentCount > 0) {
			return j
		}
	}
	return nil
}
func (a *App) reviewPortableRestart(id string) (*Job, []string, string, error) {
	a.portableRestartReview = portableRestartReview{}
	j := a.findPortableRestartMember(id)
	if j == nil {
		return nil, nil, "", errors.New("Plan review expired or changed; review again")
	}
	_, part := a.paths(j)
	paths := []string{part}
	matches, e := segmentFiles(part)
	if e != nil {
		return nil, nil, "", e
	}
	paths = append(paths, matches...)
	return a.commitPortableRestartReview(j, paths)
}

// commitPortableRestartReview stores the review for an already-inspected member.
func (a *App) commitPortableRestartReview(j *Job, paths []string) (*Job, []string, string, error) {
	id := j.ID
	token := randomID(24)
	a.portableRestartReview = portableRestartReview{token, id, a.portableRestartMember(j), "plans-" + randomID(24), a.portablePlanFingerprint(portableSailPlans{}, j.QueueID, j.Folder), time.Now().Add(10 * time.Minute)}
	copy := *j
	return &copy, paths, token, nil
}
func (a *App) applyPortableRestart(id, token string) ([]string, error) {
	r := a.portableRestartReview
	if token == "" || r.Token != token || r.ID != id {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	a.portableRestartReview = portableRestartReview{}
	j := a.findPortableRestartMember(id)
	if j == nil || time.Now().After(r.Expires) || a.portableRestartMember(j) != r.Member || a.portablePlanFingerprint(portableSailPlans{}, j.QueueID, j.Folder) != r.Environment {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	return a.commitPortableRestart(j, r)
}

// commitPortableRestart is one atomic state commit: retire the prior attempt
// and create a fresh held ID. It never deletes/opens/adopts any prior partial,
// regular, foreign or symlink. Caller holds App.mu.
func (a *App) commitPortableRestart(j *Job, r portableRestartReview) ([]string, error) {
	rollback := a.stateRollback()
	j.Status = "canceled"
	j.PortableRetained = true
	j.RetryAt = 0
	j.RetryCount = 0
	j.BatchReleaseScheduled = false
	j.Error = ""
	ids, e := a.admitBatchInternal([]BatchAdmissionEntry{{j.URL, j.Name}}, j.QueueID, j.Folder, r.RequestID, []string{j.Description}, true)
	if e != nil {
		rollback()
		return nil, e
	}
	return ids, nil
}

// applyPortableRestartOffLock: caller holds App.mu and holds it on return. The
// folder, target and pre-picked partial path checks run with the lock released;
// the member, reviewed environment and job list must then be unchanged before
// the same serialized atomic commit, which uses a private exact-payload permit.
// Old bytes are still never touched. The namespace can change after inspection;
// publish stays no-overwrite and the partial create stays exclusive.
func (a *App) applyPortableRestartOffLock(id, token string) ([]string, error) {
	r := a.portableRestartReview
	if token == "" || r.Token != token || r.ID != id {
		return nil, errors.New("Plan review expired or changed; review again")
	}
	a.portableRestartReview = portableRestartReview{}
	changed := errors.New("Plan review expired or changed; review again")
	j := a.findPortableRestartMember(id)
	if j == nil || time.Now().After(r.Expires) || a.portableRestartMember(j) != r.Member || a.portablePlanFingerprint(portableSailPlans{}, j.QueueID, j.Folder) != r.Environment {
		return nil, changed
	}
	for _, rc := range a.state.BatchReceipts {
		if rc.RequestID == r.RequestID {
			return a.commitPortableRestart(j, r)
		}
	}
	v, e := normalizePortablePlans(portableSailPlans{"Sail download plans", 1, []portableSailDownloadPlan{{j.URL, j.Name, j.Description}}})
	if e != nil {
		return nil, e
	}
	taken := map[string]bool{}
	for _, x := range a.state.Jobs {
		taken[x.ID] = true
	}
	newID := randomID(8)
	for taken[newID] {
		newID = randomID(8)
	}
	_, part := a.paths(&Job{ID: newID, Folder: j.Folder, Name: j.Name, QueueID: j.QueueID, TempFolder: a.state.TemporaryFolder})
	in := portablePlanFSInput{Folder: j.Folder, Temp: a.state.TemporaryFolder, Targets: []string{filepath.Join(j.Folder, j.Name)}}
	member, env, folder, queue := r.Member, r.Environment, j.Folder, j.QueueID
	e = a.withoutLock(func() error {
		if e := portablePlanFSInspector(in); e != nil {
			return e
		}
		if _, e := os.Lstat(part); !os.IsNotExist(e) {
			return errors.New("Imported plan partial path already exists; review destination")
		}
		if m, e := segmentFiles(part); e != nil || len(m) > 0 {
			return errors.New("Imported plan partial path already exists; review destination")
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	j = a.findPortableRestartMember(id)
	if j == nil || a.portableRestartMember(j) != member || a.portablePlanFingerprint(portableSailPlans{}, queue, folder) != env {
		return nil, changed
	}
	for _, x := range a.state.Jobs {
		if x.ID == newID {
			return nil, changed
		}
	}
	a.portableAdmitPermit = &portableAdmitPermit{r.RequestID, queue, folder, settingsToken(v.Plans), 1, []string{newID}}
	defer func() { a.portableAdmitPermit = nil }()
	return a.commitPortableRestart(j, r)
}
func portablePlanSafeError(e error) string {
	s := e.Error()
	if errors.Is(e, context.Canceled) {
		return "Imported plan stopped; partial data may remain"
	}
	if strings.Contains(s, "quota") || strings.Contains(s, "Quota") {
		return "Imported plan quota needs attention; partial data may remain"
	}
	if strings.Contains(s, "partial path") {
		return "Imported plan partial data was kept; use reviewed restart with a new ID"
	}
	var path *os.PathError
	if errors.As(e, &path) || strings.Contains(s, "destination already exists") {
		return "Imported plan disk or destination failed; partial data may remain"
	}
	if strings.Contains(s, "Imported plans require") || strings.Contains(s, "request headers") || strings.Contains(s, "destination needs") {
		return "Imported plan policy needs review; partial data may remain"
	}
	var unknownAuthority x509.UnknownAuthorityError
	var invalidCert x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var recordErr tls.RecordHeaderError
	if errors.As(e, &unknownAuthority) || errors.As(e, &invalidCert) || errors.As(e, &hostErr) || errors.As(e, &recordErr) || strings.Contains(s, "tls:") || strings.Contains(s, "x509:") {
		return "Imported plan secure connection failed; partial data may remain"
	}
	if strings.Contains(s, "server returned HTTP") {
		return "Imported plan server answered with an HTTP error; partial data may remain"
	}
	if errors.Is(e, io.ErrUnexpectedEOF) || strings.Contains(s, "range") || strings.Contains(s, "size does not match") || strings.Contains(s, "HTTP") || strings.Contains(s, "web page") {
		return "Imported plan response was incomplete or invalid; partial data may remain"
	}
	var n net.Error
	if errors.As(e, &n) {
		return "Imported plan network request failed; partial data may remain"
	}
	return "Imported plan failed; partial data may remain"
}

type portableRetainedPath struct {
	Path, Kind string
	Size       int64
}

func (a *App) inspectPortableRetained(j *Job) ([]portableRetainedPath, error) {
	_, part := a.paths(j)
	return portableRetainedInspector(part)
}

// portableRetainedInspector touches only the filesystem and immutable inputs.
// It is a variable so tests can block it and prove App.mu is not held.
var portableRetainedInspector = inspectPortableRetainedPaths

func inspectPortableRetainedPaths(part string) ([]portableRetainedPath, error) {
	paths := []string{part}
	matches, e := segmentFiles(part)
	if e != nil {
		return nil, e
	}
	if len(matches) > 64 {
		return nil, errors.New("Retained imported paths need manual review")
	}
	paths = append(paths, matches...)
	var out []portableRetainedPath
	for _, p := range paths {
		k := "unknown"
		size := int64(-1)
		st, e := os.Lstat(p)
		if os.IsNotExist(e) {
			k = "absent"
		} else if e == nil {
			if st.Mode().IsRegular() {
				k = "regular"
				size = st.Size()
			} else if st.Mode()&os.ModeSymlink != 0 {
				k = "link-not-followed"
			} else {
				k = "nonregular"
			}
		}
		out = append(out, portableRetainedPath{p, k, size})
	}
	return out, nil
}

// withoutLock releases App.mu around fn and always re-takes it, even if fn
// panics, so a handler's deferred Unlock stays balanced. Caller holds App.mu.
func (a *App) withoutLock(fn func() error) error {
	a.mu.Unlock()
	defer a.mu.Lock()
	return fn()
}

func (a *App) findPortableRetainedMember(id string) *Job {
	for _, j := range a.state.Jobs {
		if j.ID == id && j.PortableRetained && !j.Running && j.Status == "canceled" {
			return j
		}
	}
	return nil
}

// Off-lock retained/restart review. Copy inputs under App.mu, inspect without
// it, then re-acquire and require the same job state. Any change means a fresh
// review (no merge). The namespace can still change after inspection; the
// commit paths keep their own no-overwrite/exclusive checks. Caller must NOT
// hold App.mu; it is released/re-acquired inside and held on return.
func (a *App) snapshotThenInspect(find func() *Job) (*Job, []portableRetainedPath, error) {
	j := find()
	if j == nil {
		return nil, nil, errors.New("Plan review expired or changed; review again")
	}
	snap := settingsToken(j)
	_, part := a.paths(j)
	var paths []portableRetainedPath
	e := a.withoutLock(func() error {
		var err error
		paths, err = portableRetainedInspector(part)
		return err
	})
	if e != nil {
		return nil, nil, e
	}
	j = find()
	if j == nil || settingsToken(j) != snap {
		return nil, nil, errors.New("Plan review expired or changed; review again")
	}
	return j, paths, nil
}

// Explicit reference-only forget. The caller shows exact paths, kinds and
// sizes, and confirms the member token. It never claims bytes were freed.
func (a *App) forgetPortableRetained(id, token string) error {
	j := a.findPortableRetainedMember(id)
	if j == nil {
		return errors.New("Plan review expired or changed; review again")
	}
	paths, e := a.inspectPortableRetained(j)
	if e != nil {
		return e
	}
	return a.finishForgetPortableRetained(j, paths, token)
}

func (a *App) finishForgetPortableRetained(j *Job, paths []portableRetainedPath, token string) error {
	if token == "" || token != settingsToken([]interface{}{j, paths}) {
		return errors.New("Plan review expired or changed; review again")
	}
	j.PortableRetained = false
	if e := a.save(); e != nil {
		j.PortableRetained = true
		return e
	}
	return nil
}

// Handler path: caller holds App.mu; inspection runs with it released.
func (a *App) forgetPortableRetainedOffLock(id, token string) error {
	j, paths, e := a.snapshotThenInspect(func() *Job { return a.findPortableRetainedMember(id) })
	if e != nil {
		return e
	}
	return a.finishForgetPortableRetained(j, paths, token)
}
