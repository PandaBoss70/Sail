package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Explicit separate-copy publication only. Never replaces a destination,
// modifies the original member, promotes a baseline or starts a queue.
// Caller must obtain exact destination review before this helper is exposed.
type sailSyncCandidatePublication struct {
	Final, SHA256 string
	Size          int64
}

func readSyncCandidatePublicationRecord(stage *os.Root, id string) (syncCandidateStageJournal, error) {
	var record syncCandidateStageJournal
	bad := errors.New("Synchronization retained candidate needs fresh review")
	if _, e := stage.Lstat("failed-retained.json"); !os.IsNotExist(e) {
		return record, bad
	}
	info, e := stage.Lstat("verified-bytes-needs-review.json")
	if e != nil || !info.Mode().IsRegular() || info.Size() > 32768 {
		return record, bad
	}
	f, e := stage.Open("verified-bytes-needs-review.json")
	if e != nil {
		return record, bad
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 32769))
	if e != nil || len(raw) > 32768 {
		return record, bad
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var extra interface{}
	if d.Decode(&record) != nil || d.Decode(&extra) != io.EOF || record.Version != 1 || record.ID != id || record.Status != "verified-bytes-needs-review" || record.MemberID == "" || record.MemberToken == "" || !validSyncBaseline(record.Baseline.Local) || !validSyncIdentity(record.Expected) || record.Size != record.Expected.Size || record.Created.IsZero() {
		return record, bad
	}
	digest, e := hex.DecodeString(record.SHA256)
	if e != nil || len(digest) != 32 || hex.EncodeToString(digest) != record.SHA256 {
		return record, bad
	}
	policy, e := planSailSyncTransfer(record.Baseline.Source, record.Baseline.Policy.UserAgent, record.Baseline.Policy.Referrer, record.Baseline.Policy.Proxy)
	if e != nil || policy.Policy != record.Baseline.Policy || (policy.Policy.Proxy.Mode == "environment" || policy.Policy.Proxy.Mode == "system") {
		return record, bad
	}
	return record, nil
}
func syncCandidateDigestFile(ctx context.Context, f *os.File) (string, int64, error) {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return "", 0, e
	}
	h := sha256.New()
	n, e := io.Copy(h, &contextFileReader{ctx: ctx, r: f})
	return hex.EncodeToString(h.Sum(nil)), n, e
}
func (a *App) publishSeparateSyncCandidate(ctx context.Context, id, expectedRecord, folder, name string) (sailSyncCandidatePublication, error) {
	var out sailSyncCandidatePublication
	bad := errors.New("Separate candidate publication requires fresh review; existing files were kept")
	if !supportsSyncCandidateCopy() {
		return out, errors.New("Separate copy publication is unavailable until native no-replace directory binding is verified")
	}
	if validateDynamicPlainPath(folder) != nil || dynamicPathsOverlap(a.dir, folder) {
		return out, bad
	}
	if !validSyncStageID(id) || !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || name == "" || safeName(name) != name || filepath.Base(name) != name {
		return out, bad
	}
	syncCandidateAllocationMu.Lock()
	defer syncCandidateAllocationMu.Unlock()
	a.mu.Lock()
	busy := len(a.syncChecks) > 0 || a.closing
	a.mu.Unlock()
	if busy {
		return out, bad
	}
	appRoot, e := os.OpenRoot(a.dir)
	if e != nil {
		return out, bad
	}
	defer appRoot.Close()
	info, e := appRoot.Lstat(id)
	if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return out, bad
	}
	stage, e := appRoot.OpenRoot(id)
	if e != nil {
		return out, bad
	}
	defer stage.Close()
	record, e := readSyncCandidatePublicationRecord(stage, id)
	if e != nil || expectedRecord == "" || settingsToken(record) != expectedRecord {
		return out, bad
	}
	a.mu.Lock()
	var member *Job
	for _, j := range a.state.Jobs {
		if j.ID == record.MemberID {
			member = j
			break
		}
	}
	baseline, present := a.state.SyncEvidence[record.MemberID]
	if member == nil || !present || settingsToken(baseline) != settingsToken(record.Baseline) || member.Status != "complete" || !member.SyncCaptureRequested || record.PublicationMemberToken == "" || syncMemberToken(member, baseline) != record.PublicationMemberToken {
		a.mu.Unlock()
		return out, bad
	}
	memberToken := syncMemberToken(member, baseline)
	a.mu.Unlock()
	if e = verifySailSyncBaseline(ctx, record.Baseline.Local); e != nil {
		return out, bad
	}
	dataInfo, e := stage.Lstat("candidate.data")
	if e != nil || !dataInfo.Mode().IsRegular() || dataInfo.Size() != record.Size {
		return out, bad
	}
	data, e := stage.Open("candidate.data")
	if e != nil {
		return out, bad
	}
	defer data.Close()
	opened, e := data.Stat()
	if e != nil || !os.SameFile(dataInfo, opened) {
		return out, bad
	}
	sum, n, e := syncCandidateDigestFile(ctx, data)
	if e != nil || sum != record.SHA256 || n != record.Size {
		return out, bad
	}
	client := transferClientForProxy(record.Baseline.Policy.Proxy)
	defer client.CloseIdleConnections()
	probe, e := probeSailSyncRepresentation(ctx, client, record.Baseline.Source, record.Baseline.Policy.UserAgent, record.Baseline.Policy.Referrer)
	if e != nil || probe.Identity != record.Expected || probe.Representation != record.Baseline.Representation {
		return out, bad
	}
	if e = verifySailSyncBaseline(ctx, record.Baseline.Local); e != nil {
		return out, bad
	}
	if e = ensureDynamicSpace(folder, uint64(record.Size)+(16<<20)); e != nil {
		return out, errors.New("Separate candidate destination has insufficient or unknown free space")
	}
	if validateDynamicPlainPath(folder) != nil || validateDynamicPlainPath(a.dir) != nil {
		return out, bad
	}
	destination, e := os.OpenRoot(folder)
	if e != nil {
		return out, bad
	}
	defer destination.Close()
	destinationInfo, err := destination.Stat(".")
	if err != nil {
		return out, bad
	}
	privateInfo, err := appRoot.Stat(".")
	if err != nil {
		return out, bad
	}
	// Identity walk catches alternate names for the private root in either ancestry.
	for _, pair := range []struct {
		path      string
		forbidden os.FileInfo
	}{{folder, privateInfo}, {a.dir, destinationInfo}} {
		for current := pair.path; ; current = filepath.Dir(current) {
			st, err := os.Stat(current)
			if err != nil || os.SameFile(st, pair.forbidden) {
				return out, bad
			}
			if filepath.Dir(current) == current {
				break
			}
		}
	}
	if _, e = destination.Lstat(name); !os.IsNotExist(e) {
		return out, bad
	}
	count, e := a.countSyncCandidateCopyRecords(ctx)
	if e != nil || count >= 100 {
		return out, errors.New("Separate copy record limit reached; inspect tracked copies before another publication")
	}
	a.mu.Lock()
	currentBefore, okBefore := a.state.SyncEvidence[record.MemberID]
	validBefore := okBefore && syncMemberToken(member, currentBefore) == memberToken && !a.closing && ctx.Err() == nil
	a.mu.Unlock()
	if !validBefore {
		return out, bad
	}
	copyID := randomID(16)
	temp := ".sail-candidate-copy-" + copyID
	journal := syncCandidateCopyJournal{Version: 1, ID: copyID, StageID: id, Folder: folder, Temporary: temp, Final: name, Status: "copy-may-be-partial", SHA256: record.SHA256, Size: record.Size}
	journalFile, e := appRoot.OpenFile("sync-copy-"+copyID+".json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return out, bad
	}
	encoded, _ := json.Marshal(journal)
	_, e = journalFile.Write(encoded)
	if e == nil {
		e = journalFile.Sync()
	}
	closeErr := journalFile.Close()
	if e != nil || closeErr != nil {
		return out, bad
	}
	copyFile, e := destination.OpenFile(temp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return out, bad
	}
	defer copyFile.Close()
	// Failure preserves the private stage and this uniquely named destination
	// partial. Never delete by path on an uncertain failure or crash.
	if _, e = data.Seek(0, io.SeekStart); e != nil {
		return out, errors.New("Separate copy failed; tracked destination partial may remain")
	}
	if _, e = io.Copy(copyFile, &contextFileReader{ctx: ctx, r: io.LimitReader(data, record.Size+1)}); e != nil {
		return out, errors.New("Separate copy failed; original and retained stage were kept, destination partial may remain")
	}
	if e = copyFile.Sync(); e != nil {
		return out, errors.New("Separate copy failed; tracked destination partial may remain")
	}
	sum, n, e = syncCandidateDigestFile(ctx, copyFile)
	if e != nil || sum != record.SHA256 || n != record.Size {
		return out, bad
	}
	if e = verifySailSyncBaseline(ctx, record.Baseline.Local); e != nil {
		return out, errors.New("Separate copy not committed; original changed and tracked partial remains")
	}
	finalProbe, probeErr := probeSailSyncRepresentation(ctx, client, record.Baseline.Source, record.Baseline.Policy.UserAgent, record.Baseline.Policy.Referrer)
	if probeErr != nil || finalProbe.Identity != record.Expected || finalProbe.Representation != record.Baseline.Representation {
		return out, errors.New("Separate copy not committed; source changed and tracked partial remains")
	}
	// This is still not an atomic lock on original bytes versus commit. Verify
	// after the final network probe, as close to commit as this read-only model permits.
	if e = verifySailSyncBaseline(ctx, record.Baseline.Local); e != nil {
		return out, errors.New("Separate copy not committed; original changed and tracked partial remains")
	}
	// Recheck the selected directory path against its anchored identity. The
	// native commit uses that same directory handle and never replaces a name.
	if validateDynamicPlainPath(folder) != nil {
		return out, errors.New("Separate copy not committed; tracked destination partial remains")
	}
	currentDir, e := os.Stat(folder)
	if e != nil || !os.SameFile(currentDir, destinationInfo) {
		return out, errors.New("Separate copy not committed; selected destination changed")
	}
	if e = copyFile.Close(); e != nil {
		return out, errors.New("Separate copy not committed; tracked destination partial remains")
	}
	a.mu.Lock()
	currentBaseline, present := a.state.SyncEvidence[record.MemberID]
	memberPresent := false
	for _, j := range a.state.Jobs {
		if j == member {
			memberPresent = true
			break
		}
	}
	if a.closing || ctx.Err() != nil || !present || !memberPresent || syncMemberToken(member, currentBaseline) != memberToken {
		a.mu.Unlock()
		return out, errors.New("Separate copy not committed; tracked destination partial remains")
	}
	e = commitSyncCandidateCopy(destination, temp, name)
	a.mu.Unlock()
	if e != nil {
		return out, errors.New("Separate copy not committed; destination exists or no-replace move failed, tracked partial may remain")
	}
	out = sailSyncCandidatePublication{Final: filepath.Join(folder, name), SHA256: sum, Size: n}
	// The pre-write record remains conservative after success. Explicit recovery
	// must reconcile temporary/final hashes and identities, never rerun blindly.
	directory, e := destination.Open(".")
	if e == nil {
		e = directory.Sync()
		directory.Close()
	}
	if e != nil {
		return out, errors.New("Separate copy is visible but directory durability is unconfirmed")
	}
	return out, nil
}
