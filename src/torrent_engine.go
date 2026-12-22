package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/anacrolix/torrent/bencode"
	"golang.org/x/time/rate"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

const maxTorrentFileBytes = 10 << 20

// torrentEngine starts the BitTorrent client lazily: no port is opened
// until the first torrent is added, and it is closed when idle.
type torrentEngine struct {
	// broken keeps saved records that could not be restored, so they stay visible and removable instead of
	// disappearing or taking the whole list down with them.
	broken       map[string]brokenTorrent
	sched        map[string]*time.Timer // timed starts waiting to fire, by hash
	mu           sync.Mutex
	client       *torrent.Client
	dir          string
	seed         bool
	prev         map[string]torrentSample
	paused       map[string]bool
	lastPeers    map[string][]torrent.PeerInfo // peers a paused torrent was connected to, tried again on resume
	addedPeers   map[string][]torrent.PeerInfo // peers handed to the engine, kept so a storage move can carry them over
	checking     map[string]bool
	checkDone    map[string]int // pieces verified so far in a running recheck
	pending      map[string]bool
	seq          map[string]bool
	limits       map[string][2]int64
	cats         map[string]string
	seqStop      chan struct{}
	dirs         map[string]string
	order        []string
	names        map[string]string
	noUpload     map[string]bool
	torrentFile  map[string]string // the .torrent file saved next to the download, when the user asked to keep it
	skipSaved    map[string][]int
	stateDir     string
	local        bool              // tests: loopback only, no DHT
	onDone       func(name string) // called once when a torrent that was downloading finishes
	working      map[string]bool
	seedSince    map[string]time.Time // when a torrent was first seen seeding in this session
	limitHit     map[string]bool      // seeding stopped by the ratio or time limit; the user may turn it back on
	metaText     map[string][2]string // comment and creator read from the .torrent file when it was added
	watchStop    chan struct{}
	set          TorrentSettings
	dlim         *rate.Limiter
	ulim         *rate.Limiter
	queued       map[string]bool
	qSkip        map[string][]int
	forced       map[string]bool
	streams      map[string]*torrentStreamState
	listURL      func() string // public tracker list address chosen in Settings, empty = off
	incomingSeen bool          // a peer has connected in from outside this session: the port works
	incomingPort int           // the port that connection arrived on; a different port starts over
}

type torrentFileInfo struct {
	Path     string  `json:"path"`
	Size     int64   `json:"size"`
	Progress float64 `json:"progress"`
	Priority string  `json:"priority"`
	Check    float64 `json:"check"` // 0..1 while this file is being checked (see torrentInfo.Status)
}

type torrentPeerInfo struct {
	IP       string  `json:"ip"`
	Port     int     `json:"port"`
	Client   string  `json:"client"`
	CC       string  `json:"cc"`
	Progress float64 `json:"progress"`
	Down     int64   `json:"down"`
	Up       int64   `json:"up"`
}

type torrentTrackerInfo struct {
	URL      string `json:"url"`
	OK       bool   `json:"ok"`
	Seeds    int    `json:"seeds"`
	Peers    int    `json:"peers"`
	Leechers int    `json:"leechers"`
	Message  string `json:"message"`
	Detail   string `json:"detail,omitempty"`
}

type torrentInfo struct {
	Hash           string               `json:"hash"`
	Stream         string               `json:"stream,omitempty"`
	StreamClosed   bool                 `json:"streamClosed,omitempty"`
	StreamNote     string               `json:"streamNote,omitempty"`
	Name           string               `json:"name"`
	Size           int64                `json:"size"`
	Dir            string               `json:"dir"`
	Progress       float64              `json:"progress"`
	CheckProgress  float64              `json:"checkProgress,omitempty"` // 0..1 while the files are being checked
	Status         string               `json:"status"`
	DownSpeed      int64                `json:"downSpeed"`
	UpSpeed        int64                `json:"upSpeed"`
	ETA            int64                `json:"eta"`
	Seeds          int                  `json:"seeds"`
	Peers          int                  `json:"peers"`
	Uploaded       int64                `json:"uploaded"`
	NoUpload       bool                 `json:"noUpload,omitempty"`       // uploading is switched off for this torrent
	HasTorrentFile bool                 `json:"hasTorrentFile,omitempty"` // a saved .torrent file exists for it
	Availability   float64              `json:"availability"`
	Active         int64                `json:"active"`
	Pieces         string               `json:"pieces"`
	Creator        string               `json:"creator"`
	Comment        string               `json:"comment"`
	Files          []torrentFileInfo    `json:"files"`
	Sequential     bool                 `json:"sequential"`
	DownLimit      int64                `json:"downLimit"`
	UpLimit        int64                `json:"upLimit"`
	Category       string               `json:"category"`
	Broken         string               `json:"broken,omitempty"`
	PeerList       []torrentPeerInfo    `json:"peerList"`
	Trackers       []torrentTrackerInfo `json:"trackers"`
}

type torrentSample struct {
	at         time.Time
	read, sent int64
	down, up   int64
}

