package main

// App file-client quota wrapper. Counts response body
// bytes delivered by the HTTP transport, not transport prefetch or wire bytes.
import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

type downloadQuotaTransport struct {
	Base    http.RoundTripper
	Quota   *downloadQuotaCore
	Waiting func(bool)
}

func (t downloadQuotaTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if t.Base == nil || t.Quota == nil {
		return nil, errors.New("Download quota transport is not configured")
	}
	response, e := t.Base.RoundTrip(request)
	if e != nil {
		return response, e
	}
	if request.Method != "HEAD" && response.Body != nil && response.Body != http.NoBody {
		response.Body = &downloadQuotaBody{source: response.Body, ctx: request.Context(), quota: t.Quota, remaining: response.ContentLength, closed: make(chan struct{}), waiting: t.Waiting}
	}
	return response, nil
}

type downloadQuotaBody struct {
	source     io.ReadCloser
	ctx        context.Context
	quota      *downloadQuotaCore
	remaining  int64
	closed     chan struct{}
	once       sync.Once
	closeError error
	waiting    func(bool)
}

func (b *downloadQuotaBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	select {
	case <-b.closed:
		return 0, io.ErrClosedPipe
	default:
	}
	if e := b.ctx.Err(); e != nil {
		return 0, e
	}
	if b.remaining == 0 {
		return 0, io.EOF
	}
	for {
		changed := b.quota.changeSignal()
		want := int64(len(p))
		if want > 32768 {
			want = 32768
		}
		if b.remaining >= 0 && want > b.remaining {
			want = b.remaining
		}
		ticket, until, e := b.quota.reserve(time.Now(), want)
		if e != nil {
			return 0, e
		}
		if ticket.ID != "" {
			return b.readReserved(p, ticket)
		}

		if b.waiting != nil {
			b.waiting(true)
		}
		timer := time.NewTimer(time.Until(until))
		var waitError error
		select {
		case <-b.ctx.Done():
			waitError = b.ctx.Err()
		case <-b.closed:
			waitError = io.ErrClosedPipe
		case <-changed:
		case <-timer.C:
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		if b.waiting != nil {
			b.waiting(false)
		}
		if waitError != nil {
			return 0, waitError
		}
	}
}
func (b *downloadQuotaBody) Close() error {
	b.once.Do(func() { close(b.closed); b.closeError = b.source.Close() })
	return b.closeError
}

// If an underlying Reader panics or violates the Reader contract, release the
// ticket while keeping its full conservative charge. Never invent a refund.
func (b *downloadQuotaBody) readReserved(p []byte, ticket downloadQuotaTicket) (n int, result error) {
	finished := false
	defer func() {
		if !finished {
			_ = b.quota.finish(ticket, ticket.Bytes)
		}
	}()
	n, result = b.source.Read(p[:int(ticket.Bytes)])
	if n < 0 || int64(n) > ticket.Bytes {
		return 0, errors.New("Invalid download quota body read")
	}
	if b.remaining >= 0 {
		b.remaining -= int64(n)
	}
	e := b.quota.finish(ticket, int64(n))
	finished = true
	if e != nil {
		return n, e
	}
	return n, result
}

func (t downloadQuotaTransport) CloseIdleConnections() {
	if closer, ok := t.Base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// App hook remains inert until a future validated policy workflow installs a
// core. Metadata/ZIP/video-tool clients are deliberately not routed here yet.
func (a *App) downloadClientForProxy(proxy DownloadProxy, j *Job) *http.Client {
	client := a.transferClientFor(proxy)
	if j != nil && j.PortablePublicOnly {
		client.CloseIdleConnections()
		client = portablePlanClient()
	}
	if j != nil && j.CredentialID != "" {
		client = a.credentialedDownloadClient(client, j.CredentialID)
	}
	return a.attachDownloadQuota(client, j)
}

func (a *App) attachDownloadQuota(client *http.Client, j *Job) *http.Client {
	a.mu.Lock()
	quota := a.downloadQuota
	fault := a.downloadQuotaCommitError
	if a.state.DownloadQuota != nil {
		if !a.state.DownloadQuota.Enabled {
			quota = nil
		} else if a.downloadQuotaError != nil {
			fault = a.downloadQuotaError
		} else if quota == nil {
			fault = errors.New("Download quota ledger is unavailable; review quota recovery")
		}
	}
	a.mu.Unlock()
	if fault != nil {
		client.Transport = proxyFailureTransport{fault}
		return client
	}
	if quota != nil {
		client.Transport = downloadQuotaTransport{Base: client.Transport, Quota: quota, Waiting: func(wait bool) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if wait {
				j.QuotaWaiting++
			} else if j.QuotaWaiting > 0 {
				j.QuotaWaiting--
			}
		}}
	}
	return client
}
