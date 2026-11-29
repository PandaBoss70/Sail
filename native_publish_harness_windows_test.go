//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Native publish harness. Build on any machine with `go test -c` (GOOS=windows) and run the exe on Windows:
//   SAIL_NATIVE_DIR   required, an existing folder to write scratch data into (a subfolder is created, nothing else is touched)
//   SAIL_NATIVE_OTHER optional, a folder on a different drive (cross-volume check)
//   SAIL_NATIVE_UNC   optional, a writable network share folder (UNC check)
// Nothing here deletes anything. Delete the scratch subfolder by hand afterwards. Results are logged, not assumed.

func nativeScratch(t *testing.T, env string) string {
	d := os.Getenv(env)
	if d == "" {
		t.Skip(env + " not set")
	}
	s, e := os.MkdirTemp(d, "sail-native-")
	if e != nil {
		t.Fatal(e)
	}
	t.Log("scratch:", s)
	return s
}

func publishOnce(t *testing.T, a *App, stageDir, finalDir, id, body string) error {
	f, e := openExclusiveStage(stageDir, ".sail-"+id+".part")
	if e != nil {
		t.Fatal("stage create:", e)
	}
	defer f.Close()
	f.WriteString(body)
	ordinaryHandlePublish = true
	defer func() { ordinaryHandlePublish = false }()
	j := &Job{ID: id, Status: "running", Total: int64(len(body))}
	return a.publishOrdinaryHandle(context.Background(), j, f, filepath.Join(finalDir, "out-"+id+".bin"))
}

func TestNativeStageIsExclusive(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	f, e := openExclusiveStage(s, "x.part")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if g, e := openExclusiveStage(s, "x.part"); e == nil {
		g.Close()
		t.Fatal("second CREATE_NEW on the same name must fail")
	}
}

func TestNativeSameFolderPublishAndNoReplace(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	a := testApp(t)
	if e := publishOnce(t, a, s, s, "a", "native body"); e != nil {
		t.Fatal("publish:", e)
	}
	if b, _ := os.ReadFile(filepath.Join(s, "out-a.bin")); string(b) != "native body" {
		t.Fatalf("content %q", b)
	}
	if _, e := os.Lstat(filepath.Join(s, ".sail-a.part")); e == nil {
		t.Log("stage name still present after rename (unexpected for a rename)")
	} else {
		t.Log("stage name gone after rename, as expected")
	}
	os.WriteFile(filepath.Join(s, "out-b.bin"), []byte("owner"), 0600)
	if e := publishOnce(t, a, s, s, "b", "other"); e == nil {
		t.Fatal("must refuse to replace an existing final")
	}
	if b, _ := os.ReadFile(filepath.Join(s, "out-b.bin")); string(b) != "owner" {
		t.Fatal("existing final changed")
	}
}

func TestNativeSwappedStageNameDoesNotPublishForeignBytes(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	f, e := openExclusiveStage(s, ".sail-sw.part")
	if e != nil {
		t.Fatal(e)
	}
	f.WriteString("real")
	// Windows may refuse to rename the open stage name away; either outcome is logged, a foreign publish is the only failure.
	if e := os.Rename(filepath.Join(s, ".sail-sw.part"), filepath.Join(s, "aside")); e != nil {
		t.Log("rename of the open stage name was refused (sharing works as intended):", e)
	} else {
		os.WriteFile(filepath.Join(s, ".sail-sw.part"), []byte("foreign"), 0600)
	}
	a := testApp(t)
	j := &Job{ID: "sw", Status: "running", Total: 4}
	ordinaryHandlePublish = true
	defer func() { ordinaryHandlePublish = false }()
	e = a.publishOrdinaryHandle(context.Background(), j, f, filepath.Join(s, "out-sw.bin"))
	f.Close()
	if e != nil {
		t.Log("publish error:", e)
		return
	}
	if b, _ := os.ReadFile(filepath.Join(s, "out-sw.bin")); string(b) != "real" {
		t.Fatalf("published %q", b)
	}
}