func (e *torrentEngine) start() (*torrent.Client, error) {
	if e.client != nil {
		return e.client, nil
	}
	if e.dir == "" {
		return nil, errors.New("no save folder")
	}
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = e.dir
	// A magnet or a new .torrent is added without a spec of its own, so the library uses the client's default storage
	// for it. The default storage is the library's own piece database, unguarded: a corrupt one in the default folder
	// could still take the process down when he adds something. Point it at the guarded storage for the default folder
	// so every path (restore, add, magnet, move) goes through the guard.
	cfg.DefaultStorage = e.fileStorage(e.dir)
	// Sail shares while downloading and after: Stop seeding on a torrent turns upload off for that torrent only.
	cfg.Seed = true
	cfg.NoUpload = false
	if e.dlim == nil {
		e.dlim = rate.NewLimiter(rate.Inf, 256<<10)
		e.ulim = rate.NewLimiter(rate.Inf, 256<<10)
		kbLimit(e.dlim, e.set.DownKB)
		kbLimit(e.ulim, e.set.UpKB)
	}
	cfg.DownloadRateLimiter, cfg.UploadRateLimiter = e.dlim, e.ulim
	e.set.applyClientConfig(cfg)
	// The library doubles the wait after every failed announce, up to half an hour by default, so one burst
	// of failures (a sleep, a dropped connection, a tracker that timed out) leaves a torrent with no announce
	// and no peers for that long. Sail hands such a torrent the peers its own tracker checks already hold
	// (topUpPeers); this keeps the library's own retry close behind that instead of half an hour away.
	if cfg.FailedAnnounceMinInterval <= 0 || cfg.FailedAnnounceMinInterval > 30*time.Second {
		cfg.FailedAnnounceMinInterval = 30 * time.Second
	}
	if cfg.FailedAnnounceMaxInterval <= 0 || cfg.FailedAnnounceMaxInterval > 5*time.Minute {
		cfg.FailedAnnounceMaxInterval = 5 * time.Minute
	}
	// Half-open dials are the ones that have not answered yet. The log showed the count sitting at the cap for
	// minutes with nothing connected, so a swarm of unreachable peers starved every live peer of a slot. The
	// cap has to be small enough that dead dials cannot fill it, and the handshake timeout short enough that a
	// slot comes back quickly.
	if cfg.HalfOpenConnsPerTorrent == 0 || cfg.HalfOpenConnsPerTorrent > maxHalfOpenPerTorrent {
		cfg.HalfOpenConnsPerTorrent = maxHalfOpenPerTorrent
	}
	if cfg.TotalHalfOpenConns == 0 || cfg.TotalHalfOpenConns > maxHalfOpenTotal {
		cfg.TotalHalfOpenConns = maxHalfOpenTotal
	}
	if cfg.HandshakesTimeout <= 0 || cfg.HandshakesTimeout > maxHandshakeTimeout {
		cfg.HandshakesTimeout = maxHandshakeTimeout
	}
	if e.local {
		// Tests only: loopback TCP, nothing else. Binding every interface left the listen address as
		// 0.0.0.0, which does not reach a local seeder on every system, and uTP needs UDP.
		cfg.NoDHT = true
		cfg.ListenPort = 0
		cfg.ListenHost = func(string) string { return "127.0.0.1" }
		cfg.DisableTrackers = true
		cfg.DisableIPv6 = true
		cfg.DisableUTP = true
	}
	c, err := torrent.NewClient(cfg)
	if err != nil && cfg.ListenPort != 0 {
		// A fixed port another program already holds must not stop torrents: Sail asks the system for one
		// instead, says so in the log, and Settings shows the port it really got.
		sailLogC("TORRENT", "listen port %d could not be opened (%v), asking the system for another one", cfg.ListenPort, err)
		cfg.ListenPort = 0
		c, err = torrent.NewClient(cfg)
	}
	if err != nil {
		// A client that cannot be created leaves every add refusing. Say why in the log instead of failing quietly,
		// and leave e.client nil so the next add tries again.
		sailLogC("TORRENT", "the torrent engine could not start: %v", err)
		return nil, err
	}
	e.client = c
	setAnnounceIdentity(c.LocalPort(), c.PeerID())
	e.incomingSeen, e.incomingPort = false, 0 // a new listener has not been reached yet
	// One line at start so the log says what the engine is allowed to do, instead of leaving it to inference
	// when a magnet later finds no peers.
	sailLogC("TORRENT", "engine started: listen port %d, dht %v, trackers %v, ipv6 %v, port mode %s settings port %d dht-off %v no-port-forward %v max-conns %d half-open %d handshake %s",
		c.LocalPort(), !cfg.NoDHT, !cfg.DisableTrackers, !cfg.DisableIPv6,
		e.set.PortMode, e.set.Port, e.set.NoDHT, e.set.NoPortForward, e.set.MaxConns,
		cfg.HalfOpenConnsPerTorrent, cfg.HandshakesTimeout)
	e.watchStop = make(chan struct{})
	go e.watchDone(e.watchStop)
	return c, nil
}

// watchDone samples the list so a finished download is noticed even when the window is closed.
func (e *torrentEngine) watchDone(stop chan struct{}) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	ticks := 0
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			e.list(false)
			e.mu.Lock()
			e.queueStepLocked()
			e.mu.Unlock()
			ticks++
			if ticks%3 == 0 {
				// Every 15 s; recovery itself is throttled per torrent, so a swarm that
				// drops to zero mid-stream is noticed in seconds, not up to a minute later.
				e.topUpPeers()
			}
		}
	}
}

// maxRecoverPeers caps how many peers one recovery hands to a torrent, so a tracker that answers with a huge
// swarm cannot flood the client's peer set.
const maxRecoverPeers = 100

// peerTopUpAt remembers when a torrent was last asked for peers again, so a torrent with none does not re-announce
// on every tick.
var peerTopUpAt = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

// topUpPeers keeps peer discovery going while a download runs. Only a torrent still missing data with
// few connected peers is touched, and recovery is throttled per torrent, so this never becomes a loop.
const (
	// maxHalfOpenPerTorrent bounds the dials that have not answered yet, so a handful of dead peers cannot
	// occupy every slot a live peer needs. maxHalfOpenTotal does the same across all torrents, and
	// maxHandshakeTimeout decides how long a slot is held before the peer is treated as dead.
	maxHalfOpenPerTorrent = 16
	maxHalfOpenTotal      = 64
	maxHandshakeTimeout   = 2 * time.Second
)

func (e *torrentEngine) topUpPeers() {
	e.mu.Lock()
	if e.client == nil {
		e.mu.Unlock()
		return
	}
	var need []string
	for _, t := range e.client.Torrents() {
		if t.Info() != nil && t.BytesMissing() == 0 {
			continue
		}
		hash := t.InfoHash().HexString()
		// Remember who is connected now, while they still are: after a drop to zero these are
		// the addresses recovery re-dials first.
		var connected []torrent.PeerInfo
		for _, c := range t.PeerConns() {
			if c.RemoteAddr != nil {
				connected = append(connected, torrent.PeerInfo{Addr: c.RemoteAddr})
			}
		}
		e.rememberPeersLocked(hash, connected)
		if e.paused[hash] || e.queued[hash] {
			continue
		}
		// A streaming torrent gets help sooner and at a higher peer floor: playback needs a
		// live swarm, not merely a download that will finish eventually.
		floor := 3
		if e.streams[hash] != nil {
			floor = 5
		}
		if t.Stats().ActivePeers < floor {
			need = append(need, hash)
		}
	}
	e.mu.Unlock()
	for _, hash := range need {
		// Real recovery (known peers + DHT kick + our own tracker announce asking for peers),
		// throttled per torrent. Re-adding tracker addresses the library already has, which is
		// what this used to do, announces nothing.
		e.recoverPeersThrottled(hash, "periodic top-up", 45*time.Second)
	}
}

