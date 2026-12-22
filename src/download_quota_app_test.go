package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloadQuotaAppDirectFixedDynamicExactAndAccounted(t *testing.T) {
	for _, mode := range []string{"direct", "fixed", "dynamic"} {
		t.Run(mode, func(t *testing.T) {
			payload := bytes.Repeat([]byte("quota-app"), 150000)
			var ranges atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") != "" {
					ranges.Add(1)
				}
				w.Header().Set("ETag", `"quota"`)
				http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
			}))
			defer server.Close()
			a := testApp(t)
			a.state.MaxConnections = 4
			if mode == "direct" {
				a.state.MaxConnections = 1
			}
			record := quotaRecord()
			record.Bytes = int64(len(payload) * 2)
			record.WindowStart = time.Now().Unix()
			ledger := filepath.Join(t.TempDir(), "quota.json")
			if e := saveDownloadQuotaLedger(ledger, record); e != nil {
				t.Fatal(e)
			}
			q, release, e := openDownloadQuotaLedger(ledger)
			if e != nil {
				t.Fatal(e)
			}
			defer release()
			a.downloadQuota = q
			j := &Job{ID: randomID(8), URL: server.URL, Name: "quota.bin", Folder: t.TempDir(), Status: "paused"}
			a.state.Jobs = []*Job{j}
			if mode == "dynamic" {
				if e = a.prepareDynamicJob(j); e != nil {
					t.Fatal(e)
				}
			}
			j.Status = "downloading"
			j.Running = true
			a.download(context.Background(), j)
			final, _ := a.paths(j)
			body, e := os.ReadFile(final)
			if e != nil || !bytes.Equal(body, payload) || j.Status != "complete" {
				t.Fatal(mode, j.Status, j.Error, e)
			}
			if q.snapshot().Charged != int64(len(payload)) {
				t.Fatal("wrong accounting", q.snapshot(), len(payload))
			}
			if mode != "direct" && ranges.Load() < 2 {
				t.Fatal("range fixture inactive", ranges.Load())
			}
		})
	}
}
func TestDownloadQuotaAppExhaustionCancelAndWindowResume(t *testing.T) {
	for _, mode := range []string{"direct", "fixed", "dynamic"} {
		t.Run(mode, func(t *testing.T) {
			payload := bytes.Repeat([]byte("x"), 1200000)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"quota-wait"`)
				http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
			}))
			defer server.Close()
			a := testApp(t)
			a.state.MaxConnections = 4
			if mode == "direct" {
				a.state.MaxConnections = 1
			}
			record := quotaRecord()
			record.Bytes = 600000
			record.PeriodSeconds = 1
			record.WindowStart = time.Now().Unix()
			q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
			a.downloadQuota = q
			j := &Job{ID: randomID(8), URL: server.URL, Name: "quota.bin", Folder: t.TempDir(), Status: "paused"}
			a.state.Jobs = []*Job{j}
			if mode == "dynamic" {
				if e := a.prepareDynamicJob(j); e != nil {
					t.Fatal(e)
				}
			}
			j.Status = "downloading"
			j.Running = true
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { a.download(ctx, j); close(done) }()
			deadline := time.Now().Add(3 * time.Second)
			for q.snapshot().Charged < record.Bytes {
				if time.Now().After(deadline) {
					cancel()
					<-done
					t.Fatal("no exhaustion")
				}
				time.Sleep(time.Millisecond)
			}
			a.mu.Lock()
			j.Status = "paused"
			a.mu.Unlock()
			cancel()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("cancel while waiting stuck")
			}
			if j.Status != "paused" || j.Running || j.QuotaWaiting != 0 {
				t.Fatal(j.Status, j.Error)
			}
			a.mu.Lock()
			j.Status = "downloading"
			j.Running = true
			a.mu.Unlock()
			a.download(context.Background(), j)
			final, _ := a.paths(j)
			body, e := os.ReadFile(final)
			if e != nil || !bytes.Equal(body, payload) || j.Status != "complete" {
				t.Fatal(mode, j.Status, j.Error, e)
			}
		})
	}
}

func TestDownloadQuotaAppWaitingCountDoesNotHideOtherReaders(t *testing.T) {
	a := testApp(t)
	record := quotaRecord()
	record.WindowStart = time.Now().Unix()
	record.Charged = record.Bytes
	q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
	a.downloadQuota = q
	j := &Job{ID: "waiters"}
	client := a.downloadClientForProxy(DownloadProxy{Mode: "direct"}, j)
	wrapper := client.Transport.(downloadQuotaTransport)
	wrapper.Waiting(true)
	wrapper.Waiting(true)
	wrapper.Waiting(false)
	if j.QuotaWaiting != 1 {
		t.Fatal(j.QuotaWaiting)
	}
	wrapper.Waiting(false)
	wrapper.Waiting(false)
	if j.QuotaWaiting != 0 {
		t.Fatal(j.QuotaWaiting)
	}
}

func TestDownloadQuotaAppClosedResponseRetainsSafeExplicitResume(t *testing.T) {
	for _, mode := range []string{"direct", "fixed", "dynamic"} {
		t.Run(mode, func(t *testing.T) {
			payload := bytes.Repeat([]byte("idle-close"), 130000)
			var truncate atomic.Bool
			truncate.Store(true)
			var resumed atomic.Int32
			var directOffset atomic.Int64
			var fixedOffsets sync.Map
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"quota-idle"`)
				if !truncate.Load() && r.Method == "GET" {
					var begin, end int64
					raw := r.Header.Get("Range")
					fmt.Sscanf(raw, "bytes=%d-%d", &begin, &end)
					if mode == "direct" {
						if begin != directOffset.Load() || begin <= 0 || r.Header.Get("If-Range") != `"quota-idle"` {
							t.Error("direct resume offset/identity", raw, r.Header)
						}
					} else {
						if r.Header.Get("If-Range") != `"quota-idle"` && r.Header.Get("If-Match") != `"quota-idle"` {
							t.Error("range identity missing", r.Header)
						}
						if mode == "fixed" {
							if expected, ok := fixedOffsets.Load(end); ok && begin == expected.(int64) {
								resumed.Add(1)
							}
						}
					}
					if mode != "fixed" && begin > 0 {
						resumed.Add(1)
					}
				}
				if r.Method == "HEAD" || !truncate.Load() {
					http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
					return
				}
				start, end := int64(0), int64(len(payload)-1)
				status := 200
				if raw := r.Header.Get("Range"); raw != "" {
					status = 206
					if _, e := fmt.Sscanf(raw, "bytes=%d-%d", &start, &end); e != nil {
						fmt.Sscanf(raw, "bytes=%d-", &start)
						end = int64(len(payload) - 1)
					}
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
				}
				connection, buffer, e := w.(http.Hijacker).Hijack()
				if e != nil {
					t.Error(e)
					return
				}
				defer connection.Close()
				fmt.Fprintf(buffer, "HTTP/1.1 %d status\r\nContent-Length: %d\r\nETag: \"quota-idle\"\r\nAccept-Ranges: bytes\r\n", status, end-start+1)
				if status == 206 {
					fmt.Fprintf(buffer, "Content-Range: bytes %d-%d/%d\r\n", start, end, len(payload))
				}
				fmt.Fprint(buffer, "\r\n")
				limit := start + 131072
				if limit > end+1 {
					limit = end + 1
				}
				buffer.Write(payload[start:limit])
				buffer.Flush()
				time.Sleep(30 * time.Millisecond)
			}))
			defer server.Close()
			a := testApp(t)
			a.state.MaxConnections = 2
			if mode == "direct" {
				a.state.MaxConnections = 1
			}
			record := quotaRecord()
			record.Bytes = 65536
			record.PeriodSeconds = 1
			record.WindowStart = time.Now().Unix()
			q, _ := newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
			a.downloadQuota = q
			j := &Job{ID: randomID(8), URL: server.URL, Name: "quota.bin", Folder: t.TempDir(), Status: "paused"}
			a.state.Jobs = []*Job{j}
			if mode == "dynamic" {
				if e := a.prepareDynamicJob(j); e != nil {
					t.Fatal(e)
				}
			}
			j.Status = "downloading"
			j.Running = true
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			a.download(ctx, j)
			cancel()
			if j.Status != "error" || j.QuotaWaiting != 0 {
				t.Fatal("idle close not explicit error or wait count stale", mode, j.Status, j.Error, j.QuotaWaiting)
			}
			final, _ := a.paths(j)
			if _, e := os.Stat(final); !os.IsNotExist(e) {
				t.Fatal("truncated response published")
			}
			if mode == "direct" {
				_, part := a.paths(j)
				info, e := os.Stat(part)
				if e != nil {
					t.Fatal(e)
				}
				directOffset.Store(info.Size())
			}
			if mode == "fixed" {
				_, part := a.paths(j)
				for i := 0; i < j.SegmentCount; i++ {
					info, e := os.Stat(fmt.Sprintf("%s.segment-%d", part, i))
					if e != nil {
						t.Fatal(e)
					}
					start := int64(i) * j.Total / int64(j.SegmentCount)
					end := int64(i+1)*j.Total/int64(j.SegmentCount) - 1
					fixedOffsets.Store(end, start+info.Size())
				}
			}

			truncate.Store(false)
			record.Bytes = int64(len(payload) * 3)
			record.WindowStart = time.Now().Unix()
			a.downloadQuota, _ = newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
			j.Status = "downloading"
			j.Running = true
			a.download(context.Background(), j)
			body, e := os.ReadFile(final)
			if resumed.Load() == 0 {
				t.Fatal("no observed positive-offset reuse", mode)
			}
			if e != nil || !bytes.Equal(body, payload) || j.Status != "complete" || j.QuotaWaiting != 0 {
				t.Fatal("explicit identity-bound resume failed", mode, j.Status, j.Error, e, j.QuotaWaiting)
			}
		})
	}
}

