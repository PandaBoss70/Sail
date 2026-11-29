package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAuditPermitPayloadBinding(t *testing.T) {
	a, raw, folder, _, v := reviewedImport(t)
	a.mu.Lock()
	defer a.mu.Unlock()
	rid := a.portablePlanReview.RequestID
	ids := []string{"idaaaaaa", "idbbbbbb"}[:len(v.Plans)]
	for len(ids) < len(v.Plans) {
		ids = append(ids, "idcccccc")
	}
	a.portableAdmitPermit = &portableAdmitPermit{rid, "main", folder, settingsToken(v.Plans), len(v.Plans), ids}
	// same request ID/queue/folder/count, different names; foreign final exists for the altered name
	es := make([]BatchAdmissionEntry, len(v.Plans))
	ds := make([]string, len(v.Plans))
	for i, p := range v.Plans {
		es[i] = BatchAdmissionEntry{p.URL, p.Name}
		ds[i] = p.Description
	}
	es[0].Name = "other-name.bin"
	os.WriteFile(filepath.Join(folder, "other-name.bin"), []byte("foreign"), 0600)
	_, e := a.admitBatchInternal(es, "main", folder, rid, ds, true)
	t.Logf("altered payload with live permit, foreign final present: err=%v jobs=%d", e, len(a.state.Jobs))
	a.portableAdmitPermit = nil
	_ = raw
}
