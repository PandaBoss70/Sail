package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestPortableDownloadPlansStrictCodecNoSideEffects(t *testing.T) {
	plans := []portableSailDownloadPlan{{URL: "https://example.test/file?private=token", Name: "file.bin", Description: "user note\nsecond line"}}
	raw, e := encodePortablePlans(plans)
	if e != nil {
		t.Fatal(e)
	}
	value, e := decodePortablePlans(raw)
	if e != nil || len(value.Plans) != 1 || value.Plans[0] != plans[0] {
		t.Fatal(value, e)
	}
	for _, bad := range [][]byte{append(raw, []byte(`{}`)...), bytes.Replace(raw, []byte(`"Version": 1`), []byte(`"Version": 1,"Version": 1`), 1), bytes.Replace(raw, []byte(`"Version": 1`), []byte(`"Version": 2`), 1), bytes.Replace(raw, []byte(`"Plans":`), []byte(`"Folder":"/private","Plans":`), 1), []byte(strings.Repeat(" ", 4<<20+1))} {
		if _, e = decodePortablePlans(bad); e == nil {
			t.Fatal("invalid plans accepted")
		}
	}
	for _, mutate := range []func(*portableSailDownloadPlan){func(p *portableSailDownloadPlan) { p.URL = "file:///tmp/x" }, func(p *portableSailDownloadPlan) { p.URL = "https://user:secret@example.test/f" }, func(p *portableSailDownloadPlan) { p.Name = "../file" }, func(p *portableSailDownloadPlan) { p.Name = "CON" }, func(p *portableSailDownloadPlan) { p.Description = "bad\x00" }} {
		p := plans[0]
		mutate(&p)
		if _, e = encodePortablePlans([]portableSailDownloadPlan{p}); e == nil {
			t.Fatal("invalid plan accepted")
		}
	}
	if _, e = encodePortablePlans(append(plans, plans...)); e == nil {
		t.Fatal("duplicate URLs accepted")
	}
}
func TestPortableDownloadPlansSelectedDirectOnly(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{ID: "direct", URL: "https://example.test/file", Name: "file.bin", Description: "note", Status: "complete"}, {ID: "video", IsVideo: true, URL: "https://example.test/video", Name: "video.mp4"}}
	raw, e := a.portableDownloadPlans([]string{"direct"})
	if e != nil {
		t.Fatal(e)
	}
	for _, forbidden := range []string{"Folder", "Status", "SyncEvidence", "Proxy", "Activation", "Done", "Total", "Schedule"} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatal("private/runtime state exported", forbidden)
		}
	}
	if _, e = a.portableDownloadPlans([]string{"video"}); e == nil {
		t.Fatal("video plan accepted")
	}
	if len(a.state.Jobs) != 2 {
		t.Fatal("export changed jobs")
	}
}

func TestPortablePlansExactScalarAndFormatText(t *testing.T) {
	base := `{"Format":"Sail download plans","Version":1,"Plans":[{"URL":"https://example.com/f","Name":"f.bin","Description":"ok"}]}`
	for _, text := range []string{`x\ud800y`, `x\udc00y`, `x\ud800\ud800y`, `x\u202ey`, `x\u200by`} {
		if _, e := decodePortablePlans([]byte(strings.Replace(base, `"ok"`, `"`+text+`"`, 1))); e == nil {
			t.Fatal("unsafe text accepted", text)
		}
	}
	for _, text := range []string{`x\ud83d\ude00y`, `literal\\ud800`} {
		if _, e := decodePortablePlans([]byte(strings.Replace(base, `"ok"`, `"`+text+`"`, 1))); e != nil {
			t.Fatal("valid scalar rejected", e)
		}
	}
	for _, name := range []string{"f\u202egnp.exe", "f\u200b.bin"} {
		if _, e := decodePortablePlans([]byte(strings.Replace(base, "f.bin", name, 1))); e == nil {
			t.Fatal("format filename accepted")
		}
	}
}

func TestPortablePlansAggregateLimitActionable(t *testing.T) {
	var ps []portableSailDownloadPlan
	for i := 0; i < 1000; i++ {
		ps = append(ps, portableSailDownloadPlan{fmt.Sprintf("https://example.com/%d", i), fmt.Sprintf("%d.bin", i), strings.Repeat("x", 4096)})
	}
	if _, e := encodePortablePlans(ps); e == nil || !strings.Contains(e.Error(), "4 MiB") {
		t.Fatal("aggregate export limit", e)
	}
	if _, e := decodePortablePlans([]byte(strings.Repeat(" ", 4<<20+1))); e == nil || !strings.Contains(e.Error(), "4 MiB") {
		t.Fatal("aggregate import limit", e)
	}
}