func TestDownloadQuotaErrorAutomaticRetryPolicyRemainsExplicit(t *testing.T) {
	for _, mode := range []string{"direct", "fixed", "dynamic"} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-%v", mode, enabled), func(t *testing.T) {
				payload := bytes.Repeat([]byte("r"), 1200000)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == "HEAD" {
						w.Header().Set("ETag", `"retry-quota"`)
						http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
						return
					}
					start, end := int64(0), int64(len(payload)-1)
					status := 200
					if raw := r.Header.Get("Range"); raw != "" {
						fmt.Sscanf(raw, "bytes=%d-%d", &start, &end)
						status = 206
					}
					connection, buffer, e := w.(http.Hijacker).Hijack()
					if e != nil {
						t.Error(e)
						return
					}
					defer connection.Close()
					fmt.Fprintf(buffer, "HTTP/1.1 %d status\r\nContent-Length: %d\r\nETag: \"retry-quota\"\r\n", status, end-start+1)
					if status == 206 {
						fmt.Fprintf(buffer, "Content-Range: bytes %d-%d/%d\r\n", start, end, len(payload))
					}
					fmt.Fprint(buffer, "\r\n")
					buffer.Write(payload[start : start+100])
					buffer.Flush()
				}))
				defer server.Close()
				a := testApp(t)
				a.state.MaxConnections = 2
				if mode == "direct" {
					a.state.MaxConnections = 1
				}
				record := quotaRecord()
				record.Bytes = 5000000
				record.WindowStart = time.Now().Unix()
				a.downloadQuota, _ = newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
				j := &Job{ID: randomID(8), URL: server.URL, Name: "quota.bin", Folder: t.TempDir(), Status: "paused"}
				if enabled {
					j.RetryPolicy = &DownloadRetryPolicy{MaxRetries: 1, DelaySeconds: 5}
				}
				a.state.Jobs = []*Job{j}
				if mode == "dynamic" {
					if e := a.prepareDynamicJob(j); e != nil {
						t.Fatal(e)
					}
				}
				j.Status = "downloading"
				j.Running = true
				a.download(context.Background(), j)
				if j.Status != "error" || (j.RetryAt > 0) != (enabled || mode != "dynamic") || j.QuotaWaiting != 0 {
					t.Fatal(mode, enabled, j.Status, j.Error, j.RetryAt, j.QuotaWaiting)
				}
			})
		}
	}
}