// safeTorrentPath rejects paths that escape the save folder.
func safeTorrentPath(base, rel string) (string, error) {
	rel = filepath.FromSlash(strings.ReplaceAll(rel, "\\", "/"))
	if rel == "" || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", errors.New("unsafe path")
	}
	for _, p := range strings.Split(rel, string(filepath.Separator)) {
		if p == ".." {
			return "", errors.New("unsafe path")
		}
	}
	return filepath.Join(base, rel), nil
}

func (e *torrentEngine) AddMagnet(uri string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, err := e.start()
	if err != nil {
		return "", err
	}
	t, err := c.AddMagnet(uri)
	if err != nil {
		return "", err
	}
	ensureFallbackTrackers(t, uri)
	return t.InfoHash().HexString(), nil
}

func (e *torrentEngine) AddFile(data []byte) (string, error) {
	if len(data) > maxTorrentFileBytes {
		return "", errors.New("torrent file too large")
	}
	mi, err := metainfo.Load(bytesReader(data))
	if err != nil {
		return "", err
	}
	hasV1, hasV2, err := torrentInfoShape(mi)
	if err != nil {
		return "", err
	}
	if !hasV1 {
		sailLogC("TORRENT", "a torrent file was refused: it is v2-only (the info dictionary has no v1 pieces)")
		return "", errors.New(v2OnlyRefusal)
	}
	if hasV2 {
		sailLogC("TORRENT", "a hybrid v1+v2 torrent file was added with its v1 data")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	c, err := e.start()
	if err != nil {
		return "", err
	}
	// Added from a cleaned-up spec, so a torrent file with hundreds of trackers or a junk url-list cannot flood the
	// announce fan-out.
	t, _, err := c.AddTorrentSpec(specFromMeta(mi))
	if err != nil {
		return "", err
	}
	if e.metaText == nil {
		e.metaText = map[string][2]string{}
	}
	e.metaText[t.InfoHash().HexString()] = [2]string{mi.Comment, mi.CreatedBy}
	return t.InfoHash().HexString(), nil
}

func (e *torrentEngine) List() []torrentInfo { return e.list(false) }

func (e *torrentEngine) list(withPending bool) []torrentInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.brokenLocked()
	if e.client == nil {
		return out
	}
	if e.prev == nil {
		e.prev = map[string]torrentSample{}
	}
	now := time.Now()
	for _, t := range e.orderedLocked() {
		h := t.InfoHash().HexString()
		if _, isBroken := e.broken[h]; isBroken {
			// Kept in the list as broken: it must not also show as a live torrent.
			continue
		}
		if e.pending[h] && !withPending {
			continue
		}
		st := t.Stats()
		ti := torrentInfo{Hash: h, Name: e.displayName(h, t.Name()), Dir: e.dirOf(h), Files: []torrentFileInfo{}, PeerList: []torrentPeerInfo{}, Trackers: []torrentTrackerInfo{}}
		ti.Stream, ti.StreamClosed = e.streamInfo(h)
		ti.StreamNote = e.streamNote(h)
		ti.Seeds, ti.Peers = st.ConnectedSeeders, st.ActivePeers
		ti.Sequential = e.seq[h]
		ti.DownLimit, ti.UpLimit = e.limits[h][0], e.limits[h][1]
		ti.Category = e.cats[h]
		ti.Uploaded = st.BytesWrittenData.Int64()
		ti.NoUpload = e.noUpload[h]
		if p := e.torrentFile[h]; p != "" {
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
				ti.HasTorrentFile = true
			}
		}
		read := st.BytesReadUsefulData.Int64()
		if p, ok := e.prev[h]; ok && now.After(p.at) {
			dt := now.Sub(p.at).Seconds()
			if dt >= 0.5 {
				ti.DownSpeed = int64(float64(read-p.read) / dt)
				ti.UpSpeed = int64(float64(ti.Uploaded-p.sent) / dt)
				e.prev[h] = torrentSample{now, read, ti.Uploaded, ti.DownSpeed, ti.UpSpeed}
			} else {
				ti.DownSpeed, ti.UpSpeed = p.down, p.up
			}
		} else {
			e.prev[h] = torrentSample{now, read, ti.Uploaded, 0, 0}
		}
		ti.Status = "meta"
		if t.Info() != nil {
			ti.Size = t.Length()
			done := t.BytesCompleted()
			var want int64
			if e.queued[h] {
				want, _ = e.wantLocked(t, h)
			}
			qskip := map[int]bool{}
			for _, i := range e.qSkip[h] {
				qskip[i] = true
			}
			pausedSkip := map[int]bool{}
			for _, i := range e.skipSaved[h] {
				pausedSkip[i] = true
			}
			for fi, f := range t.Files() {
				pr := "normal"
				if e.queued[h] {
					if qskip[fi] {
						pr = "skip"
					}
				} else if e.paused[h] {
					// A paused torrent has every file set to "none" to stop the transfer. That is not the user's
					// choice, so the real skipped files are the ones saved when it was paused.
					if pausedSkip[fi] {
						pr = "skip"
					} else {
						want += f.Length()
					}
				} else if f.Priority() == torrent.PiecePriorityNone {
					pr = "skip"
				} else if !e.queued[h] {
					want += f.Length()
				}
				fp := 0.0
				if f.Length() > 0 {
					fp = float64(f.BytesCompleted()) / float64(f.Length())
				}
				chk := 0.0
				if e.checking[h] {
					b, en := f.BeginPieceIndex(), f.EndPieceIndex()
					if en > b {
						chk = float64(e.checkDone[h]-b) / float64(en-b)
						chk = math.Max(0, math.Min(1, chk))
					}
				}
				ti.Files = append(ti.Files, torrentFileInfo{f.DisplayPath(), f.Length(), fp, pr, chk})
			}
			if ti.Size > 0 {
				ti.Progress = float64(done) / float64(ti.Size)
			}
			ti.Pieces = fmt.Sprintf("%d x %d KiB", t.NumPieces(), t.Info().PieceLength/1024)
			ti.Comment, ti.Creator = e.metaText[h][0], e.metaText[h][1]
			switch {
			case e.checking[h]:
				ti.Status = "checking"
				if n := t.NumPieces(); n > 0 {
					ti.CheckProgress = float64(e.checkDone[h]) / float64(n)
				}
			case e.paused[h]:
				ti.Status = "paused"
			case e.queued[h]:
				ti.Status = "queued"
			case want > 0 && done >= want:
				ti.Status = "seeding"
			case ti.DownSpeed > 0:
				ti.Status = "downloading"
			case ti.Peers == 0:
				ti.Status = "stalled"
			default:
				ti.Status = "downloading"
			}
			if ti.Status == "paused" || ti.Status == "queued" {
				// A stopped torrent shows no activity.
				ti.DownSpeed, ti.UpSpeed, ti.Seeds, ti.Peers = 0, 0, 0, 0
			}
			if ti.DownSpeed > 0 && want > done {
				ti.ETA = (want - done) / ti.DownSpeed
			} else {
				ti.ETA = -1
			}
		}
		if t.Info() != nil || true {
			ti.Trackers = e.trackerInfos(t)
		}
		for _, pc := range t.PeerConns() {
			host, port := peerHostPort(pc.RemoteAddr)
			pi := torrentPeerInfo{IP: host, Port: port, Client: fmt.Sprint(pc.PeerClientName.Load()), CC: strings.ToUpper(countryOf(host))}
			if np := t.NumPieces(); np > 0 && t.Info() != nil {
				if bm := pc.PeerPieces(); bm != nil {
					pi.Progress = float64(bm.GetCardinality()) / float64(np)
				}
			}
			ti.PeerList = append(ti.PeerList, pi)
		}
		if e.working == nil {
			e.working = map[string]bool{}
		}
		switch ti.Status {
		case "downloading", "stalled":
			e.working[h] = true
		case "seeding":
			e.seedLimitLocked(h, t, ti)
			ti.NoUpload = e.noUpload[h]
			if e.working[h] {
				delete(e.working, h)
				if e.onDone != nil {
					go e.onDone(ti.Name)
				}
			}
		}
		out = append(out, ti)
	}
	return out
}

