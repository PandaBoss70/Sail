//go:build windows

package main

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// watchPlayerPlayback closes the card when the player itself says it is playing.
//
// The player's request for the video's first byte is not that evidence: his log shows mpv asking for bytes about
// 170 ms after it launches (02:39:22.566 launch, 02:39:22.737 request from 0 MB) while the window still has nothing
// in it, and closing there is what made the card flash and vanish. mpv reports its own state on the command pipe it
// was started with, so the card closes on the position actually moving, which cannot happen before frames are
// being decoded, or on playback-restart followed by a moving position.
//
// stop is the channel that closes when the player process exits, so this watcher never outlives its player.
func watchPlayerPlayback(pipe, hash string, stop <-chan struct{}) {
	if hash == "" {
		return
	}
	// No 90 s give-up: a stream that stalls for minutes before its first frame (exactly the
	// 0-peer case) starts playing after any fixed window, and a watcher that had already left
	// never reported it — the card stayed up and a stream-only close raised no Keep/Delete
	// question. The watcher lives until the player exits (stop), like the pipe reader below.
	var f *os.File
	for {
		select {
		case <-stop:
			return
		default:
		}
		var err error
		if f, err = os.OpenFile(pipe, os.O_RDWR, 0); err == nil {
			break
		}
		time.Sleep(120 * time.Millisecond)
	}
	defer f.Close()
	// Two properties, both cheap: the position, and the event mpv sends when playback restarts after a load or a
	// seek. The position decides; playback-restart is logged so the log shows which came first.
	_, _ = f.WriteString(`{"command":["observe_property",1,"time-pos"]}` + "\n")
	_, _ = f.WriteString(`{"command":["observe_property",2,"playback-restart"]}` + "\n")
	go func() {
		select {
		case <-stop:
			f.Close()
		case <-time.After(6 * time.Hour):
			f.Close()
		}
	}()
	restarted := false
	loaded := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, "time-pos") && !strings.Contains(line, "playback-restart") && !strings.Contains(line, "file-loaded") {
			continue
		}
		var msg struct {
			Event string      `json:"event"`
			Name  string      `json:"name"`
			Data  interface{} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		switch msg.Event {
		case "file-loaded":
			loaded = true
		case "playback-restart":
			restarted = true
		case "property-change":
			if msg.Name != "time-pos" {
				continue
			}
			pos, ok := msg.Data.(float64)
			if !ok || pos < 0.3 {
				continue
			}
			sailLogC("PLAYER", "playback started: the player reports position %.2f s (file-loaded %v, playback-restart %v)",
				pos, loaded, restarted)
			notePlayerPlayback(hash, "the player reported its position moving")
			return
		}
	}
}