func TestDownloadQuotaChangedIdentityExistingEngineSemantics(t *testing.T) {
	for _, mode := range []string{"direct", "fixed", "dynamic"} {
		t.Run(mode, func(t *testing.T) {
			old := bytes.Repeat([]byte("o"), 1200000)
			fresh := bytes.Repeat([]byte("n"), len(old))
			var changed atomic.Bool
			var freshZero atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				payload, etag := old, `"old"`
				if changed.Load() {
					payload, etag = fresh, `"new"`
					if r.Method == "GET" {
						if raw := r.Header.Get("Range"); raw == "" || strings.HasPrefix(raw, "bytes=0-") {
							freshZero.Store(true)
						}
					}
				}
				w.Header().Set("ETag", etag)
				http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
			}))
			defer server.Close()
			a := testApp(t)
			a.state.MaxConnections = 2
			if mode == "direct" {
				a.state.MaxConnections = 1
			}
			record := quotaRecord()
			record.Bytes = 65536
			record.WindowStart = time.Now().Unix()
			a.downloadQuota, _ = newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
			j := &Job{ID: randomID(8), URL: server.URL, Name: "quota.bin", Folder: t.TempDir(), Status: "paused"}
			a.state.Jobs = []*Job{j}
			if mode == "dynamic" {
				if e := a.prepareDynamicJob(j); e != nil {
					t.Fatal(e)
				}
			}
			j.Status = "downloading"
			j.Running = true
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { a.download(ctx, j); close(done) }()
			deadline := time.Now().Add(3 * time.Second)
			for a.downloadQuota.snapshot().Charged < record.Bytes {
				if time.Now().After(deadline) {
					cancel()
					<-done
					t.Fatal("no quota prefix")
				}
				time.Sleep(time.Millisecond)
			}
			a.mu.Lock()
			j.Status = "paused"
			a.mu.Unlock()
			cancel()
			<-done
			changed.Store(true)
			record.Bytes = int64(len(fresh) * 3)
			record.WindowStart = time.Now().Unix()
			a.downloadQuota, _ = newDownloadQuotaCore(record, func(downloadQuotaRecord) error { return nil })
			j.Status = "downloading"
			j.Running = true
			a.download(context.Background(), j)
			final, _ := a.paths(j)
			body, e := os.ReadFile(final)
			if mode == "dynamic" {
				if j.Status != "error" || !os.IsNotExist(e) {
					t.Fatal("dynamic identity change not refused", j.Status, j.Error, e)
				}
			} else if e != nil || j.Status != "complete" || !bytes.Equal(body, fresh) || mode == "fixed" && !freshZero.Load() {
				t.Fatal("legacy engine did not safely restart changed identity", mode, j.Status, j.Error, e)
			}
			if j.QuotaWaiting != 0 {
				t.Fatal("wait count stale")
			}
		})
	}
}
