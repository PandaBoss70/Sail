package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/tracker"
)

// announceOutcome collects what peer discovery did while Inspect waits for a file list: how many of the
// magnet's trackers answered, how many never answered at all, and how many seeders they reported. It is the
// difference between a dead link, a blocked tracker, a blocked DHT and blocked peer traffic, which otherwise
// all look like the same silent wait.
type announceOutcome struct {
	mu       sync.Mutex
	answered int
	failed   int
	seeds    int
}

func (a *announceOutcome) record(ok bool, seeds int) {
	a.mu.Lock()
	if ok {
		a.answered++
		a.seeds += seeds
	} else {
		a.failed++
	}
	a.mu.Unlock()
}

func (a *announceOutcome) snapshot() (answered, failed, seeds int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.answered, a.failed, a.seeds
}

// announceOnce asks one tracker about one torrent and reports what came back. It is the same request the
// Trackers tab makes: it only asks the tracker to count the swarm, so it works before the file list is known.
func announceOnce(u string, ih [20]byte, left int64, port uint16) (seeds, leechers int, took time.Duration, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	a := tracker.Announce{TrackerUrl: u, Context: ctx}
	a.Request.InfoHash = ih
	a.Request.Left = left
	a.Request.NumWant = 0
	a.Request.Port = port
	copy(a.Request.PeerId[:], "-SL0001-announce0000")
	started := time.Now()
	r, err := a.Do()
	took = time.Since(started)
	if err != nil {
		return 0, 0, took, err
	}
	return int(r.Seeders), int(r.Leechers), took, nil
}

// logTrackers asks every tracker of a torrent, one line each, so the log says which tracker was asked, what
// it answered and how long it took. It runs while Inspect waits, so it never delays the file list.
func (e *torrentEngine) logTrackers(hash string, t *torrent.Torrent, out *announceOutcome) {
	urls := trackerList(t)
	short := hash
	if len(short) > 12 {
		short = short[:12]
	}
	if len(urls) == 0 {
		sailLogC("TORRENT", "inspect %s: the magnet carries no tracker, so only the DHT can find peers", short)
		return
	}
	sailLogC("TORRENT", "inspect %s: asking %d tracker(s)", short, len(urls))
	left := t.Length() - t.BytesCompleted()
	port := uint16(e.listenPort())
	var wg sync.WaitGroup
	for _, u := range urls {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			seeds, leechers, took, err := announceOnce(u, t.InfoHash(), left, port)
			if err != nil {
				sailLogC("TORRENT", "inspect %s: tracker %s gave no answer in %d ms: %s", short, u, took.Milliseconds(), shortErr(err))
				out.record(false, 0)
				return
			}
			sailLogC("TORRENT", "inspect %s: tracker %s answered %d seeder(s), %d leecher(s) in %d ms", short, u, seeds, leechers, took.Milliseconds())
			out.record(true, seeds)
		}(u)
	}
	wg.Wait()
}

// listenPort is the port the engine is listening on, 0 when the client is not running.
func (e *torrentEngine) listenPort() int {
	e.mu.Lock()
	c := e.client
	e.mu.Unlock()
	if c == nil {
		return 0
	}
	return c.LocalPort()
}

// dhtNodeCount is how many DHT nodes the client knows. Zero with the DHT on means its bootstrap could not
// reach anything, which is a network block rather than a problem with the magnet.
func (e *torrentEngine) dhtNodeCount() (nodes int, known bool) {
	e.mu.Lock()
	c := e.client
	e.mu.Unlock()
	if c == nil {
		return 0, false
	}
	for _, s := range c.DhtServers() {
		if st, ok := s.Stats().(dht.ServerStats); ok {
			return st.Nodes, true
		}
	}
	return 0, false
}

// dhtStatus is the DHT part of the inspect log line.
func (e *torrentEngine) dhtStatus() string {
	nodes, known := e.dhtNodeCount()
	if !known {
		return "dht not running"
	}
	return fmt.Sprintf("dht %d node(s)", nodes)
}

// magnetNoPeerMessage names what peer discovery actually did, so the same long wait gives a different answer
// for a dead link, a blocked tracker, a blocked DHT and blocked peer traffic.
func magnetNoPeerMessage(answered, failed, seeds, dhtNodes int, dhtKnown bool) string {
	noNodes := dhtKnown && dhtNodes == 0
	switch {
	case answered == 0 && failed == 0 && noNodes:
		return "This magnet has no tracker and the DHT found no nodes, so this network is blocking peer discovery."
	case answered == 0 && failed == 0:
		return "This magnet has no tracker and the DHT found no peers for it. The link may be dead."
	case answered == 0 && noNodes:
		return "No tracker answered and the DHT found no nodes, so this network is blocking peer discovery."
	case answered == 0 && failed == 1:
		return "The magnet's tracker did not answer, and the DHT found no peers for it. The tracker may be blocked on this network."
	case answered == 0:
		return fmt.Sprintf("None of the magnet's %d trackers answered, and the DHT found no peers for it. The trackers may be blocked on this network.", failed)
	case seeds == 0:
		return "The trackers answered but report no seeders for this magnet, so the link looks dead."
	default:
		return fmt.Sprintf("The trackers report %d seeder(s) but no peer connection was made, so peer traffic looks blocked on this network.", seeds)
	}
}
