package main

import (
	"sync"
	"time"
)

type syncDiscardGrant struct {
	ID, Manifest string
	Expires      time.Time
}
type syncDiscardReviews struct {
	mu         sync.Mutex
	token      string
	grant      syncDiscardGrant
	timer      *time.Timer
	generation uint64
}

func (p *syncDiscardReviews) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.token = ""
	p.grant = syncDiscardGrant{}
}
func (p *syncDiscardReviews) store(id, manifest string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	generation := p.generation
	if p.timer != nil {
		p.timer.Stop()
	}
	p.token = randomID(24)
	p.grant = syncDiscardGrant{ID: id, Manifest: manifest, Expires: time.Now().Add(10 * time.Minute)}
	p.timer = time.AfterFunc(10*time.Minute, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.generation == generation {
			p.token = ""
			p.grant = syncDiscardGrant{}
			p.timer = nil
		}
	})
	return p.token
}
func (p *syncDiscardReviews) consume(id, token string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id != p.grant.ID || token == "" || token != p.token || !time.Now().Before(p.grant.Expires) {
		return "", false
	}
	manifest := p.grant.Manifest
	p.generation++
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.token = ""
	p.grant = syncDiscardGrant{}
	return manifest, true
}
