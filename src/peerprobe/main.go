package main

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

func main() {
	mode := flag.String("mode", "tracker", "tracker or dht")
	file := flag.String("file", "", "torrent file")
	wait := flag.Duration("wait", 30*time.Second, "how long to wait")
	flag.Parse()
	mi, err := metainfo.LoadFromFile(*file)
	if err != nil {
		fmt.Println("load:", err)
		os.Exit(1)
	}
	ih := mi.HashInfoBytes().HexString()
	var trs []string
	for _, tier := range mi.AnnounceList {
		trs = append(trs, tier...)
	}
	if len(trs) == 0 && mi.Announce != "" {
		trs = append(trs, mi.Announce)
	}
	fmt.Printf("infohash %s trackers %d %v\n", ih, len(trs), trs)

	dir, _ := os.MkdirTemp("", "probe")
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dir
	cfg.Seed = true
	cfg.NoUpload = false
	c, err := torrent.NewClient(cfg)
	if err != nil {
		fmt.Println("client:", err)
		os.Exit(1)
	}
	defer c.Close()
	fmt.Println("listen port:", c.LocalPort())

	u := "magnet:?xt=urn:btih:" + ih
	if *mode == "tracker" {
		for _, tr := range trs {
			u += "&tr=" + url.QueryEscape(tr)
		}
	}
	t, err := c.AddMagnet(u)
	if err != nil {
		fmt.Println("add:", err)
		os.Exit(1)
	}
	fmt.Printf("announce lists in spec: %d\n", len(t.Metainfo().AnnounceList))
	start := time.Now()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	deadline := time.After(*wait)
	for {
		select {
		case <-t.GotInfo():
			fmt.Printf("GOT INFO after %.0fs: %q files %d\n", time.Since(start).Seconds(), t.Name(), len(t.Files()))
			return
		case <-tick.C:
			st := t.Stats()
			fmt.Printf("%.0fs active %d half-open %d pending %d total %d\n", time.Since(start).Seconds(), st.ActivePeers, st.HalfOpenPeers, st.PendingPeers, st.TotalPeers)
		case <-deadline:
			st := t.Stats()
			fmt.Printf("TIMEOUT %.0fs active %d half-open %d pending %d total %d\n", time.Since(start).Seconds(), st.ActivePeers, st.HalfOpenPeers, st.PendingPeers, st.TotalPeers)
			return
		}
	}
}
