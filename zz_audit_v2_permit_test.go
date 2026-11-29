package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// After the off-lock inspector returns, plant foreign final + partial + segment, then commit and start.
func TestAuditPermitNamespaceAfterInspection(t *testing.T) {
	for _, kind := range []string{"final", "part", "segment"} {
		a, raw, folder, tok, v := reviewedImport(t)
		orig := portablePlanFSInspector
		var planted string
		portablePlanFSInspector = func(in portablePlanFSInput) error {
			e := orig(in)
			a.mu.Lock() // lock is released during inspector
			defer a.mu.Unlock()
			switch kind {
			case "final":
				planted = filepath.Join(folder, v.Plans[0].Name)
			default:
				// IDs are picked under lock; recover from the pending permit-less state by scanning later
			}
			if planted != "" {
				os.WriteFile(planted, []byte("foreign"), 0600)
			}
			return e
		}
		a.mu.Lock()
		ids, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok)
		a.mu.Unlock()
		portablePlanFSInspector = orig
		t.Logf("%s: admit err=%v ids=%d permitCleared=%v", kind, e, len(ids), a.portableAdmitPermit == nil)
		if e != nil || kind != "final" {
			if kind != "final" {
				// plant partial after admission, before start
				a.mu.Lock()
				j := a.state.Jobs[0]
				_, part := a.paths(j)
				a.mu.Unlock()
				if kind == "part" {
					os.WriteFile(part, []byte("foreign-part"), 0600)
					planted = part
				} else {
					os.WriteFile(part+".segment-0", []byte("foreign-seg"), 0600)
					planted = part + ".segment-0"
				}
			} else {
				continue
			}
		}
		a.mu.Lock()
		j := a.state.Jobs[0]
		a.mu.Unlock()
		a.download(context.Background(), j)
		b, _ := os.ReadFile(planted)
		a.mu.Lock()
		t.Logf("%s: start status=%s err=%q foreignBytes=%q", kind, j.Status, j.Error, b)
		a.mu.Unlock()
	}
}

func TestAuditPermitLeakAndReplay(t *testing.T) {
	a, raw, folder, tok, _ := reviewedImport(t)
	a.mu.Lock()
	_, e := a.applyPortablePlanImportOffLock(raw, "main", folder, tok)
	t.Logf("first: %v jobs=%d permit=%v", e, len(a.state.Jobs), a.portableAdmitPermit)
	_, e = a.applyPortablePlanImportOffLock(raw, "main", folder, tok)
	t.Logf("replay same token: %v jobs=%d", e, len(a.state.Jobs))
	// unrelated admit after: permit must not apply
	_, e = a.admitBatchInternal([]BatchAdmissionEntry{{"https://example.com/z.bin", "z.bin"}}, "main", folder, "plans-x", []string{""}, true)
	t.Logf("unrelated portable admit: %v", e)
	a.mu.Unlock()
}
