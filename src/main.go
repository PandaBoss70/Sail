package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed creator-avatar.jpg
var creatorAvatarJPG []byte

//go:embed guide/step-devmode.png guide/step-loaded.png guide/step-popup.png guide/step-apply.png
var guideImages embed.FS

//go:embed sail-icon.svg
var appIconSVG []byte

//go:embed ui.html
var page []byte

//go:embed help.html
var helpPage []byte

//go:embed batch_ui.js
var batchUIJS []byte

//go:embed batch.js
var batchJS []byte

//go:embed tools_ui.js
var toolsUIJS []byte

//go:embed torrents_ui.js
var torrentsUIJS []byte

//go:embed zip_preview_ui.js
var zipPreviewUIJS []byte

//go:embed download_proxy_ui.js
var downloadProxyUIJS []byte

//go:embed portable_plans_ui.js
var portablePlansUIJS []byte

//go:embed portable_settings_ui.js
var portableSettingsUIJS []byte

//go:embed grabber_ui.js
var grabberUIJS []byte

//go:embed sync_ui.js
var syncUIJS []byte

//go:embed startup_ui.js
var startupUIJS []byte

//go:embed when_done_ui.js
var whenDoneUIJS []byte

//go:embed clipboard_ui.js
var clipboardUIJS []byte

//go:embed virus_check_ui.js
var virusCheckUIJS []byte

//go:embed completion_sound_ui.js
var completionSoundUIJS []byte

//go:embed server_date_ui.js
var serverDateUIJS []byte

//go:embed scan_ui.js
var scanUIJS []byte

//go:embed native_feel_ui.js
var nativeFeelUIJS []byte

//go:embed user_agent_ui.js
var userAgentUIJS []byte

//go:embed link_drop.js
var linkDropJS []byte

//go:embed contextmenu_ui.js
var contextMenuUIJS []byte

//go:embed toolbar_ui.js
var toolbarUIJS []byte

//go:embed theme.js
var themeJS []byte

//go:embed theme.css
var themeCSS []byte

//go:embed list_appearance_ui.js
var listAppearanceUIJS []byte

//go:embed url_history_ui.js
var urlHistoryUIJS []byte

//go:embed download_quota_ui.js
var downloadQuotaUIJS []byte

//go:embed categories_ui.js
var categoriesUIJS []byte

//go:embed smart_rules_ui.js
var smartRulesUIJS []byte

//go:embed dynamic_ui.js
var dynamicUIJS []byte

//go:embed settings_layout_ui.js
var settingsLayoutUIJS []byte

//go:embed app.js
var appJS []byte

//go:embed locale.js
var localeJS []byte

type Job struct {
	PortableRetained   bool `json:",omitempty"`
	PortablePublicOnly bool `json:",omitempty"`

	SyncCaptureRequested  bool   `json:",omitempty"`
	SyncCaptureStatus     string `json:",omitempty"`
	SyncCheckStatus       string `json:",omitempty"`
	PreserveServerDate    bool
	ScanResult            string             `json:",omitempty"`
	Mirrors               []string           `json:",omitempty"`
	ConvertResult         string             `json:",omitempty"`
	ExpectedHash          string             `json:",omitempty"`
	HashVerdict           string             `json:",omitempty"`
	ConvertName           string             `json:",omitempty"`
	ScanCode              int                `json:",omitempty"`
	ServerDate            string             `json:",omitempty"`
	ServerDateWarning     string             `json:",omitempty"`
	VTChoice              string             `json:",omitempty"`
	VTBoundURL            string             `json:",omitempty"`
	VTState               string             `json:",omitempty"`
	VTDetail              string             `json:",omitempty"`
	QuotaWaiting          int                `json:",omitempty"`
	CleanupWarning        string             `json:",omitempty"`
	Dynamic               *dynamicJobBinding `json:",omitempty"`
	TempFolder            string
	PublishReceipt        *FilePublishReceipt
	CategoryID            string
	RuleID                string `json:",omitempty"`
	RuleName              string `json:",omitempty"`
	RuleFrom, RuleTo      string `json:",omitempty"`
	RetryPolicy           *DownloadRetryPolicy
	RetryOff              bool `json:",omitempty"`
	RetryCount            int
	RetryAt               int64
	BatchHeld             bool
	BatchReleaseScheduled bool
	// OverwriteDestination records that the user chose Overwrite for a regular file that already
	// existed at this job's destination when the download was reviewed. The existing file is kept
	// until the finished download is published; only then is it replaced. Cleared on publish.
	OverwriteDestination bool `json:",omitempty"`
	BatchRequestHash     string
	BatchRequestID       string
	Description          string
	Referrer             string
	SpeedLimitOverride   *int64           `json:",omitempty"`
	BrowserMetadata      *BrowserMetadata `json:",omitempty"`
	AutoBrowserFallback  bool             `json:",omitempty"`

	QueueID string

	Segments []ConnectionInfo

	Folder      string
	ScheduledAt int64
	Decision    string

	TotalEstimated bool
	DynamicNetwork *dynamicNetworkStats `json:",omitempty"`
	SpeedKnown     bool
	ETA            int64
	VideoStage     string

	IsVideo bool
	// Extractor names the tool of a video job; empty means yt-dlp.
	Extractor string `json:",omitempty"`

	VideoOutputExt   string
	VideoFormatIDs   []string
	VideoFormat      string
	VideoChoiceLabel string
	VideoEstimate    int64 `json:",omitempty"`
	startRequested   time.Time
	VideoAudioKnown  bool
	VideoHeight      int
	AudioOnly        bool
	VideoName        string
	VideoStart       string `json:",omitempty"`
	VideoEnd         string `json:",omitempty"`
	PackResult       string `json:",omitempty"`
	PackName         string `json:",omitempty"`

	SegmentCount int

	RequestID string
	Source    string
	// CredentialID names a saved login (an id, never a secret) used only for requests to its exact https origin.
	CredentialID string `json:",omitempty"`
	// LoginRetryGuard is set when a saved login was attached after a 401/403. Such a job always downloads from zero in one stream, on a fresh exclusively created stage.
	LoginRetryGuard bool `json:",omitempty"`
	// StageSalt makes the partial file name of a login retry a fresh, unguessable name, so bytes fetched earlier are never adopted. Empty for every other job.
	StageSalt string `json:",omitempty"`
	// Leftovers lists full local paths of files Sail kept on purpose (only the owner-local leftovers route returns them; the UI state carries LeftoverCount) after a handle-bound finish (for example parallel segments), because removing a file by name could remove a different file that replaced it. The user cleans them up explicitly.
	Leftovers []string `json:",omitempty"`
	// LeftoverCount is only filled in the copy the UI reads (see syncSafeState): how many kept files exist, without any path.
	LeftoverCount int `json:",omitempty"`
	// SegmentState records, per kept parallel segment, its size and SHA-256 at the moment the attempt stopped. A later attempt
	// continues a segment only if the file it opens matches this exactly.
	SegmentState []SegmentCheckpoint `json:",omitempty"`
	// PartState is the single-stream part's checkpoint (see PartCheckpoint): the proof a later attempt needs to continue it.
	PartState *PartCheckpoint `json:",omitempty"`
	// ResumeWarning is set when a progress checkpoint could not be written to disk: the transfer goes on, but a restart or
	// a crash may not be able to continue it. Cleared by the next successful save. (No UI reader or locale text yet.)
	ResumeWarning string `json:",omitempty"`

	Proxy                                        DownloadProxy
	UserAgent                                    string
	ID, URL, Name, Status, Error, ETag, Modified string
	ResumeEvidence                               string
	Connections                                  int
	Done, Total, Speed                           int64
	cancel                                       context.CancelFunc
	Running                                      bool
}
type State struct {
	SyncEvidence map[string]sailSyncVerifiedBaseline `json:",omitempty"`
	// EarlierPartials: proofs for partial files of entries removed from the list. Written only when resumeExistingEnabled is on.
	EarlierPartials         []EarlierPartial `json:",omitempty"`
	PreserveServerDate      bool
	DigestAuth              bool   `json:",omitempty"`
	SponsorBlock            bool   `json:",omitempty"`
	ScanEnabled             bool   `json:",omitempty"`
	ConvertEnabled          bool   `json:",omitempty"`
	HFEnabled               bool   `json:",omitempty"`
	KeepAwake               bool   `json:",omitempty"`
	WakeForSchedule         bool   `json:",omitempty"`
	ScanProgram             string `json:",omitempty"`
	ScanArguments           string `json:",omitempty"`
	CompletionSound         bool
	SoundOnFailure          bool
	SoundQueueStart         bool
	SoundQueueEnd           bool
	SoundFile               string
	SoundCopy               string
	EventSounds             map[string]SoundChoice `json:",omitempty"`
	VirusCheckMode          string                 `json:",omitempty"`
	VirusKeySet             bool                   `json:",omitempty"`
	ClipboardCapture        bool                   `json:",omitempty"`
	WhenDone                string                 `json:",omitempty"`
	DownloadQuota           *downloadQuotaPolicy   `json:",omitempty"`
	ManualURLHistoryEnabled bool
	ManualURLHistory        []string
	DynamicArchives         []dynamicDetachedJob `json:",omitempty"`
	DownloadProxy           DownloadProxy
	ManualUserAgent         string
	DownloadToolbar         *DownloadToolbar
	Theme                   string
	CompactReview           bool
	// HideNotifications: when true Sail shows no desktop notification balloons (download complete, playlist finished).
	HideNotifications bool
	// HideTorrents hides the Torrents tab; TorrentNoticeSeen is set once the IP-sharing notice was shown.
	HideTorrents      bool
	NoTorrentCapture  bool // true = the browser extension leaves magnet and .torrent links alone
	TorrentCfg        TorrentSettings
	TrackerListURL    string // optional https address of a public tracker list, empty = off
	TorrentNoticeSeen bool
	// NoMetaLookup turns the whole movie/series metadata feature off. Default (false) looks titles up.
	NoMetaLookup bool
	// MetaAdult allows adult-tagged results in metadata searches. It can only be switched on with the
	// owner's password (see adult_lock.go) and is off by default.
	MetaAdult bool
	// MetaAdultSig signs MetaAdult with a key kept in this install's adult-lock.dat, so a settings file
	// edited by hand or copied from another computer leaves the option off (see adultSigValid).
	MetaAdultSig string
	// NoAutoUpdateCheck: when true Sail does not look for a newer version by itself when it starts. Default (false) checks.
	NoAutoUpdateCheck bool
	// SkipStartDialog: when true, a download captured from the browser is queued and started without opening the review dialog.
	// A name or destination conflict, or any refusal, still opens the dialog. Default false (the dialog is shown).
	SkipStartDialog bool
	// NoAutoTools: when true Sail does not download the video and audio tools by itself when they are missing. Default false (it does).
	NoAutoTools bool
	// DuplicateLinks: how a batch handles a link already in the list. "" or "ask" refuses and asks you to edit; "skip" leaves those links out; "rename" adds them under a new unused file name.
	DuplicateLinks  string
	ListAppearance  *DownloadListAppearance
	TemporaryFolder string
	Categories      []DownloadCategory
	SmartRules      []SmartRule `json:",omitempty"`
	// SmartRulesSeeded records that the four built-in download rules were placed once. It is never cleared, so
	// deleting them or editing them is the owner's choice and an upgrade never puts them back.
	SmartRulesSeeded    bool `json:",omitempty"`
	CategoriesEnabled   bool
	BatchReceipts       []BatchAdmissionReceipt
	ConnectionRules     []ConnectionRule
	Language            string
	LastDownloadFolder  string
	RecentFolders       []string `json:",omitempty"`
	HideProgressOnStart bool
	HideCompletion      bool

	Queues []*DownloadQueue

	MaxConnections int

	QueuePaused bool
	Folder      string
	Limit       int64
	Jobs        []*Job

	GrabberProjects []GrabberProject `json:",omitempty"`
}

// SoundChoice: the original path (display only) and the private copy name of one event's sound.
type SoundChoice struct{ File, Copy string }

type App struct {
	// overwriteOnce is set for one review decision when the user chose to replace a file with the same name.
	overwriteOnce bool
	// updaterAutoAt is when the automatic update check last ran: the page asks on every load, and without this the
	// check ran again for every reload (21 times in half an hour in one log), which is what exhausted the GitHub
	// request allowance and left the update check and the tool list answering "rate limited".
	updaterAutoAt            time.Time
	torrentMu                sync.Mutex
	torrents                 *torrentEngine
	torrentInbox             []torrentInboxItem
	torrentPending           map[string]torrentPendingItem
	playlistRun              *PlaylistRun
	playlistWatches          []*playlistWatch
	lastFailureSound         time.Time
	soundMu                  sync.Mutex
	exportMu                 sync.Mutex
	queueWasActive           map[string]bool // sound edge detection only, never saved
	credentials              *credentialStore
	proxyLogins              *proxyLoginStore
	clip                     clipStore
	clipStop                 context.CancelFunc
	clipFailed               bool
	doneSawWork              bool
	doneCommitted            atomic.Bool
	uiHoldUntil              time.Time
	startupBackend           startupBackend
	startupExePath           string
	assocBackend             assocBackend
	assocExePath             string
	doneDeadline             time.Time
	exitFn                   func()
	clipFactory              clipSourceFactory
	vtTestBase               string
	vtPoll                   time.Duration
	vtTestAllowPrivate       bool
	vtResolve                func(context.Context, string) ([]net.IP, error)
	portablePlanExportReview portablePlanExportReview
	portableRestartReview    portableRestartReview
	portablePlanReview       portablePlanReview
	portableAdmitPermit      *portableAdmitPermit
	portableDiscardReview    portableDiscardReview

	syncDiscardReviews       syncDiscardReviews
	syncCandidateReviews     syncCandidateReviews
	grabber                  sailGrabberPreview
	syncChecks               map[string]context.CancelFunc
	quotaExternalOperations  int
	downloadQuotaRelease     func() error
	downloadQuotaError       error
	downloadQuotaCommitError error
	downloadQuota            *downloadQuotaCore
	toolApplyMu              sync.Mutex
	toolRegistryMu           sync.Mutex
	toolRegistry             *ToolRegistry
	mu                       sync.Mutex
	state                    State
	dir, token, host, device string
	private                  ed25519.PrivateKey
	closing                  bool
	armedWakeAt              int64
	desktop                  bool
	zipPreviewBusy           bool
	pendingVideoURL          string
	pendingVideoTitle        string
	pendingVideoView         string
	pendingVideoAt           time.Time
	videoPendingMu           sync.Mutex
}

