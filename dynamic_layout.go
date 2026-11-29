package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Pure persisted-partition model. Not yet connected to the transfer engine.
// A caller may split only after canceling, waiting for and syncing its worker.
// Offsets come from verified regular-file sizes, not progress UI counters.
type DynamicSpan struct {
	ID         string
	Start, End int64
}
type DynamicLayout struct {
	Total int64
	ETag  string
	Spans []DynamicSpan
}

const dynamicMaxSpans = 1024

var dynamicPartID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func validateDynamicLayout(layout DynamicLayout) error {
	if layout.Total <= 0 || len(layout.Spans) == 0 || len(layout.Spans) > dynamicMaxSpans || !strongDynamicETag(layout.ETag) {
		return errors.New("Invalid dynamic range layout")
	}
	next := int64(0)
	ids := map[string]bool{}
	for _, s := range layout.Spans {
		if !dynamicPartID.MatchString(s.ID) || ids[s.ID] || s.Start != next || s.End < s.Start || s.End >= layout.Total {
			return errors.New("Invalid dynamic range layout")
		}
		ids[s.ID] = true
		next = s.End + 1
	}
	if next != layout.Total {
		return errors.New("Invalid dynamic range layout")
	}
	return nil
}
func strongDynamicETag(value string) bool {
	if len(value) < 2 || len(value) > 4096 || !strings.HasPrefix(value, `"`) || !strings.HasSuffix(value, `"`) {
		return false
	}
	for _, b := range []byte(value[1 : len(value)-1]) {
		if b == '"' || b < 0x21 || b == 0x7f {
			return false
		}
	}
	return true
}
func initialDynamicLayout(total int64, etag string, count int) (DynamicLayout, error) {
	layout := DynamicLayout{Total: total, ETag: etag}
	if count < 1 || count > 32 || total < int64(count) {
		return layout, errors.New("Invalid dynamic range layout")
	}
	// Quotient/remainder avoids int64 overflow from multiplying total by index.
	q, rem := total/int64(count), total%int64(count)
	start := int64(0)
	for i := 0; i < count; i++ {
		size := q
		if int64(i) < rem {
			size++
		}
		layout.Spans = append(layout.Spans, DynamicSpan{randomID(8), start, start + size - 1})
		start += size
	}
	return layout, validateDynamicLayout(layout)
}
func cloneDynamicLayout(layout DynamicLayout) DynamicLayout {
	layout.Spans = append([]DynamicSpan(nil), layout.Spans...)
	return layout
}

// Pure proposal. Caller commits atomically before launching new range requests.
// The original ID keeps exactly its existing prefix, so saved bytes never move.
func splitDynamicSpan(layout DynamicLayout, index int, completed, minimum int64) (DynamicLayout, error) {
	if e := validateDynamicLayout(layout); e != nil {
		return DynamicLayout{}, e
	}
	if index < 0 || index >= len(layout.Spans) || minimum < 1 || len(layout.Spans) > dynamicMaxSpans-2 {
		return DynamicLayout{}, errors.New("Cannot split this dynamic range")
	}
	old := layout.Spans[index]
	size := old.End - old.Start + 1
	if completed < 0 || completed > size {
		return DynamicLayout{}, errors.New("Invalid dynamic range progress")
	}
	remaining := size - completed
	if remaining/2 < minimum {
		return DynamicLayout{}, errors.New("Dynamic range is too small to split")
	}
	start := old.Start + completed
	middle := start + remaining/2 - 1
	replacement := []DynamicSpan{}
	if completed > 0 {
		replacement = append(replacement, DynamicSpan{old.ID, old.Start, start - 1})
	}
	firstID := old.ID
	if completed > 0 {
		firstID = randomID(8)
	}
	replacement = append(replacement, DynamicSpan{firstID, start, middle}, DynamicSpan{randomID(8), middle + 1, old.End})
	next := cloneDynamicLayout(layout)
	next.Spans = append(append(append([]DynamicSpan{}, layout.Spans[:index]...), replacement...), layout.Spans[index+1:]...)
	if e := validateDynamicLayout(next); e != nil {
		return DynamicLayout{}, fmt.Errorf("Split rejected: %w", e)
	}
	return next, nil
}
