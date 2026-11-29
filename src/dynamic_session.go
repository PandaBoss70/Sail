package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
)

// Isolated session entry: identity probe and pinned range/retry/redirect traffic
// consume one shared request budget. Captured request policy remains caller-owned.
func runProbedConfirmedDynamic(ctx context.Context, c confirmedDynamicConfig) (final DynamicSealedLayout, result error) {
	if c.Client == nil || c.Request == nil {
		return c.Checkpoint, errors.New("Invalid dynamic transfer configuration")
	}
	if c.MaximumRequests == 0 {
		c.MaximumRequests = 256
	}
	if c.MaximumRequests < 1 || c.MaximumRequests > 4096 {
		return c.Checkpoint, errors.New("Invalid dynamic request limit")
	}
	release, e := ownDynamicWorkspace(c.Directory)
	if e != nil {
		return c.Checkpoint, e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	if _, e := newDynamicCoordinator(c.Checkpoint, func(DynamicSealedLayout) error { return nil }); e != nil {
		return c.Checkpoint, e
	}
	var confirmed int64
	for _, part := range c.Checkpoint.Parts {
		confirmed += part.Size
	}
	if e = preflightDynamicDownloadSpace(c.Directory, c.PlannedFinal, c.Checkpoint.Layout.Total, confirmed); e != nil {
		return c.Checkpoint, e
	}
	used := c.requestBudget
	if used == nil {
		used = &atomic.Int32{}
	}
	probeClient := *c.Client
	base := probeClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	probeClient.Transport = dynamicBudgetTransport{base, used, int32(c.MaximumRequests)}
	protectDynamicProbeRedirects(&probeClient)
	rawFactory := c.Request
	checkedFactory := func(ctx context.Context) (*http.Request, error) {
		r, e := rawFactory(ctx)
		if e != nil {
			return nil, e
		}
		if r == nil || r.URL == nil || r.URL.User != nil {
			return nil, errors.New("Dynamic request requires a URL without embedded credentials")
		}
		return r, nil
	}
	var pinned, etag, modified string
	var total int64
	if c.initialIdentity != nil {
		pinned, total, etag = c.initialIdentity.URL, c.initialIdentity.Total, c.initialIdentity.ETag
		modified = c.initialIdentity.Modified
	} else {
		pinned, total, etag, e = probeDynamicResourceDate(ctx, &probeClient, checkedFactory, &modified)
	}
	if e != nil {
		return c.Checkpoint, e
	}
	if total != c.Checkpoint.Layout.Total || etag != c.Checkpoint.Layout.ETag {
		return c.Checkpoint, errors.New("Dynamic resource changed. Confirmed partial files were kept")
	}
	if c.CaptureServerDate != nil {
		c.CaptureServerDate(modified)
	}
	target, e := url.Parse(pinned)
	if e != nil {
		return c.Checkpoint, e
	}
	originalFactory := checkedFactory
	c.Request = func(ctx context.Context) (*http.Request, error) {
		request, e := originalFactory(ctx)
		if e != nil {
			return nil, e
		}
		request = request.Clone(ctx)
		if referrerOrigin(request.URL) != referrerOrigin(target) {
			retainDynamicCrossOriginHeaders(request)
		}
		copyURL := *target
		request.URL = &copyURL
		request.Host = ""
		raw, _ := request.Context().Value(referrerContextKey{}).(string)
		setDownloadReferrer(request, raw)
		return request, nil
	}
	pinnedClient := *c.Client
	oldRedirect := pinnedClient.CheckRedirect
	pinnedClient.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if oldRedirect != nil {
			if e := oldRedirect(request, via); e != nil {
				return e
			}
		} else {
			if e := downloadRedirect(request, via); e != nil {
				return e
			}
		}
		return errors.New("Dynamic range destination redirected after identity was pinned. Partial files were kept")
	}
	c.Client = &pinnedClient
	c.requestBudget = used
	return runOwnedConfirmedDynamic(ctx, c)
}

// An allowlist is intentional: custom API keys are credentials too. A future
// authenticated factory needs explicit per-origin policy, not a header denylist.
func retainDynamicCrossOriginHeaders(request *http.Request) {
	for key := range request.Header {
		switch http.CanonicalHeaderKey(key) {
		case "User-Agent", "Accept", "Accept-Encoding", "Range", "If-Range":
		default:
			delete(request.Header, key)
		}
	}
	raw, _ := request.Context().Value(referrerContextKey{}).(string)
	setDownloadReferrer(request, raw)
}

func protectDynamicProbeRedirects(client *http.Client) {
	originalProbeRedirect := client.CheckRedirect
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if e := safeTransferRedirect(request, via); e != nil {
			return e
		}
		if request.URL.User != nil {
			return errors.New("Dynamic URLs cannot include embedded credentials")
		}
		if originalProbeRedirect != nil {
			if e := originalProbeRedirect(request, via); e != nil {
				return e
			}
		} else {
			if e := downloadRedirect(request, via); e != nil {
				return e
			}
		}
		if len(via) > 0 && referrerOrigin(request.URL) != referrerOrigin(via[0].URL) {
			retainDynamicCrossOriginHeaders(request)
		}
		return nil
	}
}