// seedLimitLocked stops uploading for a finished torrent once the ratio or seeding time set in Settings is reached.
func (e *torrentEngine) seedLimitLocked(h string, t *torrent.Torrent, ti torrentInfo) {
	if (e.set.RatioLimit <= 0 && e.set.SeedMinutes <= 0) || e.noUpload[h] || e.limitHit[h] {
		return
	}
	if e.seedSince == nil {
		e.seedSince = map[string]time.Time{}
		e.limitHit = map[string]bool{}
	}
	if _, ok := e.seedSince[h]; !ok {
		e.seedSince[h] = time.Now()
	}
	hit := false
	if e.set.RatioLimit > 0 && ti.Size > 0 && float64(ti.Uploaded)/float64(ti.Size) >= e.set.RatioLimit {
		hit = true
	}
	if e.set.SeedMinutes > 0 && time.Since(e.seedSince[h]) >= time.Duration(e.set.SeedMinutes)*time.Minute {
		hit = true
	}
	if !hit {
		return
	}
	e.limitHit[h] = true
	if e.noUpload == nil {
		e.noUpload = map[string]bool{}
	}
	e.noUpload[h] = true
	t.DisallowDataUpload()
	e.persistLocked()
}

func (e *torrentEngine) find(hash string) *torrent.Torrent {
	if e.client == nil {
		return nil
	}
	for _, t := range e.client.Torrents() {
		if t.InfoHash().HexString() == hash {
			return t
		}
	}
	return nil
}

// AddPeers gives a torrent more peers and remembers them. Start re-adds a torrent that gets its own
// save folder, and the dropped handle would take peers it was given with it; the remembered ones are
// handed to the new handle there.
func (e *torrentEngine) AddPeers(hash string, pp []torrent.PeerInfo) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil {
		return
	}
	if e.addedPeers == nil {
		e.addedPeers = map[string][]torrent.PeerInfo{}
	}
	e.addedPeers[hash] = append(e.addedPeers[hash], pp...)
	t.AddPeers(pp)
}

// SetTorrentFile remembers the .torrent file saved next to a download so Remove can offer to delete it.
func (e *torrentEngine) SetTorrentFile(hash, path string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.torrentFile == nil {
		e.torrentFile = map[string]string{}
	}
	e.torrentFile[hash] = path
	e.persistLocked()
}

// Start begins downloading with the chosen file priorities (index -> skip).
func (e *torrentEngine) Start(hash string, skip map[int]bool, dir string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.client == nil {
		// The engine is not up. Say that, and try to start it now: an engine that never came up makes every add
		// refuse, and "torrent not ready" would send him looking in the wrong place.
		if _, err := e.start(); err != nil {
			if err.Error() == "no save folder" {
				return err
			}
			sailLogC("TORRENT", "add refused: the torrent engine is not running: %v", err)
			return fmt.Errorf("the torrent engine is not running: %w", err)
		}
	}
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return errors.New("torrent not ready")
	}
	if dir != "" && filepath.Clean(dir) != filepath.Clean(e.dir) {
		// Use another save folder for this torrent: re-add it with its own storage. The dropped
		// handle takes its peers with it, so carry over the ones it knows or was given.
		var keep []torrent.PeerInfo
		keep = append(keep, e.addedPeers[hash]...)
		keep = append(keep, e.lastPeers[hash]...)
		for _, c := range t.PeerConns() {
			keep = append(keep, torrent.PeerInfo{Addr: c.RemoteAddr})
		}
		mi := t.Metainfo()
		spec := specFromMeta(&mi)
		spec.Storage = e.fileStorage(dir)
		t.Drop()
		nt, _, err := e.client.AddTorrentSpec(spec)
		if err != nil {
			return err
		}
		<-nt.GotInfo()
		if len(keep) > 0 {
			nt.AddPeers(keep)
		}
		t = nt
		if e.dirs == nil {
			e.dirs = map[string]string{}
		}
		e.dirs[hash] = dir
	}
	delete(e.pending, hash)
	e.applyTrackerList(t)
	for i, f := range t.Files() {
		if skip[i] {
			f.SetPriority(torrent.PiecePriorityNone)
		} else {
			f.SetPriority(torrent.PiecePriorityNormal)
		}
	}
	e.persistLocked()
	return nil
}

