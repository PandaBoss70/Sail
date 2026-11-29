package main

import (
	"context"
	"sync"
	"time"
)

// One budget shared by every dynamic worker. Read/write buffers can lead the
// pacer by at most one32KiB buffer per worker, not an ISP/wire quota.
type dynamicRatePacer struct {
	mu    sync.Mutex
	next  time.Time
	limit func() int64
}

func (p *dynamicRatePacer) wait(ctx context.Context, n int) error {
	limit := p.limit()
	if limit <= 0 {
		return ctx.Err()
	}
	p.mu.Lock()
	now := time.Now()
	if p.next.Before(now) {
		p.next = now
	}
	p.next = p.next.Add(time.Duration(float64(n) / float64(limit) * float64(time.Second)))
	wait := time.Until(p.next)
	p.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
