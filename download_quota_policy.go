package main

// Provisional policy lifecycle, deliberately no API or UI exposure yet.
import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type downloadQuotaPolicy struct {
	Enabled              bool
	ID                   string
	Bytes, PeriodSeconds int64
}

func validDownloadQuotaPolicy(p downloadQuotaPolicy) bool {
	if len(p.ID) != 32 {
		return false
	}
	for _, c := range p.ID {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return p.Bytes >= 1 && p.Bytes <= 1<<50 && p.PeriodSeconds >= 1 && p.PeriodSeconds <= 604800
}
func (a *App) quotaLedgerPath(id string) string {
	return filepath.Join(a.dir, "download-quota", id+".json")
}

// A bad binding is a quota-specific blocked state, not failure to open Sail.
func (a *App) loadDownloadQuota() {
	p := a.state.DownloadQuota
	if p == nil {
		return
	}
	if !validDownloadQuotaPolicy(*p) {
		a.downloadQuotaError = errors.New("Invalid saved download quota policy")
		return
	}
	q, release, e := openDownloadQuotaLedger(a.quotaLedgerPath(p.ID))
	if e != nil {
		a.downloadQuotaError = e
		return
	}
	r := q.snapshot()
	if r.PolicyID != p.ID || r.Bytes != p.Bytes || r.PeriodSeconds != p.PeriodSeconds {
		release()
		a.downloadQuotaError = errors.New("Download quota ledger does not match the saved policy")
		return
	}
	a.downloadQuota = q
	a.downloadQuotaRelease = release
}

// Caller holds App.mu and has established no active jobs. A new configuration
// is an explicit reset epoch. Unbound new ledgers are retained on failure; they
// never become automatic candidates on restart.
func (a *App) configureDownloadQuota(enabled bool, bytes, period int64, reset bool) error {
	if a.downloadQuotaCommitError != nil {
		return a.downloadQuotaCommitError
	}
	for _, j := range a.state.Jobs {
		if j.Running {
			return errors.New("Pause all transfers before changing the download quota")
		}
	}
	if a.quotaExternalOperations > 0 {
		return errors.New("Wait for video inspection to finish before changing the download quota")
	}
	old := a.state.DownloadQuota
	if old == nil && !enabled {
		return nil
	}
	var next downloadQuotaPolicy
	var newCore *downloadQuotaCore
	var newRelease func() error
	replace := old == nil || reset
	if old != nil {
		next = *old
		if enabled && (bytes != old.Bytes || period != old.PeriodSeconds) {
			replace = true
			if !reset {
				return errors.New("Confirm a new quota window before changing its budget or period")
			}
		}
	}
	if replace {
		if e := a.checkDownloadQuotaEpochCapacity(); e != nil {
			return e
		}
		if !enabled {
			return errors.New("Enable the download quota before resetting its window")
		}
		next = downloadQuotaPolicy{Enabled: true, ID: randomID(16), Bytes: bytes, PeriodSeconds: period}
		if !validDownloadQuotaPolicy(next) {
			return errors.New("Invalid download quota budget or period")
		}
		directory := filepath.Dir(a.quotaLedgerPath(next.ID))
		if e := validateDynamicPlainPath(directory); e != nil {
			return e
		}
		if e := os.MkdirAll(directory, 0700); e != nil {
			return e
		}
		record := downloadQuotaRecord{Version: 1, PolicyID: next.ID, Bytes: bytes, PeriodSeconds: period, WindowStart: time.Now().Unix()}
		if e := saveDownloadQuotaLedger(a.quotaLedgerPath(next.ID), record); e != nil {
			return e
		}
		var e error
		newCore, newRelease, e = openDownloadQuotaLedger(a.quotaLedgerPath(next.ID))
		if e != nil {
			return e
		}
	} else {
		if enabled && a.downloadQuotaError != nil {
			return a.downloadQuotaError
		}
		if enabled && a.downloadQuota == nil {
			return errors.New("Download quota ledger is unavailable; review quota recovery")
		}
		next.Enabled = enabled
	}
	a.state.DownloadQuota = &next
	// A save error may be ambiguous. Keep the in-memory old binding for display,
	// latch all further transfer starts until a restart reads committed state.
	e := a.save()
	if e == nil {
		file, openError := os.OpenFile(filepath.Join(a.dir, "state.json"), os.O_RDWR, 0)
		e = openError
		if e == nil {
			e = file.Sync()
			ce := file.Close()
			if e == nil {
				e = ce
			}
		}
	}
	if e == nil {
		e = syncDynamicDirectory(a.dir)
	}
	if e != nil {
		a.state.DownloadQuota = old
		if newRelease != nil {
			newRelease()
		}
		a.downloadQuotaCommitError = errors.New("Download quota settings may have been saved; restart Sail before any transfer")
		return a.downloadQuotaCommitError
	}
	if replace {
		if a.downloadQuotaRelease != nil {
			a.downloadQuotaRelease()
		}
		a.downloadQuota = newCore
		a.downloadQuotaRelease = newRelease
		a.downloadQuotaError = nil
	}
	return nil
}

// Caller holds App.mu. Metadata subprocesses must use this too before future
// quota exposure; no external process can be inferred from its progress text.
func (a *App) downloadQuotaExternalToolError() error {
	if a.downloadQuotaCommitError != nil {
		return a.downloadQuotaCommitError
	}
	if a.state.DownloadQuota != nil && a.state.DownloadQuota.Enabled {
		return errors.New("Video tool traffic cannot be bounded by the direct-file download quota; disable the quota before using video tools")
	}
	return nil
}

func (a *App) downloadQuotaToken() string {
	fault := ""
	if a.downloadQuotaCommitError != nil {
		fault = a.downloadQuotaCommitError.Error()
	}
	ledgerError := ""
	if a.downloadQuotaError != nil {
		ledgerError = a.downloadQuotaError.Error()
	}
	if a.downloadQuota != nil {
		if e := a.downloadQuota.currentError(); e != nil {
			ledgerError = e.Error()
		}
	}
	return settingsToken([]interface{}{a.state.DownloadQuota, fault, ledgerError})
}

// Bounded metadata retention. No automatic deletion or ownership inference.
func (a *App) checkDownloadQuotaEpochCapacity() error {
	directory := filepath.Join(a.dir, "download-quota")
	if e := validateDynamicPlainPath(directory); e != nil {
		return e
	}
	folder, e := os.Open(directory)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	defer folder.Close()
	count, visited := 0, 0
	for {
		entries, e := folder.ReadDir(128)
		for _, entry := range entries {
			visited++
			if strings.HasSuffix(entry.Name(), ".json") {
				count++
			}
			if count >= 64 || visited >= 4096 {
				return errors.New("Quota metadata retention limit reached; review the retained ledger folder before another reset")
			}
		}
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
	}
}

type downloadQuotaView struct {
	Policy         *downloadQuotaPolicy
	Token          string
	Record         *downloadQuotaRecord
	NextWindow     int64
	WindowExpired  bool
	ClockAnomaly   bool
	RetainedFolder string
	Error          string
}

func (a *App) downloadQuotaStatus(now time.Time) downloadQuotaView {
	v := downloadQuotaView{Policy: a.state.DownloadQuota, Token: a.downloadQuotaToken(), RetainedFolder: filepath.Join(a.dir, "download-quota")}
	if a.downloadQuotaCommitError != nil {
		v.Error = a.downloadQuotaCommitError.Error()
	} else if a.downloadQuotaError != nil {
		v.Error = a.downloadQuotaError.Error()
	}
	if a.downloadQuota != nil {
		if e := a.downloadQuota.currentError(); e != nil && v.Error == "" {
			v.Error = e.Error()
		}
		r := a.downloadQuota.snapshot()
		v.Record = &r
		v.NextWindow = r.WindowStart + r.PeriodSeconds
		v.WindowExpired = now.Unix() >= v.NextWindow
		v.ClockAnomaly = now.Unix() < r.WindowStart
	}
	return v
}
