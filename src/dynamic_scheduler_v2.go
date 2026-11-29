package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

// Stable-ID scheduler for opt-in App transfers. Commit serializes
// complete synced manifests; workers continue unrelated ranges during splits.
type dynamicInitialIdentity struct {
	URL, ETag string
	Modified  string
	Total     int64
}
type dynamicNetworkStats struct {
	Received      int64
	Active, Slots int
	Validated     bool
}
type confirmedDynamicConfig struct {
	CaptureServerDate func(string)
	Traffic           func(dynamicNetworkStats)
	requestBudget     *atomic.Int32
	initialIdentity   *dynamicInitialIdentity
	Checkpoint        DynamicSealedLayout
	Workers           int
	MinimumSplit      int64
	MaximumRequests   int
	Directory         string
	PlannedFinal      string
	Client            *http.Client
	Request           func(context.Context) (*http.Request, error)
	Commit            func(DynamicSealedLayout) error
	Observe           func(DynamicSealedLayout)
	Pace              func(context.Context, int) error
	SpanRetries       int
	RetryDelay        time.Duration
}
type confirmedWorkerResult struct {
	id   string
	seal DynamicPartSeal
	err  error
}
type confirmedActiveWorker struct {
	worker     *confirmedDynamicWorker
	span       DynamicSpan
	backingOff atomic.Bool
	cancel     context.CancelFunc
	splitting  bool
}

func runConfirmedDynamic(ctx context.Context, c confirmedDynamicConfig) (final DynamicSealedLayout, result error) {
	release, e := ownDynamicWorkspace(c.Directory)
	if e != nil {
		return c.Checkpoint, e
	}
	defer func() {
		if e := release(); e != nil {
			if result != nil {
				result = fmt.Errorf("transfer result: %v; workspace release failed: %w", result, e)
			} else {
				result = e
			}
		}
	}()
	return runOwnedConfirmedDynamic(ctx, c)
}

