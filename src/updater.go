package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The installing part of the updater. Everything it writes is logged under [UPDATER].
//
// Order of an update: the user checked for updates, chose Download, the ZIP was verified (selfupdate.go). Then, only when the
// user presses Install and restart: the ZIP is checked again, unpacked into a staging folder next to Sail.exe, running
// downloads are paused and remembered, and a short-lived helper (a copy of the NEW Sail.exe) is started with the old Sail's
// process id. Sail exits. The helper waits for that process to end, renames the old files to *.old, moves the new files in,
// starts the new Sail and waits for it to report that it is listening. If it does not, the helper puts the old files back
// and starts the old Sail again. SailData and the download folders are never touched. The helper is not resident: it ends
// when the swap is done.

const (
	updaterHelperFlag = "--sail-apply-update"
	updaterAfterFlag  = "--sail-after-update"
	updaterStageName  = "Sail-update-staging"
	updaterMaxFile    = 300 << 20
	updaterMaxTotal   = 600 << 20
)

// Top-level entries an update package may contain. Anything else is refused, so a package cannot place files elsewhere.
var updaterAllowed = map[string]bool{
	"Sail.exe": true, "Browser-Extension": true, "CHANGELOG.md": true, "README.md": true, "INSTALL-AND-CONNECT.md": true,
	"LICENSE": true, "THIRD_PARTY.md": true, "SOURCE-OFFER.txt": true, "SECURITY.md": true, "sail-portable.txt": true,
}

func updaterDir(dataDir string) string { return filepath.Join(dataDir, "updates") }

// updaterExtract unpacks the update ZIP into stage. The ZIP has one top-level folder, which is removed.
func updaterExtract(zipPath, stage string) error {
	zr, e := zip.OpenReader(zipPath)
	if e != nil {
		return e
	}
	defer zr.Close()
	os.RemoveAll(stage)
	if e := os.MkdirAll(stage, 0755); e != nil {
		return e
	}
	var total int64
	sawExe := false
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		parts := strings.Split(strings.Trim(name, "/"), "/")
		if len(parts) < 2 {
			if f.FileInfo().IsDir() {
				continue
			}
			return errors.New("The update package has an unexpected layout.")
		}
		rel := parts[1:]
		for _, p := range rel {
			if p == "" || p == "." || p == ".." || strings.ContainsAny(p, ":") {
				return errors.New("The update package contains an unsafe path.")
			}
		}
		if !updaterAllowed[rel[0]] {
			return errors.New("The update package contains a file Sail does not expect: " + rel[0])
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return errors.New("The update package contains a link.")
		}
		target := filepath.Join(append([]string{stage}, rel...)...)
		if f.FileInfo().IsDir() {
			if e := os.MkdirAll(target, 0755); e != nil {
				return e
			}
			continue
		}
		if len(rel) > 1 && rel[0] != "Browser-Extension" {
			return errors.New("The update package contains an unexpected folder.")
		}
		if f.UncompressedSize64 > updaterMaxFile {
			return errors.New("The update package contains a file that is too large.")
		}
		total += int64(f.UncompressedSize64)
		if total > updaterMaxTotal {
			return errors.New("The update package is too large.")
		}
		if e := os.MkdirAll(filepath.Dir(target), 0755); e != nil {
			return e
		}
		rc, e := f.Open()
		if e != nil {
			return e
		}
		out, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
		if e != nil {
			rc.Close()
			return e
		}
		n, ce := io.Copy(out, io.LimitReader(rc, updaterMaxFile+1))
		rc.Close()
		if se := out.Close(); ce == nil {
			ce = se
		}
		if ce != nil {
			return ce
		}
		if n != int64(f.UncompressedSize64) {
			return errors.New("The update package is damaged.")
		}
		if len(rel) == 1 && rel[0] == "Sail.exe" {
			sawExe = true
		}
	}
	if !sawExe {
		return errors.New("The update package has no Sail.exe.")
	}
	b, e := os.ReadFile(filepath.Join(stage, "Sail.exe"))
	if e != nil || len(b) < 1<<20 || b[0] != 'M' || b[1] != 'Z' {
		if len(b) < 1<<20 && !updaterTestMode {
			return errors.New("The update package holds an invalid Sail.exe.")
		}
		if !updaterTestMode && (len(b) < 2 || b[0] != 'M' || b[1] != 'Z') {
			return errors.New("The update package holds an invalid Sail.exe.")
		}
	}
	return nil
}

