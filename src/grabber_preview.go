package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Private ephemeral preview controller. Nothing is serialized to disk/state.
// One active scan, explicit reviewed scope, ten-minute expiry.
type sailGrabberPreview struct {
	mu             sync.Mutex
	generation     uint64
	scope          sailGrabberScope
	review         string
	handle         string
	expires        time.Time
	cancel         context.CancelFunc
	running        bool
	result         sailGrabberResult
	failure        bool
	expiry         *time.Timer
	expiryRevision uint64
	credential     string // saved-login id bound at review time; never a secret
	loginLabel     string // user @ origin shown to the person; not a secret
}

func (p *sailGrabberPreview) prepare(scope sailGrabberScope, now time.Time) (string, error) {
	validated, e := newGrabberScope(scope.Start, scope.Depth, scope.Pages, scope.Candidates)
	if e != nil || validated != scope {
		return "", errors.New("Grabber scope requires review")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running {
		return "", errors.New("Grabber scan is already running")
	}
	p.stopExpiryLocked()
	p.generation++
	p.scope = scope
	p.review = randomID(24)
	p.handle = p.review
	p.expires = now.Add(10 * time.Minute)
	p.armExpiryLocked(10 * time.Minute)
	p.result = sailGrabberResult{}
	p.failure = false
	p.credential = ""
	p.loginLabel = ""
	return p.review, nil
}
func (p *sailGrabberPreview) run(ctx context.Context, review string, now time.Time, create func(sailGrabberScope) (*sailGrabberSession, error)) error {
	p.mu.Lock()
	if p.running || review == "" || p.review != review || !now.Before(p.expires) {
		p.mu.Unlock()
		return errors.New("Grabber review expired or changed")
	}
	ctx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.running = true
	p.stopExpiryLocked()
	p.review = ""
	generation := p.generation
	scope := p.scope
	p.mu.Unlock()
	defer cancel()
	session, e := create(scope)
	var result sailGrabberResult
	if e == nil {
		defer session.close()
		result, e = session.discover(ctx)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation != generation {
		p.running = false
		p.cancel = nil
		return errors.New("Grabber review expired or changed")
	}
	p.cancel = nil
	p.running = false
	p.result = result
	p.failure = e != nil
	p.expires = time.Now().Add(10 * time.Minute)
	p.armExpiryLocked(10 * time.Minute)
	return e
}
func (p *sailGrabberPreview) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clearLocked()
}
func (p *sailGrabberPreview) clearLocked() {
	if p.cancel != nil {
		p.cancel()
	}
	p.stopExpiryLocked()
	p.generation++
	p.scope = sailGrabberScope{}
	p.review = ""
	p.handle = ""
	p.expires = time.Time{}
	p.result = sailGrabberResult{}
	p.failure = false
	if !p.running {
		p.cancel = nil
	}
}
func (p *sailGrabberPreview) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		p.cancel()
	}
}
func (p *sailGrabberPreview) snapshot(now time.Time) (sailGrabberResult, bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running && !now.Before(p.expires) {
		p.scope = sailGrabberScope{}
		p.review = ""
		p.result = sailGrabberResult{}
		p.failure = false
	}
	out := p.result
	out.Links = append([]sailGrabberLink(nil), out.Links...)
	return out, p.running, p.failure
}

func (p *sailGrabberPreview) authorized(token string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return token != "" && token == p.handle && (p.running || now.Before(p.expires))
}
func (p *sailGrabberPreview) authorizedSnapshot(token string, now time.Time) (sailGrabberResult, bool, bool, bool) {
	r, running, failed, _, ok := p.authorizedView(token, now)
	return r, running, failed, ok
}
func (p *sailGrabberPreview) authorizedView(token string, now time.Time) (sailGrabberResult, bool, bool, time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if token == "" || token != p.handle || (!p.running && !now.Before(p.expires)) {
		return sailGrabberResult{}, false, false, time.Time{}, false
	}
	out := p.result
	out.Links = append([]sailGrabberLink(nil), out.Links...)
	return out, p.running, p.failure, p.expires, true
}

// Caller holds mu. The revision also invalidates callbacks already queued behind mu.
func (p *sailGrabberPreview) stopExpiryLocked() {
	p.expiryRevision++
	if p.expiry != nil {
		p.expiry.Stop()
		p.expiry = nil
	}
}
func (p *sailGrabberPreview) armExpiryLocked(ttl time.Duration) {
	p.stopExpiryLocked()
	generation, revision := p.generation, p.expiryRevision
	p.expiry = time.AfterFunc(ttl, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation != generation || p.expiryRevision != revision || p.running {
			return
		}
		p.scope = sailGrabberScope{}
		p.review, p.handle = "", ""
		p.expires = time.Time{}
		p.result = sailGrabberResult{}
		p.failure = false
		p.expiry = nil
	})
}

// Authorization and effect share one critical section; an old caller cannot
// act on a newer handle between an authorization read and its mutation.
func (p *sailGrabberPreview) act(token string, now time.Time, clear bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if token == "" || token != p.handle || (!p.running && !now.Before(p.expires)) {
		return false
	}
	if clear {
		p.clearLocked()
	} else if p.cancel != nil {
		p.cancel()
	}
	return true
}

// authorizedScope returns the reviewed scope behind a live review token.
func (p *sailGrabberPreview) authorizedScope(token string, now time.Time) (sailGrabberScope, bool) {
	if !p.authorized(token, now) {
		return sailGrabberScope{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.scope, true
}

// bindCredential attaches a saved-login id to the current review. The id is fixed before the scan starts and
// cannot change at run time.
func (p *sailGrabberPreview) bindCredential(review, id, label string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running || review == "" || p.review != review {
		return false
	}
	p.credential = id
	p.loginLabel = label
	return true
}

// credentialFor returns the id bound to a still-valid review token, or "".
func (p *sailGrabberPreview) credentialFor(review string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if review == "" || p.review != review {
		return ""
	}
	return p.credential
}

// loginLabelFor returns the user @ origin label of the review or scan that owns this handle, or "".
func (p *sailGrabberPreview) loginLabelFor(handle string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if handle == "" || handle != p.handle {
		return ""
	}
	return p.loginLabel
}