func (e *torrentEngine) Remove(hash string) { e.RemoveFiles(hash, false) }

// RemoveFiles drops the torrent and, when del is set, deletes its files inside its save folder only.
func (e *torrentEngine) RemoveFiles(hash string, del bool) { e.RemoveWith(hash, del, false) }

// RemoveWith drops the torrent from the list. delData also deletes the downloaded files inside the torrent's own save
// folder; delTorrent also deletes the .torrent file Sail saved next to the download (never any other file).
func (e *torrentEngine) RemoveWith(hash string, delData, delTorrent bool) {
	for _, p := range e.RemoveWithReport(hash, delData, delTorrent) {
		sailLogC("TORRENT", "a file of a removed torrent stays on disk: %s", p)
	}
}

// removeFileWithRetry deletes one file, waiting out a handle that is still open. The torrent library releases its data
// files a moment after the torrent is dropped, and on Windows a file that is still open cannot be deleted at all, so a
// first refusal is retried instead of leaving the data behind.
func removeFileWithRetry(path string) error {
	var err error
	for i := 0; i < 8; i++ {
		err = os.Remove(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// RemoveWithReport removes a torrent and reports every file it could not delete, as "path: reason", so the window can
// say which file stayed and why instead of silently keeping the data.
func (e *torrentEngine) RemoveWithReport(hash string, delData, delTorrent bool) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var left []string
	if e.clearBrokenLocked(hash) {
		// A record that never restored has no files of its own to delete, so removing it clears the record and the
		// saved copy of the .torrent file, and nothing else.
		if e.client == nil {
			e.saveWithoutLocked(hash)
		} else {
			e.persistLocked()
		}
		sailLogC("TORRENT", "the broken torrent record %s was removed from the list", hash)
		return left
	}
	if t := e.find(hash); t != nil {
		var paths []string
		base := e.dirOf(hash)
		if delData {
			if t.Info() == nil {
				// No file list yet: say so rather than pretending the data was deleted.
				sailLogC("TORRENT", "the file list of this torrent is not known yet, so its data stays on disk")
				left = append(left, "the file list of this torrent is not known yet, so its data stays in "+base)
			} else {
				for _, f := range t.Files() {
					if p, err := safeTorrentPath(base, f.Path()); err == nil {
						paths = append(paths, p)
					}
				}
			}
		}
		saved := e.torrentFile[hash]
		t.Drop()
		for _, p := range paths {
			ok := true
			// A file that is not finished yet is on disk as name.part, so both names are removed. Deleting only the
			// finished name is why an unfinished torrent kept all of its data.
			for _, q := range []string{p, p + ".part"} {
				if err := removeFileWithRetry(q); err != nil && !errors.Is(err, os.ErrNotExist) {
					left = append(left, q+": "+err.Error())
					ok = false
				}
			}
			if !ok {
				continue
			}
			// Folders the torrent made are removed when they are empty, never the save folder itself.
			for d := filepath.Dir(p); d != base && strings.HasPrefix(d, base+string(filepath.Separator)); d = filepath.Dir(d) {
				if os.Remove(d) != nil {
					break
				}
			}
		}
		if delTorrent && saved != "" && strings.EqualFold(filepath.Ext(saved), ".torrent") {
			if st, err := os.Lstat(saved); err == nil && st.Mode().IsRegular() {
				os.Remove(saved)
			}
		}
		e.dropStreamLocked(hash) // reads e.dirs, so it runs first
		delete(e.torrentFile, hash)
		delete(e.dirs, hash)
		delete(e.paused, hash)
		delete(e.prev, hash)
		delete(e.pending, hash)
		delete(e.noUpload, hash)
		delete(e.seedSince, hash)
		delete(e.limitHit, hash)
		delete(e.seq, hash)
		delete(e.limits, hash)
		delete(e.cats, hash)
		delete(e.skipSaved, hash)
		delete(e.queued, hash)
		delete(e.qSkip, hash)
		delete(e.forced, hash)
		delete(e.addedPeers, hash)
		e.persistLocked()
	}
	if e.client != nil && len(e.client.Torrents()) == 0 {
		if e.watchStop != nil {
			close(e.watchStop)
			e.watchStop = nil
		}
		e.client.Close()
		e.client = nil
	}
	return left
}

func (e *torrentEngine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seqStop != nil {
		close(e.seqStop)
		e.seqStop = nil
	}
	if e.watchStop != nil {
		close(e.watchStop)
		e.watchStop = nil
	}
	if e.client != nil {
		e.client.Close()
		e.client = nil
	}
}

// inspectWait is how long Inspect waits for a magnet's file list. A test shortens it.
var inspectWait = 90 * time.Second

// inspectTargetHash names the torrent a magnet or .torrent file refers to without adding anything, so Inspect
// can tell a torrent Sail already has from one it is about to create.
func inspectTargetHash(magnet string, data []byte) (string, bool) {
	if magnet != "" {
		m, err := metainfo.ParseMagnetUri(magnet)
		if err != nil {
			return "", false
		}
		return m.InfoHash.HexString(), true
	}
	mi, err := metainfo.Load(bytesReader(data))
	if err != nil {
		return "", false
	}
	return mi.HashInfoBytes().HexString(), true
}

// Inspect adds a magnet or .torrent without downloading anything and waits for the file list. Inspecting a
// torrent Sail already has (the same magnet clicked again while it downloads) changes nothing about it: it is
// not hidden as pending, its file priorities are not reset, and a metadata timeout does not remove it. Only a
// torrent this Inspect created is pending, held at priority None, and removed when no file list arrives.
func (e *torrentEngine) Inspect(magnet string, data []byte) (torrentInfo, error) {
	knownHash, known := inspectTargetHash(magnet, data)
	created, wasPending := false, false
	if known {
		e.mu.Lock()
		if e.pending == nil {
			e.pending = map[string]bool{}
		}
		if e.find(knownHash) == nil && !e.pending[knownHash] {
			// Claim it before adding, so a second Inspect of the same magnet sees it as existing
			// instead of also believing it created (and may later delete) the torrent.
			e.pending[knownHash] = true
			created = true
		} else {
			wasPending = e.pending[knownHash]
		}
		e.mu.Unlock()
	}
	var hash string
	var err error
	if known && !created {
		hash = knownHash // already here: adding it again would merge trackers into a running torrent
	} else if magnet != "" {
		hash, err = e.AddMagnet(magnet)
	} else {
		hash, err = e.AddFile(data)
	}
	if err != nil {
		if created {
			e.mu.Lock()
			delete(e.pending, knownHash)
			e.mu.Unlock()
		}
		return torrentInfo{}, err
	}
	e.mu.Lock()
	t := e.find(hash)
	if e.pending == nil {
		e.pending = map[string]bool{}
	}
	if created || !known {
		e.pending[hash] = true
		created = true
	}
	e.mu.Unlock()
	if t == nil {
		return torrentInfo{}, errors.New("torrent not found")
	}
	// The log masker hides any run of 24 or more hex characters, so the full info hash would reach the log as
	// "(hidden)" and every line would be untraceable. The short form stays readable and still names the torrent.
	shortHash := hash
	if len(shortHash) > 12 {
		shortHash = shortHash[:12]
	}
	// A magnet that reaches no peer sits here for the whole wait with nothing on screen to show for it. The
	// peer state goes to the log every few seconds, and the error names what actually happened, so a dead link
	// and a slow swarm give different answers instead of one silent 90 seconds.
	waitStart := time.Now()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	deadline := time.NewTimer(inspectWait)
	defer deadline.Stop()
	// Ask every tracker of the magnet straight away and record the answers, so the log and the final error can
	// name what peer discovery actually did instead of guessing.
	outcome := &announceOutcome{}
	e.applyTrackerList(t)
	go e.logTrackers(hash, t, outcome)
	e.recoverPeersThrottled(hash, "magnet inspect", 15*time.Second)
	for waiting := true; waiting; {
		select {
		case <-t.GotInfo():
			waiting = false
		case <-tick.C:
			st := t.Stats()
			if st.ActivePeers == 0 {
				// Peers die and totals drop to zero mid-wait; keep discovery going instead of
				// sitting out the whole 90s on the first answer.
				e.recoverPeersThrottled(hash, "magnet inspect", 15*time.Second)
			}
			sailLogC("TORRENT", "inspect %s: %.0fs waiting for the file list, peers %d connected, %d half-open, %d pending, %d total, %s",
				hash, time.Since(waitStart).Seconds(), st.ActivePeers, st.HalfOpenPeers, st.PendingPeers, st.TotalPeers, e.dhtStatus())
		case <-deadline.C:
			st := t.Stats()
			answered, failed, seeds := outcome.snapshot()
			nodes, nodesKnown := e.dhtNodeCount()
			sailLogC("TORRENT", "inspect %s: gave up after %.0fs, peers %d connected, %d half-open, %d pending, %d total, %s, trackers answered %d of %d with %d seeder(s)",
				hash, time.Since(waitStart).Seconds(), st.ActivePeers, st.HalfOpenPeers, st.PendingPeers, st.TotalPeers, e.dhtStatus(), answered, answered+failed, seeds)
			// Only a torrent this Inspect created, and that nobody has started since, is removed. An
			// existing download that was merely re-inspected stays exactly as it was.
			e.mu.Lock()
			stillPending := e.pending[hash]
			e.mu.Unlock()
			if created && stillPending {
				e.Remove(hash)
			}
			if st.ActivePeers+st.HalfOpenPeers+st.PendingPeers+st.TotalPeers == 0 {
				return torrentInfo{}, errors.New(magnetNoPeerMessage(answered, failed, seeds, nodes, nodesKnown))
			}
			return torrentInfo{}, errors.New("Peers were found but none sent the file list in time. Try again, or use a .torrent file instead.")
		}
	}
	// Hold a newly inspected torrent at priority None until the user chooses files. A torrent that was
	// already downloading keeps its priorities; the pending check also covers a start that raced this
	// Inspect, whose choices must not be reset either.
	e.mu.Lock()
	if e.pending[hash] {
		for _, f := range t.Files() {
			f.SetPriority(torrent.PiecePriorityNone)
		}
	}
	e.mu.Unlock()
	for _, ti := range e.list(true) {
		if ti.Hash == hash {
			if created || wasPending {
				for i := range ti.Files {
					ti.Files[i].Priority = "normal"
				}
			}
			return ti, nil
		}
	}
	return torrentInfo{}, errors.New("torrent not found")
}

func (e *torrentEngine) SetPaused(hash string, paused bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.paused == nil {
		e.paused = map[string]bool{}
	}
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return
	}
	if paused {
		delete(e.forced, hash)
	}
	if paused && e.queued[hash] {
		if e.skipSaved == nil {
			e.skipSaved = map[string][]int{}
		}
		e.skipSaved[hash] = e.qSkip[hash]
		delete(e.queued, hash)
		delete(e.qSkip, hash)
	} else if paused && !e.paused[hash] {
		if e.skipSaved == nil {
			e.skipSaved = map[string][]int{}
		}
		var sk []int
		for i, f := range t.Files() {
			if f.Priority() == torrent.PiecePriorityNone {
				sk = append(sk, i)
			}
		}
		e.skipSaved[hash] = sk
	}
	e.paused[hash] = paused
	e.applyPauseNetLocked(hash, t, paused)
	defer e.persistLocked()
	skipped := map[int]bool{}
	for _, i := range e.skipSaved[hash] {
		skipped[i] = true
	}
	for i, f := range t.Files() {
		if !paused && skipped[i] {
			f.SetPriority(torrent.PiecePriorityNone)
			continue
		}
		if paused {
			f.SetPriority(torrent.PiecePriorityNone)
		} else {
			f.SetPriority(torrent.PiecePriorityNormal)
		}
	}
}

// Recheck hashes the files on disk. Pieces that are missing or damaged become incomplete
// and are fetched again by the normal download; complete pieces are never downloaded twice.
func (e *torrentEngine) Recheck(hash string) error {
	e.mu.Lock()
	t := e.find(hash)
	e.mu.Unlock()
	if t == nil || t.Info() == nil {
		return errors.New("torrent not ready")
	}
	e.mu.Lock()
	if e.checking == nil {
		e.checking = map[string]bool{}
	}
	e.checking[hash] = true
	e.mu.Unlock()
	if e.checkDone == nil {
		e.checkDone = map[string]int{}
	}
	e.checkDone[hash] = 0
	go func() {
		// The same piece-by-piece check as Torrent.VerifyData, counted so the list can show how far it is.
		for i := 0; i < t.NumPieces(); i++ {
			if err := t.Piece(i).VerifyDataContext(context.Background()); err != nil {
				break
			}
			e.mu.Lock()
			e.checkDone[hash] = i + 1
			e.mu.Unlock()
		}
		e.mu.Lock()
		delete(e.checking, hash)
		delete(e.checkDone, hash)
		e.mu.Unlock()
	}()
	return nil
}

// SetSeeding turns uploading on or off for one torrent.
func (e *torrentEngine) SetSeeding(hash string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil {
		return errors.New("torrent not found")
	}
	if e.noUpload == nil {
		e.noUpload = map[string]bool{}
	}
	e.noUpload[hash] = !on
	if on {
		t.AllowDataUpload()
	} else {
		t.DisallowDataUpload()
	}
	e.persistLocked()
	return nil
}

// Export returns the .torrent file bytes once the torrent info is known.
func (e *torrentEngine) Export(hash string) ([]byte, string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return nil, "", errors.New("torrent not ready")
	}
	mi := t.Metainfo()
	b, err := bencode.Marshal(mi)
	return b, t.Name(), err
}

