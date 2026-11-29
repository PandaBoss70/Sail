package main

import (
	"context"
	"errors"

	"sync"
)

// Inactive initial session. Construction makes no requests. No caller-supplied
// proxy/client in production constructor, no page fetch before robots approval.
type sailGrabberSession struct {
	mu              sync.Mutex
	scope           sailGrabberScope
	client          *sailGuardedGrabberClient
	pageClient      *sailGuardedGrabberClient // same guarded client, or a credentialed wrapper for page fetches only
	redact          func(string) string
	budget          *sailGrabberBudget
	robots          sailGrabberRobots
	approved, busy  bool
	robotsAttempted bool
	pages           map[string]bool
}

func newGrabberSession(scope sailGrabberScope) (*sailGrabberSession, error) {
	validated, e := newGrabberScope(scope.Start, scope.Depth, scope.Pages, scope.Candidates)
	if e != nil || validated != scope {
		return nil, errors.New("Grabber scope requires review")
	}
	b, e := newGrabberBudget(scope.Pages+1, 32<<20)
	if e != nil {
		return nil, e
	}
	s := &sailGrabberSession{scope: scope, client: newGuardedGrabberClient(), budget: b, pages: make(map[string]bool)}
	return s.withPageClient(), nil
}
func (s *sailGrabberSession) loadRobots(ctx context.Context) error {
	s.mu.Lock()
	if s.busy || s.approved || s.robotsAttempted {
		s.mu.Unlock()
		return errors.New("Grabber robots policy requires review")
	}
	s.busy = true
	s.robotsAttempted = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.busy = false; s.mu.Unlock() }()
	data, e := fetchGrabberMetadata(ctx, s.client, s.scope.Origin+"/robots.txt", "SailGrabber/1.0", "robots", s.budget)
	if e != nil {
		return e
	}
	policy, e := parseGrabberRobots(data)
	if e != nil {
		return e
	}
	policy.origin = s.scope.Origin
	if !policy.allows(s.scope.Start) {
		return errors.New("Grabber robots policy denies the selected source")
	}
	s.mu.Lock()
	policy.origin = s.scope.Origin
	s.robots = policy
	s.approved = true
	s.mu.Unlock()
	return nil
}
func (s *sailGrabberSession) page(ctx context.Context, raw string, depth int) ([]byte, error) {
	s.mu.Lock()
	if s.busy || !s.approved || !s.scope.exploreDepth(depth) || len(s.pages) >= s.scope.Pages || s.pages[raw] {
		s.mu.Unlock()
		return nil, errors.New("Grabber page attempt is unavailable or its limits were reached")
	}
	resolved, e := s.scope.resolve(s.scope.Start, raw)
	if e != nil || resolved != raw || !s.robots.allows(raw) {
		s.mu.Unlock()
		return nil, errors.New("Grabber page is outside the approved policy")
	}
	s.busy = true
	s.pages[raw] = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.busy = false; s.mu.Unlock() }()
	client := s.pageClient
	if client == nil {
		client = s.client
	}
	data, e := fetchGrabberMetadata(ctx, client, raw, "SailGrabber/1.0", "html", s.budget)
	if e != nil && s.redact != nil {
		return nil, &redactedError{msg: s.redact(e.Error()), orig: e}
	}
	return data, e
}
func (s *sailGrabberSession) close() { s.client.client.CloseIdleConnections() }

func (s *sailGrabberSession) withPageClient() *sailGrabberSession {
	s.pageClient = s.client
	return s
}

// useCredential makes page fetches (not robots.txt) carry a saved login. The credentialed client wraps the SAME
// address-guarded client, sends the login only to the exact saved https origin and never follows redirects.
// Errors from those fetches are passed through the redactor.
func (s *sailGrabberSession) useCredential(store *credentialStore, id string) error {
	if store == nil || id == "" {
		return errors.New("Saved login is unavailable")
	}
	if o, e := credentialOrigin(s.scope.Origin); e != nil || o != s.scope.Origin || s.scope.Origin[:8] != "https://" {
		return errors.New("Saved logins are used only with https sites")
	}
	if _, secret, oe := store.open(id); oe != nil || len(secret) < 4 {
		return errors.New("Saved login is unavailable")
	}
	c, redact, e := store.Client(id, s.client.client)
	if e != nil {
		return errors.New("Saved login is unavailable")
	}
	s.pageClient = &sailGuardedGrabberClient{client: c}
	s.redact = redact
	return nil
}
