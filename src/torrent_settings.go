package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/mse"
	"golang.org/x/time/rate"
)

// TorrentSettings are the options of the Torrents section in Settings.
type TorrentSettings struct {
	DownKB    int64  // global download limit in KB/s, 0 = none
	UpKB      int64  // global upload limit in KB/s, 0 = none
	Port      int    // incoming port, 0 = default (takes effect after a restart)
	MaxActive int    // torrents downloading at the same time, 0 = no limit
	WatchDir  string // new .torrent files here are added automatically, empty = off
	CacheGB   int    // streaming cache size in GB, 0 = default 5
	KeepCache bool   // false = delete the streaming cache after watching (default)

	// Network options. The zero value of every one keeps the old behaviour. They apply after Sail restarts.
	RandomPort    bool    // old flag, kept so older saved settings keep their meaning: same as PortMode "auto"
	// PortMode decides the listen port. "auto" asks the system for a new port at every start, "keep" takes one
	// free port the first time and reuses it, "fixed" uses the number in Port. An empty value means the setting
	// was saved before PortMode existed and is read from Port and RandomPort. Port always holds the number Sail
	// uses, so Settings can show it and the router can be pointed at it.
	PortMode      string
	NoPortForward bool    // do not ask the router to open the port (UPnP / NAT-PMP)
	NoDHT         bool    // do not use the DHT
	NoPEX         bool    // do not exchange peers with other peers
	LSD           bool    // look for peers on the local network too (off by default)
	NoUTP         bool    // TCP only
	NoTCP         bool    // uTP only
	Encryption    string  // "" = prefer encryption, "require", "off"
	Anonymous     bool    // do not tell peers the client name and version
	MaxConns      int     // connections per torrent, 0 = default (50)
	RatioLimit    float64 // stop seeding at this upload/size ratio, 0 = no limit
	SeedMinutes   int     // stop seeding after this many minutes, 0 = no limit

	// Subtitles for the player (the keys are stored separately, sealed).
	SubLang   string // preferred subtitle language code, empty = English
	SubLang2  string // optional second subtitle language code, empty = none
	SubLang3  string // optional third subtitle language code, empty = none
	NoSubAuto bool   // do not look for subtitles by itself when the player starts

	// Subtitle appearance. Zero values mean the defaults (see cleanSubStyle).
	SubFont         string
	SubSize         int    // 20-100, default 36
	SubRaise        int    // percent above the bottom edge, 0-60
	NoSubOutline    bool   // outline is on by default
	SubOutlineWidth int    // 1-10, default 3
	SubOutlineColor string // #RRGGBB, default black
	SubBox          bool   // draw a box behind the text instead of an outline
	SubShadow       bool   // soft drop shadow behind the text (not used with the box)
	SubBackColor    string // box color, default black
	SubBackOpacity  int    // 5-100, default 60
	SubTextColor    string // default white
	SubTextOpacity  int    // 10-100, default 100
}

func (s TorrentSettings) clean() TorrentSettings {
	clamp := func(v, lo, hi int64) int64 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	s.DownKB = clamp(s.DownKB, 0, 10_000_000)
	s.UpKB = clamp(s.UpKB, 0, 10_000_000)
	s.Port = int(clamp(int64(s.Port), 0, 65535))
	s.MaxActive = int(clamp(int64(s.MaxActive), 0, 100))
	s.CacheGB = int(clamp(int64(s.CacheGB), 0, 2000))
	s.WatchDir = strings.TrimSpace(s.WatchDir)
	s.MaxConns = int(clamp(int64(s.MaxConns), 0, 2000))
	switch s.PortMode {
	case "auto", "keep", "fixed":
	default:
		// Settings saved before this option existed carry only Port and RandomPort: 0 or "random" meant the
		// system picks the port, a number meant that exact port. Both keep their old meaning.
		if s.RandomPort || s.Port == 0 {
			s.PortMode = "auto"
		} else {
			s.PortMode = "fixed"
		}
	}
	if s.PortMode == "fixed" && (s.Port < 1024 || s.Port > 65535) {
		// A port Sail cannot use must not take the rest of the settings down with it.
		s.PortMode, s.Port = "auto", 0
	}
	if s.PortMode == "auto" {
		s.Port = 0
	}
	s.RandomPort = s.PortMode == "auto"
	s.SeedMinutes = int(clamp(int64(s.SeedMinutes), 0, 10_000_000))
	if !(s.RatioLimit > 0) || s.RatioLimit > 100000 {
		s.RatioLimit = 0
	}
	if !validSubLang(s.SubLang) {
		s.SubLang = ""
	}
	if s.SubLang2 != "" && !validSubLang(s.SubLang2) {
		s.SubLang2 = ""
	}
	if s.SubLang3 != "" && !validSubLang(s.SubLang3) {
		s.SubLang3 = ""
	}
	if s.SubLang2 != "" && !validSubLang(s.SubLang2) {
		s.SubLang2 = ""
	}
	if s.SubLang3 != "" && !validSubLang(s.SubLang3) {
		s.SubLang3 = ""
	}
	if s.SubLang2 != "" && !validSubLang(s.SubLang2) {
		s.SubLang2 = ""
	}
	if s.SubLang3 != "" && !validSubLang(s.SubLang3) {
		s.SubLang3 = ""
	}
	if s.SubLang2 != "" && !validSubLang(s.SubLang2) {
		s.SubLang2 = ""
	}
	if s.SubLang3 != "" && !validSubLang(s.SubLang3) {
		s.SubLang3 = ""
	}
	if s.Encryption != "require" && s.Encryption != "off" {
		s.Encryption = ""
	}
	if s.NoUTP && s.NoTCP { // both off would leave no way to connect
		s.NoTCP = false
	}
	return s.cleanSubStyle()
}

