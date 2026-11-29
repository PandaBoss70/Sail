package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncCandidateDiscardExactReviewNoRecursiveCleanup(t *testing.T) {
	a := testApp(t)
	id := "sync-candidate-stage-" + strings.Repeat("b", 32)
	dir := filepath.Join(a.dir, id)
	os.Mkdir(dir, 0700)
	os.WriteFile(filepath.Join(dir, "candidate.data"), []byte("bytes"), 0600)
	review, e := a.reviewSyncCandidateDiscard(context.Background(), id)
	if e != nil || review.Files != 1 || review.Bytes != 5 {
		t.Fatal(review, e)
	}
	if e = a.discardSyncCandidate(context.Background(), id, review.Token, "wrong"); e == nil {
		t.Fatal("no exact confirmation")
	}
	os.WriteFile(filepath.Join(dir, "unknown"), []byte("keep"), 0600)
	if e = a.discardSyncCandidate(context.Background(), id, review.Token, id); e == nil {
		t.Fatal("unknown deleted")
	}
	os.Remove(filepath.Join(dir, "unknown"))
	os.WriteFile(filepath.Join(dir, "candidate.data"), []byte("changed"), 0600)
	if e = a.discardSyncCandidate(context.Background(), id, review.Token, id); e == nil {
		t.Fatal("stale manifest deleted")
	}
	review, e = a.reviewSyncCandidateDiscard(context.Background(), id)
	if e != nil {
		t.Fatal(e)
	}
	if e = a.discardSyncCandidate(context.Background(), id, review.Token, id); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("stage retained")
	}
}

func TestSyncCandidateDiscardEmptyInterruptedDirectory(t *testing.T) {
	a := testApp(t)
	id := "sync-candidate-stage-" + strings.Repeat("c", 32)
	os.Mkdir(filepath.Join(a.dir, id), 0700)
	review, e := a.reviewSyncCandidateDiscard(context.Background(), id)
	if e != nil || review.Files != 0 || review.Bytes != 0 {
		t.Fatal(review, e)
	}
	if e = a.discardSyncCandidate(context.Background(), id, review.Token, id); e != nil {
		t.Fatal(e)
	}
}

func TestSyncCandidateIndependentCopyRecordTracksPartialAndForgetKeepsBytes(t *testing.T) {
	a := testApp(t)
	folder := t.TempDir()
	id := strings.Repeat("e", 32)
	stageID := "sync-candidate-stage-" + strings.Repeat("f", 32)
	record := syncCandidateCopyJournal{Version: 1, ID: id, StageID: stageID, Folder: folder, Temporary: ".sail-candidate-copy-" + id, Final: "copy.bin", Status: "copy-may-be-partial", SHA256: strings.Repeat("0", 64), Size: 10}
	raw, _ := json.Marshal(record)
	os.WriteFile(filepath.Join(a.dir, "sync-copy-"+id+".json"), raw, 0600)
	os.WriteFile(filepath.Join(folder, record.Temporary), []byte("part"), 0600)
	copies, e := a.inspectSyncCandidateCopies(context.Background())
	if e != nil || len(copies) != 1 || copies[0].Status != "copy-partial-retained" || copies[0].Size != 4 {
		t.Fatal(copies, e)
	}
	if e = a.forgetSyncCandidateCopy(context.Background(), id, copies[0].Token, "wrong"); e == nil {
		t.Fatal("forgot without confirmation")
	}
	if e = a.forgetSyncCandidateCopy(context.Background(), id, copies[0].Token, id); e != nil {
		t.Fatal(e)
	}
	bytes, e := os.ReadFile(filepath.Join(folder, record.Temporary))
	if e != nil || string(bytes) != "part" {
		t.Fatal("forget touched partial", e)
	}
}

func TestSyncCandidateCorruptTrackingRecoverableBeyondAdmissionCap(t *testing.T) {
	a := testApp(t)
	for i := 0; i < 101; i++ {
		name := fmt.Sprintf("sync-copy-junk-%03d", i)
		if e := os.WriteFile(filepath.Join(a.dir, name), []byte("broken"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	count, e := a.countSyncCandidateCopyRecords(context.Background())
	if e != nil || count < 100 {
		t.Fatal(count, e)
	}
	items, e := a.inspectSyncCandidateCopies(context.Background())
	if e != nil || len(items) != 101 {
		t.Fatal(len(items), e)
	}
	name := items[0].ID
	review, e := a.reviewUnknownSyncCopyRecord(name)
	if e != nil || review.Token == "" || review.Warning == "" {
		t.Fatal(review, e)
	}
	if e = a.forgetUnknownSyncCopyRecord(name, review.Token, "wrong"); e == nil {
		t.Fatal("forgot without exact confirmation")
	}
	if e = a.forgetUnknownSyncCopyRecord(name, review.Token, name); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(a.dir, name)); !os.IsNotExist(e) {
		t.Fatal("tracking remained")
	}
}

func TestSyncCandidateUnknownForgetCannotBypassValidDisclosure(t *testing.T) {
	a := testApp(t)
	id := strings.Repeat("a", 32)
	record := syncCandidateCopyJournal{Version: 1, ID: id, StageID: "sync-candidate-stage-" + strings.Repeat("b", 32), Folder: t.TempDir(), Temporary: ".sail-candidate-copy-" + id, Final: "visible.bin", Status: "copy-may-be-partial", SHA256: strings.Repeat("0", 64), Size: 0}
	raw, _ := json.Marshal(record)
	name := "sync-copy-" + id + ".json"
	os.WriteFile(filepath.Join(a.dir, name), raw, 0600)
	if _, e := a.reviewUnknownSyncCopyRecord(name); e == nil {
		t.Fatal("valid tracking bypassed full destination disclosure")
	}
	review, e := a.reviewSyncCopyForget(context.Background(), id)
	if e != nil || review.Final == "" || review.Temporary == "" || review.Token == "" {
		t.Fatal(review, e)
	}
}
