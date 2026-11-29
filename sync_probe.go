package main

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Isolated, explicit bounded HEAD check. No queue/file mutation or downloads.
// Caller supplies a captured-policy client. Redirects require separate review,
// rather than silently widening a synchronized source's identity.
type sailSyncProbe struct {
	Identity       sailSyncIdentity
	Representation sailSyncRepresentation
}

func probeSailSyncIdentity(ctx context.Context, client *http.Client, raw, ua, referrer string) (sailSyncIdentity, error) {
	p, e := probeSailSyncRepresentation(ctx, client, raw, ua, referrer)
	return p.Identity, e
}

func probeSailSyncRepresentation(ctx context.Context, client *http.Client, raw, ua, referrer string) (sailSyncProbe, error) {
	var out sailSyncProbe
	v, e := probeSailSyncResponse(ctx, client, raw, ua, referrer, &out.Representation)
	out.Identity = v
	return out, e
}

func probeSailSyncResponse(ctx context.Context, client *http.Client, raw, ua, referrer string, representation *sailSyncRepresentation) (sailSyncIdentity, error) {
	var v sailSyncIdentity
	if client == nil || validateURL(raw) != nil {
		return v, errors.New("Synchronization source requires a direct HTTP(S) URL")
	}
	caller := ctx
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r, e := http.NewRequestWithContext(ctx, "HEAD", raw, nil)
	if e != nil {
		return v, errors.New("Synchronization source could not be checked")
	}
	setDownloadUserAgent(r, ua)
	setDownloadReferrer(r, referrer)
	r.Header.Set("Accept-Encoding", "identity")
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, e := copyClient.Do(r)
	if e != nil {
		if caller.Err() != nil {
			return v, caller.Err()
		}
		if ctx.Err() != nil {
			return v, errors.New("Synchronization source check timed out")
		}
		return v, errors.New("Synchronization source could not be checked")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Encoding") != "" {
		return v, errors.New("Synchronization source needs review before checking")
	}
	v = sailSyncIdentity{ETag: response.Header.Get("ETag"), Size: response.ContentLength}
	if !validSyncIdentity(v) {
		return sailSyncIdentity{}, errors.New("Synchronization requires a bounded size and strong server validator")
	}
	metadata, e := syncRepresentation(response.Header)
	if e != nil {
		return sailSyncIdentity{}, e
	}
	*representation = metadata
	return v, nil
}
