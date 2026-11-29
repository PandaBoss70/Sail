package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSplitConfirmedDynamicPreservesUnrelatedSeals(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 2)
	checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}, {ID: layout.Spans[1].ID, SHA256: strings.Repeat("a", 64), Size: 100}}}
	before, _ := json.Marshal(checkpoint)
	target := DynamicPartSeal{ID: layout.Spans[0].ID, SHA256: strings.Repeat("b", 64), Size: 500}
	next, e := splitConfirmedDynamicSpan(checkpoint, target, 100)
	if e != nil {
		t.Fatal(e)
	}
	if len(next.Layout.Spans) != 4 || next.Parts[0] != target || next.Parts[3] != checkpoint.Parts[1] {
		t.Fatal(next)
	}
	after, _ := json.Marshal(checkpoint)
	if string(before) != string(after) {
		t.Fatal("mutated prior checkpoint")
	}
	for _, part := range next.Parts[1:3] {
		if part.Size != 0 || part.SHA256 != emptyDynamicDigest() {
			t.Fatal(part)
		}
	}
}

func TestConfirmedSplitRejectsInvalidDigests(t *testing.T) {
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	for _, digest := range []string{strings.Repeat("z", 64), strings.Repeat("a", 64), "short"} {
		checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: digest}}}
		if _, e := splitConfirmedDynamicSpan(checkpoint, DynamicPartSeal{ID: layout.Spans[0].ID, SHA256: strings.Repeat("b", 64), Size: 500}, 100); e == nil {
			t.Fatal(digest)
		}
	}
}
