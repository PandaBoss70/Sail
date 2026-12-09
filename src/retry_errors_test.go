package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestConnectionResetIsRecognised(t *testing.T) {
	wsa := &url.Error{Op: "Get", URL: "https://x", Err: &net.OpError{Op: "read", Err: os.NewSyscallError("wsarecv", syscall.Errno(10054))}}
	for _, e := range []error{wsa, syscall.ECONNRESET, syscall.Errno(10053), io.EOF, fmt.Errorf("x: %w", io.ErrUnexpectedEOF),
		errors.New("read tcp 1.2.3.4:1->5.6.7.8:443: wsarecv: An existing connection was forcibly closed by the remote host.")} {
		if !isConnectionReset(e) || !retryableTransferError(e) {
			t.Errorf("%v not treated as a retryable reset", e)
		}
	}
	for _, e := range []error{nil, errors.New("permission denied"), os.ErrNotExist} {
		if isConnectionReset(e) {
			t.Errorf("%v wrongly a reset", e)
		}
	}
}

func TestRunSegmentRetriesResetThenSucceeds(t *testing.T) {
	calls := 0
	err := runSegment(make(chan struct{}), "retry-ok.example", 16, func() error {
		calls++
		if calls < 3 {
			return syscall.Errno(10054)
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	if got := learnedHostLimit("retry-ok.example", time.Now()); got != 0 {
		t.Fatalf("a recovered reset still lowered the host limit to %d", got)
	}
}

func TestRepeatedResetLowersTheHostLimit(t *testing.T) {
	err := runSegment(make(chan struct{}), "retry-bad.example", 16, func() error { return syscall.Errno(10054) })
	if err == nil {
		t.Fatal("expected the reset to surface")
	}
	if got := learnedHostLimit("retry-bad.example", time.Now()); got != 8 {
		t.Fatalf("host limit after repeated resets: %d, want 8", got)
	}
}

func TestRunSegmentGivesUpAndSkipsOtherErrors(t *testing.T) {
	calls := 0
	err := runSegment(make(chan struct{}), "h.example", 1, func() error { calls++; return io.EOF })
	if err == nil || calls != segmentRetries+1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	calls = 0
	want := errors.New("disk full")
	if err := runSegment(make(chan struct{}), "h.example", 1, func() error { calls++; return want }); err != want || calls != 1 {
		t.Fatalf("non-reset retried: %v %d", err, calls)
	}
	done := make(chan struct{})
	close(done)
	calls = 0
	runSegment(done, "h.example", 1, func() error { calls++; return io.EOF })
	if calls != 1 {
		t.Fatalf("retried after cancel: %d", calls)
	}
}

func TestDefaultRetryPolicyAndOptOut(t *testing.T) {
	reset := syscall.Errno(10054)
	now := time.Now()
	j := &Job{}
	armDownloadRetry(j, reset, now)
	if j.RetryAt == 0 || j.RetryCount != 1 {
		t.Fatalf("default policy did not retry: %+v", j)
	}
	j = &Job{RetryOff: true}
	armDownloadRetry(j, reset, now)
	if j.RetryAt != 0 {
		t.Fatal("opted-out job retried")
	}
	j = &Job{RetryPolicy: &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}, RetryCount: 1}
	armDownloadRetry(j, reset, now)
	if j.RetryAt != 0 {
		t.Fatal("own policy limit ignored")
	}
	j = &Job{}
	armDownloadRetry(j, errors.New("permission denied"), now)
	if j.RetryAt != 0 {
		t.Fatal("non-network error retried")
	}
	j = &Job{}
	for i := 0; i < defaultRetryAttempts+2; i++ {
		armDownloadRetry(j, reset, now)
	}
	if j.RetryCount != defaultRetryAttempts {
		t.Fatalf("count %d", j.RetryCount)
	}
}

func TestFriendlyDownloadError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{errors.New("read tcp 192.168.8.50:58766->142.251.142.65:443: wsarecv: An existing connection was forcibly closed by the remote host."), errMsgReset},
		{&url.Error{Op: "Get", URL: "u", Err: stallError{}}, errMsgTimeout},
		{&net.DNSError{Err: "no such host", Name: "x"}, errMsgNotFound},
		{errors.New("dial tcp: lookup x: temporary failure in name resolution"), errMsgNoNetwork},
		{errors.New("dial tcp 1.2.3.4:443: connectex: No connection could be made because the target machine actively refused it."), errMsgRefused},
		{transientHTTPError{Code: 503}, errMsgServerBusy},
		{&url.Error{Op: "Get", URL: "u", Err: &net.OpError{Op: "dial", Err: errors.New("weird")}}, errMsgNetworkFail},
		{&url.Error{Op: "Get", URL: "https://x/get.bin?t=secret", Err: errDownloadLoginRedirect}, errDownloadLoginRedirect.Error()},
		{errors.New("Not enough space on the disk"), "Not enough space on the disk"},
	}
	for _, c := range cases {
		if got := friendlyDownloadError(c.err); got != c.want {
			t.Errorf("%v -> %q, want %q", c.err, got, c.want)
		}
	}
}
