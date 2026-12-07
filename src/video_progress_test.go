package main

import (
	"strings"
	"testing"
)

func TestVideoProgressExact(t *testing.T) {
	a := testApp(t)
	j := &Job{}
	a.applyVideoProgress(j, `{"status":"downloading","downloaded_bytes":1048576,"total_bytes":4194304,"total_bytes_estimate":4500000.5,"speed":250000.75,"eta":12,"info_dict":{"format_id":"137","vcodec":"avc1","acodec":"none"}}`)
	if j.Total != 4194304 || j.TotalEstimated || j.Speed != 250000 || !j.SpeedKnown || j.ETA != 12 || j.Done != 1048576 {
		t.Fatalf("bad progress: %+v", j)
	}
}
func TestVideoProgressEstimateUnknown(t *testing.T) {
	a := testApp(t)
	j := &Job{}
	a.applyVideoProgress(j, `{"status":"downloading","downloaded_bytes":1000,"total_bytes":null,"total_bytes_estimate":5000.9,"speed":null,"eta":null}`)
	if j.Total != 5000 || !j.TotalEstimated || j.SpeedKnown || j.ETA != -1 {
		t.Fatalf("bad estimate: %+v", j)
	}
	a.applyVideoProgress(j, `{"status":"downloading","downloaded_bytes":20,"total_bytes":null,"total_bytes_estimate":null,"speed":100}`)
	if j.Total != -1 || j.TotalEstimated || !j.SpeedKnown {
		t.Fatalf("stale total: %+v", j)
	}
}
func TestVideoProgressStage(t *testing.T) {
	a := testApp(t)
	j := &Job{}
	a.applyVideoProgress(j, `{"status":"finished","downloaded_bytes":200,"total_bytes":200,"speed":20,"info_dict":{"format_id":"140","vcodec":"none","acodec":"mp4a"}}`)
	if j.SpeedKnown || j.ETA != -1 || j.VideoStage == "" {
		t.Fatalf("bad finished stage: %+v", j)
	}
	a.applyVideoProgress(j, `not json`)
	if j.Done != 200 {
		t.Fatal("invalid progress changed state")
	}
}

func TestFriendlyVideoErrorsDoNotExposeSource(t *testing.T) {
	for _, raw := range []string{"ERROR: Unsupported URL: https://private.example/token-secret", "HTTP Error 403: https://private.example/token-secret", "Sign in to confirm you're not a bot https://private.example/token-secret", "random extractor traceback https://private.example/token-secret"} {
		got := friendlyVideoError(raw)
		if strings.Contains(got, "token-secret") || strings.Contains(got, "https://") || len(got) == 0 {
			t.Fatalf("unsafe error: %s", got)
		}
	}
}

func TestVideoBaseName(t *testing.T) {
	for _, input := range []string{"اسم أغنية.mp3", "../CON.mp3", `C:\other\name.mp4`, "100% name", "", "   "} {
		got := videoBaseName(input)
		if strings.ContainsAny(got, `/\<>:"|?*`) {
			t.Fatalf("unsafe name %q", got)
		}
	}
	if videoBaseName("اسم أغنية.mp3") != "اسم أغنية" {
		t.Fatal("extension not stripped")
	}
	if videoBaseName("") != "" {
		t.Fatal("blank must retain metadata default")
	}
}

func TestVideoErrorsDoNotMistakePageForAge(t *testing.T) {
	for _, raw := range []string{"Unable to extract webpage data", "Error downloading page", "page is unavailable", "unexpected end of message", "adult word alone without classification"} {
		if strings.Contains(friendlyVideoError(raw), "Age-restricted") {
			t.Fatalf("false age label: %q", raw)
		}
	}
	for _, raw := range []string{"This video is age-restricted", "age limit exceeded", "Please confirm your age"} {
		if !strings.Contains(friendlyVideoError(raw), "requires access") {
			t.Fatalf("missing precise age error: %q", raw)
		}
	}
	if unsupportedVideoMetadata(VideoInfo{}) != "" {
		t.Fatal("ordinary metadata rejected")
	}
	if !strings.Contains(unsupportedVideoMetadata(VideoInfo{IsLive: true}), "Live streams") {
		t.Fatal("live not separate")
	}
	if strings.Contains(unsupportedVideoMetadata(VideoInfo{IsLive: true}), "+18") {
		t.Fatal("live mislabeled age")
	}
	if unsupportedVideoMetadata(VideoInfo{AgeLimit: 18}) != "" {
		t.Fatal("arbitrary metadata age filter retained")
	}
	for _, arg := range videoArgs() {
		if arg == "--age-limit" {
			t.Fatal("global age filter retained")
		}
	}
}
