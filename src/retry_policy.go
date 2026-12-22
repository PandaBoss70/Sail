package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type DownloadRetryPolicy struct {
	MaxRetries   int
	DelaySeconds int
}
type transientHTTPError struct {
	Code       int
	RetryAfter string
}

func (e transientHTTPError) Error() string {
	return fmt.Sprintf("Temporary server failure (HTTP %d)", e.Code)
}
func retryableTransferError(err error) bool {
	var dynamic dynamicHTTPStatusError
	if errors.As(err, &dynamic) {
		return dynamic.Status == 502 || dynamic.Status == 503 || dynamic.Status == 504
	}
	var h transientHTTPError
	if errors.As(err, &h) {
		return true
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || isConnectionReset(err) {
		return true
	}
	var n net.Error
	if errors.As(err, &n) && n.Timeout() {
		return true
	}
	return offlineTransferError(err)
}

// offlineTransferError reports a failure that says the network itself was not there: a temporary
// name-resolution failure, a refused connection, or no route to the host. Those are exactly what a
// scheduled download meets when it fires while the computer is offline, so they retry within the
// same bounded policy. A name that does not exist, a certificate failure, an auth refusal and a
// cancellation are not this and never retry through here.
func offlineTransferError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		// IsNotFound means the name really does not exist; retrying cannot fix that.
		return dns.IsTemporary || dns.IsTimeout
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch uintptr(errno) {
		// Refused, network/host unreachable and network down: POSIX values, then the
		// Windows (Winsock) values for the same conditions.
		case 111, 101, 113, 100, 10061, 10051, 10065, 10050:
			return true
		}
	}
	s := strings.ToLower(err.Error())
	for _, phrase := range []string{
		"connection refused", "actively refused",
		"network is unreachable", "host is unreachable", "no route to host", "network is down",
		"temporary failure in name resolution", "server misbehaving",
	} {
		if strings.Contains(s, phrase) {
			return true
		}
	}
	return false
}

// Caller holds mu. A direct file retries a few times by default (defaultRetryAttempts); a download can switch
// that off with zero retries. Credentials, denied requests, local
// filesystem failures, changed resources and cancellations are not retried.
func (a *App) setJobRetry(id string, p *DownloadRetryPolicy) error {
	if p != nil && (p.MaxRetries < 0 || p.MaxRetries > 20 || p.DelaySeconds < 5 || p.DelaySeconds > 86400) {
		return errors.New("Invalid retry policy")
	}
	for _, j := range a.state.Jobs {
		if j.ID == id {
			if j.Running || j.IsVideo || j.Status == "complete" || j.Status == "canceled" {
				return errors.New("Pause a direct-file download before changing automatic retry")
			}
			rollback := a.stateRollback()
			j.RetryPolicy = nil
			j.RetryOff = p != nil && p.MaxRetries == 0
			if p != nil && p.MaxRetries > 0 {
				v := *p
				j.RetryPolicy = &v
			}
			j.RetryCount = 0
			j.RetryAt = 0
			if e := a.save(); e != nil {
				rollback()
				return e
			}
			return nil
		}
	}
	return errors.New("Download not found")
}

// effectiveRetryPolicy is the policy a download runs under: its own, the default, or none when switched off.
func effectiveRetryPolicy(j *Job) *DownloadRetryPolicy {
	if j.RetryPolicy != nil {
		return j.RetryPolicy
	}
	// A dynamic download keeps its own explicit-only retry rule; the default is for ordinary direct files.
	if j.RetryOff || j.Dynamic != nil {
		return nil
	}
	return &DownloadRetryPolicy{MaxRetries: defaultRetryAttempts, DelaySeconds: defaultRetryDelay}
}

func armDownloadRetry(j *Job, err error, now time.Time) {
	j.RetryAt = 0
	policy := effectiveRetryPolicy(j)
	if policy == nil {
		return
	}
	if j.IsVideo || j.RetryCount >= policy.MaxRetries || !retryableTransferError(err) {
		return
	}
	delay := policy.DelaySeconds
	if delay < 5 || delay > 86400 || policy.MaxRetries < 1 || policy.MaxRetries > 20 {
		return
	}
	if delay > 3600 {
		delay = 3600
	}
	for n := 0; n < j.RetryCount && delay < 3600; n++ {
		delay *= 2
		if delay > 3600 {
			delay = 3600
		}
	}
	// A server backoff is a minimum, never permission to retry another class
	// of error. Unusable/too distant values refuse automatic retry instead of
	// guessing an earlier time. Bounds match the explicit policy maximum.
	var status dynamicHTTPStatusError
	var transient transientHTTPError
	retryAfter := ""
	if errors.As(err, &status) {
		retryAfter = status.RetryAfter
	} else if errors.As(err, &transient) {
		retryAfter = transient.RetryAfter
	}
	if retryAfter != "" {
		raw := strings.TrimSpace(retryAfter)
		seconds, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			at, dateError := http.ParseTime(raw)
			if dateError != nil {
				return
			}
			delta := at.Sub(now)
			seconds = int64(delta / time.Second)
			if delta > 0 && delta%time.Second != 0 {
				seconds++
			}
			if seconds < 0 {
				seconds = 0
			}
		}
		if seconds < 0 || seconds > 86400 {
			return
		}
		if seconds > int64(delay) {
			delay = int(seconds)
		}
	}
	j.RetryCount++
	j.RetryAt = now.Add(time.Duration(delay) * time.Second).Unix()
}
