package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryPolicyClassificationBudgetAndRollback(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "r", Status: "paused"}
	a.state.Jobs = []*Job{j}
	p := &DownloadRetryPolicy{MaxRetries: 2, DelaySeconds: 5}
	if e := a.setJobRetry(j.ID, p); e != nil {
		t.Fatal(e)
	}
	p.MaxRetries = 20
	if j.RetryPolicy.MaxRetries != 2 {
		t.Fatal("aliased policy")
	}
	for _, e := range []error{errors.New("HTTP 403"), context.Canceled, os.ErrPermission, errors.New("changed resource")} {
		armDownloadRetry(j, e, time.Now())
		if j.RetryAt != 0 {
			t.Fatal("unsafe retry", e)
		}
	}
	now := time.Now()
	armDownloadRetry(j, io.ErrUnexpectedEOF, now)
	if j.RetryCount != 1 || j.RetryAt != now.Unix()+5 {
		t.Fatal(j)
	}
	armDownloadRetry(j, transientHTTPError{Code: 503}, now)
	if j.RetryCount != 2 || j.RetryAt != now.Unix()+10 {
		t.Fatal(j)
	}
	armDownloadRetry(j, io.ErrUnexpectedEOF, now)
	if j.RetryAt != 0 || j.RetryCount != 2 {
		t.Fatal("budget not enforced")
	}
	a.dir = filepath.Join(a.dir, "blocked")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if a.setJobRetry(j.ID, nil) == nil || j.RetryPolicy == nil || j.RetryCount != 2 {
		t.Fatal("rollback lost policy/budget")
	}
}
func TestRetryActualHTTPAndQueueHold(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" || r.Header.Get("Range") == "bytes=0-0" {
			w.WriteHeader(405)
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte("recovered"))
	}))
	defer srv.Close()
	a := testApp(t)
	j := &Job{ID: "r", QueueID: "main", Name: "retry.bin", URL: srv.URL, Folder: t.TempDir(), Status: "downloading", Running: true, RetryPolicy: &DownloadRetryPolicy{MaxRetries: 2, DelaySeconds: 5}}
	a.state.Jobs = []*Job{j}
	a.download(context.Background(), j)
	if j.Status != "error" || j.RetryAt == 0 || j.RetryCount != 1 {
		t.Fatal(j)
	}
	a.mu.Lock()
	j.RetryAt = time.Now().Unix() - 1
	a.queueByID("main").Running = false
	a.state.QueuePaused = true
	a.startReadyJobs()
	if j.Running {
		t.Fatal("retry bypassed hold")
	}
	a.queueByID("main").Running = true
	a.state.QueuePaused = false
	a.startReadyJobs()
	a.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		done := j.Status == "complete"
		a.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.Status != "complete" || calls.Load() != 2 || j.RetryAt != 0 {
		t.Fatal(j, calls.Load())
	}
	b, e := os.ReadFile(filepath.Join(j.Folder, j.Name))
	if e != nil || string(b) != "recovered" {
		t.Fatal(e, string(b))
	}
}
func TestBulkRetryPauseRollbackAndReset(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "r", Status: "error", RetryAt: 123, RetryCount: 2, BatchReleaseScheduled: true}
	a.state.Jobs = []*Job{j}
	good := a.dir
	a.dir = filepath.Join(good, "bad")
	os.WriteFile(a.dir, []byte("x"), 0600)
	if a.bulkJobs([]string{j.ID}, "pause") == nil || j.RetryAt != 123 || j.RetryCount != 2 || !j.BatchReleaseScheduled || j.Status != "error" {
		t.Fatal("failed pause lost retry state")
	}
	a.dir = good
	if e := a.bulkJobs(nil, "pause-all"); e != nil {
		t.Fatal(e)
	}
	if j.RetryAt != 0 || j.RetryCount != 0 || j.BatchReleaseScheduled || j.Status != "paused" {
		t.Fatal("pause-all left retry")
	}
}

func TestDynamicOuterRetryRespectsRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 24, 14, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		value string
		delay int64
		armed bool
	}{{"120", 120, true}, {now.Add(2 * time.Minute).Format(http.TimeFormat), 120, true}, {"0", 5, true}, {"999999", 0, false}, {"bad", 0, false}, {"-1", 0, false}} {
		j := &Job{RetryPolicy: &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}}
		armDownloadRetry(j, dynamicHTTPStatusError{Status: 503, RetryAfter: tc.value}, now)
		if (j.RetryAt > 0) != tc.armed {
			t.Fatal(tc, j.RetryAt)
		}
		if tc.armed && j.RetryAt-now.Unix() != tc.delay {
			t.Fatal(tc, j.RetryAt-now.Unix())
		}
	}
}

func TestDynamicDurabilityFailureDoesNotRetryWrappedStatus(t *testing.T) {
	j := &Job{RetryPolicy: &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}}
	err := fmt.Errorf("transfer result: %v; could not sync retained data: %w", dynamicHTTPStatusError{Status: 503}, errors.New("disk failure"))
	armDownloadRetry(j, err, time.Now())
	if j.RetryAt != 0 {
		t.Fatal("retry after durability failure")
	}
}

func TestDynamicRetryHTTPDateNeverRoundsEarlier(t *testing.T) {
	now := time.Date(2026, 11, 24, 14, 0, 0, 100000000, time.UTC)
	at := now.Truncate(time.Second).Add(120 * time.Second)
	j := &Job{RetryPolicy: &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}}
	armDownloadRetry(j, dynamicHTTPStatusError{Status: 503, RetryAfter: at.Format(http.TimeFormat)}, now)
	if j.RetryAt < at.Unix() {
		t.Fatal("date backoff rounded early", j.RetryAt, at.Unix())
	}
}

func TestRetryAfterHonouredOnOrdinaryPath(t *testing.T) {
	j := &Job{ID: "r", RetryPolicy: &DownloadRetryPolicy{MaxRetries: 3, DelaySeconds: 5}}
	now := time.Now()
	armDownloadRetry(j, transientHTTPError{Code: 429, RetryAfter: "120"}, now)
	if j.RetryAt != now.Unix()+120 {
		t.Fatal("Retry-After seconds ignored", j.RetryAt-now.Unix())
	}
	j2 := &Job{ID: "s", RetryPolicy: &DownloadRetryPolicy{MaxRetries: 3, DelaySeconds: 5}}
	armDownloadRetry(j2, transientHTTPError{Code: 503, RetryAfter: "nonsense"}, now)
	if j2.RetryAt != 0 {
		t.Fatal("unusable Retry-After must refuse an automatic retry")
	}
}
