package main

// Isolated accounting core. Not wired to App, HTTP transports or settings yet.
// Reservations are charged durably before callers may read bytes. A restart
// loses refundable tickets, conservatively retaining their charges.
import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type downloadQuotaRecord struct {
	Version       int
	PolicyID      string
	Bytes         int64
	PeriodSeconds int64
	WindowStart   int64
	Charged       int64
}
type downloadQuotaTicket struct {
	ID                 string
	WindowStart, Bytes int64
}
type downloadQuotaCore struct {
	mu      sync.Mutex
	record  downloadQuotaRecord
	pending map[string]downloadQuotaTicket
	save    func(downloadQuotaRecord) error
	failure error
	changed chan struct{}
}

func validateDownloadQuotaRecord(r downloadQuotaRecord) error {
	if r.Version != 1 || r.PolicyID == "" || len(r.PolicyID) > 128 || r.Bytes < 1 || r.Bytes > 1<<50 || r.PeriodSeconds < 1 || r.PeriodSeconds > 604800 || r.WindowStart < 0 || r.WindowStart > 1<<62 || r.Charged < 0 || r.Charged > r.Bytes {
		return errors.New("Invalid download quota ledger")
	}
	return nil
}
func newDownloadQuotaCore(r downloadQuotaRecord, save func(downloadQuotaRecord) error) (*downloadQuotaCore, error) {
	if e := validateDownloadQuotaRecord(r); e != nil {
		return nil, e
	}
	if save == nil {
		return nil, errors.New("Download quota persistence is required")
	}
	return &downloadQuotaCore{record: r, pending: map[string]downloadQuotaTicket{}, save: save, changed: make(chan struct{})}, nil
}

// Caller has q.mu. Even a failed save may have reached disk before reporting
// an error. Latch failure and require an explicit reload, never reuse allowance.
func (q *downloadQuotaCore) persist(next downloadQuotaRecord) error {
	if e := q.save(next); e != nil {
		q.failure = fmt.Errorf("Download quota accounting stopped: %w", e)
		close(q.changed)
		q.changed = make(chan struct{})
		return q.failure
	}
	q.record = next
	return nil
}

// Returns a durable permit or the boundary at which to try again. It never
// sleeps under the mutex. The caller owns context-aware waiting/cancellation.
func (q *downloadQuotaCore) reserve(now time.Time, want int64) (downloadQuotaTicket, time.Time, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failure != nil {
		return downloadQuotaTicket{}, time.Time{}, q.failure
	}
	if want < 1 {
		return downloadQuotaTicket{}, time.Time{}, errors.New("Invalid download quota reservation")
	}
	if len(q.pending) >= 4096 {
		return downloadQuotaTicket{}, time.Time{}, errors.New("Too many pending download quota reservations")
	}
	stamp := now.Unix()
	if stamp < 0 || stamp > 1<<62 {
		return downloadQuotaTicket{}, time.Time{}, errors.New("Invalid download quota clock")
	}
	next := q.record
	if stamp < next.WindowStart {
		return downloadQuotaTicket{}, time.Time{}, errors.New("Download quota clock moved backwards; check the system clock and review quota recovery")
	}
	end := next.WindowStart + next.PeriodSeconds
	if stamp >= end {
		steps := (stamp - next.WindowStart) / next.PeriodSeconds
		next.WindowStart += steps * next.PeriodSeconds
		next.Charged = 0
	}
	available := next.Bytes - next.Charged
	if available == 0 {
		return downloadQuotaTicket{}, time.Unix(next.WindowStart+next.PeriodSeconds, 0), nil
	}
	if want > available {
		want = available
	}
	next.Charged += want
	if e := q.persist(next); e != nil {
		return downloadQuotaTicket{}, time.Time{}, e
	}
	ticket := downloadQuotaTicket{ID: randomID(16), WindowStart: next.WindowStart, Bytes: want}
	q.pending[ticket.ID] = ticket
	return ticket, time.Time{}, nil
}

