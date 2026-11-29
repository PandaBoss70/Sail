package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestConfirmedSchedulerBoundedSpanRetry(t *testing.T) {
	payload := bytes.Repeat([]byte("retry"), 50000)
	for _, status := range []int{403, 429, 500, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var hits atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) == 1 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(status)
					return
				}
				w.Header().Set("ETag", `"v1"`)
				http.ServeContent(w, r, "a", time.Time{}, bytes.NewReader(payload))
			}))
			defer s.Close()
			layout, _ := initialDynamicLayout(int64(len(payload)), `"v1"`, 1)
			checkpoint := DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}
			start := time.Now()
			result, e := runConfirmedDynamic(context.Background(), confirmedDynamicConfig{Checkpoint: checkpoint, Workers: 1, MinimumSplit: 65536, SpanRetries: 1, RetryDelay: 30 * time.Millisecond, Directory: t.TempDir(), Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
				return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
			}, Commit: func(DynamicSealedLayout) error { return nil }})
			if status == 403 {
				var typed dynamicHTTPStatusError
				if !errors.As(e, &typed) || hits.Load() != 1 {
					t.Fatal(e, hits.Load())
				}
				return
			}
			if e != nil || hits.Load() != 2 || time.Since(start) < 25*time.Millisecond || result.Parts[0].Size != int64(len(payload)) {
				t.Fatal(e, hits.Load(), result.Parts)
			}
		})
	}
}
func TestConfirmedSchedulerRetryAfterOutOfBoundsDoesNotRetry(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "999999")
		w.WriteHeader(429)
	}))
	defer s.Close()
	layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
	_, e := runConfirmedDynamic(context.Background(), confirmedDynamicConfig{Checkpoint: DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}, Workers: 1, MinimumSplit: 100, SpanRetries: 3, RetryDelay: time.Millisecond, Directory: t.TempDir(), Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
	}, Commit: func(DynamicSealedLayout) error { return nil }})
	if e == nil || hits.Load() != 1 {
		t.Fatal(e, hits.Load())
	}
}

func TestConfirmedSchedulerRetryWaitCancellationAndBudget(t *testing.T) {
	for _, budget := range []int{1, 5} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			var hits atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(503) }))
			defer s.Close()
			layout, _ := initialDynamicLayout(10000, `"v1"`, 1)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, e := runConfirmedDynamic(ctx, confirmedDynamicConfig{Checkpoint: DynamicSealedLayout{Layout: layout, Parts: []DynamicPartSeal{{ID: layout.Spans[0].ID, SHA256: emptyDynamicDigest()}}}, Workers: 1, MinimumSplit: 100, MaximumRequests: budget, SpanRetries: 3, RetryDelay: 30 * time.Millisecond, Directory: t.TempDir(), Client: s.Client(), Request: func(ctx context.Context) (*http.Request, error) {
				return http.NewRequestWithContext(ctx, "GET", s.URL, nil)
			}, Commit: func(DynamicSealedLayout) error { return nil }})
			if e == nil || time.Since(start) > time.Second || hits.Load() > int32(budget) {
				t.Fatal(e, hits.Load(), time.Since(start))
			}
		})
	}
}
