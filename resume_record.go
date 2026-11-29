package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
)

// Persisting and reading back the record that ResumeAdoptionRecord describes. Unwired: no route or download path calls
// these yet. The record is written once, through a handle created exclusively, and is never edited by path afterwards.

const resumeRecordVersion = 1
const resumeRecordMaxBytes = 4096

type resumeRecordFile struct {
	Version int `json:"version"`
	ResumeAdoptionRecord
}

var errResumeRecord = errors.New("resume record is missing or not trustworthy")

// writeResumeRecord creates path exclusively (it fails if anything already exists there) and writes the record through that handle.
// A failed write truncates through the handle; it never removes by path.
// The reader opens a path the caller supplies and follows a symlink there, so a record found that way carries no authority: the caller must hold the path itself.
func writeResumeRecord(path string, rec ResumeAdoptionRecord) error {
	if !rec.usable() {
		return errResumeRecord
	}
	b, e := json.Marshal(resumeRecordFile{Version: resumeRecordVersion, ResumeAdoptionRecord: rec})
	if e != nil {
		return e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if e != nil {
		f.Truncate(0)
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	return e
}

// readResumeRecord reads at most resumeRecordMaxBytes, refuses unknown fields, a wrong version, trailing data and anything
// that is not usable. It follows no special meaning in the file name; the caller still has to check the partial itself.
func readResumeRecord(path string) (ResumeAdoptionRecord, error) {
	f, e := os.Open(path)
	if e != nil {
		return ResumeAdoptionRecord{}, errResumeRecord
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() {
		return ResumeAdoptionRecord{}, errResumeRecord
	}
	b, e := io.ReadAll(io.LimitReader(f, resumeRecordMaxBytes+1))
	if e != nil || len(b) > resumeRecordMaxBytes {
		return ResumeAdoptionRecord{}, errResumeRecord
	}
	if !resumeRecordExactKeys(b) {
		return ResumeAdoptionRecord{}, errResumeRecord
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var rf resumeRecordFile
	if e := d.Decode(&rf); e != nil || d.More() || rf.Version != resumeRecordVersion || !rf.ResumeAdoptionRecord.usable() {
		return ResumeAdoptionRecord{}, errResumeRecord
	}
	var extra json.RawMessage
	if d.Decode(&extra) != io.EOF {
		return ResumeAdoptionRecord{}, errResumeRecord
	}
	return rf.ResumeAdoptionRecord, nil
}

// resumeRecordExactKeys requires a flat object whose keys are unique and match the written record's field names exactly
// (case included). Go's decoder would otherwise keep the last duplicate and accept case-folded aliases.
func resumeRecordExactKeys(b []byte) bool {
	out, e := json.Marshal(resumeRecordFile{Version: resumeRecordVersion})
	if e != nil {
		return false
	}
	var ref map[string]json.RawMessage
	if json.Unmarshal(out, &ref) != nil {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		t, e := d.Token()
		k, ok := t.(string)
		if e != nil || !ok || seen[k] {
			return false
		}
		if _, known := ref[k]; !known {
			return false
		}
		seen[k] = true
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return false
		}
	}
	t, e := d.Token()
	return e == nil && t == json.Delim('}') && len(seen) == len(ref)
}
