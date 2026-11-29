package main

import (
	"errors"
	"net/http"
	"net/url"
)

var errDownloadLoginRedirect = errors.New("The server redirected to another address. A saved login is only sent to its own https site, so the download was stopped. Save the final link without the login, or use a login for that site.")

// credentialStoreHeld is credentialStore for callers that already hold a.mu (the API handlers do).
func (a *App) credentialStoreHeld() *credentialStore {
	if a.credentials == nil {
		a.credentials = newCredentialStore(a.credentialDir(), osCredentialProtector{})
	}
	return a.credentials
}

// checkDownloadCredential validates a saved-login choice when a direct download is added. Browser handoffs never
// carry one: a page cannot pick a login for Sail. The caller holds a.mu.
func (a *App) checkDownloadCredential(rawURL, id, requestID string) error {
	return a.checkDownloadCredentialOpen(rawURL, id, requestID, true)
}

// checkDownloadCredentialOpen is checkDownloadCredential with the secret-length check optional, so a batch decrypts
// the saved password once for its admission instead of once per link. Nothing is cached after the call.
func (a *App) checkDownloadCredentialOpen(rawURL, id, requestID string, openSecret bool) error {
	if requestID != "" {
		return errors.New("A saved login cannot be chosen for a download sent from the browser")
	}
	store := a.credentialStoreHeld()
	if !store.available() {
		return errCredentialUnavailable
	}
	origin, e := credentialOrigin(rawURL)
	if e != nil {
		return e
	}
	logins, e := store.List()
	if e != nil {
		return e
	}
	for _, l := range logins {
		if l.ID == id && l.Origin == origin {
			if !openSecret {
				return nil
			}
			if _, secret, e := store.open(id); e != nil || len(secret) < 4 {
				return errors.New("This saved login has a password under 4 bytes and cannot be used. Remove it and save it again with a longer password.")
			}
			return nil
		}
	}
	return errors.New("Saved login does not match this https site")
}

// credentialedDownloadClient wraps a download client so every request carries the login for its exact origin.
// The login is read again per request; a deleted login stops the download. A redirect to any other origin is refused.
// If the store cannot supply the login, requests fail instead of going out without it.
func (a *App) credentialedDownloadClient(base *http.Client, id string) *http.Client {
	store := a.credentialStore()
	cl, _, e := store.Client(id, base)
	if e != nil {
		failing := *base
		failing.Transport = proxyFailureTransport{e}
		return &failing
	}
	cl.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && !credentialRedirectAllowed(via[len(via)-1].URL, req.URL) {
			return errDownloadLoginRedirect
		}
		return downloadRedirect(req, via)
	}
	return cl
}

// transferErrorFor removes the query, fragment and any user info from the address inside a request error of a
// download that uses a saved login. A redirect target can carry a one-use or signed token, and the error text is
// stored and shown. Jobs without a login keep their existing error text.
func transferErrorFor(j *Job, e error) error {
	e = proxyRefusalError(e)
	if e == nil || j == nil || j.CredentialID == "" {
		return e
	}
	var ue *url.Error
	if !errors.As(e, &ue) {
		return e
	}
	clean := *ue
	if u, err := url.Parse(ue.URL); err == nil {
		u.User, u.RawQuery, u.Fragment, u.ForceQuery = nil, "", "", false
		clean.URL = u.String()
	} else {
		clean.URL = "(address hidden)"
	}
	return &clean
}

// proxyLoginStoreHeld is proxyLoginStore for a caller that already holds a.mu.
func (a *App) proxyLoginStoreHeld() *proxyLoginStore {
	if a.proxyLogins == nil {
		a.proxyLogins = newProxyLoginStore(a.credentialDir(), osCredentialProtector{})
	}
	return a.proxyLogins
}