// applyClientConfig sets the network options on a new client configuration.
func (s TorrentSettings) applyClientConfig(cfg *torrent.ClientConfig) {
	// The listen port. "auto" leaves the choice to the system at every start. "keep" and "fixed" both use the
	// number in Port; "keep" gets that number from Sail the first time (see ensureTorrentPort), so after that it
	// is the same port at every start.
	if s.PortMode != "auto" && s.Port > 0 {
		cfg.ListenPort = s.Port
	} else {
		cfg.ListenPort = 0
	}
	cfg.NoDefaultPortForwarding = s.NoPortForward
	cfg.NoDHT = s.NoDHT
	cfg.DisablePEX = s.NoPEX
	if !s.LSD {
		cfg.LocalServiceDiscovery = nil
	} else {
		cfg.LocalServiceDiscovery = &torrent.LocalServiceDiscoveryConfig{}
	}
	cfg.DisableUTP = s.NoUTP
	cfg.DisableTCP = s.NoTCP
	switch s.Encryption {
	case "require":
		cfg.HeaderObfuscationPolicy = torrent.HeaderObfuscationPolicy{Preferred: true, RequirePreferred: true}
		cfg.CryptoProvides = mse.CryptoMethodRC4
	case "off":
		cfg.HeaderObfuscationPolicy = torrent.HeaderObfuscationPolicy{Preferred: false, RequirePreferred: false}
		cfg.CryptoProvides = mse.CryptoMethodPlaintext
	}
	cfg.AnonymousMode = s.Anonymous
	if s.MaxConns > 0 {
		cfg.EstablishedConnsPerTorrent = s.MaxConns
	}
}

func (s TorrentSettings) cacheGB() int {
	if s.CacheGB <= 0 {
		return 5
	}
	return s.CacheGB
}

func kbLimit(l *rate.Limiter, kb int64) {
	if kb <= 0 {
		l.SetLimit(rate.Inf)
		return
	}
	l.SetLimit(rate.Limit(kb * 1024))
	b := int(kb * 1024)
	if b < 256<<10 {
		b = 256 << 10
	}
	l.SetBurst(b)
}

// ApplySettings stores the options and applies the speed limits and the queue at once.
func (e *torrentEngine) ApplySettings(s TorrentSettings) {
	s = s.clean()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.set = s
	if e.dlim == nil {
		e.dlim = rate.NewLimiter(rate.Inf, 256<<10)
		e.ulim = rate.NewLimiter(rate.Inf, 256<<10)
	}
	kbLimit(e.dlim, s.DownKB)
	kbLimit(e.ulim, s.UpKB)
	e.queueStepLocked()
}

// wantLocked is the number of bytes the torrent wants, honouring files held back by the queue.
func (e *torrentEngine) wantLocked(t *torrent.Torrent, h string) (want, done int64) {
	skipped := map[int]bool{}
	if e.queued[h] {
		for _, i := range e.qSkip[h] {
			skipped[i] = true
		}
	}
	for i, f := range t.Files() {
		if e.queued[h] {
			if !skipped[i] {
				want += f.Length()
			}
		} else if f.Priority() != torrent.PiecePriorityNone {
			want += f.Length()
		}
	}
	return want, t.BytesCompleted()
}