func randomID(n int) string {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func deviceID() string {
	h, _ := os.Hostname()
	u := os.Getenv("USERNAME")
	if u == "" {
		u = os.Getenv("USER")
	}
	s := sha256.Sum256([]byte(h + "|" + u + "|Sail-v1"))
	return strings.ToUpper(hex.EncodeToString(s[:16]))
}
func (a *App) save() error {
	oldEvidence := a.state.SyncEvidence
	a.pruneSyncEvidence()
	committed := false
	defer func() {
		if !committed {
			a.state.SyncEvidence = oldEvidence
		}
	}()
	data, e := json.MarshalIndent(a.state, "", "  ")
	if e != nil {
		return e
	}
	// One atomic write: state.tmp is flushed to the disk and only then replaces state.json, so a crash or a power cut
	// in the middle of a save can never leave a half-written state.json behind (that file is what stopped Sail from
	// opening at all).
	if e = writeStateFileBytesVia(filepath.Join(a.dir, "state.tmp"), filepath.Join(a.dir, "state.json"), data); e != nil {
		return e
	}
	committed = true
	return nil
}
func newApp(dir string) (*App, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	home, _ := os.UserHomeDir()
	a := &App{dir: dir, device: deviceID()}
	if runtime.GOOS == "windows" {
		mpvRoot = filepath.Join(dir, "managed-tools")
	}
	a.state.Folder = filepath.Join(home, "Downloads", "Sail")
	catalogCacheDir = dir
	a.state.MaxConnections = 4
	a.state.Language = "en"
	// The saved downloads and settings must never stop Sail from opening. A file that is empty, half written, not
	// JSON or JSON of the wrong shape is moved aside as state.json.corrupt-<stamp> with one line in the log, and Sail
	// starts with default state instead of refusing to open.
	var saved State
	if found, _ := readStateFileJSON(filepath.Join(dir, "state.json"), "STATE", "the saved downloads and settings", &saved); found {
		a.state = saved
		a.dropEmptyStateEntries()
	}
	a.seedDefaults(home)
	a.screenSyncEvidence()
	if a.state.ManualURLHistoryEnabled {
		a.state.ManualURLHistory = normalizedManualURLHistory(a.state.ManualURLHistory)
	} else {
		a.state.ManualURLHistory = []string{}
	}
	if !validLanguage(a.state.Language) {
		a.state.Language = "en"
	}
	for _, j := range a.state.Jobs {
		if j.Folder == "" {
			j.Folder = a.state.Folder
		}
		if j.Status == "downloading" || j.Status == "finalizing" || j.Status == "queued" {
			j.Status = "paused"
		}
		j.QuotaWaiting = 0
		j.DynamicNetwork = nil
		j.Speed = 0
		j.Connections = 0
		for i := range j.Segments {
			j.Segments[i].Speed = 0
			if j.Segments[i].Status != "complete" {
				j.Segments[i].Status = "stopped"
			}
		}
		j.Running = false
	}
	a.loadDownloadQuota()
	digestAuthEnabled.Store(a.state.DigestAuth)
	sponsorBlockEnabled.Store(a.state.SponsorBlock)
	a.initQueues()
	notificationsHidden.Store(a.state.HideNotifications)
	return a, nil
}

// dropEmptyStateEntries removes the entries a partly written or hand-edited state file can hold as null. A null entry in
// the download list or the queue list would crash every screen that reads it, so it is dropped once, with a line in the
// log, instead of being carried into the running program.
func (a *App) dropEmptyStateEntries() {
	dropped := 0
	jobs := a.state.Jobs[:0]
	for _, j := range a.state.Jobs {
		if j == nil {
			dropped++
			continue
		}
		jobs = append(jobs, j)
	}
	a.state.Jobs = jobs
	queues := a.state.Queues[:0]
	for _, q := range a.state.Queues {
		if q == nil {
			dropped++
			continue
		}
		queues = append(queues, q)
	}
	a.state.Queues = queues
	if dropped > 0 {
		sailLogC("STATE", "the saved state held %d empty entries; they were dropped so the list opens", dropped)
	}
}

// safeStartup runs one part of the program that starts in the background. A panic in it is written to the log with its
// stack, and the rest of the program keeps running. This matters most during startup: the main window is created by the
// program's main goroutine, so a panic anywhere else used to end the process with nothing in the log at all (a window
// build has no console to print a stack to), which is exactly the silent death that cost a night of testing.
func safeStartup(what string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			sailLogC("APP", "startup part %q stopped by a panic: %v\n%s", what, r, debug.Stack())
		}
	}()
	fn()
}

func safeName(s string) string {
	s = repairMojibake(s)
	s = filepath.Base(strings.ReplaceAll(s, "\\", "/"))
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune("<>:\"/\\|?*", r) {
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(s, " .")
	if s == "" || s == "." {
		s = "download.bin"
	}
	if isReservedDeviceName(strings.Split(s, ".")[0]) {
		s = "_" + s
	}
	return truncateKeepExtension(s, 120)
}
func validateURL(raw string) error {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return errors.New("use a direct http:// or https:// link without embedded passwords")
	}
	return nil
}
func (a *App) paths(j *Job) (string, string) {
	temp := a.jobFolder(j)
	if j.TempFolder != "" {
		temp = j.TempFolder
	}
	return filepath.Join(a.jobFolder(j), j.Name), filepath.Join(temp, ".sail-"+j.ID+j.StageSalt+".part")
}
func (a *App) schedule() {
	for {
		func() {
			defer func() {
				if r := recover(); r != nil {
					sailLogC("APP", "download scheduler step stopped by a panic: %v\n%s", r, debug.Stack())
				}
			}()
			a.scheduleStep()
		}()
		time.Sleep(250 * time.Millisecond)
	}
}

// scheduleStep runs one scheduling step. The lock is released by a defer, so a panic inside the step leaves no lock
// behind for every later step to wait on.
func (a *App) scheduleStep() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.processRecurringQueues(time.Now())
	a.startReadyJobs()
	a.powerStep(time.Now())
	a.queueSoundStep()
	a.playlistFinishStep()
	a.doneStep(time.Now())
}

