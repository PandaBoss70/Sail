package main

import "testing"

func TestVideoSection(t *testing.T) {
	s, e, err := normalizeSection("1:23", "2:45")
	if err != nil || s != "0:01:23" || e != "0:02:45" {
		t.Fatal(s, e, err)
	}
	if sectionArg(s, e) != "*0:01:23-0:02:45" || sectionSuffix(s, e) != " (0.01.23 to 0.02.45)" {
		t.Fatal(sectionArg(s, e), sectionSuffix(s, e))
	}
	s, e, _ = normalizeSection("90", "")
	if s != "0:01:30" || e != "" || sectionArg(s, e) != "*0:01:30-inf" {
		t.Fatal(s, e)
	}
	if s, e, err := normalizeSection("", ""); err != nil || s != "" || e != "" || sectionArg(s, e) != "" {
		t.Fatal("empty")
	}
	for _, bad := range [][2]string{{"5:00", "4:00"}, {"1:99", ""}, {"a", ""}, {"1:2:3:4", ""}, {"-1", ""}, {"1:00", "1:00"}} {
		if _, _, err := normalizeSection(bad[0], bad[1]); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
