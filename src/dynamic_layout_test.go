package main

import (
	"encoding/json"
	"math"
	"testing"
)

func TestDynamicLayoutPartitionAndSplit(t *testing.T) {
	for _, total := range []int64{32, 1048576, math.MaxInt64} {
		for _, count := range []int{1, 4, 32} {
			layout, e := initialDynamicLayout(total, `"stable"`, count)
			if e != nil {
				t.Fatal(e)
			}
			before, _ := json.Marshal(layout)
			first := layout.Spans[0]
			size := first.End - first.Start + 1
			if size >= 4 {
				next, e := splitDynamicSpan(layout, 0, 1, 1)
				if e != nil {
					t.Fatal(e)
				}
				if len(next.Spans) != len(layout.Spans)+2 || next.Spans[0].ID != first.ID || next.Spans[0].Start != first.Start || next.Spans[0].End != first.Start {
					t.Fatal(next)
				}
				if e := validateDynamicLayout(next); e != nil {
					t.Fatal(e)
				}
				after, _ := json.Marshal(layout)
				if string(before) != string(after) {
					t.Fatal("proposal mutated original")
				}
			}
		}
	}
}
func TestDynamicLayoutBadAndZeroProgressSplit(t *testing.T) {
	layout, _ := initialDynamicLayout(1024, `"stable"`, 1)
	id := layout.Spans[0].ID
	next, e := splitDynamicSpan(layout, 0, 0, 128)
	if e != nil || len(next.Spans) != 2 || next.Spans[0].ID != id || next.Spans[0].End != 511 || next.Spans[1].Start != 512 {
		t.Fatal(next, e)
	}
	for _, progress := range []int64{-1, 1025, 1024, 1023} {
		if _, e := splitDynamicSpan(layout, 0, progress, 1); e == nil {
			t.Fatal(progress)
		}
	}
	for _, etag := range []string{"", `W/"weak"`, `unquoted`, `"has space"`, `"bad"quote"`} {
		if _, e := initialDynamicLayout(100, etag, 1); e == nil {
			t.Fatal(etag)
		}
	}
	for _, mutate := range []func(*DynamicLayout){func(x *DynamicLayout) { x.Spans[0].Start = 1 }, func(x *DynamicLayout) { x.Spans[0].End = 1024 }, func(x *DynamicLayout) { x.Spans[0].ID = "../bad" }, func(x *DynamicLayout) { x.Spans = append(x.Spans, x.Spans[0]) }} {
		bad := cloneDynamicLayout(layout)
		mutate(&bad)
		if validateDynamicLayout(bad) == nil {
			t.Fatal(bad)
		}
	}
}
func TestDynamicLayoutRepeatedSplitBounded(t *testing.T) {
	layout, _ := initialDynamicLayout(32*1024*1024, `"v1"`, 1)
	for len(layout.Spans) < 1000 {
		largest := 0
		for i, s := range layout.Spans {
			if s.End-s.Start > layout.Spans[largest].End-layout.Spans[largest].Start {
				largest = i
			}
		}
		next, e := splitDynamicSpan(layout, largest, 0, 1)
		if e != nil {
			t.Fatal(e)
		}
		layout = next
	}
	if e := validateDynamicLayout(layout); e != nil {
		t.Fatal(e)
	}
}