func (a *App) download(ctx context.Context, j *Job) {
	var err error
	a.mu.Lock()
	if !j.startRequested.IsZero() {
		sailLogC("DOWNLOAD", "download: the transfer began %d ms after Start was pressed", time.Since(j.startRequested).Milliseconds())
		j.startRequested = time.Time{}
	}
	j.ResumeEvidence = "unknown"
	if j.SyncCaptureRequested {
		j.SyncCaptureStatus = "not-captured"
		a.syncCandidateReviews.clearMember(j.ID)
		delete(a.state.SyncEvidence, j.ID)
	}
	a.mu.Unlock()
	gateStopped := false
	browserRefused := false
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		j.Running = false
		j.cancel = nil
		j.DynamicNetwork = nil
		j.Speed = 0
		j.Connections = 0
		for i := range j.Segments {
			j.Segments[i].Speed = 0
			if j.Segments[i].Status != "complete" {
				j.Segments[i].Status = "stopped"
			}
		}
		if j.Status == "paused" || j.Status == "canceled" || gateStopped {
		} else if err != nil && browserRefused && !browserFallbackEligible(j) {
			sailLogC("BROWSER", "handoff: not handed back (request %q, video %t, credential %t, decision %q); error stays", j.RequestID[:min(len(j.RequestID), 8)], j.IsVideo, j.CredentialID != "", j.Decision)
			j.Status = "error"
			j.Error = friendlyDownloadError(err)
			sailLogC("DOWNLOAD", "download failed: %s (%s) %v", j.Name, j.Source, err)
			armDownloadRetry(j, err, time.Now())
			a.maybePlayFailureSound(j)
		} else if err != nil && browserRefused && browserFallbackEligible(j) {
			// The site refused Sail (401, 403, 404 or 410) for a file the browser handed over, even after a fresh request to
			// the original address. Hand the file back to the browser, which has the sign-in.
			j.Status = "canceled"
			j.Decision = "browser"
			j.AutoBrowserFallback = true
			j.Error = ""
			sailLogC("BROWSER", "handed back to the browser: %s (%s) %v", j.Name, j.Source, err)
		} else if err != nil {
			j.Status = "error"
			j.Error = friendlyDownloadError(err)
			sailLogC("DOWNLOAD", "download failed: %s (%s) %v", j.Name, j.Source, err)
			if j.PortablePublicOnly {
				j.Error = portablePlanSafeError(err)
			}
			armDownloadRetry(j, err, time.Now())
			if len(j.Mirrors) > 0 && j.RetryAt == 0 {
				safeGo("the mirror retry of a job", func() { a.tryMirrors(j.ID) })
			}
			a.maybePlayFailureSound(j)
		} else {
			j.Status = "complete"
			sailLogC("DOWNLOAD", "download complete: %s (%s)", j.Name, j.Source)
			j.ResumeWarning, j.PartState, j.SegmentState = "", nil, nil
			for i := range j.Segments {
				j.Segments[i].Status = "complete"
			}
			j.Error = ""
			a.maybePlayCompletionSound()
			if j.ExpectedHash != "" {
				if p, e := a.completedPath(j); e == nil {
					j.HashVerdict = "running"
					safeGo("the hash check of a finished job", func() { a.verifyExpectedHash(j.ID, p, j.ExpectedHash) })
				}
			}
			if a.state.ScanEnabled && !j.IsVideo {
				if p, e := a.completedPath(j); e == nil {
					j.ScanResult = "running"
					safeGo("the virus scan of a finished job", func() { a.runScan(j.ID, p, a.state.ScanProgram, a.state.ScanArguments) })
				}
			}
			if a.desktop && isPlaylistJob(j) {
				// Playlist videos get a notification only; one summary window follows when the whole playlist is done.
				if _, e := a.completedPath(j); e == nil {
					name, dir := j.Name, a.dir
					go showMainBalloon(nativeText(dir, "Download complete"), name)
				}
			} else if a.desktop && !a.state.HideCompletion {
				if _, e := a.completedPath(j); e == nil {
					if e := a.openAuxWindow("complete", j.ID); e != nil {
						log.Println("Completion window:", e)
					}
				}
			}
		}
		if e := a.save(); e != nil {
			log.Println("Could not save state:", e)
		}
	}()
	if a.virusGate(ctx, j) {
		gateStopped = true
		return
	}
	a.mu.Lock()
	quotaBlocked := a.downloadQuotaCommitError
	quotaEnabled := a.state.DownloadQuota != nil && a.state.DownloadQuota.Enabled
	a.mu.Unlock()
	if quotaBlocked != nil {
		err = quotaBlocked
		return
	}
	if j.IsVideo && quotaEnabled && j.Extractor != streamExtractor { // stream bytes all pass the quota-counted gateway client
		err = errors.New("Video tool traffic cannot be bounded by the direct-file download quota; disable the quota before using video tools")
		return
	}
	if j.LoginRetryGuard {
		// Every attempt of a login-retry job starts on a new, never-seen stage name and never continues earlier bytes
		// (single stream, no Range). The name is saved before the file is created exclusively, so a stage left by an earlier
		// attempt keeps its name and is never reopened.
		a.mu.Lock()
		j.StageSalt = "-" + randomID(16)
		j.ETag, j.Modified, j.Done, j.Segments = "", "", 0, nil
		e := a.save()
		a.mu.Unlock()
		if e != nil {
			err = e
			return
		}
	}
	if j.Dynamic != nil {
		err = a.dynamicJobDownload(ctx, j)
		return
	}
	if ordinaryHandlePublish && !j.IsVideo {
		a.mu.Lock() // paths reads job fields that other goroutines update under this lock
		finalPath, partPath := a.paths(j)
		a.mu.Unlock()
		if done, e := a.resumeInterruptedPublish(ctx, j, partPath, finalPath); done || e != nil {
			err = e
			return
		}
	}
	if ordinaryHandlePublish && j.IsVideo {
		// A stream or video publish that was interrupted left an intent receipt naming its destination. That destination
		// must be inside this job's own output folder; it is then settled by hash before any tool runs again.
		a.mu.Lock()
		r := j.PublishReceipt
		dir := a.jobFolder(j)
		a.mu.Unlock()
		if r != nil && r.Intent {
			if filepath.Dir(r.Final) != dir {
				err = errors.New("The saved finish record does not name this download's destination. Nothing was changed")
				return
			}
			if done, e := a.settleIntentReceipt(ctx, j, r.Final); done || e != nil {
				err = e
				return
			}
			// Nothing reached the destination: the record is dropped so the tool can run again. Output kept by the
			// interrupted attempt stays where it is and is never reused or removed by name.
			a.mu.Lock()
			if j.PublishReceipt == r {
				j.PublishReceipt = nil
			}
			e := a.save()
			a.mu.Unlock()
			if e != nil {
				err = e
				return
			}
		}
	}
	if ok, e := a.recoverPublished(ctx, j); ok || e != nil {
		err = e
		return
	}
	if j.IsVideo {
		if j.Extractor == streamExtractor {
			err = a.streamDownload(ctx, j)
			return
		}
		err = a.videoDownload(ctx, j)
		return
	}
	a.refineJobName(ctx, j)
	if !j.SyncCaptureRequested && !j.PortablePublicOnly && !j.LoginRetryGuard {
		handled, pe := a.parallel(ctx, j)
		if handled {
			err = pe
			return
		}
	}
	a.mu.Lock()
	final, part := a.paths(j)
	etag, modified := j.ETag, j.Modified
	folder := a.jobFolder(j)
	referrer := j.Referrer
	userAgent := j.UserAgent
	proxy := j.Proxy
	overwriteDest := j.OverwriteDestination
	knownTotal := j.Total
	a.mu.Unlock()
	if j.PortablePublicOnly {
		if validateDynamicPlainPath(folder) != nil || validateDynamicPlainPath(filepath.Dir(part)) != nil {
			err = errors.New("Imported plan destination needs review")
			return
		}
		if _, e := os.Lstat(part); !os.IsNotExist(e) {
			err = errors.New("Imported plan partial path already exists; review destination")
			return
		}
		matches, e := segmentFiles(part)
		if e != nil || len(matches) > 0 {
			err = errors.New("Imported plan partial path already exists; review destination")
			return
		}
	}
	if err = os.MkdirAll(filepath.Dir(part), 0700); err != nil {
		return
	}
	if err = os.MkdirAll(folder, 0700); err != nil {
		return
	}
	if _, e := os.Stat(final); e == nil && !overwriteDest {
		err = errors.New("destination already exists; rename or move it before retrying")
		return
	}
	var adopted *os.File
	var adoptedSum hash.Hash
	var adoptedSize int64
	if ordinaryHandlePublish && !j.LoginRetryGuard && !j.PortablePublicOnly {
		var switched bool
		adopted, adoptedSum, adoptedSize, switched, err = a.adoptOrdinaryPart(ctx, j, part, etag, modified)
		if err != nil {
			return
		}
		if switched {
			a.mu.Lock()
			final, part = a.paths(j)
			etag, modified = j.ETag, j.Modified
			a.mu.Unlock()
		}
		if adopted != nil {
			defer adopted.Close()
		}
	}
	retryStage := j.LoginRetryGuard
	var offset int64
	if adopted != nil {
		offset = adoptedSize
	} else if !retryStage {
		if st, e := os.Stat(part); e == nil {
			offset = st.Size()
		}
	}
	if (etag == "" && modified == "") || retryStage {
		offset = 0
		etag, modified = "", ""
	}
	req, e := http.NewRequestWithContext(ctx, "GET", j.URL, nil)
	if e != nil {
		err = e
		return
	}
	setDownloadReferrer(req, referrer)
	setDownloadUserAgent(req, userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		if etag != "" {
			req.Header.Set("If-Range", etag)
		} else {
			req.Header.Set("If-Range", modified)
		}
	}
	client := a.downloadClientForProxy(proxy, j)
	var syncPlan *sailSyncTransferPlan
	if j.SyncCaptureRequested && !j.PortablePublicOnly && j.CredentialID == "" && offset == 0 {
		plan, planErr := planSailSyncTransfer(j.URL, userAgent, referrer, proxy)
		if planErr == nil {
			planned, clientErr := plan.client(nil, nil)
			if clientErr == nil {
				client.CloseIdleConnections()
				// Preserve ordinary redirect download behavior; redirected responses
				// remain ineligible for capture and never gain source evidence.
				planned.CheckRedirect = downloadRedirect
				client = a.attachDownloadQuota(planned, j)
				req, e = plan.request(ctx)
				if e != nil {
					err = e
					return
				}
				syncPlan = &plan
			}
		}
	}
	defer client.CloseIdleConnections()
	resp, e := client.Do(req)
	if e == nil && browserHandoffRequest(j) {
		sailLogC("BROWSER", "handoff: %s asked %s, answered %d (final %s); original %s; sign-in cookies remembered for this host: %t", j.RequestID[:min(len(j.RequestID), 8)], handoffLogAddr(j.URL), resp.StatusCode, handoffLogAddr(resp.Request.URL.String()), handoffLogAddr(browserOriginalURL(j)), browserCookiesKnown(j.URL))
	}
	if e == nil && syncPlan == nil && browserServerRefused(resp.StatusCode) {
		// A browser handoff carries the address after redirects. Such an address can be a short-lived signed link that
		// has expired, so ask again from the address the browser started with. Redirects are followed from there.
		if orig := browserOriginalURL(j); orig != "" && orig != j.URL {
			if req2, e2 := newOriginalRequest(ctx, req, orig, referrer, userAgent); e2 == nil {
				resp.Body.Close()
				resp, e = client.Do(req2)
				if e == nil {
					sailLogC("BROWSER", "handoff: asked again from the original address %s, answered %d", handoffLogAddr(orig), resp.StatusCode)
				} else {
					sailLogC("BROWSER", "handoff: asked again from the original address %s, failed", handoffLogAddr(orig))
				}
			}
		}
	}
	if e != nil {
		err = transferErrorFor(j, e)
		err = proxyRefusalError(err)
		return
	}
	defer func() { resp.Body.Close() }() // resp is replaced by the 416 restart below
	var syncObserver *sailSyncGETEvidence
	if syncPlan != nil {
		syncObserver, _ = syncPlan.accept(resp)
	}
	guardedBody := newStallBody(resp.Body)
	var responseBody io.Reader = guardedBody
	if syncObserver != nil {
		responseBody = syncObserver.observeBody(guardedBody)
	}
	defer client.CloseIdleConnections()
	// A resume that asks past the end because the part already holds every byte (Sail stopped
	// after the last byte, before publishing) is answered 416. That is a finished download, not
	// an error: publish the part. A part longer than the file cannot be trusted, so it restarts
	// from zero with a plain request.
	partComplete := false
	responseTotal := int64(-1)
	if resp.StatusCode == 416 && offset > 0 {
		total416, ok := parseUnsatisfiableRange(resp.Header.Get("Content-Range"))
		if !ok && knownTotal > 0 {
			total416, ok = knownTotal, true
		}
		switch {
		case ok && offset == total416:
			partComplete = true
			responseTotal = total416
		case ok && offset > total416:
			resp.Body.Close()
			offset, etag, modified = 0, "", ""
			req2, e2 := http.NewRequestWithContext(ctx, "GET", j.URL, nil)
			if e2 != nil {
				err = e2
				return
			}
			setDownloadReferrer(req2, referrer)
			setDownloadUserAgent(req2, userAgent)
			req2.Header.Set("Accept-Encoding", "identity")
			resp, e = client.Do(req2)
			if e != nil {
				err = proxyRefusalError(transferErrorFor(j, e))
				return
			}
			syncObserver = nil
			responseBody = newStallBody(resp.Body)
		default:
			err = errors.New("server sent an invalid resume range")
			return
		}
	}
	if !partComplete && resp.StatusCode != 200 && resp.StatusCode != 206 {
		if resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
			err = transientHTTPError{Code: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
		} else {
			browserRefused = browserServerRefused(resp.StatusCode)
			if resp.StatusCode == 407 {
				err = errProxyLoginRefused
			} else if resp.StatusCode == 401 || resp.StatusCode == 403 {
				err = errors.New(authRefusedMessage)
			} else {
				err = fmt.Errorf("server returned HTTP %d; retry with a fresh direct link", resp.StatusCode)
			}
		}
		return
	}
	rangeChunk := false // the body is one range of the file; more ranges may follow (see the continuation loop)
	curETag, curModified := etag, modified
	if !partComplete {
		if nonIdentityContentEncoding(resp) {
			err = errContentEncoding
			return
		}
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") && !strings.HasSuffix(strings.ToLower(j.Name), ".html") && !strings.HasSuffix(strings.ToLower(j.Name), ".htm") {
			err = errors.New("The server returned a web page, not the requested file. This link may need sign-in or a fresh direct download URL. Browser fallback remains available.")
			return
		}
		if resp.StatusCode == 206 {
			// A capped range (end before the last byte, or an unknown total "/*") is
			// accepted: this chunk is written and the rest is asked for in further
			// range requests, instead of the resume failing forever.
			start, end, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok || start != offset || (resp.ContentLength >= 0 && resp.ContentLength != end-start+1) {
				err = errors.New("server sent an invalid resume range")
				return
			}
			if syncObserver != nil && (total < 0 || end < total-1) {
				err = errors.New("server sent an invalid resume range")
				return
			}
			responseTotal = total
			rangeChunk = true
			if offset > 0 && ((etag != "" && resp.Header.Get("ETag") != etag) || (etag == "" && modified != "" && resp.Header.Get("Last-Modified") != modified)) {
				err = errors.New("remote file changed; restart with a new download")
				return
			}
		}
		if resp.StatusCode == 200 {
			offset = 0
		}
		if v := resp.Header.Get("ETag"); v != "" && !strings.HasPrefix(v, "W/") {
			curETag = v
		} else if resp.StatusCode == 200 {
			curETag = ""
		}
		if v := resp.Header.Get("Last-Modified"); v != "" {
			curModified = v
		}
	}
	partBind := ""
	if ordinaryHandlePublish && resp.Request != nil && resp.Request.URL != nil {
		partBind = a.requestBind(j, resp.Request.URL)
		if adopted != nil && offset > 0 {
			a.mu.Lock()
			cp := j.PartState
			a.mu.Unlock()
			if cp == nil || cp.Bind != partBind { // the answer came from a different resource or context than the proof
				err = errors.New("remote file changed; restart with a new download")
				return
			}
		}
	}
	flags := os.O_CREATE | os.O_WRONLY
	if ordinaryHandlePublish && !j.LoginRetryGuard && !j.PortablePublicOnly {
		flags = os.O_CREATE | os.O_RDWR // the publish reads and hashes through this same handle
	}
	if offset == 0 {
		flags |= os.O_TRUNC
	}
	var f *os.File
	if retryStage {
		// Exclusive creation of a fresh stage; the handle is the only way this attempt touches the file.
		f, e = openExclusiveStage(filepath.Dir(part), filepath.Base(part))
	} else if j.PortablePublicOnly {
		root, openErr := os.OpenRoot(filepath.Dir(part))
		if openErr != nil {
			err = openErr
			return
		}
		f, e = root.OpenFile(filepath.Base(part), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		root.Close()
	} else if ordinaryHandlePublish && adopted != nil {
		f = adopted
		if offset == 0 { // the server restarted the body: the adopted file is rewritten from zero through its own handle
			if e = f.Truncate(0); e == nil {
				_, e = f.Seek(0, io.SeekStart)
			}
			adoptedSum = nil
		}
	} else if ordinaryHandlePublish {
		f, e = openExclusiveStage(filepath.Dir(part), filepath.Base(part)) // created here, never adopted by name
	} else {
		f, e = os.OpenFile(part, flags, 0600)
	}
	if e != nil {
		err = e
		return
	}
	defer f.Close()
	staged := false
	var partSum hash.Hash
	var partLen int64
	gatedPart := ordinaryHandlePublish && !retryStage && !j.PortablePublicOnly
	if gatedPart {
		if offset > 0 && adoptedSum != nil {
			partSum, partLen = adoptedSum, offset
		} else {
			partSum = sha256.New()
		}
		defer func() {
			if staged {
				a.mu.Lock()
				j.PartState = nil
				a.mu.Unlock()
				return
			}
			f.Sync()
			a.recordPart(j, part, partSum, partLen, partBind)
			a.mu.Lock()
			a.saveCheckpoint(j)
			a.mu.Unlock()
		}()
	}
	if retryStage {
		// An attempt that stops before publishing empties its own stage through the handle (never by path); it cannot be resumed anyway. Best effort: a failed truncate is not reported as an empty stage.
		defer func() {
			if !staged {
				f.Truncate(0)
			}
		}()
	}
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return
	}
	total := int64(-1)
	if responseTotal >= 0 {
		total = responseTotal
	} else if resp.StatusCode == 200 && resp.ContentLength >= 0 {
		// A 206 with an unknown total ("/*") keeps total unknown: its Content-Length is
		// only this chunk, and treating it as the whole file would publish a truncated file.
		total = offset + resp.ContentLength
	}
	if e := checkDownloadSpace(filepath.Dir(f.Name()), total-offset); e != nil {
		err = e
		return
	}
	a.mu.Lock()
	j.Done = offset
	j.SegmentCount = 1
	j.ResumeEvidence = "restart"
	if resp.StatusCode == 206 || partComplete {
		j.ResumeEvidence = "validated"
	} else if strings.EqualFold(resp.Header.Get("Accept-Ranges"), "bytes") {
		j.ResumeEvidence = "unknown"
	}
	j.Connections = 1
	j.Segments = []ConnectionInfo{{Index: 1, Start: offset, End: total - 1, Done: offset, Total: total, Status: "downloading"}}
	j.Total = total
	if !partComplete { // a 416 carries no new validator; keep the one the part was resumed with
		j.ETag = resp.Header.Get("ETag")
		if strings.HasPrefix(j.ETag, "W/") {
			j.ETag = ""
		}
		j.Modified = resp.Header.Get("Last-Modified")
		captureJobServerDate(j, resp.Header.Get("Last-Modified"))
	}
	a.save()
	a.mu.Unlock()
	buf := make([]byte, 32768)
	last := time.Now()
	lastBytes := offset
	saveAt := time.Now()
	// readChunk writes one response body to the part file. A capped range answer is
	// followed by further range requests below, each read through here.
	readChunk := func(body io.Reader) error {
		for {
			started := time.Now()
			n, re := body.Read(buf)
			if n > 0 {
				wn, we := f.Write(buf[:n])
				if gatedPart && wn > 0 {
					partSum.Write(buf[:wn])
					partLen += int64(wn)
				}
				if we != nil {
					return we
				}
				if wn != n {
					return io.ErrShortWrite
				}
				a.mu.Lock()
				j.Done += int64(n)
				if len(j.Segments) == 1 {
					j.Segments[0].Done = j.Done
				}
				limit := a.jobSpeedLimit(j)
				if time.Since(last) >= 500*time.Millisecond {
					j.Speed = int64(float64(j.Done-lastBytes) / time.Since(last).Seconds())
					if len(j.Segments) == 1 {
						j.Segments[0].Speed = j.Speed
					}
					last = time.Now()
					lastBytes = j.Done
				}
				checkpointDue := gatedPart && time.Since(saveAt) > 2*time.Second
				if !checkpointDue && time.Since(saveAt) > 2*time.Second {
					a.save()
					saveAt = time.Now()
				}
				a.mu.Unlock()
				if checkpointDue { // fsync and record outside the global lock, then save
					if f.Sync() == nil {
						a.recordPart(j, part, partSum, partLen, partBind)
					}
					a.mu.Lock()
					a.saveCheckpoint(j)
					a.mu.Unlock()
					saveAt = time.Now()
				}
				if limit > 0 {
					wait := time.Duration(float64(n)/float64(limit)*float64(time.Second)) - time.Since(started)
					if wait > 0 {
						select {
						case <-ctx.Done():
							return ctx.Err()
						case <-time.After(wait):
						}
					}
				}
			}
			if re == io.EOF {
				return nil
			}
			if re != nil {
				return re
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
		}
	}
	if !partComplete {
		if err = readChunk(responseBody); err != nil {
			return
		}
	}
	// The server capped its range answer (or does not know the total): keep asking for the
	// next range from the byte after the last one written, until the file is complete. A 416
	// naming exactly the bytes already held is the end of an unknown-total file.
	for rangeChunk {
		a.mu.Lock()
		doneNow := j.Done
		a.mu.Unlock()
		if total >= 0 && doneNow >= total {
			break
		}
		req2, e2 := http.NewRequestWithContext(ctx, "GET", j.URL, nil)
		if e2 != nil {
			err = e2
			return
		}
		setDownloadReferrer(req2, referrer)
		setDownloadUserAgent(req2, userAgent)
		req2.Header.Set("Accept-Encoding", "identity")
		req2.Header.Set("Range", fmt.Sprintf("bytes=%d-", doneNow))
		if curETag != "" {
			req2.Header.Set("If-Range", curETag)
		} else if curModified != "" {
			req2.Header.Set("If-Range", curModified)
		}
		resp2, e2 := client.Do(req2)
		if e2 != nil {
			err = proxyRefusalError(transferErrorFor(j, e2))
			return
		}
		if resp2.StatusCode == 416 {
			total416, ok := parseUnsatisfiableRange(resp2.Header.Get("Content-Range"))
			resp2.Body.Close()
			if ok && doneNow == total416 {
				total = doneNow
				a.mu.Lock()
				j.Total = total
				if len(j.Segments) == 1 {
					j.Segments[0].End = total - 1
					j.Segments[0].Total = total
				}
				a.mu.Unlock()
				break
			}
			err = errors.New("server sent an invalid resume range")
			return
		}
		if resp2.StatusCode != 206 {
			code, retryAfter := resp2.StatusCode, resp2.Header.Get("Retry-After")
			resp2.Body.Close()
			switch {
			case code == 429 || code == 502 || code == 503 || code == 504:
				err = transientHTTPError{Code: code, RetryAfter: retryAfter}
			case code == 200:
				err = errors.New("remote file changed; restart with a new download")
			case code == 407:
				err = errProxyLoginRefused
			case code == 401 || code == 403:
				err = errors.New(authRefusedMessage)
			default:
				err = fmt.Errorf("server returned HTTP %d; retry with a fresh direct link", code)
			}
			return
		}
		if nonIdentityContentEncoding(resp2) {
			resp2.Body.Close()
			err = errContentEncoding
			return
		}
		start, end, chunkTotal, ok := parseContentRange(resp2.Header.Get("Content-Range"))
		if !ok || start != doneNow || (resp2.ContentLength >= 0 && resp2.ContentLength != end-start+1) || (total >= 0 && chunkTotal >= 0 && chunkTotal != total) {
			resp2.Body.Close()
			err = errors.New("server sent an invalid resume range")
			return
		}
		if (curETag != "" && resp2.Header.Get("ETag") != curETag) || (curETag == "" && curModified != "" && resp2.Header.Get("Last-Modified") != curModified) {
			resp2.Body.Close()
			err = errors.New("remote file changed; restart with a new download")
			return
		}
		if ordinaryHandlePublish && resp2.Request != nil && resp2.Request.URL != nil && partBind != "" && a.requestBind(j, resp2.Request.URL) != partBind {
			resp2.Body.Close()
			err = errors.New("remote file changed; restart with a new download")
			return
		}
		if chunkTotal >= 0 && total < 0 {
			total = chunkTotal
			if e := checkDownloadSpace(filepath.Dir(f.Name()), total-doneNow); e != nil {
				resp2.Body.Close()
				err = e
				return
			}
			a.mu.Lock()
			j.Total = total
			if len(j.Segments) == 1 {
				j.Segments[0].End = total - 1
				j.Segments[0].Total = total
			}
			a.mu.Unlock()
		}
		e2 = readChunk(newStallBody(resp2.Body))
		resp2.Body.Close()
		if e2 != nil {
			err = e2
			return
		}
		a.mu.Lock()
		progressed := j.Done > doneNow
		a.mu.Unlock()
		if !progressed {
			err = errors.New("server sent an invalid resume range")
			return
		}
	}
	a.mu.Lock()
	done := j.Done
	a.mu.Unlock()
	if total >= 0 && done != total {
		err = io.ErrUnexpectedEOF
		return
	}
	if err = a.beginFinalizing(ctx, j); err != nil {
		return
	}
	if err = f.Sync(); err != nil {
		return
	}
	if retryStage {
		// The body is complete and verified: never empty it, whether or not publishing works.
		staged = true
		_, err = a.publishRetryStage(ctx, j, f, final)
		return
	}
	if ordinaryHandlePublish && !j.PortablePublicOnly {
		staged = true
		err = a.publishOrdinaryHandle(ctx, j, f, final, func(p *FilePublishReceipt) {
			a.admitSyncCapture(ctx, j, syncObserver, p)
		})
		return
	}
	staged = true
	if err = f.Close(); err != nil {
		return
	} // Link refuses overwrite atomically, including races with another program.
	err = a.publishFile(ctx, j, part, final, func(p *FilePublishReceipt) {
		a.admitSyncCapture(ctx, j, syncObserver, p)
	})
}
func jsonOut(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func (a *App) handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Host != a.host {
		http.Error(w, "Invalid host", 403)
		return
	}
	origin := r.Header.Get("Origin")
	extensionOrigin := strings.HasPrefix(origin, "chrome-extension://") || strings.HasPrefix(origin, "moz-extension://")
	if extensionOrigin {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Headers", "X-Sail, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Vary", "Origin")
	}
	if r.Method == "OPTIONS" && extensionOrigin {
		w.WriteHeader(204)
		return
	}
	if r.URL.Path == "/sail-hello" && r.Method == "GET" && extensionOrigin && r.Header.Get("X-Sail") == "1" {
		// The extension asks every port of the block who answers. The reply carries only a fingerprint of the private
		// link, so the token is sent later, and only to the port whose fingerprint matches.
		jsonOut(w, map[string]string{"app": "sail", "fp": linkFingerprint(a.token)})
		return
	}
	prefix := "/" + a.token + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		// The extension's background worker and its page scripts do not always send an extension
		// Origin, so a refused request was not recorded as a stale link and the Browser connection
		// tab kept saying the extension was simply not connected. A request that carries the Sail
		// header and a token-shaped first path segment is the extension holding an old link; a web
		// page cannot set that header without a preflight this handler does not approve.
		if extensionOrigin || (r.Header.Get("X-Sail") == "1" && wrongTokenPath(r.URL.Path)) {
			extActivity.stale()
		}
		http.NotFound(w, r)
		return
	}
	route := strings.TrimPrefix(r.URL.Path, prefix)
	if extensionOrigin && r.Method != "OPTIONS" {
		extActivity.seen(route)
	}
	if strings.HasPrefix(route, "guide/step-") && strings.HasSuffix(route, ".png") && r.Method == "GET" {
		if b, e := guideImages.ReadFile(route); e == nil {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "max-age=86400")
			w.Write(b)
			return
		}
		http.NotFound(w, r)
		return
	}
	if route == "creator-avatar.jpg" && r.Method == "GET" {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "max-age=86400")
		w.Write(creatorAvatarJPG)
		return
	}
	if route == "sail-icon.svg" && r.Method == "GET" {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write(appIconSVG)
		return
	}
	if strings.HasPrefix(route, "torrent-stream/") {
		a.torrentStreamHTTP(w, r, route)
		return
	}
	if strings.HasPrefix(route, "subtitle-auto/") {
		a.torrentSubtitleHTTP(w, r, route)
		return
	}
	if strings.HasPrefix(route, "torrent-stream-next/") {
		a.torrentStreamNextHTTP(w, r, route)
		return
	}
	if strings.HasPrefix(route, "torrent-stream-prev/") {
		a.torrentStreamPrevHTTP(w, r, route)
		return
	}
	if strings.HasPrefix(route, "torrent-sub-file/") {
		a.torrentSubFileHTTP(w, r, route)
		return
	}
	if serveLocale(w, r, route) {
		return
	}
	if route == "settings-defaults" && r.Method == "GET" {
		home, _ := os.UserHomeDir()
		jsonOut(w, map[string]interface{}{"Language": "en", "Folder": filepath.Join(home, "Downloads", "Sail"), "Limit": 0, "MaxConnections": 4, "HideProgressOnStart": false, "HideCompletion": false, "ConnectionRules": []ConnectionRule{}})
		return
	}
	if route == "language" && r.Method == "POST" {
		var q struct{ Language string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&q) != nil || !validLanguage(q.Language) {
			http.Error(w, "Invalid language", 400)
			return
		}
		if r.Header.Get("X-Sail") != "1" {
			http.Error(w, "Forbidden", 403)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.host && !extensionOrigin {
			http.Error(w, "Invalid origin", 403)
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		previous := a.state.Language
		a.state.Language = q.Language
		if e := a.save(); e != nil {
			a.state.Language = previous
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if route == "help" && r.Method == "GET" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		a.mu.Lock()
		language := a.state.Language
		theme := a.state.Theme
		a.mu.Unlock()
		page := localizedHelp(helpPage, language)
		if theme == "light" || theme == "system" {
			page = bytes.Replace(page, []byte("<html "), []byte("<html data-theme=\""+theme+"\" "), 1)
		}
		w.Write(page)
		return
	}
	if route == "batch_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(batchUIJS)
		return
	}
	if route == "batch.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(batchJS)
		return
	}
	if route == "torrents_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(torrentsUIJS)
		return
	}
	if route == "tools_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(toolsUIJS)
		return
	}
	if route == "zip_preview_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(zipPreviewUIJS)
		return
	}
	if route == "download_proxy_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(downloadProxyUIJS)
		return
	}
	if route == "portable_plans_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(portablePlansUIJS)
		return
	}
	if route == "portable_settings_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(portableSettingsUIJS)
		return
	}
	if route == "grabber_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(grabberUIJS)
		return
	}
	if route == "sync_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(syncUIJS)
		return
	}
	if route == "startup_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(startupUIJS)
		return
	}
	if route == "when_done_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(whenDoneUIJS)
		return
	}
	if route == "clipboard_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(clipboardUIJS)
		return
	}
	if route == "virus_check_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(virusCheckUIJS)
		return
	}
	if route == "completion_sound_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(completionSoundUIJS)
		return
	}
	if route == "native_feel_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(nativeFeelUIJS)
		return
	}
	if route == "native_feel_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(nativeFeelUIJS)
		return
	}
	if route == "scan_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(scanUIJS)
		return
	}
	if route == "server_date_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(serverDateUIJS)
		return
	}
	if route == "user_agent_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(userAgentUIJS)
		return
	}
	if route == "link_drop.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(linkDropJS)
		return
	}
	if route == "contextmenu_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(contextMenuUIJS)
		return
	}
	if route == "toolbar_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(toolbarUIJS)
		return
	}
	if route == "theme.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(themeJS)
		return
	}
	if route == "flag" && r.Method == "GET" {
		serveFlag(w, r)
		return
	}
	if route == "meta-img" && r.Method == "GET" {
		a.serveMetaImage(w, r)
		return
	}
	if route == "meta-frame" && r.Method == "GET" {
		a.serveMetaFrame(w, r)
		return
	}
	if route == "meta-frame" && r.Method == "GET" {
		a.serveMetaFrame(w, r)
		return
	}
	if route == "meta-frame" && r.Method == "GET" {
		a.serveMetaFrame(w, r)
		return
	}
	if route == "theme.css" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Write(themeCSS)
		return
	}
	if route == "list_appearance_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(listAppearanceUIJS)
		return
	}
	if route == "download_quota_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(downloadQuotaUIJS)
		return
	}
	if route == "url_history_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(urlHistoryUIJS)
		return
	}
	if route == "smart_rules_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(smartRulesUIJS)
		return
	}
	if route == "categories_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(categoriesUIJS)
		return
	}
	if route == "settings_layout_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(settingsLayoutUIJS)
		return
	}
	if route == "dynamic_ui.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(dynamicUIJS)
		return
	}
	if route == "app.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(appJS)
		return
	}
	if route == "locale.js" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write(localeJS)
		return
	}
	if route == "" && r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-src 'self'; form-action 'none'")
		pageServes.Add(1)
		theme := "dark"
		// The page must never wait for a long operation that holds the main lock, or its window stays blank.
		if a.mu.TryLock() {
			theme = a.state.Theme
			a.mu.Unlock()
		}
		if theme != "light" && theme != "system" {
			theme = "dark"
		}
		w.Write([]byte(strings.Replace(string(page), `<html dir="ltr"`, `<html data-theme="`+theme+`" dir="ltr"`, 1)))
		return
	}
	if r.Header.Get("X-Sail") != "1" {
		http.Error(w, "Forbidden", 403)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.host && !extensionOrigin {
		http.Error(w, "Invalid origin", 403)
		return
	}
	if route == "extension-log" && r.Method == "POST" {
		var q struct{ Message string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&q) == nil {
			sailLogC("EXTENSION", "extension %s", q.Message)
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	notePageRequest()
	if route == "app-log" && r.Method == "GET" {
		dir := appLogDirFor(a.dir)
		// The view asks for the newest lines only; Copy log asks for the whole log.
		if r.URL.Query().Get("tail") == "1" {
			text, truncated := readAppLogTail(dir)
			jsonOut(w, map[string]interface{}{"Text": text, "Path": filepath.Join(dir, appLogName), "Truncated": truncated, "Lines": strings.Count(text, "\n")})
			return
		}
		text := readAppLog(dir)
		jsonOut(w, map[string]interface{}{"Text": text, "Path": filepath.Join(dir, appLogName), "Truncated": false, "Lines": strings.Count(text, "\n")})
		return
	}
	if route == "sail-update" && r.Method == "POST" {
		a.sailUpdateAPI(w, r)
		return
	}
	if route == "open-external" && r.Method == "POST" {
		var q struct{ Url string }
		if r.Header.Get("X-Sail") != "1" || json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&q) != nil {
			http.Error(w, "Forbidden", 403)
			return
		}
		u, e := cleanExternalURL(q.Url)
		if e == nil {
			e = openBrowserFn(u)
		}
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if route == "open-external" && r.Method == "POST" {
		var q struct{ Url string }
		if r.Header.Get("X-Sail") != "1" || json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&q) != nil {
			http.Error(w, "Forbidden", 403)
			return
		}
		u, e := cleanExternalURL(q.Url)
		if e == nil {
			e = openBrowserFn(u)
		}
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if route == "open-external" && r.Method == "POST" {
		var q struct{ Url string }
		if r.Header.Get("X-Sail") != "1" || json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&q) != nil {
			http.Error(w, "Forbidden", 403)
			return
		}
		u, e := cleanExternalURL(q.Url)
		if e == nil {
			e = openBrowserFn(u)
		}
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if route == "open-external" && r.Method == "POST" {
		var q struct{ Url string }
		if r.Header.Get("X-Sail") != "1" || json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&q) != nil {
			http.Error(w, "Forbidden", 403)
			return
		}
		u, e := cleanExternalURL(q.Url)
		if e == nil {
			e = openBrowserFn(u)
		}
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if route == "open-log-folder" && r.Method == "POST" {
		if e := openFolder(a.dir); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if route == "view-loaded" || route == "view-error" {
		a.viewReport(w, r, route)
		return
	}
	if route == "credentials" && r.Method == "POST" {
		a.credentialAPI(w, r)
		return
	}
	if route == "proxy-logins" && r.Method == "POST" {
		a.proxyLoginAPI(w, r)
		return
	}
	if route == "grabber" && r.Method == "POST" {
		a.grabberAPI(w, r)
		return
	}
	if route == "sync" && r.Method == "POST" {
		a.syncAPI(w, r)
		return
	}
	if route == "portable-plans" && r.Method == "POST" {
		a.portablePlansAPI(w, r)
		return
	}
	if route == "portable-settings" && r.Method == "POST" {
		a.portableSettingsAPI(w, r)
		return
	}
	if a.doneCommitted.Load() && r.Method != "GET" && route != "when-done-cancel" && route != "job" && route != "bulk-jobs" {
		http.Error(w, "Sail is closing because all downloads finished. Try again after it restarts.", 503)
		return
	}
	if route == "cli-control" && r.Method == "POST" {
		a.sailCLIAPI(w, r)
		return
	}
	if route == "dynamic-job" && r.Method == "POST" {
		a.dynamicJobAPI(w, r)
		return
	}
	if route == "torrents" && r.Method == "POST" {
		a.torrentRoute(w, r)
		return
	}
	if route == "tools" && r.Method == "POST" {
		a.toolsAPI(w, r)
		return
	}
	if strings.HasPrefix(route, "playlist-") && r.Method == "POST" {
		a.playlistAPI(w, r)
		return
	}
	if (route == "video-info" || route == "video-add" || route == "stream-add") && r.Method == "POST" {
		a.videoAPI(w, r)
		return
	}
	if r.Method == "POST" && (route == "batch-preview" || route == "text-preview" || route == "batch-admit" || route == "text-export") {
		var q struct {
			Spec                              BatchRangeSpec
			Text                              string
			Entries                           []BatchAdmissionEntry
			QueueID, Folder, RequestID, Scope string
			Credential                        string
			IDs                               []string
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "Invalid or oversized batch request", 400)
			return
		}
		fail := func(e error) { http.Error(w, e.Error(), 400) }
		switch route {
		case "batch-preview":
			preview, e := PreviewBatchRange(q.Spec)
			if e != nil {
				fail(e)
				return
			}
			urls, e := GenerateBatchRange(r.Context(), q.Spec)
			if e != nil {
				fail(e)
				return
			}
			jsonOut(w, map[string]interface{}{"preview": preview, "urls": urls})
			return
		case "text-preview":
			review, e := ParseURLText(r.Context(), q.Text, URLTextLimits{})
			if e != nil {
				fail(e)
				return
			}
			jsonOut(w, review)
			return
		case "batch-admit":
			a.mu.Lock()
			defer a.mu.Unlock()
			ids, e := a.admitBatchWithLogin(q.Entries, q.QueueID, q.Folder, q.RequestID, q.Credential, extensionOrigin)
			if e != nil {
				fail(e)
				return
			}
			missing := 0
			for _, id := range ids {
				if !a.hasJob(id) {
					missing++
				}
			}
			skipped := len(q.Entries) - len(ids)
			if skipped < 0 {
				skipped = 0
			}
			jsonOut(w, map[string]interface{}{"ids": ids, "removed": missing, "skipped": skipped})
			return
		case "text-export":
			a.mu.Lock()
			var urls []string
			ids := map[string]bool{}
			for _, id := range q.IDs {
				ids[id] = true
			}
			if q.Scope != "all" && q.Scope != "selected" && q.Scope != "queue" {
				a.mu.Unlock()
				fail(errors.New("Choose an export scope"))
				return
			}
			for _, j := range a.state.Jobs {
				if q.Scope == "all" || (q.Scope == "selected" && ids[j.ID]) || (q.Scope == "queue" && j.QueueID == q.QueueID) {
					urls = append(urls, j.URL)
				}
			}
			a.mu.Unlock()
			if len(urls) > 1000 {
				fail(errors.New("This export contains more than 1000 links. Select a smaller set or queue"))
				return
			}
			for i, raw := range urls {
				if ValidateSailListURL(raw) != nil {
					fail(fmt.Errorf("Download list entry %d cannot be exported as a safe HTTP(S) link. Select other entries", i+1))
					return
				}
			}
			text, e := ExportURLText(r.Context(), urls, URLTextLimits{})
			if e != nil {
				fail(e)
				return
			}
			jsonOut(w, map[string]string{"text": text})
			return
		}
	}
	if route == "replace-address" && r.Method == "POST" {
		var q struct{ ID, URL string }
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		if e := a.replaceDownloadAddress(r.Context(), q.ID, q.URL); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}
	if route == "suggest-filename" && r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		var q struct{ ID, Folder, Name string }
		if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		name, e := a.suggestUnusedFilename(q.ID, q.Folder, q.Name)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]string{"name": name})
		return
	}
	if (route == "resume-candidates" || route == "resume-adopt") && r.Method == "POST" {
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		if !resumeExistingEnabled {
			http.Error(w, "Resuming from an earlier file is not available in this build", 400)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var q struct{ ID, Source string }
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		if route == "resume-adopt" {
			if e := a.adoptEarlierPartial(r.Context(), q.ID, q.Source); e != nil {
				http.Error(w, e.Error(), 400)
				return
			}
			jsonOut(w, map[string]string{"id": q.ID})
			return
		}
		a.mu.Lock()
		var list []map[string]interface{}
		for _, j := range a.state.Jobs {
			if j.ID == q.ID {
				for _, c := range a.earlierPartialsFor(j.URL, j.ID) {
					list = append(list, map[string]interface{}{"source": c.Name, "bytes": c.Size})
				}
			}
		}
		a.mu.Unlock()
		jsonOut(w, map[string]interface{}{"candidates": list})
		return
	}
	if route == "manifest-review-consent" && r.Method == "POST" {
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		a.mu.Lock()
		proxy := a.state.DownloadProxy
		a.mu.Unlock()
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var q struct {
			URL             string
			Socks5hOverride bool
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		info, e := issueReviewConsent(q.URL, proxy, q.Socks5hOverride)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, info)
		return
	}
	if route == "manifest-review" && r.Method == "POST" {
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		a.mu.Lock()
		proxy := a.state.DownloadProxy
		a.mu.Unlock()
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var q struct {
			URL             string
			Consent         string
			Socks5hOverride bool
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		client := (*http.Client)(nil)
		if !manifestReviewDirectAllowed(proxy) {
			if !consumeReviewConsent(q.Consent, q.URL, proxy, q.Socks5hOverride) {
				http.Error(w, errManifestReviewProxy.Error(), 400)
				return
			}
			var ok bool
			if client, ok = proxiedReviewClient(proxy, q.Socks5hOverride); !ok {
				http.Error(w, errManifestReviewProxy.Error(), 400)
				return
			}
		} else {
			client = httpsOnlyReviewClient()
		}
		select {
		case manifestReviewSlots <- struct{}{}:
			defer func() { <-manifestReviewSlots }()
		default:
			http.Error(w, "Another manifest review is running. Try again in a moment", 429)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		rev, e := reviewStreamManifest(ctx, client, q.URL)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, rev)
		return
	}
	if route == "move-existing-aside" && r.Method == "POST" {
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		var q struct {
			ID, Folder, Name, To, Identity string
			Execute                        bool
		}
		if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		from, to, ident, e := a.moveExistingAside(q.ID, q.Folder, q.Name, q.To, q.Identity, q.Execute)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]string{"from": from, "to": to, "identity": ident})
		return
	}
	if route == "zip-preview" && r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var q struct{ ID string }
		if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		if a.vtHoldsOrigin(q.ID) {
			http.Error(w, vtHoldMessage, 409)
			return
		}
		a.zipPreview(w, r, q.ID)
		return
	}
	if route == "metadata" && r.Method == "POST" {
		var q struct {
			ID       string
			UseLogin bool
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		if a.vtHoldsOrigin(q.ID) {
			http.Error(w, vtHoldMessage, 409)
			return
		}
		a.metadata(w, r, q.ID, q.UseLogin)
		return
	}
	if route == "clear-recent-folders" && r.Method == "POST" {
		a.clearRecentFolders(w)
		return
	}
	if route == "choose-folder" && r.Method == "POST" {
		var q struct{ Folder string }
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q)
		a.mu.Lock()
		initial := a.nextDownloadFolder()
		if filepath.IsAbs(q.Folder) {
			initial = q.Folder
		}
		a.mu.Unlock()
		folder, e := chooseFolder(initial)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]string{"folder": folder})
		return
	}

	if (route == "sound-file" || route == "sound-preview") && r.Method == "POST" {
		var q struct{ SoundFile, Event string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&q) != nil {
			http.Error(w, "Invalid request", 400)
			return
		}
		// Same gates the locked path applies to every settings route: closing after all downloads finished, and the licence lock.
		if q.Event == "" {
			q.Event = "done"
		}
		if _, known := soundEventPrefix[q.Event]; !known {
			http.Error(w, "Unknown sound event", 400)
			return
		}
		a.mu.Lock()
		dir := a.dir
		_, copyName := a.eventSound(q.Event)
		a.mu.Unlock()
		if a.doneCommitted.Load() {
			http.Error(w, "Sail is closing because all downloads finished. Try again after it restarts.", 503)
			return
		}
		if route == "sound-preview" {
			kind := map[string]int{"done": soundDone, "failure": soundFailed, "queuestart": soundQueueStart, "queueend": soundQueueEnd}[q.Event]
			if copyName != "" {
				go playPrivateSoundOrDefaultKind(soundCopyPath(dir, copyName), kind)
			} else {
				go playSystemSound(kind)
			}
			jsonOut(w, map[string]bool{"ok": true})
			return
		}
		if e := a.saveEventSound(q.Event, q.SoundFile); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if route == "leftovers" && r.Method == "GET" {
		// Local review of kept files: full paths go only to the app's own page, never to a browser extension.
		if extensionOrigin {
			http.Error(w, "not available here", 403)
			return
		}
		for _, j := range a.state.Jobs {
			if j.ID == r.URL.Query().Get("id") {
				jsonOut(w, map[string]interface{}{"paths": append([]string{}, j.Leftovers...)})
				return
			}
		}
		http.Error(w, "unknown download", 404)
		return
	}
	if route == "state" && r.Method == "GET" {
		a.videoPendingMu.Lock()
		pendingVideoURL, pendingVideoTitle, pendingVideoView := a.pendingVideoURL, a.pendingVideoTitle, a.pendingVideoView
		a.videoPendingMu.Unlock()
		jsonOut(w, map[string]interface{}{"virusAvailable": a.vtServiceEnabled(), "powerAvailable": powerSupported, "resumeExistingAvailable": resumeExistingEnabled, "proxyLoginAvailable": proxyLoginEnabled && a.proxyLoginStoreHeld().available(), "proxyLoginSel": proxyLoginSelection(a.state.DownloadProxy, extensionOrigin), "clipboardAvailable": a.clipAvailable(), "clipboardFailed": a.clipFailed, "whenDoneSecs": a.doneSecsLeft(), "whenDoneAvailable": a.whenDoneAvailable(), "startup": a.startupView(), "torrentAssoc": a.assocView(), "torrentPort": a.torrentPort(), "torrentConnect": a.torrentConnect(), "torrentCapture": !a.state.NoTorrentCapture, "manifestReviewMode": manifestReviewMode(a.state.DownloadProxy), "settingsTokens": a.settingsTokens(), "state": a.syncSafeState(), "version": fullVersion(), "platform": runtime.GOOS + "/" + runtime.GOARCH, "desktop": a.desktop, "streamAvailable": streamBoundaryEnforced, "pendingVideoURL": pendingVideoURL, "pendingVideoTitle": pendingVideoTitle, "pendingVideoView": pendingVideoView, "extension": extActivity.view()})
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	var q struct {
		URL, Name, ID, Action, Folder, Code, Device, RequestID, Title string
		Description, Referrer                                         string
		ReviewDescription                                             *string
		Overwrite                                                     bool
		ExpectedSettingsToken                                         string
		TemporaryFolder                                               string
		Theme                                                         string
		CompactReview                                                 *bool
		SkipStartDialog                                               *bool
		NoAutoTools                                                   *bool
		HideNotifications                                             *bool
		HideTorrents                                                  *bool
		NoTorrentCapture                                              *bool
		TorrentCfg                                                    *TorrentSettings
		TrackerListURL                                                *string
		NoAutoUpdateCheck                                             *bool
		DuplicateLinks                                                *string
		LoginRetryID                                                  string
		MirrorList                                                    []string
		ManualUserAgent                                               string
		PreserveServerDate                                            bool
		DigestAuth                                                    bool
		KeepAwake, WakeForSchedule                                    bool
		ConvertEnabled                                                bool
		ConvertTarget                                                 string
		ShrinkMB                                                      int
		HFEnabled                                                     bool
		HFRepo                                                        string
		ExpectedHash                                                  string
		QueueSpeedLimit                                               int64
		SponsorBlock                                                  bool
		ScanEnabled                                                   bool
		ScanProgram, ScanArguments                                    string
		CompletionSound                                               bool
		SoundOnFailure                                                bool
		SoundQueueStart                                               bool
		SoundQueueEnd                                                 bool
		SoundFile                                                     string
		VirusMode                                                     string
		HashExpected                                                  string
		VirusKey                                                      string
		VirusChoice                                                   string
		VirusShownURL                                                 string
		ClipboardCapture                                              bool
		WhenDone                                                      string
		StartupOn                                                     bool
		StartupHidden                                                 bool
		ClipboardID                                                   string
		ClipboardURL                                                  string
		DownloadProxy                                                 DownloadProxy
		ListAppearance                                                DownloadListAppearance
		DownloadToolbar                                               DownloadToolbar
		Language                                                      string
		CategoryID                                                    *string
		Categories                                                    []DownloadCategory
		SmartRules                                                    []SmartRule
		CategoriesEnabled                                             bool
		ManualURLHistoryEnabled                                       bool
		ClearURLHistory                                               bool
		QuotaEnabled                                                  bool
		QuotaBytes, QuotaPeriodSeconds                                int64
		BrowserMIME, OriginalURL                                      string
		Credential                                                    string
		BrowserTotal                                                  *int64
		BrowserCookies, OriginalCookies                               string
		Limit                                                         int64
		SpeedLimitOverride                                            *int64
		ConnectionRules                                               []ConnectionRule
		ScheduledAt                                                   int64
		QueueID                                                       string
		Concurrent                                                    int
		MaxConnections                                                int
		IDs                                                           []string
		HideProgressOnStart                                           *bool
		HideCompletion                                                *bool
		RetryPolicy                                                   *DownloadRetryPolicy
		Recurring                                                     *QueueRecurringPolicy
	}
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	fail := func(e error) { http.Error(w, e.Error(), 400) }
	if a.doneCommitted.Load() && r.Method != "GET" && !(route == "when-done-cancel" || route == "job" && (q.Action == "pause" || q.Action == "cancel") || route == "bulk-jobs" && (q.Action == "pause" || q.Action == "pause-all")) {
		http.Error(w, "Sail is closing because all downloads finished. Try again after it restarts.", 503)
		return
	}
	key := route
	if route == "managed-queue" && q.Action == "save" || route == "job-properties" || route == "job-speed-limit" || route == "job-retry-policy" || route == "job-category" {
		key += ":" + q.ID
	}
	if route == "recurring-queue" {
		key += ":" + q.QueueID
	}
	if q.ExpectedSettingsToken != "" && a.settingsTokens()[key] != q.ExpectedSettingsToken {
		http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
		return
	}
	switch route {
	case "download-quota-status":
		jsonOut(w, a.downloadQuotaStatus(time.Now()))
		return
	case "download-quota":
		if q.ExpectedSettingsToken == "" || q.ExpectedSettingsToken != a.downloadQuotaToken() {
			http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
			return
		}
		if q.Action != "apply" && q.Action != "reset" {
			fail(errors.New("Choose quota apply or explicit reset"))
			return
		}
		if e := a.configureDownloadQuota(q.QuotaEnabled, q.QuotaBytes, q.QuotaPeriodSeconds, q.Action == "reset"); e != nil {
			fail(e)
			return
		}
		jsonOut(w, a.downloadQuotaStatus(time.Now()))
		return
	case "manual-url-history":
		if q.ExpectedSettingsToken == "" {
			fail(errors.New("Settings changed in another window. Cancel to reload saved values before applying."))
			return
		}
		if e := a.saveManualURLHistory(q.ManualURLHistoryEnabled, q.ClearURLHistory); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "download-proxy":
		if e := a.saveDownloadProxy(q.DownloadProxy); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "server-date":
		if q.ExpectedSettingsToken == "" {
			fail(errors.New("Settings changed in another window. Cancel to reload saved values before applying."))
			return
		}
		if e := a.savePreserveServerDate(q.PreserveServerDate); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "startup-set":
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		if q.ExpectedSettingsToken == "" || q.ExpectedSettingsToken != a.settingsTokens()[route] {
			http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
			return
		}
		if e := a.saveStartup(q.StartupOn, q.StartupHidden); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "when-done", "when-done-cancel":
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		if route == "when-done" && (q.ExpectedSettingsToken == "" || q.ExpectedSettingsToken != a.settingsTokens()[route]) {
			http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
			return
		}
		if route == "when-done" {
			if e := a.saveWhenDone(q.WhenDone); e != nil {
				fail(e)
				return
			}
		} else {
			a.doneCancel()
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "clipboard-capture", "clipboard-list", "clipboard-use", "clipboard-dismiss":
		// Local page only. Candidate text never goes to extensions or general state.
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		if route == "clipboard-capture" && (q.ExpectedSettingsToken == "" || q.ExpectedSettingsToken != a.settingsTokens()[route]) {
			http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
			return
		}
		out, e := a.clipboardRoute(route, q.ClipboardCapture, q.ClipboardID, q.ClipboardURL)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, out)
		return
	case "virus-mode", "virus-key", "virus-choice":
		// Local page only (never an extension origin) and stale-write guarded.
		if extensionOrigin {
			http.Error(w, "Not available from the browser extension", 403)
			return
		}
		if route != "virus-choice" && (q.ExpectedSettingsToken == "" || q.ExpectedSettingsToken != a.settingsTokens()[route]) {
			http.Error(w, "Settings changed in another window. Cancel to reload saved values before applying.", 409)
			return
		}
		var e error
		switch route {
		case "virus-mode":
			e = a.saveVirusMode(q.VirusMode)
		case "virus-key":
			if q.VirusKey == "" {
				e = a.clearVTKey()
			} else {
				e = a.saveVTKey(q.VirusKey)
			}
		default:
			e = a.setVirusChoice(q.ID, q.VirusChoice, q.VirusShownURL)
		}
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "queue-speed":
		if e := a.setQueueSpeedLimit(q.ID, q.QueueSpeedLimit); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "sponsorblock":
		old := a.state.SponsorBlock
		a.state.SponsorBlock = q.SponsorBlock
		if e := a.save(); e != nil {
			a.state.SponsorBlock = old
			fail(e)
			return
		}
		sponsorBlockEnabled.Store(q.SponsorBlock)
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "digest-auth":
		old := a.state.DigestAuth
		a.state.DigestAuth = q.DigestAuth
		if e := a.save(); e != nil {
			a.state.DigestAuth = old
			fail(e)
			return
		}
		digestAuthEnabled.Store(q.DigestAuth)
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "job-mirrors":
		if e := a.saveMirrors(q.ID, q.MirrorList); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "convert-settings":
		if e := a.saveConvertSettings(q.ConvertEnabled); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "convert-file":
		if e := a.startConvert(q.ID, q.ConvertTarget); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "pack-file":
		if e := a.startPack(q.ID); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "shrink-file":
		if e := a.startShrink(q.ID, q.ShrinkMB); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "hf-settings":
		if e := a.saveHFSettings(q.HFEnabled); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "hf-list":
		if !a.state.HFEnabled {
			fail(errors.New("The Hugging Face window is turned off in Settings"))
			return
		}
		a.mu.Unlock()
		repo, files, e := a.hfList(r.Context(), q.HFRepo)
		a.mu.Lock()
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]interface{}{"repo": repo, "files": files})
		return
	case "power-settings":
		if e := a.savePowerSettings(q.KeepAwake, q.WakeForSchedule); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "scan-settings":
		if e := a.saveScanSettings(q.ScanEnabled, q.ScanProgram, q.ScanArguments); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "completion-sound":
		if e := a.saveCompletionSound(q.CompletionSound); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "event-sounds":
		if e := a.saveEventSounds(q.SoundOnFailure, q.SoundQueueStart, q.SoundQueueEnd); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "manual-user-agent":
		if e := a.saveManualUserAgent(q.ManualUserAgent); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "download-toolbar":
		if e := a.saveDownloadToolbar(q.DownloadToolbar); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "compact-review":
		if q.CompactReview == nil {
			fail(errors.New("Choose whether the review dialog is compact"))
			return
		}
		old := a.state.CompactReview
		a.state.CompactReview = *q.CompactReview
		if e := a.save(); e != nil {
			a.state.CompactReview = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "auto-update-check":
		if q.NoAutoUpdateCheck == nil {
			fail(errors.New("Choose whether Sail checks for updates when it starts"))
			return
		}
		old := a.state.NoAutoUpdateCheck
		a.state.NoAutoUpdateCheck = *q.NoAutoUpdateCheck
		if e := a.save(); e != nil {
			a.state.NoAutoUpdateCheck = old
			fail(e)
			return
		}
		sailLogC("UPDATER", "automatic check at start: %t", !a.state.NoAutoUpdateCheck)
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "notifications":
		if q.HideNotifications == nil {
			fail(errors.New("Choose whether notifications are shown"))
			return
		}
		old := a.state.HideNotifications
		a.state.HideNotifications = *q.HideNotifications
		if e := a.save(); e != nil {
			a.state.HideNotifications = old
			fail(e)
			return
		}
		notificationsHidden.Store(a.state.HideNotifications)
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "torrent-settings":
		if q.TorrentCfg == nil {
			fail(errors.New("Missing torrent settings"))
			return
		}
		c := q.TorrentCfg.clean()
		if c.PortMode == "keep" && c.Port == 0 {
			// "One port picked by Sail": choose it now and save it, so Settings can show it straight away and
			// every later start uses the same number.
			c.Port = freeTorrentPort()
		}
		if c.WatchDir != "" && !filepath.IsAbs(c.WatchDir) {
			fail(errors.New("Choose a full folder path"))
			return
		}
		old := a.state.TorrentCfg
		a.state.TorrentCfg = c
		if e := a.save(); e != nil {
			a.state.TorrentCfg = old
			fail(e)
			return
		}
		safeGo("applying the torrent settings", func() { a.torrentEngine().ApplySettings(c) })
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "torrent-capture":
		if q.NoTorrentCapture == nil {
			fail(errors.New("Choose whether magnet links open in Sail"))
			return
		}
		old := a.state.NoTorrentCapture
		a.state.NoTorrentCapture = *q.NoTorrentCapture
		if e := a.save(); e != nil {
			a.state.NoTorrentCapture = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "torrents-tab":
		if q.HideTorrents == nil {
			fail(errors.New("Choose whether the Torrents tab is shown"))
			return
		}
		old := a.state.HideTorrents
		a.state.HideTorrents = *q.HideTorrents
		if e := a.save(); e != nil {
			a.state.HideTorrents = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "tracker-list-url":
		if q.TrackerListURL == nil {
			fail(errors.New("Enter the list address"))
			return
		}
		v := strings.TrimSpace(*q.TrackerListURL)
		if v != "" {
			if p, e := url.Parse(v); e != nil || p.Scheme != "https" || p.Host == "" {
				fail(errors.New("The list address must start with https://"))
				return
			}
		}
		old := a.state.TrackerListURL
		a.state.TrackerListURL = v
		if e := a.save(); e != nil {
			a.state.TrackerListURL = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "torrent-notice":
		old := a.state.TorrentNoticeSeen
		a.state.TorrentNoticeSeen = true
		if e := a.save(); e != nil {
			a.state.TorrentNoticeSeen = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "auto-tools":
		if q.NoAutoTools == nil {
			fail(errors.New("Choose whether Sail downloads the tools by itself"))
			return
		}
		old := a.state.NoAutoTools
		a.state.NoAutoTools = *q.NoAutoTools
		if e := a.save(); e != nil {
			a.state.NoAutoTools = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "start-dialog":
		if q.SkipStartDialog == nil {
			fail(errors.New("Choose whether browser downloads show the start dialog"))
			return
		}
		old := a.state.SkipStartDialog
		a.state.SkipStartDialog = *q.SkipStartDialog
		if e := a.save(); e != nil {
			a.state.SkipStartDialog = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "job-login":
		// Explicit recovery for a Sail-started download the server refused with 401 or 403: attach a saved login chosen by
		// the user for this exact https origin and queue the same job again. Browser-origin downloads never get a Sail login.
		if !loginRetryEnabled {
			fail(errors.New("Retrying a refused download with a saved login is not available yet. Add the link again as a new download"))
			return
		}
		var j *Job
		for _, c := range a.state.Jobs {
			if c.ID == q.LoginRetryID {
				j = c
			}
		}
		if j == nil || j.Running || j.Status != "error" || j.Error != authRefusedMessage || j.RequestID != "" || j.PortablePublicOnly || j.IsVideo {
			fail(errors.New("This download cannot take a saved login"))
			return
		}
		if q.Credential == "" {
			fail(errors.New("Choose a saved login"))
			return
		}
		if e := a.checkDownloadCredential(j.URL, q.Credential, j.RequestID); e != nil {
			fail(e)
			return
		}
		// The retry gets a fresh random partial name. Bytes fetched earlier stay on disk, are never continued and are never
		// deleted by path. Validators and progress are cleared so the new login starts from zero.
		saved := *j
		j.CredentialID, j.Status, j.Error, j.LoginRetryGuard = q.Credential, "queued", "", true
		j.StageSalt = "-" + randomID(16)
		j.ETag, j.Modified, j.Done, j.Segments, j.Total = "", "", 0, nil, -1
		if e := a.save(); e != nil {
			c := saved
			*j = c
			fail(e)
			return
		}
		jsonOut(w, map[string]string{"id": j.ID})
		return
	case "duplicate-links":
		if q.DuplicateLinks == nil || (*q.DuplicateLinks != "ask" && *q.DuplicateLinks != "skip" && *q.DuplicateLinks != "rename") {
			fail(errors.New("Choose ask, skip or add with a new name for duplicate links"))
			return
		}
		old := a.state.DuplicateLinks
		a.state.DuplicateLinks = *q.DuplicateLinks
		if e := a.save(); e != nil {
			a.state.DuplicateLinks = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "theme":
		if q.Theme != "dark" && q.Theme != "light" && q.Theme != "system" {
			fail(errors.New("Choose dark, light, or system theme"))
			return
		}
		old := a.state.Theme
		a.state.Theme = q.Theme
		if e := a.save(); e != nil {
			a.state.Theme = old
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "list-appearance":
		if e := a.saveListAppearance(q.ListAppearance); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "temporary-storage":
		if e := a.saveTemporaryFolder(q.TemporaryFolder); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "smart-rules":
		if e := a.saveSmartRules(q.SmartRules); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "categories":
		if e := a.saveCategories(q.Categories, q.CategoriesEnabled); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "job-category":
		if q.CategoryID == nil || (*q.CategoryID != "" && a.categoryByID(*q.CategoryID) == nil) {
			fail(errors.New("Category not found"))
			return
		}
		for _, j := range a.state.Jobs {
			if j.ID == q.ID {
				old := j.CategoryID
				j.CategoryID = *q.CategoryID
				if e := a.save(); e != nil {
					j.CategoryID = old
					fail(e)
					return
				}
				jsonOut(w, map[string]bool{"ok": true})
				return
			}
		}
		fail(errors.New("Download not found"))
		return
	case "remove-with-files":
		res, e := a.removeEntriesAndFiles(q.IDs)
		if e != nil {
			fail(e)
			return
		}
		jsonOut(w, res)
		return
	case "bulk-jobs":
		if e := a.bulkJobs(q.IDs, q.Action); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "completed-file":
		a.completedAction(w, q.ID, q.Action, q.HashExpected)
		return
	case "browser-fallback":
		a.returnToBrowser(w, q.ID)
		return
	case "prepare":
		if q.Credential != "" {
			if e := a.checkDownloadCredential(strings.TrimSpace(q.URL), q.Credential, q.RequestID); e != nil {
				fail(e)
				return
			}
			a.prepareDownloadCredential(w, q.URL, q.Name, "", nil, true, "", "", "", q.Credential)
			return
		}
		if q.BrowserCookies != "" && (strings.HasPrefix(q.RequestID, "browser-") || strings.HasPrefix(q.RequestID, "link-")) {
			if cu, e := url.Parse(strings.TrimSpace(q.URL)); e == nil && cu.Scheme == "https" {
				rememberBrowserCookies(cu.Host, q.BrowserCookies)
			}
		}
		if q.OriginalCookies != "" && strings.HasPrefix(q.RequestID, "browser-") {
			if ou, e := url.Parse(strings.TrimSpace(q.OriginalURL)); e == nil && ou.Scheme == "https" {
				rememberBrowserCookies(ou.Host, q.OriginalCookies)
			}
		}
		a.prepareBrowserDownload(w, q.URL, q.Name, q.RequestID, q.OriginalURL, q.BrowserMIME, q.BrowserTotal, q.Referrer)
		return
	case "managed-queue":
		if e := a.managedQueue(q.Action, q.ID, q.Name, q.Folder, q.Concurrent, q.ScheduledAt); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "assign-queue":
		queue := a.queueByID(q.QueueID)
		if queue == nil {
			fail(errors.New("Queue not found"))
			return
		}
		found := false
		for _, j := range a.state.Jobs {
			if j.ID == q.ID {
				if j.Running {
					fail(errors.New("Pause the active transfer before moving queues"))
					return
				}
				j.QueueID = queue.ID
				found = true
			}
		}
		if !found {
			fail(errors.New("Download not found"))
			return
		}
	case "decision":
		a.overwriteOnce = q.Overwrite
		defer func() { a.overwriteOnce = false }()
		a.decideDownload(w, q.ID, q.Action, q.Folder, q.Name, q.ScheduledAt, q.QueueID, q.CategoryID, q.ReviewDescription)
		return
	case "review-window":
		if !a.hasJob(q.ID) {
			fail(errors.New("Download not found"))
			return
		}
		if e := a.openAuxWindow("preflight", q.ID); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "progress-window":
		if !a.hasJob(q.ID) {
			fail(errors.New("download not found"))
			return
		}
		kind := "progress"
		for _, j := range a.state.Jobs {
			if j.ID == q.ID && j.Status == "complete" {
				kind = "complete"
			}
		}
		if e := a.openAuxWindow(kind, q.ID); e != nil {
			fail(e)
			return
		}
	case "preflight-window":
		if !a.hasJob(q.ID) {
			fail(errors.New("download not found"))
			return
		}
		if e := a.openAuxWindow("preflight", q.ID); e != nil {
			fail(e)
			return
		}
	case "remove-entry":
		if e := a.removeEntries(q.ID, false); e != nil {
			fail(e)
			return
		}
	case "clear-entries":
		if e := a.removeEntries("", true); e != nil {
			fail(e)
			return
		}
	case "add":
		if q.RequestID != "" {
			for _, j := range a.state.Jobs {
				if j.RequestID == q.RequestID {
					jsonOut(w, map[string]string{"id": j.ID})
					return
				}
			}
		}
		if fixed, ok := huggingFaceFileLink(q.URL); ok {
			q.URL = fixed
		}
		if e := validateURL(strings.TrimSpace(q.URL)); e != nil {
			fail(e)
			return
		}
		u, _ := url.Parse(strings.TrimSpace(q.URL))
		name := q.Name
		if strings.TrimSpace(name) == "" {
			name, _ = url.PathUnescape(filepath.Base(u.Path))
		}
		name = safeName(name)
		for _, j := range a.state.Jobs {
			if strings.EqualFold(j.Name, name) || a.jobReservesDestination(j, filepath.Join(a.state.Folder, name)) {
				fail(errors.New("that filename is already in the list; choose another name"))
				return
			}
		}
		if _, e := os.Stat(filepath.Join(a.state.Folder, name)); e == nil {
			fail(errors.New("that file already exists; choose another name"))
			return
		}
		if q.Credential != "" {
			if e := a.checkDownloadCredential(strings.TrimSpace(q.URL), q.Credential, q.RequestID); e != nil {
				fail(e)
				return
			}
		}
		j := &Job{ID: randomID(8), URL: strings.TrimSpace(q.URL), Name: name, Status: "queued", QueueID: "main", Folder: a.state.Folder, Total: -1, RequestID: q.RequestID, Source: "Sail direct"}
		if q.RequestID != "" {
			j.Source = "Browser handoff"
		}
		if q.RequestID == "" {
			j.UserAgent = manualUserAgent(a.state.ManualUserAgent)
		}
		j.CredentialID = q.Credential
		if q.ExpectedHash != "" {
			if h, e := normalizeExpectedHash(q.ExpectedHash); e == nil && len(h) == 64 {
				j.ExpectedHash = h
				j.Source = "Hugging Face"
			}
		}
		j.PreserveServerDate = a.state.PreserveServerDate
		j.Proxy = a.state.DownloadProxy
		j.TempFolder = a.state.TemporaryFolder
		a.suggestJobCategory(j, false)
		a.state.Jobs = append(a.state.Jobs, j)
		if e := a.save(); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]string{"id": j.ID})
		return
	case "desktop-video":
		if !a.desktop {
			fail(errors.New("desktop window is not active"))
			return
		}
		if q.Action == "clear-view" {
			a.clearPendingVideoView(q.ID)
		} else if q.Action == "clear" {
			a.videoPendingMu.Lock()
			if a.pendingVideoURL == q.URL {
				a.pendingVideoURL, a.pendingVideoTitle, a.pendingVideoView = "", "", ""
			}
			a.videoPendingMu.Unlock()
		} else {
			// A window that closed, crashed or never opened used to leave its candidate here for good, so every later
			// video was refused until the app restarted. The window frees the slot when it ends (clearPendingVideoView),
			// and a candidate nobody came back for is replaced instead of blocking the next video.
			a.videoPendingMu.Lock()
			defer a.videoPendingMu.Unlock()
			if a.pendingVideoURL != "" && time.Since(a.pendingVideoAt) > 10*time.Minute {
				sailLogC("VIDEO", "replacing a video candidate nobody opened after %.0f s: %s", time.Since(a.pendingVideoAt).Seconds(), a.pendingVideoURL)
				a.pendingVideoURL, a.pendingVideoTitle, a.pendingVideoView = "", "", ""
			}
			if a.pendingVideoURL == q.URL && q.URL != "" {
				if e := a.openAuxWindow("quality", a.pendingVideoView); e != nil {
					fail(e)
					return
				}
				jsonOut(w, map[string]bool{"ok": true})
				return
			}
			if a.pendingVideoURL != "" {
				// Refusing silently looked like "choosing a format opens nothing" when the waiting
				// quality window was behind the browser. Bring that window forward so the user can
				// see (and close) the candidate that is blocking this one, then refuse as before.
				_ = a.openAuxWindow("quality", a.pendingVideoView)
				fail(errors.New("A video candidate is already waiting in Sail. Review it before sending another."))
				return
			}
			if e := validateURL(q.URL); e != nil {
				fail(e)
				return
			}
			a.pendingVideoView = randomID(12)
			a.pendingVideoURL = q.URL
			a.pendingVideoAt = time.Now()
			titleRunes := []rune(q.Title)
			if len(titleRunes) > 200 {
				titleRunes = titleRunes[:200]
			}
			a.pendingVideoTitle = string(titleRunes)
			if e := a.openAuxWindow("quality", a.pendingVideoView); e != nil {
				a.pendingVideoURL = ""
				a.pendingVideoTitle = ""
				fail(e)
				return
			}
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "queue":
		if e := a.queueAction(q.Action, q.ID); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "job":
		rollback := a.stateRollback()
		var cancelJob *Job
		var cancelSync context.CancelFunc
		found := false
		for _, j := range a.state.Jobs {
			if j.ID != q.ID {
				continue
			}
			found = true
			switch q.Action {
			case "pause":
				if cancel := a.syncChecks[j.ID]; cancel != nil {
					cancelSync = cancel
					j.SyncCheckStatus = "canceled"
				}
				if j.Status == "complete" && j.SyncCaptureStatus == "checking" {
					j.SyncCaptureRequested = false
					j.SyncCaptureStatus = "review"
					cancelJob = j
				}
				j.BatchReleaseScheduled = false
				if j.Status == "downloading" || j.Status == "finalizing" || j.Status == "queued" || j.Status == "scheduled" || j.RetryAt > 0 {
					j.RetryAt = 0
					j.RetryCount = 0
					j.Status = "paused"
					cancelJob = j
				}
			case "resume":
				j.BatchReleaseScheduled = false
				j.RetryAt = 0
				j.RetryCount = 0
				j.BatchHeld = false
				if !j.Running && j.Status != "complete" && j.Status != "canceled" {
					j.Status = "queued"
					j.Error = ""
				}
			case "cancel":
				if cancel := a.syncChecks[j.ID]; cancel != nil {
					cancelSync = cancel
					j.SyncCheckStatus = "canceled"
				}
				if j.Status == "complete" && j.SyncCaptureStatus == "checking" {
					j.SyncCaptureRequested = false
					j.SyncCaptureStatus = "review"
					cancelJob = j
				}
				j.RetryAt = 0
				j.RetryCount = 0
				j.BatchReleaseScheduled = false
				j.Decision = "cancel"
				if j.Status != "complete" {
					j.Status = "canceled"
					cancelJob = j
				}
			default:
				fail(errors.New("unknown action"))
				return
			}
		}
		if !found {
			fail(errors.New("download not found"))
			return
		}

		if e := a.save(); e != nil {
			rollback()
			fail(e)
			return
		}
		if cancelSync != nil {
			cancelSync()
		}
		if cancelJob != nil && cancelJob.cancel != nil {
			cancelJob.cancel()
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "recurring-queue":
		if e := a.setQueueRecurring(q.QueueID, q.Recurring, time.Now()); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "job-properties":
		if e := a.setJobProperties(q.ID, q.Description, q.Referrer); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "job-retry-policy":
		if e := a.setJobRetry(q.ID, q.RetryPolicy); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "job-speed-limit":
		if e := a.setJobSpeedLimit(q.ID, q.SpeedLimitOverride); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "connection-rules":
		if e := a.setConnectionRules(q.ConnectionRules); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "settings":
		if e := a.applySettingsWithLanguage(q.Language, q.Folder, q.Limit, q.MaxConnections, q.HideProgressOnStart, q.HideCompletion, q.ConnectionRules); e != nil {
			fail(e)
			return
		}
		jsonOut(w, map[string]bool{"ok": true})
		return
	case "browser-help":
		if e := openFolder(filepath.Join(executableDir(), "Browser-Extension")); e != nil {
			fail(e)
			return
		}
	case "folder":
		if e := openFolder(a.state.Folder); e != nil {
			fail(e)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	if e := a.save(); e != nil {
		fail(e)
		return
	}
	jsonOut(w, map[string]bool{"ok": true})
}
func openBrowser(s string) error {
	if runtime.GOOS == "windows" {
		cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", s)
		quietProcess(cmd)
		return cmd.Start()
	}
	return nil
}
func openFolder(s string) error {
	if runtime.GOOS == "windows" {
		// The window must stay visible: quietProcess hides the first window the process creates, and Explorer would open the folder hidden.
		if st, e := os.Stat(s); e != nil || !st.IsDir() {
			return errors.New("The folder was not found next to Sail.exe.")
		}
		cmd := exec.Command("explorer.exe", filepath.Clean(s))
		if e := cmd.Start(); e != nil {
			return e
		}
		go cmd.Wait()
		return nil
	}
	return nil
}
func main() {
	// Nothing may end this process without a written reason. A panic anywhere in the startup path is logged with its
	// stack and shown to the user, instead of vanishing into a window build that has no console to print it to.
	defer func() {
		if r := recover(); r != nil {
			sailLogC("APP", "Sail stopped by a panic during startup: %v\n%s", r, debug.Stack())
			desktopMessage("Sail stopped because of an unexpected error. The log in the Sail data folder says what happened. Your downloads and settings are unchanged.")
			os.Exit(1)
		}
	}()
	if len(os.Args) > 1 && os.Args[1] == "--sail-control" {
		os.Exit(runSailCLI(os.Args[2:], os.Stdout, os.Stderr))
	}

	if setupOptionRequested(os.Args) {
		os.Exit(runSetupOption(os.Args[2], os.Args[3]))
	}
	if setupOptionRequested(os.Args) {
		os.Exit(runSetupOption(os.Args[2], os.Args[3]))
	}
	if setupOptionRequested(os.Args) {
		os.Exit(runSetupOption(os.Args[2], os.Args[3]))
	}
	if updaterHelperMain(os.Args) {
		return
	}
	afterUpdateToken := ""
	if len(os.Args) == 3 && os.Args[1] == updaterAfterFlag {
		afterUpdateToken = os.Args[2]
	}
	go refreshInstalledVersion()
	go refreshInstalledVersion()
	go refreshInstalledVersion()
	hiddenStart := startHiddenRequested(os.Args)
	if len(os.Args) == 4 && os.Args[1] == "--sail-window" {
		u, err := url.Parse(os.Args[2])
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || len(strings.Split(strings.Trim(u.Path, "/"), "/")) != 1 {
			return
		}
		base, _ := sailDataDir(executableDir())
		procTag = "window"
		setAppLogDir(base)
		captureStderr(base)
		sailLogC("WINDOW", "window process started: %s", os.Args[3])
		if e := runDesktop(os.Args[2], base, false); e != nil {
			sailLogC("WINDOW", "window process failed: %v", e)
			desktopMessage(e.Error())
		}
		return
	}
	link := torrentLinkFromArgs(os.Args)
	release, e := singleInstance()
	if e != nil {
		if link != nil {
			if dd, de := sailDataDir(executableDir()); de == nil && handOffTorrentLink(dd, link) {
				return // the running Sail has the link
			}
		}
		desktopMessage(e.Error())
		fmt.Println(e)
		time.Sleep(5 * time.Second)
		return
	}
	defer release()
	base, e := sailDataDir(executableDir())
	if e != nil {
		log.Fatal(e)
	}
	setAppLogDir(base)
	// Anything the program writes to standard error, including a panic or a fatal runtime error that cannot be
	// recovered, goes into the same log file. Without this a GUI build has no console and such a crash leaves no
	// trace at all: the process simply disappears.
	captureStderr(base)
	sailLogC("APP", "Sail %s starting. %s/%s, data folder %s, program folder %s", fullVersion(), runtime.GOOS, runtime.GOARCH, base, executableDir())
	a, e := newApp(base)
	if e != nil {
		sailLogC("APP", "startup failed: %v", e)
		desktopMessage(e.Error())
		log.Fatal(e)
	}
	sailLogC("APP", "startup: saved state loaded (%d downloads, %d queues)", len(a.state.Jobs), len(a.state.Queues))
	ln, token, connInfo, e := listenWithSavedConnection(a.dir, func() string { return randomID(24) })
	if e != nil {
		log.Fatal(e)
	}
	a.token = token
	connPortNotice = connInfo.portNotice()
	sailLogC("PORT", "local server listening on %s (private link saved: yes)", ln.Addr().String())
	switch {
	case connInfo.Moved && connInfo.OutOfRange:
		sailLogC("PORT", "saved port %d was busy and every port of the block %d-%d is busy; using port %d. The browser extension cannot find it by itself, the link must be copied again", connInfo.SavedPort, portRangeFirst, portRangeLast, connInfo.Port)
	case connInfo.Moved:
		sailLogC("PORT", "saved port %d was busy; using port %d from the block %d-%d. The browser extension looks for it there by itself", connInfo.SavedPort, connInfo.Port, portRangeFirst, portRangeLast)
	case connInfo.SavedPort == 0 && connInfo.OutOfRange:
		sailLogC("PORT", "first start: every port of the block %d-%d is busy; using port %d. The link must be copied into the extension", portRangeFirst, portRangeLast, connInfo.Port)
	case connInfo.SavedPort == 0:
		sailLogC("PORT", "first start: using port %d from the block %d-%d", connInfo.Port, portRangeFirst, portRangeLast)
	default:
		sailLogC("PORT", "saved port %d is free again and was reused", connInfo.Port)
	}
	a.updaterOnStart(afterUpdateToken)
	go os.RemoveAll(filepath.Join(a.dir, "desktop-webview-aux")) // leftovers of window processes from an earlier run
	a.host = ln.Addr().String()
	address := "http://" + a.host + "/" + a.token + "/"
	fmt.Println("Sail " + fullVersion() + " (development build)")
	fmt.Println("Keep this window open while downloading. Close it to stop.")
	fmt.Println(address)
	a.desktop = (runtime.GOOS == "windows" && os.Getenv("SAIL_NO_BROWSER") == "")
	a.mu.Lock()
	a.clipSync()
	a.mu.Unlock()
	go safeStartup("the download scheduler", a.schedule)
	// The tool versions are read once in the background, so the first status request has its answer already.
	a.warmToolStatus()
	// Nothing that can start the torrent engine runs before the main window exists. Starting the engine opens listen
	// sockets, starts the DHT and announces to every tracker of every saved torrent, and his log shows the engine
	// starting in the same instant the web view was being created in every launch that died. So the watch folder and
	// the saved torrents both wait for the window.
	startTorrentWork := func() {
		go safeStartup("the torrent watch folder", a.torrentWatchLoop)
		safeStartup("restoring the saved torrents", func() { a.torrentEngine().Restore() })
	}
	if a.desktop {
		go func() {
			deadline := time.Now().Add(30 * time.Second)
			for mainWindow() == 0 && time.Now().Before(deadline) {
				time.Sleep(50 * time.Millisecond)
			}
			startTorrentWork()
		}()
	} else {
		go startTorrentWork()
	}
	if link != nil {
		a.openLinkAtStart(link)
	}
	srv := &http.Server{Handler: http.HandlerFunc(a.loggedHandler), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 120 * time.Second}
	if a.desktop {
		go safeStartup("the local server", func() {
			if e := srv.Serve(ln); e != nil && e != http.ErrServerClosed {
				log.Println(e)
			}
		})
		go pageWatchdog(30 * time.Second)
		sailLogC("APP", "startup: opening the main window")
		mainWindowThread.Store(currentThreadID()) // the folder picker must never run on the thread that creates the window
		// The window close and the tray's Exit are the same exit, so neither of them can leave the process behind.
		exit := desktopExitFunc(func() { desktopExit(a, srv) })
		setSailExitRequest(exit)
		defer setSailExitRequest(nil)
		if e := runDesktop(address, base, hiddenStart); e != nil {
			sailLogC("APP", "startup failed: the main window could not be opened: %v", e)
			desktopMessage(e.Error())
			log.Println(e)
		}
		// The window is gone, so Sail must go too.
		exit()
	}
	log.Fatal(srv.Serve(ln))
}

// The budgets of the desktop exit, one per step. Together they stay inside the six-second guard in main, so
// that guard only ever fires for something that hangs outside these steps.
const (
	shutdownDownloadsWait = 2 * time.Second
	shutdownServerWait    = time.Second
	shutdownEngineWait    = 2 * time.Second
)

// shutdownStep runs one part of the exit and gives up on it after wait. It reports whether the part finished;
// a part that had to be cut is named in the log, and the exit continues without it.
func shutdownStep(name string, wait time.Duration, fn func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
		return true
	case <-time.After(wait):
		sailLogC("APP", "shutdown: %s did not finish in %d ms; leaving it and exiting", name, wait.Milliseconds())
		return false
	}
}

// desktopExit ends the process after the desktop is gone, whether the window closed or the tray asked for the exit.
// A step here waits on a worker, on a request or on the torrent engine, and any of them can outlast the user's
// patience: the process would stay in Task Manager after Exit, and the next start would be refused as already
// running. Every step is bounded so the close finishes by itself, and the watchdog stays as the last resort for
// anything that hangs outside these steps. A step that has to be cut is named in the log, so the next report says
// which part held the exit open instead of ending in a silent kill.
func desktopExit(a *App, srv *http.Server) {
	go func() {
		time.Sleep(6 * time.Second)
		sailLogC("APP", "shutdown did not finish in 6 seconds; exiting anyway")
		os.Exit(0)
	}()
	closedAt := time.Now()
	shutdownStep("the running downloads", shutdownDownloadsWait, a.prepareDesktopClose)
	shutdownStep("the local server", shutdownServerWait, func() { srv.Close() })
	shutdownStep("the torrent engine", shutdownEngineWait, func() { a.torrentEngine().Close() })
	sailLogC("APP", "shutdown complete in %d ms", time.Since(closedAt).Milliseconds())
	os.Exit(0)
}

func executableDir() string { e, _ := os.Executable(); return filepath.Dir(e) }

// authRefusedMessage is the stored error of a transfer the server refused with 401 or 403. It is also a locale key.
const authRefusedMessage = "The site refused access and may need you to sign in. For a browser download, use Return to browser. For a link you added in Sail, add the link again as a new download in New download and choose a saved login there."

// jobHasPartialBytes reports whether the job has any non-empty partial or segment file. Any inspection error counts as unsafe.
func (a *App) jobHasPartialBytes(j *Job) (bool, error) {
	_, part := a.paths(j)
	cands := []string{part}
	if a.state.TemporaryFolder != "" {
		cands = append(cands, filepath.Join(a.state.TemporaryFolder, ".sail-"+j.ID+j.StageSalt+".part"))
	}
	for _, c := range cands {
		if st, e := os.Lstat(c); e == nil {
			if !st.Mode().IsRegular() || st.Size() > 0 {
				return true, nil
			}
		} else if !os.IsNotExist(e) {
			return false, e
		}
		segs, e := segmentFiles(c)
		if e != nil {
			return false, e
		}
		if len(segs) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// segmentFiles lists the segment files of a partial by literal directory read and name prefix. A folder name with
// pattern characters such as [ ] * ? must not hide segments, so no glob is used. A missing folder has none; any other
// read error is returned so callers fail closed.
func segmentFiles(part string) ([]string, error) {
	entries, e := os.ReadDir(filepath.Dir(part))
	if e != nil {
		if os.IsNotExist(e) {
			return nil, nil
		}
		return nil, e
	}
	prefix := strings.ToLower(filepath.Base(part) + ".segment-") // case-folded on every platform: Windows opens names case-insensitively
	var out []string
	for _, en := range entries {
		if strings.HasPrefix(strings.ToLower(en.Name()), prefix) {
			out = append(out, filepath.Join(filepath.Dir(part), en.Name()))
		}
	}
	return out, nil
}

const loginPrefixMessage = "This download has partial data that was not fetched with the chosen login. Sail kept it and will not continue it. Add the link again as a new download"

// loginRetryEnabled gates the same-job retry with a saved login. The retry uses a fresh random partial name (StageSalt);
// earlier bytes are kept, never adopted and never deleted by path.
var loginRetryEnabled = false

type SegmentCheckpoint struct {
	Index  int
	Name   string
	Size   int64
	SHA256 string
	// The representation the bytes belong to: a checkpoint is adopted only into the same ETag, total and segment count.
	ETag  string
	Total int64
	Count int
	URL   string // the exact resource: an equal ETag on another address proves nothing
	Bind  string // effective resource and request context digest (see requestBind)
}
