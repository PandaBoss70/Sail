package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

func (a *App) grabberAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+a.host {
		http.Error(w, "Grabber requires the local Sail page", 403)
		return
	}
	var q struct {
		Action, URL, Token, Include, Exclude, Name, ID, Credential string
		Depth, Pages, Candidates                                   int
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 10000))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		http.Error(w, "Invalid Grabber request", 400)
		return
	}
	var extra interface{}
	if d.Decode(&extra) != io.EOF {
		http.Error(w, "Invalid Grabber request", 400)
		return
	}
	switch q.Action {
	case "project-list", "project-save", "project-delete", "project-snapshot-save", "project-snapshot-clear", "project-compare":
		a.grabberProjectAPI(w, q.Action, q.ID, q.Name, q.URL, q.Include, q.Exclude, q.Token, q.Depth)
		return
	case "prepare":
		scope, e := newGrabberScope(q.URL, q.Depth, q.Pages, q.Candidates)
		if e != nil {
			http.Error(w, "Grabber scope requires review", 400)
			return
		}
		now := time.Now()
		token, e := a.grabber.prepare(scope, now)
		if e != nil {
			http.Error(w, "Grabber scan is already running", 400)
			return
		}
		_, _, _, expires, ok := a.grabber.authorizedView(token, now)
		if !ok {
			http.Error(w, "Grabber review expired or changed", 400)
			return
		}
		if q.Credential != "" {
			if a.grabberCredentialTooShort(q.Credential) {
				http.Error(w, "This saved login has a password under 4 bytes and cannot be used for scans. Remove it and save it again with a longer password.", 400)
				return
			}
			label, found := a.grabberCredentialLabel(scope, q.Credential)
			if !found || !a.grabber.bindCredential(token, q.Credential, label) {
				http.Error(w, "Saved login does not match this https site", 400)
				return
			}
		}
		jsonOut(w, map[string]interface{}{"Token": token, "Scope": scope, "Expires": expires, "UsesSavedLogin": q.Credential != "", "Login": a.grabber.loginLabelFor(token)})
		return
	case "run":
		credentialID := a.grabber.credentialFor(q.Token)
		create := newGrabberSession
		if credentialID != "" {
			store := a.credentialStore()
			create = func(scope sailGrabberScope) (*sailGrabberSession, error) {
				s, e := newGrabberSession(scope)
				if e != nil {
					return nil, e
				}
				if e := s.useCredential(store, credentialID); e != nil {
					s.close()
					return nil, e
				}
				return s, nil
			}
		}
		e := a.grabber.run(r.Context(), q.Token, time.Now(), create)
		if e != nil {
			http.Error(w, "Grabber scan stopped; review its status and partial findings", 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "status":
		result, running, failed, expires, ok := a.grabber.authorizedView(q.Token, time.Now())
		if !ok {
			http.Error(w, "Grabber review expired or changed", 400)
			return
		}
		jsonOut(w, map[string]interface{}{"Result": result, "Running": running, "Failed": failed, "Expires": expires, "Login": a.grabber.loginLabelFor(q.Token)})
		return
	case "select-filenames":
		result, running, _, expires, ok := a.grabber.authorizedView(q.Token, time.Now())
		if !ok {
			http.Error(w, "Grabber review expired or changed", 400)
			return
		}
		if running {
			http.Error(w, "Grabber scan is already running", 400)
			return
		}
		filter, e := newGrabberFilter(q.Include, q.Exclude, 0, 0)
		if e != nil {
			http.Error(w, "Grabber filename filters require review", 400)
			return
		}
		urls := make([]string, 0)
		for _, link := range result.Links {
			if filter.accept(link.URL, 0, false) {
				urls = append(urls, link.URL)
			}
		}
		jsonOut(w, map[string]interface{}{"URLs": urls, "Expires": expires})
		return
	case "cancel", "clear":
		if !a.grabber.act(q.Token, time.Now(), q.Action == "clear") {
			http.Error(w, "Grabber review expired or changed", 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	default:
		http.Error(w, "Invalid Grabber request", 400)
	}
}

// grabberCredentialLabel checks that a saved login exists for exactly this scan's https origin and returns the
// "user @ origin" label shown in the review.
func (a *App) grabberCredentialLabel(scope sailGrabberScope, id string) (string, bool) {
	store := a.credentialStore()
	if !store.available() || !strings.HasPrefix(scope.Origin, "https://") {
		return "", false
	}
	logins, e := store.List()
	if e != nil {
		return "", false
	}
	for _, l := range logins {
		if l.ID == id && l.Origin == scope.Origin {
			return l.Username + " @ " + l.Origin, true
		}
	}
	return "", false
}

func (a *App) grabberCredentialOK(scope sailGrabberScope, id string) bool {
	_, ok := a.grabberCredentialLabel(scope, id)
	return ok
}

// grabberCredentialTooShort is true when the saved password is under 4 characters. Such a secret cannot be kept
// out of findings by matching, so a scan refuses to use it.
func (a *App) grabberCredentialTooShort(id string) bool {
	_, secret, e := a.credentialStore().open(id)
	return e == nil && len(secret) < 4
}
