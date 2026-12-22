package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent"
)

// stallFacts is everything one stall line reports. It is a plain struct so the line can be checked without a
// running torrent.
type stallFacts struct {
	Seconds  int      // how long the playing file has not grown
	State    string   // the torrent's own state word
	File     int      // index of the file being played
	FileName string   // its name, for a reader who cannot map the index
	DonePct  float64  // how much of that file is on disk
	Peers    int      // connected peers
	Active   int      // of those, the ones actively transferring
	Seeds    int      // connected seeders
	Total    int      // peers known in total
	DHT      string   // whether the DHT is on, and where it listens
	Trackers []string // one announce result per tracker
}

// Line renders one stall line: the torrent state, the file being played, the peers, the DHT and every tracker's
// last announce result. It is written to the Sail log on its own tagged line.
func (f stallFacts) Line() string {
	var b strings.Builder
	fmt.Fprintf(&b, "stream stalled %ds: state=%s file=%d %q done=%.1f%%", f.Seconds, f.State, f.File, f.FileName, f.DonePct)
	fmt.Fprintf(&b, " peers=%d active=%d seeds=%d known %d", f.Peers, f.Active, f.Seeds, f.Total)
	fmt.Fprintf(&b, " dht=%s", f.DHT)
	if len(f.Trackers) == 0 {
		b.WriteString(" trackers=none")
	} else {
		b.WriteString(" trackers=[")
		b.WriteString(strings.Join(f.Trackers, " | "))
		b.WriteString("]")
	}
	return b.String()
}

// stallWatch turns one sample a second into at most one line per stall: it fires after threshold seconds with no
// growth, never while the player is paused, and stays quiet for two minutes after it has written one, so a
// stall that lasts an hour leaves a few lines rather than one every second.
type stallWatch struct {
	lastBytes int64
	seen      bool
	zeroFor   int
	logged    bool
	lastLog   time.Time
	threshold int
	quiet     time.Duration
}

func newStallWatch() *stallWatch {
	return &stallWatch{threshold: 10, quiet: 2 * time.Minute}
}

// sample feeds one reading of the playing file's bytes on disk. It returns the seconds without growth and
// whether this reading should write the line.
func (w *stallWatch) sample(bytes int64, paused bool, now time.Time) (int, bool) {
	if !w.seen || bytes > w.lastBytes {
		w.seen, w.lastBytes, w.zeroFor, w.logged = true, bytes, 0, false
		return 0, false
	}
	w.lastBytes = bytes
	if paused {
		// A paused player downloads nothing by design, so this is not a stall. Start counting again when it plays.
		w.zeroFor, w.logged = 0, false
		return 0, false
	}
	w.zeroFor++
	if w.zeroFor < w.threshold {
		return w.zeroFor, false
	}
	if w.logged && now.Sub(w.lastLog) < w.quiet {
		return w.zeroFor, false
	}
	w.logged, w.lastLog = true, now
	return w.zeroFor, true
}

// playerStatePath is the small file the player skin keeps up to date with whether it is paused.
func playerStatePath(dir string) string { return filepath.Join(dir, "sail-player-state.json") }

// playerPaused reads the player's pause state. A missing or unreadable file counts as playing, so a stall is
// still reported rather than hidden.
func playerPaused(dir string) bool {
	b, err := os.ReadFile(playerStatePath(dir))
	if err != nil {
		return false
	}
	var st struct {
		Paused bool `json:"paused"`
	}
	if json.Unmarshal(b, &st) != nil {
		return false
	}
	return st.Paused
}

// streamFileBytes is how much of the playing file is already on disk.
func (e *torrentEngine) streamFileBytes(hash string, idx int) (int64, bool) {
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
	return files[idx].BytesCompleted(), true
}

// streamStallLine collects the facts of one stall. It never blocks the stream: the engine lock is held only to
// read the torrent and its pause flag.
func (a *App) streamStallLine(hash string, idx, secs int) string {
	f := stallFacts{Seconds: secs, File: idx, State: "unknown", DHT: "unknown", Trackers: []string{}}
	e := a.torrentEngine()
	if e == nil {
		return f.Line()
	}
	e.mu.Lock()
	t := e.find(hash)
	paused := e.paused[hash]
	e.mu.Unlock()
	if t == nil {
		f.State = "not in the engine"
		return f.Line()
	}
	st := t.Stats()
	f.Peers, f.Active, f.Seeds, f.Total = st.ActivePeers, st.ActivePeers, st.ConnectedSeeders, st.TotalPeers
	switch {
	case t.Info() == nil:
		f.State = "metadata"
	case paused:
		f.State = "paused"
	case t.BytesMissing() <= 0:
		f.State = "complete"
	default:
		f.State = "downloading"
	}
	if files := t.Files(); idx >= 0 && idx < len(files) {
		file := files[idx]
		f.FileName = file.DisplayPath()
		if l := file.Length(); l > 0 {
			f.DonePct = float64(file.BytesCompleted()) / float64(l) * 100
		}
	}
	f.DHT = e.dhtStatus()
	for _, row := range e.trackerInfos(t) {
		f.Trackers = append(f.Trackers, trackerProbeLine(row))
	}
	return f.Line()
}

// trackerProbeLine is one tracker's last announce result, with the age of that check.
func trackerProbeLine(row torrentTrackerInfo) string {
	msg := strings.TrimSpace(row.Message)
	detail := strings.TrimSpace(row.Detail)
	switch {
	case row.OK && row.Seeds >= 0:
		return fmt.Sprintf("%s: ok seeds=%d leechers=%d", row.URL, row.Seeds, row.Leechers)
	case row.OK:
		return fmt.Sprintf("%s: ok %s", row.URL, msg)
	case detail != "":
		return fmt.Sprintf("%s: error %s (%s)", row.URL, msg, detail)
	case msg != "":
		return fmt.Sprintf("%s: %s", row.URL, msg)
	}
	return row.URL + ": no answer yet"
}

// dhtStatus says whether the DHT is on and where it listens, so a line from a DHT-less run reads differently.

// streamStallWatchdog is the one-second loop behind the stall line. It is separate from streamProgressLive so a
// failure to read the player state can never stop the progress file from being written.
func (a *App) streamStallWatchdog(hash string, idx int, dir string, done <-chan struct{}) {
	w := newStallWatch()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			e := a.torrentEngine()
			if e == nil {
				continue
			}
			b, ok := e.streamFileBytes(hash, idx)
			if !ok {
				continue
			}
			if secs, fire := w.sample(b, playerPaused(dir), time.Now()); fire {
				sailLogC("STALL", "%s", a.streamStallLine(hash, idx, secs))
				// A stall line alone does not bring peers back: kick recovery (known peers,
				// DHT, tracker re-announce) at the same moment, throttled per torrent.
				e.recoverPeersThrottled(hash, "stream stall watchdog", 20*time.Second)
			}
		}
	}
}

var _ = torrent.Torrent{}
