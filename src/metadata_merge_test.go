package main

import "testing"

func TestMergeBrowserMetadataPrefersBrowserFacts(t *testing.T) {
	hint := &BrowserMetadata{MIME: "application/octet-stream", TotalBytes: 158126080}
	size, kind := mergeBrowserMetadata(-1, "text/plain", hint, "Drive-download.zip")
	if size != 158126080 || kind != "application/zip" {
		t.Fatalf("got %d %q", size, kind)
	}
	size, kind = mergeBrowserMetadata(500, "video/mp4", hint, "a.mp4")
	if size != 500 || kind != "video/mp4" {
		t.Fatalf("got %d %q", size, kind)
	}
	size, kind = mergeBrowserMetadata(-1, "", nil, "noext")
	if size != -1 || kind != "File" {
		t.Fatalf("got %d %q", size, kind)
	}
	_, kind = mergeBrowserMetadata(-1, "application/octet-stream", &BrowserMetadata{MIME: "application/pdf", TotalBytes: -1}, "x")
	if kind != "application/pdf" {
		t.Fatal(kind)
	}
}
