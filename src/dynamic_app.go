package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

type dynamicJobBinding struct {
	Version                    int
	Revision                   uint64
	Manifest, Directory, Final string
	PendingFinal               string `json:",omitempty"`
}

// Caller holds App mutex. This captures only a stopped, unused direct job.
// An explicit stopped-job UI action enables it; old transfers stay unchanged.
func (a *App) prepareDynamicJob(j *Job) error {
	if j.PortablePublicOnly {
		return errors.New("Imported plans do not support dynamic mode")
	}
	if j.CredentialID != "" {
		return errors.New("Dynamic mode does not support downloads that use a saved login")
	}
	if j.Running || j.IsVideo || j.Dynamic != nil || j.PublishReceipt != nil || j.Status == "complete" || j.Status == "canceled" || j.Done > 0 || j.SegmentCount > 0 {
		return errors.New("Dynamic mode requires a stopped unused direct download")
	}
	u, e := url.Parse(j.URL)
	if e != nil || u.User != nil {
		return errors.New("Dynamic URLs cannot contain embedded credentials")
	}
	final, part := a.paths(j)
	candidates, e := segmentFiles(part)
	if e != nil {
		return e
	}
	candidates = append(candidates, part, final)
	for _, path := range candidates {
		if _, e = os.Lstat(path); !os.IsNotExist(e) {
			if e == nil {
				return errors.New("Existing destination or legacy partial prevents dynamic mode")
			}
			return e
		}
	}
	control := filepath.Join(a.dir, "dynamic-jobs", j.ID)
	data := filepath.Join(filepath.Dir(part), ".sail-dynamic-job-"+j.ID)
	manifest := filepath.Join(control, "manifest.json")
	if e = validateDynamicOutputPaths(control, data, final); e != nil {
		return e
	}
	for _, path := range []string{control, data} {
		if _, e = os.Lstat(path); !os.IsNotExist(e) {
			if e == nil {
				return errors.New("Existing dynamic workspace requires review")
			}
			return e
		}
	}
	oldFolder := j.Folder
	if j.Folder == "" {
		j.Folder = a.jobFolder(j)
	}
	j.Dynamic = &dynamicJobBinding{Version: 1, Manifest: manifest, Directory: data, Final: final}
	if e = a.save(); e != nil {
		j.Dynamic = nil
		j.Folder = oldFolder
		return e
	}
	return nil
}