// Exactly once completion. An old-window ticket never refunds a newer window.
func (q *downloadQuotaCore) finish(ticket downloadQuotaTicket, received int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failure != nil {
		return q.failure
	}
	saved, ok := q.pending[ticket.ID]
	if !ok || saved != ticket || received < 0 || received > ticket.Bytes {
		return errors.New("Invalid download quota completion")
	}
	if ticket.WindowStart == q.record.WindowStart && received < ticket.Bytes {
		next := q.record
		refund := ticket.Bytes - received
		if refund > next.Charged {
			return errors.New("Invalid download quota refund")
		}
		next.Charged -= refund
		if e := q.persist(next); e != nil {
			return e
		}
	}
	delete(q.pending, ticket.ID)
	close(q.changed)
	q.changed = make(chan struct{})
	return nil
}
func (q *downloadQuotaCore) snapshot() downloadQuotaRecord {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.record
}

// A dedicated permanent guard excludes another process. The owner must keep
// release for the entire ledger lifetime; missing records are never created by
// open, since deletion must not silently refill an enabled policy.
func openDownloadQuotaLedger(path string) (core *downloadQuotaCore, release func() error, result error) {
	if e := validateDynamicPlainPath(path); e != nil {
		return nil, nil, e
	}
	guardPath := path + ".guard"
	if e := validateDynamicPlainPath(guardPath); e != nil {
		return nil, nil, e
	}
	guard, e := os.OpenFile(guardPath, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, nil, e
	}
	info, e := guard.Stat()
	if e != nil || !info.Mode().IsRegular() {
		guard.Close()
		return nil, nil, errors.New("Invalid download quota guard")
	}
	unlock, e := lockDynamicGuard(guard)
	if e != nil {
		guard.Close()
		return nil, nil, e
	}
	var once sync.Once
	var closeError error
	closeGuard := func() error {
		once.Do(func() {
			closeError = unlock()
			if e := guard.Close(); closeError == nil {
				closeError = e
			}
		})
		return closeError
	}
	defer func() {
		if release == nil {
			closeGuard()
		}
	}()
	file, e := os.Open(path)
	if e != nil {
		return nil, nil, e
	}
	defer file.Close()
	info, e = file.Stat()
	if e != nil {
		return nil, nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > 16384 {
		return nil, nil, errors.New("Invalid download quota ledger")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 16385))
	decoder.DisallowUnknownFields()
	var r downloadQuotaRecord
	if e = decoder.Decode(&r); e != nil {
		return nil, nil, e
	}
	var trailing interface{}
	if e = decoder.Decode(&trailing); e != io.EOF {
		return nil, nil, errors.New("Invalid download quota ledger")
	}
	core, e = newDownloadQuotaCore(r, func(next downloadQuotaRecord) error { return saveDownloadQuotaLedger(path, next) })
	if e != nil {
		return nil, nil, e
	}
	return core, func() error {
		core.mu.Lock()
		defer core.mu.Unlock()
		if core.failure == nil {
			core.failure = errors.New("Download quota ledger is closed")
			close(core.changed)
			core.changed = make(chan struct{})
		}
		return closeGuard()
	}, nil
}
func saveDownloadQuotaLedger(path string, r downloadQuotaRecord) error {
	if e := validateDownloadQuotaRecord(r); e != nil {
		return e
	}
	if e := validateDynamicPlainPath(path); e != nil {
		return e
	}
	data, e := json.Marshal(r)
	if e != nil {
		return e
	}
	file, e := os.CreateTemp(filepath.Dir(path), ".sail-quota-")
	if e != nil {
		return e
	}
	name := file.Name()
	defer os.Remove(name)
	if e = file.Chmod(0600); e == nil {
		_, e = file.Write(data)
	}
	if e == nil {
		e = file.Sync()
	}
	ce := file.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = replaceLicenseFile(name, path); e != nil {
		return e
	}
	return syncDynamicDirectory(filepath.Dir(path))
}

func (q *downloadQuotaCore) changeSignal() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.changed
}

func (q *downloadQuotaCore) currentError() error { q.mu.Lock(); defer q.mu.Unlock(); return q.failure }
