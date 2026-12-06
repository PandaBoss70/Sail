package main

import "testing"

func TestSetupOptionRequested(t *testing.T) {
	if !setupOptionRequested([]string{"Sail.exe", setupOptionFlag, "startup", "on"}) {
		t.Fatal("valid call refused")
	}
	for _, args := range [][]string{
		{"Sail.exe"},
		{"Sail.exe", setupOptionFlag},
		{"Sail.exe", setupOptionFlag, "startup"},
		{"Sail.exe", setupOptionFlag, "startup", "on", "extra"},
		{"Sail.exe", "--other", "startup", "on"},
	} {
		if setupOptionRequested(args) {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestRunSetupOptionRefusesBadInput(t *testing.T) {
	for _, name := range []string{"", "Startup", "everything", "startup;rm"} {
		if runSetupOption(name, "on") != 1 {
			t.Errorf("name %q not refused", name)
		}
	}
	for _, value := range []string{"", "yes", "1", " on"} {
		if runSetupOption("startup", value) != 1 {
			t.Errorf("value %q not refused", value)
		}
	}
}
