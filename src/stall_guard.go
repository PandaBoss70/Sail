package main

import (
	"io"
	"sync"
	"time"
)

// A connection that stops sending data used to wait forever. The body wrapper below gives each read a limit: when a
// single read gets no data for stallLimit, the connection is closed and the read fails with a timeout error, which
// the retry policy treats as retryable. The limit applies only while a read is waiting on the network, never while
// Sail itself is pausing for a speed limit or writing to disk.
// A variable only so a test can shorten the wait; production never changes it.
var stallLimit = 60 * time.Second

type stallError struct{}

func (stallError) Error() string   { return "The server stopped sending data for 60 seconds" }
func (stallError) Timeout() bool   { return true }
func (stallError) Temporary() bool { return true }

type stallBody struct {
	rc      io.ReadCloser
	limit   time.Duration
	mu      sync.Mutex
	stalled bool
}

func newStallBody(rc io.ReadCloser) *stallBody { return &stallBody{rc: rc, limit: stallLimit} }

func (s *stallBody) Read(p []byte) (int, error) {
	t := time.AfterFunc(s.limit, func() {
		s.mu.Lock()
		s.stalled = true
		s.mu.Unlock()
		s.rc.Close()
	})
	n, err := s.rc.Read(p)
	t.Stop()
	if err != nil && err != io.EOF {
		s.mu.Lock()
		stalled := s.stalled
		s.mu.Unlock()
		if stalled {
			return n, stallError{}
		}
	}
	return n, err
}

func (s *stallBody) Close() error { return s.rc.Close() }