func (a *App) dynamicJobDownload(ctx context.Context, j *Job) error {
	a.mu.Lock()
	pending := j.Dynamic.PendingFinal
	a.mu.Unlock()
	if pending != "" {
		if e := a.retargetDynamicJob(j, pending); e != nil {
			return e
		}
	}
	a.mu.Lock()
	binding := *j.Dynamic
	final, _ := a.paths(j)
	raw, ua, ref, proxy := j.URL, j.UserAgent, j.Referrer, j.Proxy
	workers := a.connectionLimitForURL(raw)
	a.mu.Unlock()
	if binding.Version != 1 || filepath.Clean(final) != filepath.Clean(binding.Final) {
		return errors.New("Dynamic destination differs from the captured job plan")
	}
	if workers < 1 {
		workers = 1
	}
	if workers > 32 {
		workers = 32
	}
	client := a.downloadClientForProxy(proxy, j)
	defer client.CloseIdleConnections()
	factory := func(ctx context.Context) (*http.Request, error) {
		r, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
		if e != nil {
			return nil, e
		}
		if r.URL.User != nil {
			return nil, errors.New("Dynamic URLs cannot contain embedded credentials")
		}
		setDownloadUserAgent(r, ua)
		setDownloadReferrer(r, ref)
		r.Header.Set("Accept-Encoding", "identity")
		return r, nil
	}
	budget := &atomic.Int32{}
	var initialIdentity *dynamicInitialIdentity
	if _, e := os.Lstat(binding.Manifest); os.IsNotExist(e) {
		release, e := ownDynamicWorkspace(filepath.Dir(binding.Manifest))
		if e != nil {
			return e
		}
		// A prepared job binds these paths before discovery. Never overwrite an
		// existing manifest even if another actor created it after the first read.
		e = func() error {
			if _, e := os.Lstat(binding.Manifest); !os.IsNotExist(e) {
				return errors.New("Dynamic manifest appeared during initialization")
			}
			probe := *client
			base := client.Transport
			if base == nil {
				base = http.DefaultTransport
			}
			probe.Transport = dynamicBudgetTransport{base, budget, 256}
			protectDynamicProbeRedirects(&probe)
			var modified string
			pinned, total, etag, e := probeDynamicResourceDate(ctx, &probe, factory, &modified)
			if e != nil {
				return e
			}
			layout, e := initialDynamicLayout(total, etag, workers)
			if e != nil {
				return e
			}
			checkpoint := DynamicSealedLayout{Layout: layout}
			for _, span := range layout.Spans {
				checkpoint.Parts = append(checkpoint.Parts, DynamicPartSeal{ID: span.ID, SHA256: emptyDynamicDigest()})
			}
			initialIdentity = &dynamicInitialIdentity{URL: pinned, Total: total, ETag: etag, Modified: modified}
			return saveDynamicWorkspaceManifest(binding.Manifest, dynamicWorkspaceManifest{Version: 1, Directory: binding.Directory, Checkpoint: checkpoint, PlannedFinal: binding.Final})
		}()
		re := release()
		if e != nil {
			return e
		}
		if re != nil {
			return re
		}
	} else if e != nil {
		return e
	}
	value, e := readDynamicWorkspaceManifest(binding.Manifest)
	if e != nil {
		return e
	}
	if value.PlannedFinal == "" && value.Publication == nil && value.Assembly == nil {
		release, e := ownDynamicWorkspace(filepath.Dir(binding.Manifest))
		if e != nil {
			return e
		}
		current, e := readDynamicWorkspaceManifest(binding.Manifest)
		if e == nil && current.PlannedFinal == "" && current.Publication == nil && current.Assembly == nil {
			current.PlannedFinal = binding.Final
			e = saveDynamicWorkspaceManifest(binding.Manifest, current)
			value = current
		}
		re := release()
		if e != nil {
			return e
		}
		if re != nil {
			return re
		}
	}
	if value.PlannedFinal != binding.Final {
		return errors.New("Dynamic manifest destination differs from captured job plan")
	}
	if value.Publication == nil && value.Assembly == nil {
		lastTrafficAt := time.Now()
		var lastTrafficBytes int64
		a.mu.Lock()
		j.Speed = 0
		j.SpeedKnown = false
		j.DynamicNetwork = nil
		j.ETA = -1
		j.ResumeEvidence = "unknown"
		a.mu.Unlock()
		defer func() { a.mu.Lock(); j.Speed = 0; j.SpeedKnown = false; j.DynamicNetwork = nil; a.mu.Unlock() }()
		traffic := func(stats dynamicNetworkStats) {
			now := time.Now()
			elapsed := now.Sub(lastTrafficAt).Seconds()
			a.mu.Lock()
			j.DynamicNetwork = &stats
			if elapsed >= 0.2 {
				j.Speed = int64(float64(stats.Received-lastTrafficBytes) / elapsed)
				j.SpeedKnown = stats.Validated
				lastTrafficAt = now
				lastTrafficBytes = stats.Received
			}
			if stats.Validated {
				j.ResumeEvidence = "validated"
			}
			a.mu.Unlock()
		}
		pacer := &dynamicRatePacer{limit: func() int64 { a.mu.Lock(); defer a.mu.Unlock(); return a.jobSpeedLimit(j) }}
		checkpoint, e := runPersistentDynamicSession(ctx, binding.Manifest, confirmedDynamicConfig{CaptureServerDate: func(raw string) { a.mu.Lock(); defer a.mu.Unlock(); captureJobServerDate(j, raw); a.save() }, Traffic: traffic, Workers: workers, MinimumSplit: 256 * 1024, MaximumRequests: 256, PlannedFinal: binding.Final, Client: client, Request: factory, Pace: pacer.wait, requestBudget: budget, initialIdentity: initialIdentity, Observe: func(checkpoint DynamicSealedLayout) {
			a.mu.Lock()
			defer a.mu.Unlock()
			j.Total = checkpoint.Layout.Total
			j.Done = 0
			for _, part := range checkpoint.Parts {
				j.Done += part.Size
			}
			j.ETA = -1
		}})
		a.mu.Lock()
		j.Total = checkpoint.Layout.Total
		j.Done = 0
		for _, part := range checkpoint.Parts {
			j.Done += part.Size
		}
		a.mu.Unlock()
		if e != nil {
			return e
		}
	}
	if e = a.beginFinalizing(ctx, j); e != nil {
		return e
	}
	value, e = publishPersistentDynamic(ctx, binding.Manifest, binding.Final, func(path, final string, p *FilePublishReceipt) error {
		f, e := a.prepareJobDateStage(ctx, j, path, p)
		if e != nil {
			return e
		}
		if f != nil {
			defer f.Close()
			return installDateStage(f, path, final)
		}
		return installDynamicNoReplace(path, final)
	})
	if e != nil {
		return e
	}
	a.mu.Lock()
	if e = ctx.Err(); e == nil && (j.Status == "paused" || j.Status == "canceled") {
		e = context.Canceled
	}
	if e == nil {
		old := *j
		j.Status = "complete"
		j.Done = value.Publication.Size
		j.Total = j.Done
		j.Error = ""
		if e = a.save(); e != nil {
			*j = old
		}
	}
	a.mu.Unlock()
	if e != nil {
		return e
	}
	// Completed state is durable before source cleanup. Failure remains visible
	// and retryable through the bound manifest, never falls back to direct mode.
	cleanupError := cleanupPersistentDynamic(ctx, binding.Manifest)
	a.mu.Lock()
	j.CleanupWarning = ""
	if cleanupError != nil {
		j.CleanupWarning = cleanupError.Error()
	}
	if saveError := a.save(); saveError != nil {
		log.Println("Dynamic completion cleanup warning could not be saved:", saveError)
		j.CleanupWarning += "; cleanup status could not be saved"
	}
	a.mu.Unlock()
	return nil
}