// updaterTestMode lets tests use a small fake program instead of a real Windows executable.
var updaterTestMode = false

type updaterPlan struct {
	PID        int    `json:"pid"`
	ProgramDir string `json:"programDir"`
	Stage      string `json:"stage"`
	DataDir    string `json:"dataDir"`
	Token      string `json:"token"`
	From       string `json:"from"`
	To         string `json:"to"`
}

type updaterResult struct {
	Kind    string `json:"kind"` // "rolledback"
	Reason  string `json:"reason"`
	From    string `json:"from"`
	To      string `json:"to"`
	Written int64  `json:"written"`
}

type updaterPending struct {
	From              string `json:"from"`
	To                string `json:"to"`
	Token             string `json:"token"`
	ExtensionReplaced bool   `json:"extensionReplaced"`
}

func writeJSONFile(path string, v interface{}) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	tmp := path + ".tmp"
	if e = os.WriteFile(tmp, b, 0600); e != nil {
		return e
	}
	return os.Rename(tmp, path)
}

// Pauses between checks, shortened by tests.
var (
	updaterWaitExit  = 40 * time.Second
	updaterWaitStart = 45 * time.Second
	updaterPoll      = 200 * time.Millisecond
)

// updaterApply is the helper. It returns the final message for the log.
func updaterApply(p updaterPlan) (err error) {
	logf := func(format string, args ...interface{}) { sailLogC("UPDATER", "helper: "+format, args...) }
	udir := updaterDir(p.DataDir)
	os.MkdirAll(udir, 0700)
	logf("started for %s -> %s, waiting for Sail (pid %d) to close", p.From, p.To, p.PID)
	deadline := time.Now().Add(updaterWaitExit)
	for updaterProcessAlive(p.PID) {
		if time.Now().After(deadline) {
			logf("the old Sail did not close within %s; nothing was changed", updaterWaitExit)
			return errors.New("the old Sail did not close")
		}
		time.Sleep(updaterPoll)
	}
	names := []string{}
	ents, e := os.ReadDir(p.Stage)
	if e != nil {
		logf("staging folder unreadable: %v", e)
		return e
	}
	for _, en := range ents {
		if updaterAllowed[en.Name()] && en.Name() != "sail-portable.txt" {
			names = append(names, en.Name())
		}
	}
	extReplaced := false
	for _, n := range names {
		if n == "Browser-Extension" {
			extReplaced = true
		}
	}
	// Swap: old -> name.old, new -> name. Remembered so every step can be undone.
	type step struct {
		name   string
		hadOld bool
	}
	var done []step
	rollback := func(reason string) {
		logf("rolling back: %s", reason)
		for i := len(done) - 1; i >= 0; i-- {
			s := done[i]
			cur := filepath.Join(p.ProgramDir, s.name)
			os.RemoveAll(cur + ".failed")
			if _, e := os.Lstat(cur); e == nil {
				if e := os.Rename(cur, cur+".failed"); e != nil {
					logf("could not move the new %s aside: %v", s.name, e)
				}
			}
			if s.hadOld {
				if e := os.Rename(cur+".old", cur); e != nil {
					logf("could not restore %s: %v", s.name, e)
				}
			}
		}
		for _, s := range done {
			os.RemoveAll(filepath.Join(p.ProgramDir, s.name+".failed"))
		}
	}
	for _, n := range names {
		cur := filepath.Join(p.ProgramDir, n)
		os.RemoveAll(cur + ".old")
		s := step{name: n}
		if _, e := os.Lstat(cur); e == nil {
			if e := os.Rename(cur, cur+".old"); e != nil {
				done = append(done, s)
				rollback("could not rename " + n + ": " + e.Error())
				return updaterFinishRollback(p, udir, "A file could not be replaced.", logf)
			}
			s.hadOld = true
		}
		done = append(done, s)
		if e := os.Rename(filepath.Join(p.Stage, n), cur); e != nil {
			rollback("could not move in " + n + ": " + e.Error())
			return updaterFinishRollback(p, udir, "A new file could not be put in place.", logf)
		}
		logf("replaced %s", n)
	}
	exe := filepath.Join(p.ProgramDir, "Sail.exe")
	marker := filepath.Join(udir, "started-"+p.Token)
	os.Remove(marker)
	writeJSONFile(filepath.Join(udir, "pending.json"), updaterPending{From: p.From, To: p.To, Token: p.Token, ExtensionReplaced: extReplaced})
	cmd := exec.Command(exe, updaterAfterFlag, p.Token)
	cmd.Dir = p.ProgramDir
	if e := cmd.Start(); e != nil {
		rollback("the new Sail could not start: " + e.Error())
		return updaterFinishRollback(p, udir, "The new version could not be started.", logf)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	logf("new Sail started (pid %d), waiting for it to report that it is listening", cmd.Process.Pid)
	until := time.Now().Add(updaterWaitStart)
	for {
		if _, e := os.Stat(marker); e == nil {
			os.Remove(marker)
			logf("the new Sail reported ready; update finished")
			os.RemoveAll(p.Stage)
			return nil
		}
		select {
		case ee := <-exited:
			rollback(fmt.Sprintf("the new Sail ended early (%v)", ee))
			return updaterFinishRollback(p, udir, "The new version closed right after starting.", logf)
		case <-time.After(updaterPoll):
		}
		if time.Now().After(until) {
			cmd.Process.Kill()
			<-exited
			rollback("the new Sail did not report ready in time")
			return updaterFinishRollback(p, udir, "The new version did not start in time.", logf)
		}
	}
}

func updaterFinishRollback(p updaterPlan, udir, reason string, logf func(string, ...interface{})) error {
	os.Remove(filepath.Join(udir, "pending.json"))
	writeJSONFile(filepath.Join(udir, "result.json"), updaterResult{Kind: "rolledback", Reason: reason, From: p.From, To: p.To, Written: time.Now().Unix()})
	exe := filepath.Join(p.ProgramDir, "Sail.exe")
	if e := updaterStartDetached(exe, nil, p.ProgramDir); e != nil {
		logf("the old Sail could not be started again: %v", e)
	} else {
		logf("the old Sail was started again")
	}
	return errors.New(reason)
}

// updaterNotice is what the app shows after an update attempt. Set once at start.
var updaterNotice map[string]interface{}

type updaterResume struct {
	Written     int64           `json:"written"`
	Jobs        []string        `json:"jobs"`
	Queues      map[string]bool `json:"queues"`
	QueuePaused bool            `json:"queuePaused"`
}

// updaterRememberWork records which downloads were running and the queue state, before Sail closes for an update.
func (a *App) updaterRememberWork() updaterResume {
	r := updaterResume{Written: time.Now().Unix(), Queues: map[string]bool{}}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range a.state.Jobs {
		if j.Running && j.Status != "complete" {
			r.Jobs = append(r.Jobs, j.ID)
		}
	}
	for _, q := range a.state.Queues {
		r.Queues[q.ID] = q.Running
	}
	r.QueuePaused = a.state.QueuePaused
	return r
}

func (a *App) updaterActiveCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, j := range a.state.Jobs {
		if j.Running && j.Status != "complete" {
			n++
		}
	}
	return n
}