func (e *torrentEngine) enqueueLocked(h string, t *torrent.Torrent) {
	if e.queued == nil {
		e.queued = map[string]bool{}
		e.qSkip = map[string][]int{}
	}
	var sk []int
	for i, f := range t.Files() {
		if f.Priority() == torrent.PiecePriorityNone {
			sk = append(sk, i)
		}
		f.SetPriority(torrent.PiecePriorityNone)
	}
	e.qSkip[h] = sk
	e.queued[h] = true
}

func (e *torrentEngine) unqueueLocked(h string, t *torrent.Torrent) {
	skipped := map[int]bool{}
	for _, i := range e.qSkip[h] {
		skipped[i] = true
	}
	for i, f := range t.Files() {
		if !skipped[i] {
			f.SetPriority(torrent.PiecePriorityNormal)
		}
	}
	delete(e.queued, h)
	delete(e.qSkip, h)
}

// queueStepLocked keeps at most MaxActive unfinished torrents downloading; the rest wait in list order.
func (e *torrentEngine) queueStepLocked() {
	if e.client == nil {
		return
	}
	n := 0
	for _, t := range e.orderedLocked() {
		h := t.InfoHash().HexString()
		if e.pending[h] || t.Info() == nil || e.paused[h] || e.checking[h] {
			continue
		}
		want, done := e.wantLocked(t, h)
		if want > 0 && done >= want {
			if e.queued[h] {
				e.unqueueLocked(h, t)
			}
			continue
		}
		if e.set.MaxActive <= 0 || e.forced[h] {
			if e.queued[h] {
				e.unqueueLocked(h, t)
			}
			continue
		}
		if n < e.set.MaxActive {
			n++
			if e.queued[h] {
				e.unqueueLocked(h, t)
			}
		} else if !e.queued[h] {
			e.enqueueLocked(h, t)
		}
	}
	e.persistQueuedLocked()
}

func (e *torrentEngine) persistQueuedLocked() {}

// ForceStart starts a torrent at once, outside the queue limit.
func (e *torrentEngine) ForceStart(hash string) {
	e.mu.Lock()
	if e.forced == nil {
		e.forced = map[string]bool{}
	}
	e.forced[hash] = true
	if t := e.find(hash); t != nil && e.queued[hash] {
		e.unqueueLocked(hash, t)
	}
	e.mu.Unlock()
	e.SetPaused(hash, false)
}

// ScheduleStart starts a paused torrent at the given delay. A later ScheduleStart or ForceStop replaces it.
func (e *torrentEngine) ScheduleStart(hash string, wait time.Duration) {
	e.mu.Lock()
	if e.sched == nil {
		e.sched = map[string]*time.Timer{}
	}
	if old := e.sched[hash]; old != nil {
		old.Stop()
	}
	e.sched[hash] = time.AfterFunc(wait, func() {
		e.mu.Lock()
		delete(e.sched, hash)
		e.mu.Unlock()
		e.SetPaused(hash, false)
	})
	e.mu.Unlock()
}

// ForceStop stops the torrent right away, whether it is running, forced, waiting in the queue or waiting for a timed
// start. It stays stopped until the user starts it again.
func (e *torrentEngine) ForceStop(hash string) {
	e.mu.Lock()
	if t := e.sched[hash]; t != nil {
		t.Stop()
		delete(e.sched, hash)
	}
	delete(e.forced, hash)
	e.mu.Unlock()
	e.SetPaused(hash, true)
}

// watchFolderStep adds every .torrent file found in the watch folder and renames it so it is not added twice.
func (a *App) watchFolderStep() {
	a.mu.Lock()
	dir := a.state.TorrentCfg.WatchDir
	def := a.state.Folder
	a.mu.Unlock()
	if dir == "" || !filepath.IsAbs(dir) {
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	e := a.torrentEngine()
	for _, en := range ents {
		if en.IsDir() || !strings.HasSuffix(strings.ToLower(en.Name()), ".torrent") {
			continue
		}
		p := filepath.Join(dir, en.Name())
		fi, err := os.Stat(p)
		if err != nil || fi.Size() > maxTorrentFileBytes || time.Since(fi.ModTime()) < 2*time.Second {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		suffix := ".added"
		if h, err := e.AddFile(b); err != nil {
			suffix = ".rejected"
		} else if err := e.Start(h, nil, def); err != nil {
			e.Remove(h)
			suffix = ".rejected"
		}
		_ = os.Rename(p, uniquePath(p+suffix))
	}
}

func (a *App) torrentWatchLoop() {
	for {
		time.Sleep(10 * time.Second)
		a.watchFolderStep()
	}
}

// freeTorrentPort asks the system for one free TCP port and hands it back. The "keep" mode uses it once, so Sail
// can show a port number that stays the same at every start.
func freeTorrentPort() int {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		return 0
	}
	p := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return p
}