func TestNativeCrossVolume(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	o := nativeScratch(t, "SAIL_NATIVE_OTHER")
	a := testApp(t)
	if e := publishOnce(t, a, s, o, "cv", "cross volume body"); e != nil {
		t.Fatal("cross-volume publish:", e)
	}
	if b, _ := os.ReadFile(filepath.Join(o, "out-cv.bin")); string(b) != "cross volume body" {
		t.Fatalf("content %q", b)
	}
	f, _ := openExclusiveStage(s, "probe.part")
	defer f.Close()
	e := linkStageNoReplace(f, filepath.Join(o, "probe-out.bin"))
	t.Log("raw cross-volume rename error:", e, "isCrossDevice:", isCrossDevice(e), "errno17:", errors.Is(e, windows.Errno(17)))
}

func TestNativeLongPath(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	d := s
	for len(d) < 300 {
		d = filepath.Join(d, strings.Repeat("long", 10))
	}
	if e := os.MkdirAll(d, 0700); e != nil {
		t.Skip("long path folder could not be created here:", e)
	}
	a := testApp(t)
	e := publishOnce(t, a, d, d, "lp", "long path body")
	t.Log("long path (", len(d), "chars) publish result:", e)
}

func TestNativeUNC(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_UNC")
	a := testApp(t)
	e := publishOnce(t, a, s, s, "unc", "unc body")
	t.Log("UNC publish result:", e)
}

func TestNativeCancelPublishesNothingAndKeepsBody(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	a := testApp(t)
	f, e := openExclusiveStage(s, ".sail-cn.part")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	f.WriteString("body")
	j := &Job{ID: "cn", Status: "canceled", Total: 4}
	if e := a.publishOrdinaryHandle(context.Background(), j, f, filepath.Join(s, "out-cn.bin")); e == nil {
		t.Fatal("canceled job must not publish")
	}
	if _, e := os.Lstat(filepath.Join(s, "out-cn.bin")); e == nil {
		t.Fatal("published after cancel")
	}
	if b, _ := os.ReadFile(filepath.Join(s, ".sail-cn.part")); string(b) != "body" {
		t.Fatal("body not kept")
	}
}

func TestNativeSaveFailureLeavesNothingPublished(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	a := testApp(t)
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700) // makes the state save fail
	e := publishOnce(t, a, s, s, "sf", "body")
	if e == nil {
		t.Fatal("save failure must be an error")
	}
	if _, e := os.Lstat(filepath.Join(s, "out-sf.bin")); e == nil {
		t.Fatal("published although the receipt could not be saved")
	}
}

func TestNativeTruncateOnOwnHandleReportsResult(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	f, e := openExclusiveStage(s, "tr.part")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	f.WriteString("12345")
	e = f.Truncate(0)
	st, _ := os.Stat(filepath.Join(s, "tr.part"))
	t.Log("truncate error:", e, "size after:", st.Size())
	if e == nil && st.Size() != 0 {
		t.Fatal("truncate reported success but the file is not empty")
	}
}

func TestNativeOpenPartRefusesLinkAndFolder(t *testing.T) {
	s := nativeScratch(t, "SAIL_NATIVE_DIR")
	target := filepath.Join(s, "target.bin")
	os.WriteFile(target, []byte("x"), 0600)
	if f, e := openPartForPublish(target, os.O_RDWR); e != nil {
		t.Fatal("a regular file must open:", e)
	} else {
		f.Close()
	}
	if f, e := openPartForPublish(s, os.O_RDWR); e == nil {
		f.Close()
		t.Fatal("a folder must be refused")
	}
	link := filepath.Join(s, "link.bin")
	if e := os.Symlink(target, link); e != nil {
		t.Skip("symbolic links cannot be created here (needs Developer Mode or admin), link refusal NOT covered:", e)
	}
	if f, e := openPartForPublish(link, os.O_RDWR); e == nil {
		f.Close()
		t.Fatal("a symbolic link must be refused")
	}
}