// Only wrappers that hold workspace ownership call the owned scheduler.
func runOwnedConfirmedDynamic(ctx context.Context, c confirmedDynamicConfig) (final DynamicSealedLayout, result error) {
	if c.Workers < 1 || c.Workers > 32 || c.MinimumSplit < 1 || c.Client == nil || c.Request == nil || c.Commit == nil || c.SpanRetries < 0 || c.SpanRetries > 5 || c.RetryDelay < 0 || c.RetryDelay > time.Minute {
		return c.Checkpoint, errors.New("Invalid confirmed dynamic transfer configuration")
	}
	if c.MaximumRequests == 0 {
		c.MaximumRequests = 256
	}
	if c.MaximumRequests < 1 || c.MaximumRequests > 4096 {
		return c.Checkpoint, errors.New("Invalid dynamic request limit")
	}

	coordinator, e := newDynamicCoordinator(c.Checkpoint, c.Commit)
	if e != nil {
		return c.Checkpoint, e
	}
	base := c.Client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	// Only this known body-accounting wrapper may be unwrapped. Preserve it
	// around the bounded clone; unknown transports still fail closed.
	var quotaWrapper *downloadQuotaTransport
	if wrapper, ok := base.(downloadQuotaTransport); ok {
		copy := wrapper
		quotaWrapper = &copy
		base = wrapper.Base
	}
	transport, ok := base.(*http.Transport)
	if !ok {
		return c.Checkpoint, errors.New("Dynamic transfers require a bounded HTTP transport")
	}
	clone := transport.Clone()
	clone.MaxConnsPerHost = c.Workers
	clone.MaxIdleConnsPerHost = c.Workers
	clone.MaxIdleConns = c.Workers
	defer clone.CloseIdleConnections()
	used := c.requestBudget
	if used == nil {
		used = &atomic.Int32{}
	}
	client := *c.Client
	var bounded http.RoundTripper = clone
	if quotaWrapper != nil {
		quotaWrapper.Base = clone
		bounded = *quotaWrapper
	}
	client.Transport = dynamicBudgetTransport{bounded, used, int32(c.MaximumRequests)}
	// Completed parts verify and close before requests. Incomplete parts open
	// lazily only when a worker slot is available, bounding file descriptors.
	opened := map[string]*confirmedDynamicWorker{}
	for i, span := range c.Checkpoint.Layout.Spans {
		part := c.Checkpoint.Parts[i]
		if part.Size == span.End-span.Start+1 {
			sum, n, e := fileDigest(ctx, dynamicPartPath(c.Directory, span.ID))
			if e != nil {
				return c.Checkpoint, e
			}
			if n != part.Size || sum != part.SHA256 {
				return c.Checkpoint, errors.New("Completed dynamic part differs from checkpoint")
			}
		}
	}

	defer func() {
		for _, worker := range opened {
			worker.close()
		}
	}()
	session, stopAll := context.WithCancel(ctx)
	defer stopAll()
	var received atomic.Int64
	var activeRanges atomic.Int32
	var validated atomic.Bool
	emitTraffic := func() {
		if c.Traffic != nil {
			c.Traffic(dynamicNetworkStats{Received: received.Load(), Active: int(activeRanges.Load()), Slots: c.Workers, Validated: validated.Load()})
		}
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	defer emitTraffic()
	active := map[string]*confirmedActiveWorker{}
	results := make(chan confirmedWorkerResult, c.Workers)
	type workerReady struct {
		id     string
		worker *confirmedDynamicWorker
	}
	ready := make(chan workerReady)
	launchWaiting := func() error {
		checkpoint := coordinator.snapshot()
		for i, span := range checkpoint.Layout.Spans {
			if len(active) >= c.Workers {
				break
			}
			if active[span.ID] != nil || checkpoint.Parts[i].Size == span.End-span.Start+1 {
				continue
			}
			if e := coordinator.claim(span.ID); e != nil {
				return e
			}
			workerCtx, cancel := context.WithCancel(session)
			entry := &confirmedActiveWorker{span: span, cancel: cancel}
			active[span.ID] = entry
			go func(id string, index int, checkpoint DynamicSealedLayout, workerCtx context.Context, entry *confirmedActiveWorker) {
				w, e := openConfirmedDynamicWorker(workerCtx, c.Directory, checkpoint.Layout, index, checkpoint.Parts[index])
				if e != nil {
					results <- confirmedWorkerResult{id, checkpoint.Parts[index], e}
					return
				}
				w.networkReceived = &received
				w.networkActive = &activeRanges
				w.networkValidated = &validated
				// The coordinator receives file ownership before download starts.
				// Prefix hashing runs in this bounded worker slot, never in the
				// coordinator loop where it would stall unrelated completions.
				ready <- workerReady{id, w}

				request, e := c.Request(workerCtx)
				if e != nil {
					seal, se := w.seal()
					if se != nil {
						e = se
					}
					results <- confirmedWorkerResult{id, seal, e}
					return
				}
				seal, e := w.downloadWithCheckpoints(workerCtx, &client, request, c.Pace, coordinator.saveSeal, 1024*1024)
				for attempt := 0; e != nil && attempt < c.SpanRetries && workerCtx.Err() == nil; attempt++ {
					var status dynamicHTTPStatusError
					if !errors.As(e, &status) || !status.transient() {
						break
					}
					if commitError := coordinator.saveSeal(seal); commitError != nil {
						e = fmt.Errorf("worker result: %v; retry checkpoint failed: %w", e, commitError)
						break
					}
					delay := c.RetryDelay
					if delay == 0 {
						delay = time.Second
					}
					if status.RetryAfter != "" {
						seconds, parseError := strconv.ParseInt(status.RetryAfter, 10, 64)
						if parseError != nil || seconds < 0 || seconds > 60 {
							break
						}
						serverDelay := time.Duration(seconds) * time.Second
						if serverDelay > delay {
							delay = serverDelay
						}
					}
					if retryError := coordinator.takeRetry(id, c.SpanRetries); retryError != nil {
						e = fmt.Errorf("worker result: %v; retry allowance: %w", e, retryError)
						break
					}
					entry.backingOff.Store(true)
					timer := time.NewTimer(delay)
					select {
					case <-workerCtx.Done():
						timer.Stop()
						e = workerCtx.Err()
					case <-timer.C:
					}
					entry.backingOff.Store(false)
					if workerCtx.Err() != nil {
						break
					}
					request, e = c.Request(workerCtx)
					if e != nil {
						break
					}
					seal, e = w.downloadWithCheckpoints(workerCtx, &client, request, c.Pace, coordinator.saveSeal, 1024*1024)
				}
				results <- confirmedWorkerResult{id, seal, e}
			}(span.ID, i, checkpoint, workerCtx, entry)
		}
		return nil
	}
	if e = launchWaiting(); e != nil {
		stopAll()
		for range active {
			var result confirmedWorkerResult
			waiting := true
			for waiting {
				select {
				case r := <-ready:
					opened[r.id] = r.worker
					active[r.id].worker = r.worker
				case result = <-results:
					waiting = false
				}
			}
			if saveError := coordinator.finish(result.seal); saveError != nil {
				e = fmt.Errorf("launch failed: %v; final checkpoint failed: %w", e, saveError)
			}
		}
		return coordinator.snapshot(), e
	}
	var first error
	for len(active) > 0 {
		var result confirmedWorkerResult
		select {
		case <-ticker.C:
			emitTraffic()
			continue
		case r := <-ready:
			opened[r.id] = r.worker
			active[r.id].worker = r.worker
			continue
		case result = <-results:
		}
		entry := active[result.id]
		delete(active, result.id)
		entry.cancel()
		if e := coordinator.finish(result.seal); e != nil {
			if first == nil {
				first = fmt.Errorf("worker result: %v; could not commit final seal: %w", result.err, e)
			}
			stopAll()
		} else if result.err != nil && !(entry.splitting && errors.Is(result.err, context.Canceled)) {
			if first == nil {
				first = result.err
			}
			stopAll()
		}
		if first == nil && entry.splitting {
			if entry.worker != nil && (entry.span.End-entry.span.Start+1-result.seal.Size)/2 >= c.MinimumSplit {
				if e := coordinator.splitStopped(result.seal, c.MinimumSplit); e != nil {
					first = e
					stopAll()
				}
			}
		}
		if entry.worker != nil {
			entry.worker.close()
			delete(opened, result.id)
		}
		if first != nil {
			continue
		}
		if e := ctx.Err(); e != nil {
			first = e
			stopAll()
			continue
		}
		if e := launchWaiting(); e != nil {
			first = e
			stopAll()
			continue
		}
		if len(active) > 0 && len(active) < c.Workers && int(used.Load())+2*(len(coordinator.snapshot().Layout.Spans)+2) < c.MaximumRequests {
			already := false
			for _, w := range active {
				if w.splitting || w.backingOff.Load() {
					already = true
				}
			}
			if !already {
				var target *confirmedActiveWorker
				var largest int64
				for _, w := range active {
					if w.worker == nil {
						continue
					}
					remaining := w.worker.span.End - w.worker.span.Start + 1 - w.worker.progress.Load()
					if remaining/2 >= c.MinimumSplit && remaining > largest {
						largest = remaining
						target = w
					}
				}
				if target != nil {
					target.splitting = true
					target.cancel()
				}
			}
		}
	}
	if first == nil {
		first = ctx.Err()
	}
	return coordinator.snapshot(), first
}
