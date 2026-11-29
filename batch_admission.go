package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type BatchAdmissionEntry struct{ URL, Name string }
type BatchAdmissionReceipt struct {
	RequestID, Hash string
	IDs             []string
}

// Caller holds a.mu. Whole selection commits once, with no dispatcher start.
func (a *App) admitBatch(entries []BatchAdmissionEntry, queueID, folder, requestID string, browserOrigin ...bool) ([]string, error) {
	return a.admitBatchInternal(entries, queueID, folder, requestID, nil, false, browserOrigin...)
}
func (a *App) admitBatchInternal(entries []BatchAdmissionEntry, queueID, folder, requestID string, descriptions []string, portable bool, browserOrigin ...bool) ([]string, error) {
	return a.admitBatchCore(entries, queueID, folder, requestID, descriptions, portable, "", browserOrigin...)
}

// admitBatchWithLogin admits a batch whose every link uses one saved login. Caller holds a.mu. A batch sent from the
// browser never carries a login, and one link outside the login's exact https origin refuses the whole batch.
func (a *App) admitBatchWithLogin(entries []BatchAdmissionEntry, queueID, folder, requestID, credentialID string, browserOrigin bool) ([]string, error) {
	if credentialID != "" {
		if browserOrigin {
			return nil, errors.New("A saved login cannot be chosen for links sent from the browser")
		}
		for i, entry := range entries {
			// Origin is checked for every link; the password is decrypted once, with the first link.
			if e := a.checkDownloadCredentialOpen(entry.URL, credentialID, "", i == 0); e != nil {
				return nil, e
			}
		}
	}
	return a.admitBatchCore(entries, queueID, folder, requestID, nil, false, credentialID, browserOrigin)
}

