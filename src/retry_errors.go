package main

import (
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// A server that drops one of several ranged connections is not a failed download: the segment is asked again
// from where it stopped. These bound that, so a server that keeps resetting still ends in an error.
const (
	segmentRetries    = 3
	segmentRetryDelay = time.Second
)

// Default automatic retry for a direct file: a few attempts a short time apart. A download can switch it off.
const (
	defaultRetryAttempts = 3
	defaultRetryDelay    = 10
)

// isConnectionReset reports a connection the other side closed or the network aborted: a TCP reset, an abort,
// or a body that ended before the length the server promised.
func isConnectionReset(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var en syscall.Errno
	if errors.As(err, &en) {
		switch uintptr(en) {
		case uintptr(syscall.ECONNRESET), uintptr(syscall.ECONNABORTED), 10054, 10053:
			return true
		}
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection reset") || strings.Contains(s, "forcibly closed") || strings.Contains(s, "connection was aborted")
}

// Short sentences for the download pane, each one an existing catalog key so the pane can translate it. The
// technical text stays in the log.
const (
	errMsgReset       = "The server closed the connection"
	errMsgTimeout     = "No response"
	errMsgNoNetwork   = "No internet connection"
	errMsgNotFound    = "Address not found"
	errMsgRefused     = "Connection refused"
	errMsgServerBusy  = "The server is temporarily unavailable"
	errMsgNetworkFail = "The connection was interrupted"
)

// friendlyDownloadError returns the sentence for a low-level network failure. An error Sail wrote itself is
// already a sentence and comes back unchanged.
func friendlyDownloadError(err error) string {
	if err == nil {
		return ""
	}
	var h transientHTTPError
	var d dynamicHTTPStatusError
	if errors.As(err, &h) || (errors.As(err, &d) && (d.Status == 502 || d.Status == 503 || d.Status == 504 || d.Status == 429)) {
		return errMsgServerBusy
	}
	// A sentence Sail wrote itself is already the message, and a redacted error keeps its own safe text.
	var r *redactedError
	if errors.As(err, &r) {
		return err.Error()
	}
	if errors.Is(err, errDownloadLoginRedirect) {
		return errDownloadLoginRedirect.Error()
	}
	if isConnectionReset(err) {
		return errMsgReset
	}
	inner := err
	var ue *url.Error
	if errors.As(err, &ue) {
		inner = ue.Err
	}
	var n net.Error
	if errors.As(inner, &n) && n.Timeout() {
		return errMsgTimeout
	}
	s := strings.ToLower(err.Error())
	var dns *net.DNSError
	if strings.Contains(s, "network is unreachable") || strings.Contains(s, "no route to host") || strings.Contains(s, "network is down") || strings.Contains(s, "temporary failure in name resolution") || strings.Contains(s, "server misbehaving") {
		return errMsgNoNetwork
	}
	if errors.As(err, &dns) || strings.Contains(s, "no such host") || strings.Contains(s, "name or service not known") || strings.Contains(s, "nodename nor servname") {
		return errMsgNotFound
	}
	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(s, "connection refused") || strings.Contains(s, "actively refused") {
		return errMsgRefused
	}
	var oe *net.OpError
	if errors.As(err, &oe) {
		return errMsgNetworkFail
	}
	return err.Error()
}

// runSegment runs one range request, and runs it again from the bytes already written when the server resets
// the connection. attempt is told how many bytes earlier attempts delivered by the caller's own counter.
func runSegment(ctxDone <-chan struct{}, host string, count int, attempt func() error) error {
	var err error
	for try := 0; ; try++ {
		err = attempt()
		if err == nil || !isConnectionReset(err) {
			return err
		}
		if try >= segmentRetries {
			// The server keeps resetting this part: the next attempt at this host uses fewer connections.
			if count > 1 {
				learnHostLimit(host, count/2, time.Now())
			}
			return err
		}
		select {
		case <-ctxDone:
			return err
		default:
		}
		sailLogC("DOWNLOAD", "download: connection reset by %s (%v); trying this part again (%d of %d)", host, err, try+1, segmentRetries)
		select {
		case <-ctxDone:
			return err
		case <-time.After(segmentRetryDelay * time.Duration(try+1)):
		}
	}
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
