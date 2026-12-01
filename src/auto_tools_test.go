package main

import "testing"

func TestAutoToolsSettingDefaultsOnPersistsAndRejectsMissingChoice(t *testing.T) {
	a := testApp(t)
	if a.state.NoAutoTools {
		t.Fatal("automatic tools download must be on by default")
	}
	if w := repairRequest(t, a, "auto-tools", map[string]interface{}{}); w.Code != 400 || a.state.NoAutoTools {
		t.Fatal("missing choice accepted", w.Code)
	}
	if w := repairRequest(t, a, "auto-tools", map[string]interface{}{"NoAutoTools": true}); w.Code != 200 || !a.state.NoAutoTools {
		t.Fatal(w.Code, w.Body.String())
	}
	if b, e := newApp(a.dir); e != nil || !b.state.NoAutoTools {
		t.Fatal("not persisted", e)
	}
	if w := repairRequest(t, a, "auto-tools", map[string]interface{}{"NoAutoTools": false}); w.Code != 200 || a.state.NoAutoTools {
		t.Fatal(w.Code, w.Body.String())
	}
}
