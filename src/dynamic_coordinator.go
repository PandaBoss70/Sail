package main

import (
	"errors"
	"sync"
)

// V2 coordinator model only. The manifest callback is serialized and must be
// atomic/durable. An unsuccessful callback never advances the in-memory view.
// Worker ownership is keyed by stable ID, unaffected by sorted span insertion.
type dynamicCoordinator struct {
	mu         sync.Mutex
	checkpoint DynamicSealedLayout
	active     map[string]bool
	commit     func(DynamicSealedLayout) error
}

func cloneDynamicCheckpoint(value DynamicSealedLayout) DynamicSealedLayout {
	value.Layout = cloneDynamicLayout(value.Layout)
	value.Parts = append([]DynamicPartSeal(nil), value.Parts...)
	if value.RetryCounts != nil {
		counts := map[string]int{}
		for id, n := range value.RetryCounts {
			counts[id] = n
		}
		value.RetryCounts = counts
	}
	return value
}
func newDynamicCoordinator(initial DynamicSealedLayout, commit func(DynamicSealedLayout) error) (*dynamicCoordinator, error) {
	if e := validateDynamicLayout(initial.Layout); e != nil {
		return nil, e
	}
	if commit == nil || len(initial.Parts) != len(initial.Layout.Spans) {
		return nil, errors.New("Invalid dynamic coordinator checkpoint")
	}
	for i, part := range initial.Parts {
		if part.ID != initial.Layout.Spans[i].ID || part.Size < 0 || part.Size > initial.Layout.Spans[i].End-initial.Layout.Spans[i].Start+1 || !validDynamicSealDigest(part) {
			return nil, errors.New("Invalid dynamic coordinator checkpoint")
		}
	}
	ids := map[string]bool{}
	for _, span := range initial.Layout.Spans {
		ids[span.ID] = true
	}
	for id, n := range initial.RetryCounts {
		if !ids[id] || n < 0 || n > 5 {
			return nil, errors.New("Invalid dynamic retry history")
		}
	}
	return &dynamicCoordinator{checkpoint: cloneDynamicCheckpoint(initial), active: map[string]bool{}, commit: commit}, nil
}
func (c *dynamicCoordinator) claim(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active[id] {
		return errors.New("Dynamic span already has a worker")
	}
	for _, part := range c.checkpoint.Parts {
		if part.ID == id {
			c.active[id] = true
			return nil
		}
	}
	return errors.New("Dynamic span not found")
}
func (c *dynamicCoordinator) saveSeal(seal DynamicPartSeal) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active[seal.ID] || !validDynamicSealDigest(seal) {
		return errors.New("Dynamic span is not owned by a worker")
	}
	next := cloneDynamicCheckpoint(c.checkpoint)
	found := false
	for i, part := range next.Parts {
		if part.ID == seal.ID {
			if seal.Size < part.Size || seal.Size > next.Layout.Spans[i].End-next.Layout.Spans[i].Start+1 || (seal.Size == part.Size && seal.SHA256 != part.SHA256) {
				return errors.New("Invalid dynamic span progress")
			}
			next.Parts[i] = seal
			found = true
			break
		}
	}
	if !found {
		return errors.New("Dynamic span not found")
	}
	if e := c.commit(cloneDynamicCheckpoint(next)); e != nil {
		return e
	}
	c.checkpoint = next
	return nil
}

func (c *dynamicCoordinator) splitStopped(seal DynamicPartSeal, minimum int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active[seal.ID] {
		return errors.New("Stop and sync the dynamic worker before splitting")
	}
	next, e := splitConfirmedDynamicSpan(c.checkpoint, seal, minimum)
	if e != nil {
		return e
	}
	if e = c.commit(cloneDynamicCheckpoint(next)); e != nil {
		return e
	}
	c.checkpoint = next
	return nil
}
func (c *dynamicCoordinator) snapshot() DynamicSealedLayout {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneDynamicCheckpoint(c.checkpoint)
}

// Finishing ownership requires the final synced seal to commit successfully.
// A failed commit retains ownership so the coordinator cannot split/reuse it.
func (c *dynamicCoordinator) finish(seal DynamicPartSeal) error {
	if e := c.saveSeal(seal); e != nil {
		return e
	}
	c.mu.Lock()
	delete(c.active, seal.ID)
	c.mu.Unlock()
	return nil
}

// Persist allowance consumption before waiting or reissuing. Counts follow
// child spans and survive stop/restart, never reset by scheduler relaunch.
func (c *dynamicCoordinator) takeRetry(id string, maximum int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active[id] || maximum < 1 || maximum > 5 {
		return errors.New("Dynamic retry is not allowed")
	}
	next := cloneDynamicCheckpoint(c.checkpoint)
	if next.RetryCounts == nil {
		next.RetryCounts = map[string]int{}
	}
	if next.RetryCounts[id] >= maximum {
		return errors.New("Dynamic span retry allowance exhausted")
	}
	next.RetryCounts[id]++
	if e := c.commit(cloneDynamicCheckpoint(next)); e != nil {
		return e
	}
	c.checkpoint = next
	return nil
}
