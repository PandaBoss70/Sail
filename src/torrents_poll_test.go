package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The torrents page used to look for a dropped .torrent file every 0.7 seconds for the whole session, and it rebuilt
// the whole list on every reply it got. It now waits one or two seconds, and it keeps the drawing it already has
// when a reply is identical to the one before it. This is a page-level rule with no Go code behind it, so the check
// reads the page.
func TestTorrentsPagePollsSlowlyAndRendersOnChange(t *testing.T) {
	b, e := os.ReadFile("torrents_ui.js")
	if e != nil {
		t.Fatal(e)
	}
	src := string(b)
	m := regexp.MustCompile(`(?s)call\('inbox'\).*?\},\s*(\d+)\)`).FindStringSubmatch(src)
	if m == nil {
		t.Fatal("the inbox poll was not found")
	}
	ms, _ := strconv.Atoi(m[1])
	if ms < 1000 || ms > 2000 {
		t.Fatalf("the idle poll runs every %d ms, want one or two seconds", ms)
	}
	refresh := regexp.MustCompile(`(?s)async function refresh\(\).*?\n`).FindString(src)
	check := strings.Index(refresh, "sig===lastList")
	if check < 0 || check > strings.Index(refresh, "render()") {
		t.Fatalf("refresh() rebuilds the list without comparing the reply to the last one: %s", refresh)
	}
}
