package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func choiceInfo(t *testing.T, raw string) VideoInfo {
	t.Helper()
	var i VideoInfo
	if e := json.Unmarshal([]byte(raw), &i); e != nil {
		t.Fatal(e)
	}
	return i
}
func TestChoicesExactVariantsDRMAndLowHeight(t *testing.T) {
	i := choiceInfo(t, `{"formats":[{"format_id":"low","url":"https://example.test/low","height":120,"fps":15,"vcodec":"avc1","acodec":"none","ext":"mp4"},{"format_id":"a","url":"https://example.test/a","height":240,"fps":24,"vcodec":"avc1","acodec":"none","ext":"mp4"},{"format_id":"b","url":"https://example.test/b","height":240,"fps":30,"vcodec":"vp9","acodec":"none","ext":"webm"},{"format_id":"drm","url":"https://example.test/d","height":720,"vcodec":"avc1","acodec":"aac","has_drm":true},{"format_id":"maybe","url":"https://example.test/m","height":480,"vcodec":"avc1","acodec":"aac","has_drm":"maybe"},{"format_id":"audio","url":"https://example.test/audio","vcodec":"none","acodec":"aac","ext":"m4a"}]}`)
	c, e := buildVideoChoices(i)
	if e != nil || len(c) != 4 {
		t.Fatal(e, c)
	}
	if c[0].Height != 120 || c[1].FPS != 24 || c[2].FPS != 30 || c[1].Format == c[2].Format {
		t.Fatal(c)
	}
	for _, v := range c {
		if strings.Contains(v.Format, "<=") || strings.Contains(v.Format, "/best") {
			t.Fatal(v.Format)
		}
	}
	if strings.Contains(c[0].Label, "acodec=none") {
		t.Fatal("merged choice mislabeled silent")
	}
	if !c[0].HasAudio || len(c[0].FormatIDs) != 2 || !c[3].AudioOnly {
		t.Fatal(c)
	}
}
func TestChoicesUnknownAudioAndPlayableOriginal(t *testing.T) {
	i := choiceInfo(t, `{"url":"https://example.test/original.mp4","ext":"mp4","vcodec":"avc1","height":0}`)
	c, e := buildVideoChoices(i)
	if e != nil || len(c) != 1 || c[0].HasAudio || c[0].AudioOnly {
		t.Fatal(e, c)
	}
	i = choiceInfo(t, `{"formats":[{"format_id":"img","url":"https://example.test/thumb","vcodec":"none","acodec":"none"}]}`)
	if _, e = buildVideoChoices(i); e == nil {
		t.Fatal("fake Original for thumbnail")
	}
	i = choiceInfo(t, `{"formats":[{"format_id":"restricted","url":"https://example.test/a","vcodec":"avc1","acodec":"aac","has_drm":true}]}`)
	if _, e = buildVideoChoices(i); e == nil {
		t.Fatal("fake Original for DRM")
	}
}
func TestChoiceBindingExpiryAndSelectors(t *testing.T) {
	a := testApp(t)
	b := testApp(t)
	choices := []VideoChoice{{ID: "v0", Format: "best[format_id=\"id\"]"}}
	token := cacheVideoInspection(a, "https://example.test/a", choices)
	for _, input := range []struct {
		app            *App
		url, token, id string
	}{{b, "https://example.test/a", token, "v0"}, {a, "https://example.test/b", token, "v0"}, {a, "https://example.test/a", token, "v1"}, {a, "https://example.test/a", "bad", "v0"}} {
		if _, e := inspectChoice(input.app, input.url, input.token, input.id); e == nil {
			t.Fatal("accepted stale/wrong binding")
		}
	}
	if _, e := inspectChoice(a, "https://example.test/a", token, "v0"); e != nil {
		t.Fatal(e)
	}
	videoInspections.Lock()
	v := videoInspections.Items[token]
	v.Until = time.Now().Add(-time.Second)
	videoInspections.Items[token] = v
	videoInspections.Unlock()
	if _, e := inspectChoice(a, "https://example.test/a", token, "v0"); e == nil {
		t.Fatal("accepted expired")
	}
	for _, id := range []string{"", "x] /best", "x\nfoo"} {
		if _, e := exactFormatSelector(id); e == nil {
			t.Fatal(id)
		}
	}
	s, e := exactFormatSelector(`id"+best`)
	if e != nil || !strings.Contains(s, `\"`) {
		t.Fatal(s, e)
	}
}
func TestChoiceRevalidation(t *testing.T) {
	i := choiceInfo(t, `{"formats":[{"format_id":"a","url":"https://example.test/a","vcodec":"avc1","acodec":"none"}]}`)
	if e := verifySelectedFormats(i, []string{"a"}); e != nil {
		t.Fatal(e)
	}
	for _, ids := range [][]string{nil, {"missing"}, {"a", "missing"}} {
		if e := verifySelectedFormats(i, ids); e == nil {
			t.Fatal(ids)
		}
	}
	i.IsLive = true
	if e := verifySelectedFormats(i, []string{"a"}); e == nil {
		t.Fatal("live bypass")
	}
}

func TestCodecPredicatesBindAudioAndContainer(t *testing.T) {
	s := sourceCodecPredicate("all", VideoFormatInfo{Video: "none", Audio: "aac", Ext: "m4a"})
	for _, part := range []string{`[vcodec="none"]`, `[acodec="aac"]`, `[ext="m4a"]`} {
		if !strings.Contains(s, part) {
			t.Fatal(s, part)
		}
	}
}