// updaterOnStart runs once after Sail is listening. It tells the helper the new version is up, shows the result of an
// update, resumes the downloads that were paused for it and removes the old files.
func (a *App) updaterOnStart(afterToken string) {
	udir := updaterDir(a.dir)
	if afterToken != "" {
		os.MkdirAll(udir, 0700)
		os.WriteFile(filepath.Join(udir, "started-"+afterToken), []byte("ok"), 0600)
		sailLogC("UPDATER", "reported to the update helper: %s is running", fullVersion())
	}
	var pend updaterPending
	if b, e := os.ReadFile(filepath.Join(udir, "pending.json")); e == nil && afterToken != "" && json.Unmarshal(b, &pend) == nil && pend.Token == afterToken {
		updaterNotice = map[string]interface{}{"kind": "updated", "from": pend.From, "to": fullVersion(), "extension": pend.ExtensionReplaced}
		os.Remove(filepath.Join(udir, "pending.json"))
		sailLogC("UPDATER", "updated from %s to %s (browser extension files replaced: %t)", pend.From, fullVersion(), pend.ExtensionReplaced)
		go updaterCleanup(a.dir, true)
	}
	var res updaterResult
	if b, e := os.ReadFile(filepath.Join(udir, "result.json")); e == nil && json.Unmarshal(b, &res) == nil {
		updaterNotice = map[string]interface{}{"kind": "rolledback", "from": res.From, "to": res.To, "reason": res.Reason}
		os.Remove(filepath.Join(udir, "result.json"))
		sailLogC("UPDATER", "the update to %s was rolled back (%s); running %s again", res.To, res.Reason, fullVersion())
		go updaterCleanup(a.dir, false)
	}
	a.updaterResumeWork()
}

