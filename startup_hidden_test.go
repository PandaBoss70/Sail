package main

import "testing"

func TestHiddenStartArgs(t *testing.T) {
	cases := []struct {
		a    []string
		want bool
	}{
		{[]string{"Sail.exe"}, false},
		{[]string{"Sail.exe", "--sail-startup"}, false},
		{[]string{"Sail.exe", "--sail-startup", "--sail-startup-hidden"}, true},
		{[]string{"Sail.exe", "--sail-startup-hidden"}, false},
		{[]string{"Sail.exe", "--sail-startup", "--sail-startup-hidden", "x"}, false},
	}
	for _, c := range cases {
		if startHiddenRequested(c.a) != c.want {
			t.Fatal(c.a)
		}
	}
}

func TestHiddenTrayStep(t *testing.T) {
	if hiddenTrayStep(1, true) != "keep" || hiddenTrayStep(7, true) != "keep" {
		t.Fatal("icon present keeps the window hidden")
	}
	for n := 1; n < hiddenTrayTries; n++ {
		if hiddenTrayStep(n, false) != "retry" {
			t.Fatal("retry before the last attempt", n)
		}
	}
	if hiddenTrayStep(hiddenTrayTries, false) != "show" {
		t.Fatal("after the last failed attempt the window must be shown")
	}
}

func TestHiddenStartSettingKeepsExistingEntry(t *testing.T) {
	exe := `C:\Program Files\Sail\Sail.exe`
	plain, _ := startupCommand(exe)
	hid, _ := startupHiddenCommand(exe)
	if plain != `"C:\Program Files\Sail\Sail.exe" --sail-startup` || hid != plain+" --sail-startup-hidden" {
		t.Fatal(plain, hid)
	}
	if startupStateOf(plain, exe) != "on" || startupStateOf(hid, exe) != "on" || startupStateOf(plain+" --other", exe) != "other" {
		t.Fatal("state")
	}
	a, f := startupApp(t)
	if e := a.saveStartup(true, false); e != nil || f.val != plain {
		t.Fatal(e, f.val)
	}
	if v := a.startupView(); v["hidden"] != false {
		t.Fatal(v)
	}
	if e := a.saveStartup(true, true); e != nil || f.val != hid {
		t.Fatal(e, f.val)
	}
	if v := a.startupView(); v["hidden"] != true || v["state"] != "on" {
		t.Fatal(v)
	}
	if e := a.saveStartup(true, false); e != nil || f.val != plain {
		t.Fatal(e, f.val)
	}
	if e := a.saveStartup(true, true); e != nil {
		t.Fatal(e)
	}
	if e := a.saveStartup(false, true); e != nil || f.has {
		t.Fatal(e, f.has)
	}
}
