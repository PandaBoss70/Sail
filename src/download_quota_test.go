package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func quotaRecord() downloadQuotaRecord {
	return downloadQuotaRecord{Version: 1, PolicyID: "test", Bytes: 100, PeriodSeconds: 60, WindowStart: 1000}
}
func TestDownloadQuotaConcurrentReservationsAndExactlyOnceRefund(t *testing.T) {
	r := quotaRecord()
	var disk downloadQuotaRecord
	q, e := newDownloadQuotaCore(r, func(n downloadQuotaRecord) error { disk = n; return nil })
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	sum := int64(0)
	tickets := []downloadQuotaTicket{}
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticket, wait, e := q.reserve(time.Unix(1001, 0), 9)
			if e != nil {
				t.Error(e)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if ticket.ID != "" {
				sum += ticket.Bytes
				tickets = append(tickets, ticket)
			} else if wait.Unix() != 1060 {
				t.Error(wait)
			}
		}()
	}
	wg.Wait()
	if sum != 100 || disk.Charged != 100 {
		t.Fatal(sum, disk)
	}
	ticket := tickets[0]
	if e = q.finish(ticket, 0); e != nil {
		t.Fatal(e)
	}
	if e = q.finish(ticket, 0); e == nil {
		t.Fatal("double refund")
	}
	if q.snapshot().Charged != 100-ticket.Bytes {
		t.Fatal(q.snapshot())
	}
}
func TestDownloadQuotaWindowBackwardClockAndOldTicket(t *testing.T) {
	q, _ := newDownloadQuotaCore(quotaRecord(), func(downloadQuotaRecord) error { return nil })
	old, _, _ := q.reserve(time.Unix(1001, 0), 100)
	_, wait, e := q.reserve(time.Unix(900, 0), 1)
	if e == nil || !wait.IsZero() {
		t.Fatal("backward clock not surfaced", wait, e)
	}
	fresh, _, e := q.reserve(time.Unix(1181, 0), 25)
	if e != nil || fresh.WindowStart != 1180 || q.snapshot().Charged != 25 {
		t.Fatal(fresh, e)
	}
	if e = q.finish(old, 0); e != nil || q.snapshot().Charged != 25 {
		t.Fatal("old refund changed new window", e)
	}
	if e = q.finish(fresh, 26); e == nil {
		t.Fatal("overreceive accepted")
	}
	if e = q.finish(fresh, 20); e != nil || q.snapshot().Charged != 20 {
		t.Fatal(e, q.snapshot())
	}
}
func TestDownloadQuotaRestartConservativelyChargesAndMissingRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota.json")
	if e := saveDownloadQuotaLedger(path, quotaRecord()); e != nil {
		t.Fatal(e)
	}
	q, release, e := openDownloadQuotaLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	ticket, _, e := q.reserve(time.Unix(1001, 0), 70)
	if e != nil || ticket.Bytes != 70 {
		t.Fatal(e)
	}
	if _, _, e = openDownloadQuotaLedger(path); e == nil {
		t.Fatal("second ledger owner")
	}
	release()
	q, release, e = openDownloadQuotaLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	next, _, e := q.reserve(time.Unix(1002, 0), 70)
	if e != nil || next.Bytes != 30 {
		t.Fatal(next, e)
	}
	if e = q.finish(ticket, 0); e == nil {
		t.Fatal("old process ticket refunded")
	}
	missing := filepath.Join(t.TempDir(), "absent.json")
	if _, _, e = openDownloadQuotaLedger(missing); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if _, e = os.Stat(missing); !os.IsNotExist(e) {
		t.Fatal("missing ledger recreated")
	}
}
func TestDownloadQuotaSaveFailureLatchesEvenIfDiskMayHaveCommitted(t *testing.T) {
	calls := 0
	q, _ := newDownloadQuotaCore(quotaRecord(), func(downloadQuotaRecord) error { calls++; return errors.New("injected write error") })
	ticket, _, e := q.reserve(time.Unix(1001, 0), 10)
	if e == nil || ticket.ID != "" {
		t.Fatal(ticket, e)
	}
	if _, _, e = q.reserve(time.Unix(2000, 0), 10); e == nil || calls != 1 {
		t.Fatal("save failure refreshed budget", calls, e)
	}
}
func TestDownloadQuotaRejectsMalformedAndOverflow(t *testing.T) {
	for _, change := range []func(*downloadQuotaRecord){func(r *downloadQuotaRecord) { r.Version = 2 }, func(r *downloadQuotaRecord) { r.Charged = 101 }, func(r *downloadQuotaRecord) { r.Bytes = 1 << 62 }, func(r *downloadQuotaRecord) { r.WindowStart = 1<<63 - 1 }, func(r *downloadQuotaRecord) { r.PeriodSeconds = 0 }} {
		r := quotaRecord()
		change(&r)
		if _, e := newDownloadQuotaCore(r, func(downloadQuotaRecord) error { return nil }); e == nil {
			t.Fatal(r)
		}
	}
	path := filepath.Join(t.TempDir(), "bad.json")
	for _, body := range []string{"{}", "null", "{} {}", "{\"Version\":1,\"Unknown\":true}"} {
		os.WriteFile(path, []byte(body), 0600)
		if _, _, e := openDownloadQuotaLedger(path); e == nil {
			t.Fatal(body)
		}
	}
}

func TestDownloadQuotaRefundFailureAndFullWindowReset(t *testing.T) {
	calls := 0
	q, _ := newDownloadQuotaCore(quotaRecord(), func(downloadQuotaRecord) error {
		calls++
		if calls == 2 {
			return errors.New("refund save error")
		}
		return nil
	})
	ticket, _, _ := q.reserve(time.Unix(1001, 0), 100)
	if q.finish(ticket, 1) == nil {
		t.Fatal("refund failure hidden")
	}
	if _, _, e := q.reserve(time.Unix(1061, 0), 100); e == nil {
		t.Fatal("failed ledger refreshed")
	}
	q, _ = newDownloadQuotaCore(quotaRecord(), func(downloadQuotaRecord) error { return nil })
	q.reserve(time.Unix(1001, 0), 100)
	ticket, wait, e := q.reserve(time.Unix(1060, 0), 100)
	if e != nil || !wait.IsZero() || ticket.Bytes != 100 || ticket.WindowStart != 1060 {
		t.Fatal(ticket, wait, e)
	}
}

func TestDownloadQuotaReleasedCoreCannotWriteAfterNewOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota.json")
	saveDownloadQuotaLedger(path, quotaRecord())
	old, release, e := openDownloadQuotaLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	release()
	fresh, release, e := openDownloadQuotaLedger(path)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	if _, _, e = old.reserve(time.Unix(1001, 0), 100); e == nil {
		t.Fatal("closed owner wrote to ledger")
	}
	ticket, _, e := fresh.reserve(time.Unix(1001, 0), 100)
	if e != nil || ticket.Bytes != 100 {
		t.Fatal(ticket, e)
	}
}

func TestDownloadQuotaFutureClockReturnReportsAnomaly(t *testing.T) {
	q, _ := newDownloadQuotaCore(quotaRecord(), func(downloadQuotaRecord) error { return nil })
	ticket, _, e := q.reserve(time.Unix(1000+365*86400, 0), 100)
	if e != nil {
		t.Fatal(e)
	}
	q.finish(ticket, 100)
	if ticket, wait, e := q.reserve(time.Unix(1001, 0), 10); e == nil || ticket.ID != "" || !wait.IsZero() {
		t.Fatal("clock anomaly silently waited", ticket, wait, e)
	}
}