func validateDynamicEntryRemoval(j *Job) error {
	if j.PortableRetained {
		return errors.New("Review retained imported paths before forgetting this entry; no files were deleted")
	}
	if j.Dynamic != nil {
		return errors.New("Review and detach dynamic workspace references before removing this entry; no files were deleted")
	}
	return nil
}

type dynamicDetachedJob struct {
	Busy           bool `json:"-"`
	Revision       uint64
	ID, Name       string
	Binding        dynamicJobBinding
	CleanupWarning string
	JobSnapshot    *Job `json:",omitempty"`
}

func (a *App) detachDynamicJob(j *Job) error {
	if j.Dynamic == nil || j.Running {
		return errors.New("Stop the dynamic job before detaching references")
	}
	if len(a.state.DynamicArchives) >= 256 {
		return errors.New("Retained dynamic job archive is full; review archived references before detaching")
	}
	old := *j
	oldArchives := a.state.DynamicArchives
	snapshot := *j
	snapshot.Running = false
	snapshot.cancel = nil
	if snapshot.Status != "complete" {
		snapshot.Status = "paused"
	}
	a.state.DynamicArchives = append(append([]dynamicDetachedJob(nil), oldArchives...), dynamicDetachedJob{ID: j.ID, Name: j.Name, Binding: *j.Dynamic, CleanupWarning: j.CleanupWarning, JobSnapshot: &snapshot})
	j.Dynamic = nil
	if j.Status != "complete" {
		j.Status = "canceled"
	}
	j.RetryAt = 0
	if e := a.save(); e != nil {
		*j = old
		a.state.DynamicArchives = oldArchives
		return e
	}
	return nil
}
