package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net/http"
)

// Isolated observer for a future normal quota-controlled transfer. It never
// makes a request or reads response bytes. Caller must tee accepted GET bytes
// here, then finish only after the normal durable publish transaction.
type sailSyncGETEvidence struct {
	source         string
	identity       sailSyncIdentity
	representation sailSyncRepresentation
	digest         hash.Hash
	n              int64
	failed         bool
	eof            bool
	policy         sailSyncPolicy
}
type sailSyncVerifiedBaseline struct {
	Policy         sailSyncPolicy
	Local          sailSyncBaseline
	Source         string
	Representation sailSyncRepresentation
}

func beginSyncGETEvidence(r *http.Response, originalSource string, proxy DownloadProxy) (*sailSyncGETEvidence, error) {
	bad := errors.New("Synchronization baseline requires a verified identity GET")
	if r == nil || r.Request == nil || r.Request.URL == nil || r.Request.Method != "GET" || r.Request.Header.Get("Accept-Encoding") != "identity" || r.StatusCode != 200 || r.Uncompressed || r.Header.Get("Content-Encoding") != "" {
		return nil, bad
	}
	source := r.Request.URL.String()
	if source != originalSource || r.Request.Response != nil || validateURL(source) != nil || r.Request.URL.User != nil {
		return nil, bad
	}
	policy, e := captureSyncPolicy(r.Request, proxy)
	if e != nil {
		return nil, e
	}
	id := sailSyncIdentity{ETag: r.Header.Get("ETag"), Size: r.ContentLength}
	if !validSyncIdentity(id) {
		return nil, bad
	}
	rep, e := syncRepresentation(r.Header)
	if e != nil {
		return nil, e
	}
	return &sailSyncGETEvidence{source: source, identity: id, representation: rep, digest: sha256.New(), policy: policy}, nil
}
func (o *sailSyncGETEvidence) Write(p []byte) (int, error) {
	if o == nil || o.failed || int64(len(p)) > o.identity.Size-o.n {
		if o != nil {
			o.failed = true
		}
		return 0, errors.New("Synchronization GET bytes differ from server identity")
	}
	n, e := o.digest.Write(p)
	o.n += int64(n)
	if e != nil {
		o.failed = true
	}
	return n, e
}

// Wrap only the already accepted, normal quota-controlled response body.
// EOF is required. A full byte count followed by a read error is not success.
type syncEvidenceReader struct {
	observer *sailSyncGETEvidence
	body     io.Reader
}

func (o *sailSyncGETEvidence) observeBody(body io.Reader) io.Reader {
	return &syncEvidenceReader{observer: o, body: body}
}
func (r *syncEvidenceReader) Read(p []byte) (int, error) {
	n, e := r.body.Read(p)
	if n > 0 {
		if _, w := r.observer.Write(p[:n]); w != nil {
			return 0, w
		}
	}
	if e == io.EOF {
		r.observer.eof = true
	} else if e != nil {
		r.observer.failed = true
	}
	return n, e
}
func (o *sailSyncGETEvidence) finishUnchecked(ctx context.Context, p *FilePublishReceipt) (sailSyncVerifiedBaseline, error) {
	var out sailSyncVerifiedBaseline
	bad := errors.New("Synchronization GET bytes do not match the published file")
	if o == nil || o.failed || !o.eof || p == nil || o.n != o.identity.Size || p.Size != o.n || p.SHA256 != hex.EncodeToString(o.digest.Sum(nil)) {
		return out, bad
	}
	v := sailSyncBaseline{Version: 1, Final: p.Final, SHA256: p.SHA256, Identity: o.identity}
	if e := verifySailSyncBaseline(ctx, v); e != nil {
		return out, e
	}
	return sailSyncVerifiedBaseline{Policy: o.policy, Local: v, Source: o.source, Representation: o.representation}, nil
}
func checkVerifiedSailSyncBaseline(ctx context.Context, c *http.Client, b sailSyncVerifiedBaseline, ua, referrer string) (sailSyncCheckResult, error) {
	var out sailSyncCheckResult
	if e := verifySailSyncBaseline(ctx, b.Local); e != nil {
		return out, e
	}
	p, e := probeSailSyncRepresentation(ctx, c, b.Source, ua, referrer)
	if e != nil {
		return out, e
	}
	if e = compareSyncRepresentation(b.Representation, p.Representation); e != nil {
		return out, e
	}
	changed, e := compareSyncIdentity(b.Local.Identity, p.Identity)
	if e != nil {
		return out, e
	}
	if e = verifySailSyncBaseline(ctx, b.Local); e != nil {
		return out, e
	}
	return sailSyncCheckResult{Changed: changed, Current: p.Identity}, nil
}

// Admission adds one post-transfer metadata check with the same captured
// policy. It detects a reported validator/representation drift, not a lying
// origin. No durable state is written by this isolated helper.
func (o *sailSyncGETEvidence) finish(ctx context.Context, p *FilePublishReceipt) (sailSyncVerifiedBaseline, error) {
	b, e := o.finishUnchecked(ctx, p)
	if e != nil {
		return b, e
	}
	checked, e := checkCapturedSailSyncBaseline(ctx, b)
	if e != nil {
		return sailSyncVerifiedBaseline{}, e
	}
	if checked.Changed {
		return sailSyncVerifiedBaseline{}, errors.New("Server validator changed during transfer; synchronization baseline needs review")
	}
	return b, nil
}