func (a *App) admitBatchCore(entries []BatchAdmissionEntry, queueID, folder, requestID string, descriptions []string, portable bool, credentialID string, browserOrigin ...bool) ([]string, error) {
	if a.folderInsideCredentials(folder) {
		return nil, errors.New("Choose a folder outside Sail's private saved-logins folder")
	}
	usePermit := false
	if portable {
		plans := make([]portableSailDownloadPlan, len(entries))
		if len(descriptions) == len(entries) {
			for i, p := range entries {
				plans[i] = portableSailDownloadPlan{p.URL, p.Name, descriptions[i]}
			}
		}
		v, e := normalizePortablePlans(portableSailPlans{"Sail download plans", 1, plans})
		if e != nil {
			return nil, e
		}
		usePermit = a.portableAdmitPermit.matches(requestID, queueID, folder, len(entries), settingsToken(v.Plans))
		if usePermit {
			// Filesystem state was verified off-lock for these exact inputs.
			_, e = a.portablePlanMemoryChecks(v, queueID, folder)
		} else {
			e = a.validatePortablePlanAdmission(v, queueID, folder)
		}
		if e != nil {
			return nil, e
		}
	}
	if portable && len(descriptions) != len(entries) {
		return nil, errors.New("Invalid Sail download plans file")
	}
	if len(entries) == 0 || len(entries) > 1000 {
		return nil, errors.New("Choose from 1 to 1000 batch entries")
	}
	if requestID == "" || len(requestID) > 160 {
		return nil, errors.New("Invalid batch request ID")
	}
	fingerprintBytes, _ := json.Marshal(struct {
		Entries       []BatchAdmissionEntry
		Queue, Folder string
	}{entries, queueID, folder})
	if portable {
		fingerprintBytes, _ = json.Marshal(struct {
			Kind          string
			Entries       []BatchAdmissionEntry
			Descriptions  []string
			Queue, Folder string
		}{"Sail held plans v1", entries, descriptions, queueID, folder})
	}
	if credentialID != "" {
		// Only batches with a login add the login id, so receipts of older batches keep their fingerprints.
		fingerprintBytes, _ = json.Marshal(struct {
			Kind          string
			Entries       []BatchAdmissionEntry
			Queue, Folder string
			Credential    string
		}{"Sail batch with saved login v1", entries, queueID, folder, credentialID})
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(fingerprintBytes))
	for _, receipt := range a.state.BatchReceipts {
		if receipt.RequestID == requestID {
			if receipt.Hash != fingerprint {
				return nil, errors.New("Batch request already used with different entries")
			}
			return append([]string(nil), receipt.IDs...), nil
		}
	}
	if len(a.state.BatchReceipts) >= 10000 {
		return nil, errors.New("Batch admission history is full. Existing retries remain available")
	}
	var prior []string
	for _, j := range a.state.Jobs {
		if j.BatchRequestID == requestID {
			if j.BatchRequestHash != fingerprint {
				return nil, errors.New("Batch request already used with different entries")
			}
			prior = append(prior, j.ID)
		}
	}
	if len(prior) > 0 {
		// Older saved state has no durable receipt. Never recreate missing members.
		if len(prior) != len(entries) {
			return nil, errors.New("This older batch was changed. Inspect the download list before adding a new selection")
		}
		old := a.state.BatchReceipts
		a.state.BatchReceipts = append(append([]BatchAdmissionReceipt(nil), old...), BatchAdmissionReceipt{requestID, fingerprint, append([]string(nil), prior...)})
		if e := a.save(); e != nil {
			a.state.BatchReceipts = old
			return nil, e
		}
		return prior, nil
	}
	if len(a.state.Jobs)+len(entries) > 2000 {
		return nil, errors.New("Download list is full")
	}
	q := a.queueByID(queueID)
	if q == nil {
		return nil, errors.New("Queue not found")
	}
	folder = strings.TrimSpace(folder)
	if folder == "" {
		folder = q.Folder
	}
	if !filepath.IsAbs(folder) {
		return nil, errors.New("Choose an absolute destination folder")
	}
	used := map[string]bool{}
	for _, j := range a.state.Jobs {
		for _, path := range a.jobReservedDestinations(j) {
			used[strings.ToLower(filepath.Clean(path))] = true
		}
	}
	existingURLs := map[string]bool{}
	for _, j := range a.state.Jobs {
		if j.Status != "canceled" {
			existingURLs[j.URL] = true
		}
	}
	var jobs []*Job
	for _, entry := range entries {
		dup := existingURLs[entry.URL]
		if dup {
			// Only a plain batch may use the saved duplicate preference. Imported plans keep the refusal.
			mode := a.state.DuplicateLinks
			if portable {
				mode = "ask"
			}
			switch mode {
			case "skip":
				continue
			case "rename":
			default:
				return nil, errors.New("A batch URL already exists in the download list. Remove it from this review or use the existing entry")
			}
		}
		existingURLs[entry.URL] = true
		if e := ValidateSailListURL(entry.URL); e != nil {
			return nil, e
		}
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			u, _ := url.Parse(entry.URL)
			name, _ = url.PathUnescape(filepath.Base(u.Path))
		}
		name = safeName(name)
		if dup {
			// Add with a new name: pick the first numbered name that no job and no file uses.
			ext := filepath.Ext(name)
			if l := strings.ToLower(name); ext != "" && strings.HasSuffix(strings.TrimSuffix(l, strings.ToLower(ext)), ".tar") {
				ext = ".tar" + ext // keep a compound extension such as .tar.gz together
			}
			base := strings.TrimSuffix(name, ext)
			for n := 2; n < 10000; n++ {
				cand := fmt.Sprintf("%s (%d)%s", base, n, ext)
				ck := strings.ToLower(filepath.Clean(filepath.Join(folder, cand)))
				if used[ck] {
					continue
				}
				if _, e := os.Lstat(filepath.Join(folder, cand)); e == nil {
					continue
				} else if !os.IsNotExist(e) {
					return nil, e
				}
				name = cand
				break
			}
		}
		target := filepath.Join(folder, name)
		key := strings.ToLower(filepath.Clean(target))
		if used[key] {
			return nil, errors.New("Batch destinations collide. Edit filenames before adding")
		}
		used[key] = true
		if !usePermit {
			if _, e := os.Stat(target); e == nil {
				return nil, errors.New("A batch destination already exists. Edit filenames before adding")
			} else if !os.IsNotExist(e) {
				return nil, e
			}
		}
		id := randomID(8)
		if usePermit {
			id = a.portableAdmitPermit.IDs[len(jobs)]
		}
		jobs = append(jobs, &Job{ID: id, URL: entry.URL, Name: name, Folder: folder, QueueID: q.ID, Status: "queued", Decision: "queue", Total: -1, Source: "Sail batch", CredentialID: credentialID, BatchRequestID: requestID, BatchRequestHash: fingerprint, BatchHeld: true})
	}
	if portable && !usePermit {
		for _, j := range jobs {
			// An imported plan never owns pre-existing partial bytes, even if a random
			// ID collides with stale state. Refuse instead of adopting them as resume data.
			_, part := a.paths(j)
			if a.state.TemporaryFolder != "" {
				part = filepath.Join(a.state.TemporaryFolder, ".sail-"+j.ID+".part")
			}
			if _, e := os.Lstat(part); !os.IsNotExist(e) {
				return nil, errors.New("Imported plan partial path already exists; review destination")
			}
			matches, e := segmentFiles(part)
			if e != nil || len(matches) > 0 {
				return nil, errors.New("Imported plan partial path already exists; review destination")
			}
		}
	}
	for i, j := range jobs {
		if portable {
			j.Description = descriptions[i]
			j.PortablePublicOnly = true
			j.Source = "Sail imported plan"
		}
		if len(browserOrigin) == 0 || !browserOrigin[0] {
			j.UserAgent = manualUserAgent(a.state.ManualUserAgent)
		}
		j.PreserveServerDate = a.state.PreserveServerDate
		j.Proxy = a.state.DownloadProxy
		if portable {
			j.Proxy = DownloadProxy{Mode: "direct"}
		}
		j.TempFolder = a.state.TemporaryFolder
		a.suggestJobCategory(j, false)
	}
	rollback := a.stateRollback()
	if len(jobs) == 0 {
		// Every link was already in the list and the saved preference skips them: nothing is added.
		return []string{}, nil
	}
	a.state.Jobs = append(a.state.Jobs, jobs...)
	ids := make([]string, len(jobs))
	for i, j := range jobs {
		ids[i] = j.ID
	}
	a.state.BatchReceipts = append(append([]BatchAdmissionReceipt(nil), a.state.BatchReceipts...), BatchAdmissionReceipt{requestID, fingerprint, append([]string(nil), ids...)})
	if e := a.save(); e != nil {
		rollback()
		return nil, e
	}
	return ids, nil
}
