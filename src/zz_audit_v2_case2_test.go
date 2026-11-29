package main

import (
	"encoding/json"
	"testing"
)

// The lower-case gate compares with strings.ToLower, but encoding/json folds U+017F (long s) to 's'
// when matching field names (size, sha256).
func TestAuditCaseGateUnicodeFold(t *testing.T) {
	raw := []byte("{\"files\":[{\"path\":\"Sail.exe\",\"size\":1,\"\u017fize\":2}]}")
	var m updateManifest
	json.Unmarshal(raw, &m)
	if strictJSONOnce(raw) == nil && len(m.Files) == 1 && m.Files[0].Size == 2 {
		t.Error("DEFECT: key with U+017F passes the lower-case gate yet overrides size in the decoder")
	}
	for _, s := range []string{`{"name":"a","Name":"b"}`, `{"name":"a","NAME":"b"}`, `{"files":[{"Path":"x"}]}`} {
		if strictJSONOnce([]byte(s)) == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
