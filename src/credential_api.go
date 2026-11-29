package main

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
)

// credentialAPI manages saved logins for the local Sail page only. It never
// returns or logs a secret. Saved logins are not yet used by any download or
// Grabber request; the credentialStore.Client wiring is a separate step.
func (a *App) credentialAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+a.host {
		http.Error(w, "Saved logins require the local Sail page", 403)
		return
	}
	var q struct {
		Action, URL, User, Secret, ID, Confirm string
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
	store := a.credentialStore()
	if !store.available() {
		http.Error(w, "Saved logins are available only on Windows", 501)
		return
	}
	switch q.Action {
	case "list":
		if store.FileDamaged() {
			jsonOut(w, map[string]interface{}{"Logins": []credentialView{}, "Damaged": 0, "FileDamaged": true, "ManualRecovery": store.NeedsManualRecovery()})
			return
		}
		v, e := store.List()
		if e != nil {
			http.Error(w, "Saved logins could not be changed", 500)
			return
		}
		n, _ := store.Damaged()
		jsonOut(w, map[string]interface{}{"Logins": v, "Damaged": n})
	case "add":
		if len(secret) < 4 {
			http.Error(w, "The password must be at least 4 bytes long (4 letters or digits; other characters can count as more than one byte) so it can be kept out of scan results", 400)
			return
		}
		v, e := store.Add(q.URL, q.User, secret)
		if e != nil {
			http.Error(w, "Saved login was refused: check the https address, user and limits", 400)
			return
		}
		jsonOut(w, v)
	case "delete":
		if e := store.Delete(q.ID); e != nil {
			http.Error(w, "Saved logins could not be changed", 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
	case "reset-file":
		if q.Confirm != "reset-unreadable-file" {
			http.Error(w, "Saved logins could not be changed", 400)
			return
		}
		name, e := store.ResetDamagedFile()
		if e != nil {
			http.Error(w, "Saved logins could not be changed", 400)
			return
		}
		jsonOut(w, map[string]string{"MovedTo": name})
	case "remove-damaged":
		n, e := store.RemoveDamaged()
		if e != nil {
			http.Error(w, "Saved logins could not be changed", 500)
			return
		}
		jsonOut(w, map[string]int{"Removed": n})
	default:
		http.Error(w, "Invalid request", 400)
	}
}

// credentialDir is the private folder for saved logins.
func (a *App) credentialDir() string { return filepath.Join(a.dir, "credentials") }

// folderInsideCredentials reports whether a download or temporary folder would
// be the private saved-logins folder or inside it. Sail refuses such targets so
// downloads can never mix with, or be taken for, saved-login files.
func (a *App) folderInsideCredentials(folder string) bool {
	if strings.TrimSpace(folder) == "" {
		return false
	}
	return dynamicPathsOverlap(a.credentialDir(), folder) && func() bool {
		rel, e := filepath.Rel(filepath.Clean(a.credentialDir()), filepath.Clean(folder))
		if runtime.GOOS == "windows" {
			rel, e = filepath.Rel(strings.ToLower(filepath.Clean(a.credentialDir())), strings.ToLower(filepath.Clean(folder)))
		}
		return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}()
}

func (a *App) credentialStore() *credentialStore {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.credentials == nil {
		a.credentials = newCredentialStore(a.credentialDir(), osCredentialProtector{})
	}
	return a.credentials
}

func (a *App) proxyLoginStore() *proxyLoginStore {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.proxyLogins == nil {
		a.proxyLogins = newProxyLoginStore(a.credentialDir(), osCredentialProtector{})
	}
	return a.proxyLogins
}
