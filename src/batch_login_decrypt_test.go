package main

import (
	"sync/atomic"
	"testing"
)

type countingProtector struct {
	fakeProtector
	opens *int32
}

func (c countingProtector) Open(b []byte) ([]byte, error) {
	atomic.AddInt32(c.opens, 1)
	return c.fakeProtector.Open(b)
}

// A batch checks every link's origin but decrypts the saved password once, and keeps nothing afterwards.
func TestBatchLoginDecryptsOncePerAdmission(t *testing.T) {
	var opens int32
	a := testApp(t)
	a.credentials = newCredentialStore(t.TempDir(), countingProtector{fakeProtector{real: true}, &opens})
	v, e := a.credentialStore().Add("https://files.example.org", "bob", []byte("s3cretPASS"))
	if e != nil {
		t.Fatal(e)
	}
	var entries []BatchAdmissionEntry
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		entries = append(entries, BatchAdmissionEntry{"https://files.example.org/" + n + ".bin", n + ".bin"})
	}
	atomic.StoreInt32(&opens, 0)
	if _, e := admitWithLogin(a, entries, "r1", v.ID, false); e != nil {
		t.Fatal(e)
	}
	if n := atomic.LoadInt32(&opens); n != 1 {
		t.Fatalf("expected one decrypt for five links, got %d", n)
	}
	// Nothing is cached: a second admission decrypts again.
	var second []BatchAdmissionEntry
	for _, n := range []string{"f", "g"} {
		second = append(second, BatchAdmissionEntry{"https://files.example.org/" + n + ".bin", n + ".bin"})
	}
	if _, e := admitWithLogin(a, second, "r2", v.ID, false); e != nil {
		t.Fatal(e)
	}
	if n := atomic.LoadInt32(&opens); n != 2 {
		t.Fatalf("a second admission must decrypt again, total %d", n)
	}
	// A wrong-origin link in the LAST position still refuses the whole batch and adds no jobs.
	before := len(a.state.Jobs)
	bad := append(append([]BatchAdmissionEntry{}, BatchAdmissionEntry{"https://files.example.org/h.bin", "h.bin"}), BatchAdmissionEntry{"https://other.example.org/x.bin", "x.bin"})
	if _, e := admitWithLogin(a, bad, "r3", v.ID, false); e == nil {
		t.Fatal("a link on another site must refuse the batch")
	}
	if len(a.state.Jobs) != before {
		t.Fatal("refused batch added jobs")
	}
	// A deleted login refuses a new batch.
	if e := a.credentialStore().Delete(v.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := admitWithLogin(a, []BatchAdmissionEntry{{"https://files.example.org/z.bin", "z.bin"}}, "r4", v.ID, false); e == nil {
		t.Fatal("deleted login must refuse a new batch")
	}
}
