package main

import (
	"errors"
	"strings"
	"testing"
)

func TestDynamicCoordinatorStableActiveAndAtomicRollback(t *testing.T) {
	layout, _ := initialDynamicLayout(20000, `"v1"`, 2)
	initial := DynamicSealedLayout{Layout: layout}
	for _, span := range layout.Spans {
		initial.Parts = append(initial.Parts, DynamicPartSeal{ID: span.ID, SHA256: emptyDynamicDigest()})
	}
	fail := false
	commits := 0
	c, e := newDynamicCoordinator(initial, func(DynamicSealedLayout) error {
		commits++
		if fail {
			return errors.New("save failed")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	left, right := layout.Spans[0].ID, layout.Spans[1].ID
	c.claim(left)
	c.claim(right)
	if c.claim(left) == nil {
		t.Fatal("doubleworker")
	}
	target := DynamicPartSeal{ID: left, Size: 500, SHA256: strings.Repeat("b", 64)}
	if c.splitStopped(target, 100) == nil {
		t.Fatal("active split")
	}
	if e = c.saveSeal(target); e != nil {
		t.Fatal(e)
	}
	if e := c.finish(target); e != nil {
		t.Fatal(e)
	}
	fail = true
	if c.splitStopped(target, 100) == nil {
		t.Fatal("failed commit accepted")
	}
	if len(c.snapshot().Layout.Spans) != 2 {
		t.Fatal("mutation on failedcommit")
	}
	fail = false
	if e = c.splitStopped(target, 100); e != nil {
		t.Fatal(e)
	}
	if len(c.snapshot().Layout.Spans) != 4 {
		t.Fatal("not split")
	}
	rightSeal := DynamicPartSeal{ID: right, Size: 1234, SHA256: strings.Repeat("c", 64)}
	if e = c.saveSeal(rightSeal); e != nil {
		t.Fatal("unrelated active worker lost stable ownership", e)
	}
	snapshot := c.snapshot()
	if snapshot.Parts[3] != rightSeal || commits < 4 {
		t.Fatal(snapshot, commits)
	}
	snapshot.Parts[0].Size = 9999
	if c.snapshot().Parts[0].Size != 500 {
		t.Fatal("mutable snapshot")
	}
}

func TestDynamicCoordinatorFinalSealRequiredAndSameSizeDigest(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	initial := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
	fail := true
	c, _ := newDynamicCoordinator(initial, func(DynamicSealedLayout) error {
		if fail {
			return errors.New("save failed")
		}
		return nil
	})
	id := layout.Spans[0].ID
	c.claim(id)
	seal := DynamicPartSeal{ID: id, Size: 100, SHA256: strings.Repeat("a", 64)}
	if c.finish(seal) == nil {
		t.Fatal("failed commit finished")
	}
	if c.splitStopped(seal, 10) == nil {
		t.Fatal("ownership lost after failed finalseal")
	}
	fail = false
	if e := c.saveSeal(seal); e != nil {
		t.Fatal(e)
	}
	bad := seal
	bad.SHA256 = strings.Repeat("b", 64)
	if c.saveSeal(bad) == nil {
		t.Fatal("same size digest changed")
	}
	if e := c.finish(seal); e != nil {
		t.Fatal(e)
	}
	if e := c.splitStopped(seal, 10); e != nil {
		t.Fatal("finished not released", e)
	}
}

func TestDynamicRetryAllowancePersistsAcrossSplitAndRestart(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	id := layout.Spans[0].ID
	checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: id, SHA256: emptyDynamicDigest()}}}
	c, _ := newDynamicCoordinator(checkpoint, func(DynamicSealedLayout) error { return nil })
	c.claim(id)
	if e := c.takeRetry(id, 1); e != nil {
		t.Fatal(e)
	}
	if e := c.finish(checkpoint.Parts[0]); e != nil {
		t.Fatal(e)
	}
	if e := c.splitStopped(checkpoint.Parts[0], 100); e != nil {
		t.Fatal(e)
	}
	saved := c.snapshot()
	for _, span := range saved.Layout.Spans {
		if saved.RetryCounts[span.ID] != 1 {
			t.Fatal("child retry reset", saved)
		}
	}
	restored, e := newDynamicCoordinator(saved, func(DynamicSealedLayout) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	for _, span := range saved.Layout.Spans {
		restored.claim(span.ID)
		if restored.takeRetry(span.ID, 1) == nil {
			t.Fatal("restart retry reset")
		}
	}
}
