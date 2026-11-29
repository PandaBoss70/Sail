package main

import "testing"

func TestSyncIdentityStrictDecision(t *testing.T) {
	old := sailSyncIdentity{ETag: `"old"`, Size: 12}
	changed, e := compareSyncIdentity(old, old)
	if e != nil || changed {
		t.Fatal(changed, e)
	}
	changed, e = compareSyncIdentity(old, sailSyncIdentity{ETag: `"new"`, Size: 12})
	if e != nil || !changed {
		t.Fatal(changed, e)
	}
	for _, v := range []sailSyncIdentity{{ETag: `W/"old"`, Size: 12}, {ETag: "", Size: 12}, {ETag: `"old"`, Size: 13}, {ETag: `"new"`, Size: -1}, {ETag: "\"new\"\n", Size: 12}} {
		if _, e = compareSyncIdentity(old, v); e == nil {
			t.Fatal("unsafe identity accepted", v)
		}
	}
}
