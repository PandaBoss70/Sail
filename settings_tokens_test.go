package main

import (
	"testing"
)

func TestSettingsTokensExcludeProgressButTrackConfiguration(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "j", Description: "old", Done: 1}}
	before := a.settingsTokens()
	a.state.Jobs[0].Done = 999
	if a.settingsTokens()["job-properties:j"] != before["job-properties:j"] {
		t.Fatal("progress invalidates edits")
	}
	a.state.Jobs[0].Description = "new"
	if a.settingsTokens()["job-properties:j"] == before["job-properties:j"] {
		t.Fatal("properties mutation missed")
	}
	a.state.Limit++
	if a.settingsTokens()["settings"] == before["settings"] {
		t.Fatal("settings mutation missed")
	}
}