func updaterCleanup(dataDir string, removeDownloads bool) {
	prog := executableDir()
	time.Sleep(3 * time.Second)
	for _, n := range []string{"Sail.exe", "Browser-Extension", "CHANGELOG.md", "README.md", "INSTALL-AND-CONNECT.md", "LICENSE", "THIRD_PARTY.md", "SOURCE-OFFER.txt", "SECURITY.md"} {
		if removeDownloads {
			os.RemoveAll(filepath.Join(prog, n+".old"))
		}
		os.RemoveAll(filepath.Join(prog, n+".failed"))
	}
	os.RemoveAll(filepath.Join(prog, updaterStageName))
	udir := updaterDir(dataDir)
	if removeDownloads {
		if ents, e := os.ReadDir(udir); e == nil {
			for _, en := range ents {
				if en.IsDir() || strings.HasPrefix(en.Name(), "helper-") {
					os.RemoveAll(filepath.Join(udir, en.Name()))
				}
			}
		}
	}
	sailLogC("UPDATER", "cleanup finished")
}

// updaterResumeWork restarts what an update paused: the queues return to their earlier state and the paused downloads go
// back to waiting in their queues.
func (a *App) updaterResumeWork() {
	path := filepath.Join(updaterDir(a.dir), "resume.json")
	b, e := os.ReadFile(path)
	if e != nil {
		return
	}
	os.Remove(path)
	var r updaterResume
	if json.Unmarshal(b, &r) != nil || time.Since(time.Unix(r.Written, 0)) > time.Hour {
		sailLogC("UPDATER", "saved download state was too old or unreadable; downloads stay paused")
		return
	}
	a.mu.Lock()
	n := 0
	for _, j := range a.state.Jobs {
		for _, id := range r.Jobs {
			if j.ID == id && !j.Running && j.Status == "paused" {
				j.Status = "queued"
				j.Error = ""
				n++
			}
		}
	}
	for _, q := range a.state.Queues {
		if run, ok := r.Queues[q.ID]; ok {
			q.Running = run
		}
	}
	a.state.QueuePaused = r.QueuePaused
	err := a.save()
	a.mu.Unlock()
	sailLogC("UPDATER", "resumed %d download(s) that were paused for the update (save: %v)", n, err)
}

