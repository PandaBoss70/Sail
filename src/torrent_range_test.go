package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A seek arrives as a new Range request, and the piece window is re-targeted from its start byte, so
// the offset has to be read exactly - including a backward seek, which is the case that used to wait
// on a position the client never scheduled.
func TestRangeStart(t *testing.T) {
	cases := map[string]int64{
		"":                      0,
		"bytes=0-":              0,
		"bytes=5242880-":        5242880,
		"bytes=1048576-2097152": 1048576,
		"bytes=0-1023,2048-":    0,
		"bytes=-500":            0,
		"garbage":               0,
		"bytes=abc-":            0,
	}
	for header, want := range cases {
		r := httptest.NewRequest("GET", "/stream", nil)
		if header != "" {
			r.Header.Set("Range", header)
		}
		if got := rangeStart(r); got != want {
			t.Errorf("Range %q: got %d, want %d", header, got, want)
		}
	}
	if got := rangeStart(&http.Request{}); got != 0 {
		t.Errorf("no header: %d", got)
	}
}
