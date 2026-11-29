package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestCompactReviewPersistsAndRejectsMissingChoice(t *testing.T) {
	a := testApp(t)
	if a.state.CompactReview {
		t.Fatal("default must stay the full review")
	}
	if w := repairRequest(t, a, "compact-review", map[string]interface{}{}); w.Code != 400 || a.state.CompactReview {
		t.Fatal("missing choice accepted", w.Code)
	}
	if w := repairRequest(t, a, "compact-review", map[string]interface{}{"CompactReview": true}); w.Code != 200 || !a.state.CompactReview {
		t.Fatal(w.Code, w.Body.String())
	}
	b, e := newApp(a.dir)
	if e != nil || !b.state.CompactReview {
		t.Fatal("not persisted", e)
	}
	if w := repairRequest(t, a, "compact-review", map[string]interface{}{"CompactReview": false}); w.Code != 200 || a.state.CompactReview {
		t.Fatal(w.Code)
	}
	c, e := newApp(a.dir)
	if e != nil || c.state.CompactReview {
		t.Fatal("false not persisted", e)
	}
}

func TestCompactReviewPortableRoundTrip(t *testing.T) {
	a := testApp(t)
	a.state.CompactReview = true
	raw, e := json.Marshal(a.portableSettingsSnapshot())
	if e != nil || !bytes.Contains(raw, []byte(`"CompactReview":true`)) {
		t.Fatal("not exported", e)
	}
	b := testApp(t)
	tok, e := b.portableImportToken(raw)
	if e != nil {
		t.Fatal(e)
	}
	if e = b.applyReviewedPortableSettings(raw, tok); e != nil || !b.state.CompactReview {
		t.Fatal("not imported", e)
	}
	if bad := bytes.Replace(raw, []byte(`"CompactReview":true,`), nil, 1); bytes.Equal(bad, raw) {
		t.Fatal("fixture")
	} else if _, e := decodePortableSettings(bad); e == nil {
		t.Fatal("missing CompactReview accepted")
	}
}

// A file exported before the field existed is refused whole (shape check needs the same key set), so an import can never silently reset a saved CompactReview to false.
func TestCompactReviewOmittedFieldRefusedAndSettingKept(t *testing.T) {
	a := testApp(t)
	a.state.CompactReview = true
	b := testApp(t)
	raw, e := json.Marshal(b.portableSettingsSnapshot())
	if e != nil {
		t.Fatal(e)
	}
	old := bytes.Replace(raw, []byte(`"CompactReview":false,`), nil, 1)
	if bytes.Equal(old, raw) {
		t.Fatal("fixture")
	}
	if _, e := decodePortableSettings(old); e == nil {
		t.Fatal("legacy file without the field decoded")
	}
	if _, e := a.portableImportToken(old); e == nil {
		t.Fatal("legacy file got an import review")
	}
	if e := a.applyReviewedPortableSettings(old, "x"); e == nil || !a.state.CompactReview {
		t.Fatal("setting changed or file accepted", e)
	}
}
