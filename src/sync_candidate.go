package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

// Isolated versioned-candidate transfer contract. No App route, queue admission,
// file allocation, scheduling or replacement. Caller must obtain a fresh probe
// under the captured policy, then review a separate never-overwrite destination.
// A plan and a response descriptor are not proof of file content or permission.
type sailSyncCandidatePlan struct {
	baseline sailSyncVerifiedBaseline
	current  sailSyncIdentity
	transfer sailSyncTransferPlan
}

func newSailSyncCandidatePlan(b sailSyncVerifiedBaseline, probe sailSyncProbe) (sailSyncCandidatePlan, error) {
	bad := errors.New("Synchronization candidate requires a fresh changed identity")
	if !validSyncBaseline(b.Local) || !syncDurableSourceEligible(b.Source) || compareSyncRepresentation(b.Representation, probe.Representation) != nil {
		return sailSyncCandidatePlan{}, bad
	}
	changed, e := compareSyncIdentity(b.Local.Identity, probe.Identity)
	if e != nil || !changed {
		return sailSyncCandidatePlan{}, bad
	}
	transfer, e := planSailSyncTransfer(b.Source, b.Policy.UserAgent, b.Policy.Referrer, b.Policy.Proxy)
	if e != nil || transfer.Policy != b.Policy || (b.Policy.Proxy.Mode == "environment" || b.Policy.Proxy.Mode == "system") {
		return sailSyncCandidatePlan{}, bad
	}
	return sailSyncCandidatePlan{baseline: b, current: probe.Identity, transfer: transfer}, nil
}

func (p sailSyncCandidatePlan) request(ctx context.Context) (*http.Request, error) {
	if !validSyncIdentity(p.current) || p.current.ETag == p.baseline.Local.Identity.ETag {
		return nil, errors.New("Synchronization candidate requires a fresh changed identity")
	}
	req, e := p.transfer.request(ctx)
	if e != nil {
		return nil, e
	}
	req.Header.Set("If-Match", p.current.ETag)
	return req, nil
}

// Only whole identity200 for the exact conditional request is accepted. A412,
// redirect, ignored validator, changed size/type/disposition or partial response
// stops before consuming bytes. This cannot be dropped into ordinary downloads:
// their existing redirect/resume policy remains unchanged.
func (p sailSyncCandidatePlan) accept(response *http.Response) (*sailSyncGETEvidence, error) {
	bad := errors.New("Synchronization candidate response changed; existing files were kept")
	if response == nil || response.Request == nil || !singleSyncHeader(response.Request.Header, "If-Match", p.current.ETag) || !singleSyncHeader(response.Request.Header, "Range", "") || !singleSyncHeader(response.Request.Header, "If-Range", "") || !singleSyncHeader(response.Header, "Content-Range", "") || !singleSyncHeader(response.Header, "ETag", p.current.ETag) {
		return nil, bad
	}
	evidence, e := p.transfer.accept(response)
	if e != nil || evidence.identity != p.current || compareSyncRepresentation(p.baseline.Representation, evidence.representation) != nil {
		return nil, bad
	}
	return evidence, nil
}

// Read-only admission after a separately published candidate. Verify the old
// file both before and after the candidate's GET/HEAD evidence checks. It never
// installs either file or promotes the candidate into synchronization membership.
func (p sailSyncCandidatePlan) finish(ctx context.Context, evidence *sailSyncGETEvidence, receipt *FilePublishReceipt) (sailSyncVerifiedBaseline, error) {
	bad := errors.New("Synchronization candidate needs a separate verified file; existing files were kept")
	if evidence == nil || receipt == nil || !filepath.IsAbs(receipt.Final) || filepath.Clean(receipt.Final) != receipt.Final || receipt.Final == p.baseline.Local.Final || evidence.source != p.baseline.Source || evidence.policy != p.baseline.Policy || evidence.identity != p.current || compareSyncRepresentation(evidence.representation, p.baseline.Representation) != nil {
		return sailSyncVerifiedBaseline{}, bad
	}
	if e := verifySailSyncBaseline(ctx, p.baseline.Local); e != nil {
		return sailSyncVerifiedBaseline{}, e
	}
	original, e := os.Lstat(p.baseline.Local.Final)
	if e != nil {
		return sailSyncVerifiedBaseline{}, bad
	}
	candidate, e := os.Lstat(receipt.Final)
	if e != nil || !candidate.Mode().IsRegular() || os.SameFile(original, candidate) {
		return sailSyncVerifiedBaseline{}, bad
	}
	verified, e := evidence.finish(ctx, receipt)
	if e != nil {
		return sailSyncVerifiedBaseline{}, e
	}
	if e = verifySailSyncBaseline(ctx, p.baseline.Local); e != nil {
		return sailSyncVerifiedBaseline{}, e
	}
	return verified, nil
}
