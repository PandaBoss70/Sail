package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// Private, isolated snapshot. Environment lookup is resolved once for the
// actual accepted GET source; later checks do not inherit changed preferences.
// No cookies, authorization or browser credentials are captured.
type sailSyncPolicy struct {
	Proxy               DownloadProxy
	UserAgent, Referrer string
}

func captureSyncPolicy(r *http.Request, p DownloadProxy) (sailSyncPolicy, error) {
	var out sailSyncPolicy
	if r == nil || r.URL == nil || validateURL(r.URL.String()) != nil {
		return out, errors.New("Synchronization network policy needs review")
	}
	if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Proxy-Authorization") != "" {
		return out, errors.New("Synchronization authenticated requests require review")
	}
	normalized, e := normalizeDownloadProxy(p)
	if e != nil {
		return out, e
	}
	if normalized.Mode == "environment" || normalized.Mode == "system" {
		resolve := http.ProxyFromEnvironment
		if normalized.Mode == "system" {
			resolve = systemProxyResolver(readWindowsProxySettings)
		}
		selected, e := resolve(r)
		if e != nil {
			return out, errors.New("Synchronization proxy could not be captured")
		}
		normalized = DownloadProxy{Mode: "direct"}
		if selected != nil {
			normalized, e = normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: selected.String()})
			if e != nil {
				return out, errors.New("Synchronization proxy needs explicit review")
			}
		}
	}
	ua := r.UserAgent()
	if len(ua) > 1024 {
		return out, errors.New("Synchronization request headers need review")
	}
	ref := r.Referer()
	if ref != "" {
		u, e := url.Parse(ref)
		if e != nil || u.User != nil || validateURL(ref) != nil || len(ref) > 4096 {
			return out, errors.New("Synchronization request headers need review")
		}
	}
	// A proxy login is a device-local reference: a synchronization policy never carries one and never uses one.
	return sailSyncPolicy{Proxy: normalized.withoutLogins(), UserAgent: ua, Referrer: ref}, nil
}
func checkCapturedSailSyncBaseline(ctx context.Context, b sailSyncVerifiedBaseline) (sailSyncCheckResult, error) {
	p := b.Policy
	normalized, e := normalizeDownloadProxy(p.Proxy)
	if e != nil || normalized.Mode == "environment" || normalized.Mode == "system" || normalized != p.Proxy || normalized != normalized.withoutLogins() {
		return sailSyncCheckResult{}, errors.New("Synchronization captured policy needs review")
	}
	client := transferClientForProxy(normalized)
	defer client.CloseIdleConnections()
	// HEAD metadata remains outside the direct-file byte quota. This function
	// never starts candidate downloads and is not called by any schedule/UI.
	return checkVerifiedSailSyncBaseline(ctx, client, b, p.UserAgent, p.Referrer)
}

// Resolve policy before the future normal transfer starts, then use this
// request and client together. Response-time re-resolution is not evidence of
// the route actually used. Caller still installs the normal quota transport.
type sailSyncTransferPlan struct {
	Source string
	Policy sailSyncPolicy
}

func planSailSyncTransfer(raw, ua, ref string, proxy DownloadProxy) (sailSyncTransferPlan, error) {
	if !syncDurableSourceEligible(raw) || (ref != "" && !syncDurableSourceEligible(ref)) {
		return sailSyncTransferPlan{}, errors.New("Synchronization sources with query or fragment data require review")
	}
	req, e := http.NewRequest("GET", raw, nil)
	if e != nil {
		return sailSyncTransferPlan{}, errors.New("Synchronization source needs review")
	}
	setDownloadUserAgent(req, ua)
	setDownloadReferrer(req, ref)
	req.Header.Set("Accept-Encoding", "identity")
	policy, e := captureSyncPolicy(req, proxy)
	if e != nil {
		return sailSyncTransferPlan{}, e
	}
	return sailSyncTransferPlan{Source: raw, Policy: policy}, nil
}
func (p sailSyncTransferPlan) request(ctx context.Context) (*http.Request, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", p.Source, nil)
	if e != nil {
		return nil, errors.New("Synchronization source needs review")
	}
	setDownloadUserAgent(req, p.Policy.UserAgent)
	setDownloadReferrer(req, p.Policy.Referrer)
	req.Header.Set("Accept-Encoding", "identity")
	return req, nil
}
func (p sailSyncTransferPlan) accept(r *http.Response) (*sailSyncGETEvidence, error) {
	if r == nil || r.Request == nil {
		return nil, errors.New("Synchronization accepted request needs review")
	}
	captured, e := captureSyncPolicy(r.Request, p.Policy.Proxy)
	if e != nil || captured != p.Policy {
		return nil, errors.New("Synchronization request policy changed")
	}
	return beginSyncGETEvidence(r, p.Source, p.Policy.Proxy)
}

// Both the future GET and its admission HEAD must use this exact policy.
// A non-nil quota is the existing shared durable direct-file quota core.
func (p sailSyncTransferPlan) client(quota *downloadQuotaCore, waiting func(bool)) (*http.Client, error) {
	req, e := p.request(context.Background())
	if e != nil {
		return nil, e
	}
	captured, e := captureSyncPolicy(req, p.Policy.Proxy)
	if e != nil || captured != p.Policy || (captured.Proxy.Mode == "environment" || captured.Proxy.Mode == "system") {
		return nil, errors.New("Synchronization captured policy needs review")
	}
	c := transferClientForProxy(p.Policy.Proxy)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if quota != nil {
		c.Transport = downloadQuotaTransport{Base: c.Transport, Quota: quota, Waiting: waiting}
	}
	return c, nil
}

// Initial durable eligibility deliberately excludes query/fragment sources and
// referrers. No heuristic can distinguish ordinary parameters from credentials.
func syncDurableSourceEligible(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && validateURL(raw) == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.RawFragment == "" && len(raw) <= 4096
}