// AddTrackers adds tracker URLs (udp, http, https, ws or wss).
func (e *torrentEngine) AddTrackers(hash string, urls []string) error {
	_, err := e.AddTrackersReport(hash, urls)
	return err
}

// AddTrackersReport is AddTrackers with the accepted/rejected breakdown. The input may be one pasted
// blob (newline/blank/comma/semicolon/space separated, quoted or bracketed) or a list of addresses.
// Usable entries are applied and re-announced at once even when others are rejected or already present;
// only a paste with nothing new and usable in it is an error, and the report says why each entry failed.
func (e *torrentEngine) AddTrackersReport(hash string, urls []string) (trackerParseResult, error) {
	e.mu.Lock()
	t := e.find(hash)
	if t == nil {
		e.mu.Unlock()
		return trackerParseResult{Accepted: []string{}, Rejected: []trackerRejection{}}, errors.New("torrent not found")
	}
	res := parseTrackerInput(urls, trackerList(t))
	if len(res.Accepted) == 0 {
		e.mu.Unlock()
		// All duplicates is not an error: the list already has them. Still re-announce,
		// which is usually why the user pasted them again.
		allDup := len(res.Rejected) > 0
		for _, r := range res.Rejected {
			if r.Reason != "duplicate or already in the list" {
				allDup = false
			}
		}
		if allDup {
			e.recoverPeersAsync(hash, "trackers already in list", true)
			return res, nil
		}
		return res, errors.New("no valid tracker address")
	}
	var tier [][]string
	for _, u := range res.Accepted {
		tier = append(tier, []string{u})
	}
	t.AddTrackers(tier)
	e.persistLocked()
	e.mu.Unlock()
	e.ResetTrackerProbes(hash)
	// Ask the new trackers (and the DHT, and known peers) now instead of waiting for the library's
	// announce schedule, which may be backed off for minutes after earlier failures.
	e.recoverPeersAsync(hash, "trackers added", true)
	sailLogC("TORRENT", "trackers added to %s: %d accepted, %d rejected", hash, len(res.Accepted), len(res.Rejected))
	return res, nil
}

