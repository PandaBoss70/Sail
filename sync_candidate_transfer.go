package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
)

// A private client created here owns the transport, headers and redirect policy.
// No caller-supplied response/client can establish candidate provenance. The
// sink must be a separately allocated owned stage; this helper never opens paths.
type sailSyncCandidateTransfer struct {
	plan     sailSyncCandidatePlan
	evidence *sailSyncGETEvidence
}

type syncCandidateWireTransport struct {
	base http.RoundTripper
	plan sailSyncCandidatePlan
}

func singleSyncHeader(h http.Header, key, value string) bool {
	count := 0
	actual := ""
	for k, values := range h {
		if strings.EqualFold(k, key) {
			count += len(values)
			if len(values) == 1 {
				actual = values[0]
			}
		}
	}
	if value == "" {
		return count == 0
	}
	return count == 1 && actual == value
}
func (t syncCandidateWireTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	bad := errors.New("Synchronization candidate request binding changed")
	if req == nil || req.URL == nil || req.Method != "GET" || req.URL.String() != t.plan.transfer.Source || req.Body != nil || req.Host != "" && req.Host != req.URL.Host {
		return nil, bad
	}
	expected := map[string]string{"If-Match": t.plan.current.ETag, "Accept-Encoding": "identity", "User-Agent": t.plan.transfer.Policy.UserAgent, "Referer": t.plan.transfer.Policy.Referrer, "Range": "", "If-Range": "", "Cookie": "", "Authorization": "", "Proxy-Authorization": ""}
	for key, value := range expected {
		if !singleSyncHeader(req.Header, key, value) {
			return nil, bad
		}
	}
	return t.base.RoundTrip(req)
}

// Explicit transfer only, not called by App/API/queue yet. Fresh HEAD and local
// integrity checks precede the conditional GET. All body reads pass through the
// existing quota transport, and caller cancellation owns every operation.
func transferSailSyncCandidate(ctx context.Context, b sailSyncVerifiedBaseline, quota *downloadQuotaCore, waiting func(bool), sink io.Writer) (sailSyncCandidateTransfer, error) {
	return transferReviewedSailSyncCandidate(ctx, b, nil, quota, waiting, sink)
}

func transferReviewedSailSyncCandidate(ctx context.Context, b sailSyncVerifiedBaseline, reviewed *sailSyncIdentity, quota *downloadQuotaCore, waiting func(bool), sink io.Writer) (sailSyncCandidateTransfer, error) {
	var out sailSyncCandidateTransfer
	if sink == nil {
		return out, errors.New("Synchronization candidate requires an owned separate stage")
	}
	if e := verifySailSyncBaseline(ctx, b.Local); e != nil {
		return out, e
	}
	if b.Policy.Proxy.Mode == "environment" || b.Policy.Proxy.Mode == "system" {
		return out, errors.New("Synchronization captured policy needs review")
	}
	client := transferClientForProxy(b.Policy.Proxy)
	defer func() {
		if c, ok := client.Transport.(interface{ CloseIdleConnections() }); ok {
			c.CloseIdleConnections()
		}
	}()
	probe, e := probeSailSyncRepresentation(ctx, client, b.Source, b.Policy.UserAgent, b.Policy.Referrer)
	if e != nil {
		return out, e
	}
	if reviewed != nil && probe.Identity != *reviewed {
		return out, errors.New("Synchronization candidate changed since review")
	}
	plan, e := newSailSyncCandidatePlan(b, probe)
	if e != nil {
		return out, e
	}
	if e = verifySailSyncBaseline(ctx, b.Local); e != nil {
		return out, e
	}
	// Keep the actual transport private, disable redirect following, and validate
	// the request immediately before it enters the network implementation.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base := client.Transport
	defer func() {
		if c, ok := base.(interface{ CloseIdleConnections() }); ok {
			c.CloseIdleConnections()
		}
	}()
	client.Transport = syncCandidateWireTransport{base: base, plan: plan}
	if quota != nil {
		client.Transport = downloadQuotaTransport{Base: client.Transport, Quota: quota, Waiting: waiting}
	}
	req, e := plan.request(ctx)
	if e != nil {
		return out, e
	}
	response, e := client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, errors.New("Synchronization candidate transfer failed")
	}
	defer response.Body.Close()
	observer, e := plan.accept(response)
	if e != nil {
		return out, e
	}
	if _, e = io.Copy(sink, observer.observeBody(response.Body)); e != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, errors.New("Synchronization candidate stage write or transfer failed")
	}
	if e = verifySailSyncBaseline(ctx, b.Local); e != nil {
		return out, e
	}
	return sailSyncCandidateTransfer{plan: plan, evidence: observer}, nil
}
