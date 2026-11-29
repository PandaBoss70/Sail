package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// proxyLoginAPI manages proxy logins for the local Sail page only. It never
// returns, logs or echoes a password, and error text never carries request
// fields. Proxy logins live in their own sealed file, apart from site logins.
func (a *App) proxyLoginAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+a.host {
		http.Error(w, "Proxy logins require the local Sail page", 403)
		return
	}
	var q struct {
		Action, URL, User, Secret, ID string
		AllowRemote                   bool
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 10000))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	var extra interface{}
	if d.Decode(&extra) != io.EOF {
		http.Error(w, "Invalid request", 400)
		return
	}
	secret := []byte(q.Secret)
	q.Secret = ""
	defer func() {
		for i := range secret {
			secret[i] = 0
		}
	}()
	store := a.proxyLoginStore()
	if !proxyLoginEnabled {
		http.Error(w, errProxyLoginOff.Error(), 403)
		return
	}
	if !store.available() {
		http.Error(w, "Proxy logins are available only on Windows", 501)
		return
	}
	switch q.Action {
	case "list":
		v, e := store.List()
		if e != nil {
			http.Error(w, "Proxy logins could not be read", 500)
			return
		}
		jsonOut(w, map[string]interface{}{"Logins": v})
	case "add":
		if len(secret) < 1 {
			http.Error(w, "Enter the proxy password", 400)
			return
		}
		v, e := store.Add(q.URL, q.User, secret, q.AllowRemote)
		if e != nil {
			if errors.Is(e, errProxyLoginRemote) {
				http.Error(w, errProxyLoginRemote.Error(), 400)
				return
			}
			http.Error(w, "Proxy login was refused: check the proxy address, user and limits", 400)
			return
		}
		jsonOut(w, v)
	case "delete":
		// The saved proxy setting and the delete are decided together under a.mu, so a login cannot be removed
		// while the saved proxy still names it, and a save cannot bind it in between.
		a.mu.Lock()
		inUse := a.proxyLoginInUse(q.ID)
		var e error
		if inUse == "" {
			e = a.proxyLoginStoreHeld().Delete(q.ID)
		}
		a.mu.Unlock()
		if inUse != "" {
			if inUse == "job" {
				http.Error(w, errProxyLoginInUseByJob.Error(), 409)
				return
			}
			http.Error(w, errProxyLoginInUse.Error(), 409)
			return
		}
		if e != nil {
			http.Error(w, "Proxy logins could not be changed", 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	default:
		http.Error(w, "Invalid request", 400)
	}
}

var errProxyLoginInUseByJob = errors.New("A download that can still run uses this proxy login. Finish or cancel it first.")

var errProxyLoginInUse = errors.New("This proxy login is used by your saved proxy settings. Choose No login, press Apply, then delete it.")

// proxyLoginInUse says what still names this login: "setting" for the saved proxy setting, "job" for a download that
// can still run, "" for nothing. Caller holds a.mu. Complete and canceled jobs keep their old snapshot and do not
// block; a canceled job that is later restarted fails closed with the missing-login error and sends nothing.
func (a *App) proxyLoginInUse(id string) string {
	if id == "" {
		return ""
	}
	named := func(p DownloadProxy) bool { return p.CredentialID == id || p.HTTPSCredentialID == id }
	if named(a.state.DownloadProxy) {
		return "setting"
	}
	for _, j := range a.state.Jobs {
		if j.Status != "complete" && j.Status != "canceled" && named(j.Proxy) {
			return "job"
		}
	}
	return ""
}

// proxyLoginSelection tells the local page which saved logins the saved proxy uses, so its pickers show them and Apply
// does not silently drop them. The extension never receives it. Caller holds a.mu.
func proxyLoginSelection(p DownloadProxy, extensionOrigin bool) map[string]string {
	if extensionOrigin || !proxyLoginEnabled {
		return map[string]string{}
	}
	return map[string]string{"url": p.CredentialID, "https": p.HTTPSCredentialID}
}