func (e *torrentEngine) displayName(h, def string) string {
	if n := e.names[h]; n != "" {
		return n
	}
	return def
}

// orderedLocked returns torrents in queue order; new ones go to the end.
func (e *torrentEngine) orderedLocked() []*torrent.Torrent {
	if e.client == nil {
		return nil
	}
	by := map[string]*torrent.Torrent{}
	for _, t := range e.client.Torrents() {
		by[t.InfoHash().HexString()] = t
	}
	var out []*torrent.Torrent
	var keep []string
	for _, h := range e.order {
		if t, ok := by[h]; ok {
			out = append(out, t)
			keep = append(keep, h)
			delete(by, h)
		}
	}
	for _, t := range e.client.Torrents() {
		h := t.InfoHash().HexString()
		if _, ok := by[h]; ok {
			out = append(out, t)
			keep = append(keep, h)
		}
	}
	e.order = keep
	return out
}

// MoveInQueue moves a torrent: top, up, down or bottom.
func (e *torrentEngine) MoveInQueue(hash, how string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.orderedLocked()
	i := -1
	for k, h := range e.order {
		if h == hash {
			i = k
		}
	}
	if i < 0 {
		return errors.New("torrent not found")
	}
	o := append([]string{}, e.order[:i]...)
	o = append(o, e.order[i+1:]...)
	j := i
	switch how {
	case "top":
		j = 0
	case "up":
		j = i - 1
	case "down":
		j = i + 1
	case "bottom":
		j = len(o)
	default:
		return errors.New("unknown move")
	}
	if j < 0 {
		j = 0
	}
	if j > len(o) {
		j = len(o)
	}
	e.order = append(o[:j], append([]string{hash}, o[j:]...)...)
	e.persistLocked()
	return nil
}