// updaterInstall is the install action: checks, unpacks, hands over to the helper and ends Sail.
func (a *App) updaterInstall(tag string) (string, error) {
	sailUpdate.Lock()
	rel, path := sailUpdate.Checked, sailUpdate.Status.Path
	running := sailUpdate.Status.Running
	sailUpdate.Unlock()
	if running || path == "" || rel.Tag == "" || rel.Tag != tag {
		return "", errors.New("Download and check the update first.")
	}
	f, e := os.Open(path)
	if e != nil {
		return "", errors.New("The downloaded update is missing. Download it again.")
	}
	h := sha256.New()
	_, ce := io.Copy(h, f)
	f.Close()
	if ce != nil || hex.EncodeToString(h.Sum(nil)) != rel.SHA256 {
		os.Remove(path)
		sailLogC("UPDATER", "install refused: the downloaded file no longer matches its checksum")
		return "", errors.New("The downloaded update does not match its published checksum. It was deleted.")
	}
	prog := executableDir()
	stage := filepath.Join(prog, updaterStageName)
	if e := updaterExtract(path, stage); e != nil {
		os.RemoveAll(stage)
		sailLogC("UPDATER", "install refused: %v", e)
		return "", e
	}
	// The helper is a copy of the new program, so the new Sail.exe can be moved into place while it runs.
	udir := updaterDir(a.dir)
	os.MkdirAll(udir, 0700)
	token := randomID(12)
	helper := filepath.Join(udir, "helper-"+token+".exe")
	if e := updaterCopyFile(filepath.Join(stage, "Sail.exe"), helper); e != nil {
		os.RemoveAll(stage)
		return "", e
	}
	resume := a.updaterRememberWork()
	plan := updaterPlan{PID: os.Getpid(), ProgramDir: prog, Stage: stage, DataDir: a.dir, Token: token, From: fullVersion(), To: rel.Version}
	pb, _ := json.Marshal(plan)
	planFile := filepath.Join(udir, "plan-"+token+".json")
	if e := os.WriteFile(planFile, pb, 0600); e != nil {
		return "", e
	}
	if e := writeJSONFile(filepath.Join(udir, "resume.json"), resume); e != nil {
		return "", e
	}
	sailLogC("UPDATER", "installing %s: %d running download(s) will be paused and resumed; handing over to the helper", rel.Tag, len(resume.Jobs))
	a.prepareDesktopClose()
	if e := updaterStartDetached(helper, []string{updaterHelperFlag, planFile}, udir); e != nil {
		sailLogC("UPDATER", "the helper could not be started: %v; Sail stays open", e)
		a.mu.Lock()
		a.closing = false
		a.mu.Unlock()
		a.updaterResumeWork()
		os.RemoveAll(stage)
		return "", errors.New("The update helper could not be started. Nothing was changed.")
	}
	return token, nil
}

func updaterCopyFile(src, dst string) error {
	in, e := os.Open(src)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0755)
	if e != nil {
		return e
	}
	if _, e = io.Copy(out, in); e != nil {
		out.Close()
		return e
	}
	return out.Close()
}

// updaterHelperMain handles `Sail.exe --sail-apply-update <plan file>`. Returns true when the arguments were the helper's.
func updaterHelperMain(args []string) bool {
	if len(args) != 3 || args[1] != updaterHelperFlag {
		return false
	}
	var p updaterPlan
	b, e := os.ReadFile(args[2])
	if e != nil || json.Unmarshal(b, &p) != nil || p.ProgramDir == "" || p.Stage == "" || p.DataDir == "" || p.Token == "" {
		return true
	}
	procTag = "updater"
	setAppLogDir(p.DataDir)
	os.Remove(args[2])
	if e := updaterApply(p); e != nil {
		sailLogC("UPDATER", "helper finished without updating: %v", e)
	}
	return true
}

var _ = strconv.Itoa

// updaterAutoDue: the automatic check runs once at every start of Sail unless the user switched it off, and never
// again in the same run. The page asks on every load, so "at start" has to mean the program's start, not the page's:
// a page loaded again inside one run must not check again, and so cannot offer the update popup a second time.
func (a *App) updaterAutoDue() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.NoAutoUpdateCheck || !a.updaterAutoAt.IsZero() {
		return false
	}
	a.updaterAutoAt = time.Now()
	return true
}
