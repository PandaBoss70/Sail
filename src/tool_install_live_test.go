package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestActualDenoCombinedInstallAndRetained(t *testing.T) {
	if os.Getenv("SAIL_LIVE_TOOL_INSTALL") != "1" {
		t.Skip("optional real provider network test, no executable launch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	group := os.Getenv("SAIL_LIVE_TOOL_GROUP")
	if group == "" {
		group = "deno"
	}
	releases, e := fetchToolReleases(ctx, group)
	if e != nil || len(releases) == 0 {
		t.Fatal(e)
	}
	r, e := openToolRegistry(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	id, e := r.installPackage(ctx, group, releases[0])
	if e != nil {
		t.Fatal(e)
	}
	if len(r.selected) != 0 {
		t.Fatal("installation activated tools")
	}
	if st, e := os.Stat(filepath.Join(r.root, "packages", group, id, "license")); e != nil || st.Size() == 0 {
		t.Fatal("license missing", e)
	}
	entries := r.retained(group)
	if len(entries) != 1 || entries[0].Version != releases[0].Version {
		t.Fatal(entries)
	}
	if e = r.switchSelection(ManagedToolSelection{group: id}); e != nil {
		t.Fatal(e)
	}
	_, release, e := r.acquireVerified()
	if e != nil {
		t.Fatal(e)
	}
	release()
	if _, e = r.installPackage(ctx, group, releases[0]); e != nil {
		t.Fatal("reuse", e)
	}
	t.Log("Real selected provider downloaded, archived digest checked, AMD64 PE validated, version-pinned license added, receipt verified, retained/switch/reuse passed. Not executed.")
}
