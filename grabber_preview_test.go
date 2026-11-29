package main

import (
	"context"
	"testing"
	"time"
)

func TestGrabberPreviewReviewCASExpiryAndNoNetworkPreparation(t *testing.T) {
	var p sailGrabberPreview
	s, _ := newGrabberScope("https://example.test/docs/index.html", 0, 1, 10)
	now := time.Now()
	token, e := p.prepare(s, now)
	if e != nil || token == "" {
		t.Fatal(e)
	}
	calls := 0
	factory := func(sailGrabberScope) (*sailGrabberSession, error) { calls++; return nil, context.Canceled }
	if e = p.run(context.Background(), "wrong", now, factory); e == nil || calls != 0 {
		t.Fatal("stale review ran")
	}
	if e = p.run(context.Background(), token, now.Add(11*time.Minute), factory); e == nil || calls != 0 {
		t.Fatal("expired review ran")
	}
	p.clear()
	if e = p.run(context.Background(), token, now, factory); e == nil || calls != 0 {
		t.Fatal("cleared review ran")
	}
}

func TestGrabberPreviewClearActiveDoesNotOverlapOrResurrect(t *testing.T) {
	var p sailGrabberPreview
	s, _ := newGrabberScope("https://example.test/", 0, 1, 1)
	now := time.Now()
	token, _ := p.prepare(s, now)
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.run(context.Background(), token, now, func(sailGrabberScope) (*sailGrabberSession, error) {
			close(entered)
			<-release
			return nil, context.Canceled
		})
	}()
	<-entered
	p.clear()
	if _, e := p.prepare(s, now); e == nil {
		t.Fatal("new scan overlaps unwind")
	}
	if p.authorized(token, now) {
		t.Fatal("clear preserved private handle")
	}
	close(release)
	<-done
	r, running, failed := p.snapshot(now)
	if running || failed || len(r.Links) != 0 {
		t.Fatal("cleared result resurrected")
	}
	if _, e := p.prepare(s, now); e != nil {
		t.Fatal(e)
	}
	p.clear()
}

func TestGrabberPreviewRenewedExpiryRejectsQueuedOldCallback(t *testing.T) {
	var p sailGrabberPreview
	s, _ := newGrabberScope("https://example.test/", 0, 1, 1)
	token, _ := p.prepare(s, time.Now())
	defer p.clear()
	p.mu.Lock()
	p.armExpiryLocked(time.Millisecond)
	// Hold mu until the old callback is queued, so Stop alone is not enough.
	time.Sleep(20 * time.Millisecond)
	p.armExpiryLocked(time.Hour)
	p.result = sailGrabberResult{Status: "finished-limited-scan", Links: []sailGrabberLink{{URL: s.Start, Kind: "unclassified-link"}}}
	p.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	result, _, _, ok := p.authorizedSnapshot(token, time.Now())
	if !ok || len(result.Links) != 1 {
		t.Fatal("old expiry erased renewed state", result, ok)
	}
	p.mu.Lock()
	p.armExpiryLocked(time.Millisecond)
	p.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	if p.authorized(token, time.Now()) {
		t.Fatal("current expiry did not remove handle")
	}
}

func TestGrabberPreviewRunStopsPrepareTimerAndRenews(t *testing.T) {
	var p sailGrabberPreview
	s, _ := newGrabberScope("https://example.test/", 0, 1, 1)
	token, _ := p.prepare(s, time.Now())
	defer p.clear()
	p.mu.Lock()
	p.armExpiryLocked(20 * time.Millisecond)
	p.mu.Unlock()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		p.run(context.Background(), token, time.Now(), func(sailGrabberScope) (*sailGrabberSession, error) {
			close(entered)
			<-release
			return nil, context.Canceled
		})
	}()
	<-entered
	close(release)
	<-done
	time.Sleep(50 * time.Millisecond)
	if !p.authorized(token, time.Now()) {
		t.Fatal("prepare timer survived result renewal")
	}
	p.mu.Lock()
	remaining := time.Until(p.expires)
	p.mu.Unlock()
	if remaining < 9*time.Minute {
		t.Fatal("result lifetime not renewed", remaining)
	}
}

func TestGrabberPreviewStaleActionCannotTouchNewHandle(t *testing.T) {
	var p sailGrabberPreview
	s, _ := newGrabberScope("https://example.test/", 0, 1, 1)
	old, _ := p.prepare(s, time.Now())
	fresh, _ := p.prepare(s, time.Now())
	defer p.clear()
	canceled := false
	p.mu.Lock()
	p.cancel = func() { canceled = true }
	p.mu.Unlock()
	if p.act(old, time.Now(), false) || canceled {
		t.Fatal("stale stop affected new handle")
	}
	if p.act(old, time.Now(), true) || !p.authorized(fresh, time.Now()) {
		t.Fatal("stale clear affected new handle")
	}
	if !p.act(fresh, time.Now(), false) || !canceled {
		t.Fatal("current stop failed")
	}
	if !p.act(fresh, time.Now(), true) || p.authorized(fresh, time.Now()) {
		t.Fatal("current clear failed")
	}
}