// Rename changes the name shown in Sail only; the files on disk keep their names.
func (e *torrentEngine) Rename(hash, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 300 {
		return errors.New("invalid name")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.find(hash) == nil {
		return errors.New("torrent not found")
	}
	if e.names == nil {
		e.names = map[string]string{}
	}
	e.names[hash] = name
	e.persistLocked()
	return nil
}

func (e *torrentEngine) dirOf(h string) string {
	if d := e.dirs[h]; d != "" {
		return d
	}
	return e.dir
}

// DirOf returns the save folder of a torrent.
func (e *torrentEngine) DirOf(h string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.dirOf(h)
}

// specFromMeta builds a spec from the info and trackers only (no v2 piece layers), with the tracker and web seed lists
// cleaned up first: an address with no announce path is repaired, an address with an unusable scheme, host or port is
// dropped, and both lists are capped.
func specFromMeta(mi *metainfo.MetaInfo) *torrent.TorrentSpec {
	sp := torrent.TorrentSpecFromMetaInfo(mi)
	sp.PieceLayers = nil
	tiers, trackersDropped, trackersRepaired, trackersCapped := sanitizeTrackerTiers(sp.Trackers)
	sp.Trackers = tiers
	seeds, seedsDropped := sanitizeWebseeds(sp.Webseeds)
	sp.Webseeds = seeds
	if trackersDropped > 0 || trackersRepaired > 0 || trackersCapped > 0 || seedsDropped > 0 {
		sailLogC("TORRENT", "torrent %q: tracker and web seed list cleaned up: %d trackers kept (the most %d), %d repaired to /announce, %d dropped, %d over the limit; %d web seeds kept (the most %d), %d dropped",
			sp.DisplayName, trackerCount(tiers), maxTorrentTrackers, trackersRepaired, trackersDropped, trackersCapped, len(seeds), maxTorrentWebseeds, seedsDropped)
	}
	return sp
}

// maxTorrentTrackers caps the trackers one torrent may use. A torrent file can carry hundreds (one real torrent had 171
// addresses in 86 tiers); every address is announced to on its own, and a long list of dead trackers is what makes
// announces pile up and a torrent stall.
const maxTorrentTrackers = 40

// maxTorrentWebseeds caps the web seeds (BEP 19 "url-list") taken from a torrent file.
const maxTorrentWebseeds = 20

func trackerCount(tiers [][]string) int {
	n := 0
	for _, tier := range tiers {
		n += len(tier)
	}
	return n
}

// sanitizeTrackerTiers keeps the usable tracker addresses, repairs the ones without an announce path, drops the rest and
// caps the total.
func sanitizeTrackerTiers(tiers [][]string) (out [][]string, dropped, repaired, capped int) {
	kept := 0
	for _, tier := range tiers {
		var keep []string
		for _, raw := range tier {
			if kept >= maxTorrentTrackers {
				capped++
				continue
			}
			address, wasRepaired, ok := usableTrackerURL(raw)
			if !ok {
				dropped++
				continue
			}
			if wasRepaired {
				repaired++
			}
			keep = append(keep, address)
			kept++
		}
		if len(keep) > 0 {
			out = append(out, keep)
		}
	}
	return out, dropped, repaired, capped
}

// usableTrackerURL returns the address to hand to the engine. An address with no path at all (udp://host:port) is
// repaired to udp://host:port/announce; an address with an unusable scheme, host or port is refused.
func usableTrackerURL(raw string) (address string, repaired bool, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false, false
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false, false
	}
	switch strings.ToLower(u.Scheme) {
	case "udp", "http", "https", "ws", "wss":
	default:
		return "", false, false
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", false, false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", false, false
		}
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/announce"
		repaired = true
	}
	return u.String(), repaired, true
}

// sanitizeWebseeds keeps the http and https web seed addresses and caps the list.
func sanitizeWebseeds(seeds []string) (out []string, dropped int) {
	for _, raw := range seeds {
		if len(out) >= maxTorrentWebseeds {
			dropped++
			continue
		}
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") || u.Host == "" {
			dropped++
			continue
		}
		out = append(out, u.String())
	}
	return out, dropped
}

// torrentInfoShape says what the info dictionary holds. Sail's engine works with v1 torrents; a v2-only torrent has no v1
// hash, so it is refused with a readable message instead of being added as an entry with no hash.
func torrentInfoShape(mi *metainfo.MetaInfo) (hasV1, hasV2 bool, err error) {
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return false, false, err
	}
	return info.HasV1(), info.HasV2(), nil
}

// v2OnlyRefusal is what the user sees for a torrent Sail cannot download.
const v2OnlyRefusal = "This is a BitTorrent v2-only torrent (it has no v1 pieces). Sail downloads v1 torrents, so this one cannot be added. A hybrid torrent that carries both v1 and v2 data works."

// peerHostPort splits a peer's remote address into host and port. Peers that connect over uTP (and other
// transports) do not use a TCP address type, so the text form "ip:port" is parsed as well; without it those peers
// would show no country.
func peerHostPort(a interface{ String() string }) (string, int) {
	if a == nil || reflect.ValueOf(a).Kind() == reflect.Ptr && reflect.ValueOf(a).IsNil() {
		return "", 0
	}
	if ta, ok := a.(*net.TCPAddr); ok {
		return ta.IP.String(), ta.Port
	}
	if ua, ok := a.(*net.UDPAddr); ok {
		return ua.IP.String(), ua.Port
	}
	text := a.String()
	if h, ps, err := net.SplitHostPort(text); err == nil {
		n, _ := strconv.Atoi(ps)
		return h, n
	}
	return text, 0
}

// applyPauseNetLocked makes a pause real: no download, no upload, and every peer connection is closed. Resuming
// brings the connection limit back and lets data flow again.
func (e *torrentEngine) applyPauseNetLocked(hash string, t *torrent.Torrent, paused bool) {
	if paused {
		var keep []torrent.PeerInfo
		for _, c := range t.PeerConns() {
			if len(keep) < 50 {
				keep = append(keep, torrent.PeerInfo{Addr: c.RemoteAddr})
			}
		}
		if e.lastPeers == nil {
			e.lastPeers = map[string][]torrent.PeerInfo{}
		}
		if len(keep) > 0 {
			e.lastPeers[hash] = keep
		}
		t.DisallowDataDownload()
		t.DisallowDataUpload()
		t.SetMaxEstablishedConns(0)
		return
	}
	n := e.set.MaxConns
	if n <= 0 {
		n = 50
	}
	t.SetMaxEstablishedConns(n)
	t.AllowDataDownload()
	if p := e.lastPeers[hash]; len(p) > 0 {
		t.AddPeers(p)
		delete(e.lastPeers, hash)
	}
	if !e.noUpload[hash] {
		t.AllowDataUpload()
	}
}

// streamFileProgress reports the completed fraction of one file of a torrent (0..1), for the player's
// downloaded-range display. ok is false when the torrent or file is gone.
func (e *torrentEngine) streamFileProgress(hash string, idx int) (frac float64, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.find(hash)
	if t == nil || t.Info() == nil {
		return 0, false
	}
	files := t.Files()
	if idx < 0 || idx >= len(files) {
		return 0, false
	}
	f := files[idx]
	if f.Length() <= 0 {
		return 1, true
	}
	return float64(f.BytesCompleted()) / float64(f.Length()), true
}
