package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Building blocks for adopting an earlier partial file. Nothing here is wired
// to a route or to the UI. They only read the owner's file and write a staged
// copy; the original is never opened for writing.

// ResumeAdoptionRecord is what Sail itself must have recorded when it wrote the
// partial. A file that merely has the right name has no record and is refused.
type ResumeAdoptionRecord struct {
	JobID     string
	URL       string
	Validator string // strong ETag only; weak ETags and Last-Modified are not accepted
	Total     int64  // full resource length recorded with the partial
	Bytes     int64
	PrefixSHA string // hex SHA-256 of the first Bytes bytes
}

func (r ResumeAdoptionRecord) usable() bool {
	return r.JobID != "" && r.URL != "" && strongETag(r.Validator) && r.Total > r.Bytes && r.Bytes > 0 && len(r.PrefixSHA) == 64
}

// stageAdoptedPrefix re-hashes the recorded prefix of src while copying it to a new file in stageDir. The staged file is
// created exclusively and the handle stays open in the result: later steps write through that handle and never reopen
// the path. On a mismatch the staged file is emptied through the handle and marked abandoned. Sail does not delete by
// path, so a file swapped into the name is never touched; an abandoned empty file is a leak, not a risk.
func stageAdoptedPrefix(rec ResumeAdoptionRecord, jobID, url, src, stageDir string) (*stagedAdoption, error) {
	if !rec.usable() || rec.JobID != jobID || rec.URL != url {
		return nil, errors.New("This file is not a recorded Sail partial for this download")
	}
	in, e := os.Open(src)
	if e != nil {
		return nil, e
	}
	defer in.Close()
	st, e := in.Stat()
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Size() < rec.Bytes {
		return nil, errors.New("The earlier partial file is missing bytes")
	}
	out, e := os.CreateTemp(stageDir, "adopt-*.part")
	if e != nil {
		return nil, e
	}
	sa := &stagedAdoption{Path: filepath.Clean(out.Name()), f: out}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, rec.Bytes))
	if e != nil {
		return nil, sa.abandon(e)
	}
	if n != rec.Bytes || hex.EncodeToString(h.Sum(nil)) != rec.PrefixSHA {
		return nil, sa.abandon(errors.New("The earlier partial file no longer matches what Sail recorded"))
	}
	if e = out.Sync(); e != nil {
		return nil, sa.abandon(e)
	}
	return sa, nil
}

// stagedAdoption is a file Sail created in its own staging folder, held by handle.
type stagedAdoption struct {
	Path      string
	f         *os.File
	Abandoned bool
	// Emptied is true only when truncating through the handle succeeded. When false, the abandoned file may still hold bytes.
	Emptied bool
	// AbandonErr records a truncate or close failure during abandon.
	AbandonErr error
}

// abandon tries to empty the file through the handle we created, records whether that worked, closes it and keeps the name.
// It never removes by path. A failed truncate leaves Emptied false, so callers must not assume the file is empty.
func (s *stagedAdoption) abandon(cause error) error {
	if s != nil && s.f != nil {
		if e := s.f.Truncate(0); e != nil {
			s.AbandonErr = e
		} else {
			s.Emptied = true
		}
		if e := s.f.Close(); e != nil && s.AbandonErr == nil {
			s.AbandonErr = e
		}
		s.f = nil
	}
	if s != nil {
		s.Abandoned = true
	}
	return cause
}

// Close releases the handle after a successful resume. The caller decides what the file becomes.
func (s *stagedAdoption) Close() error {
	if s == nil || s.f == nil {
		return nil
	}
	e := s.f.Close()
	s.f = nil
	return e
}

func strongETag(v string) bool {
	return len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' && !strings.ContainsAny(v[1:len(v)-1], "\"\r\n")
}

// adoptedRangeAccepted is the server-side check before the first appended byte:
// 206, the same strong ETag, no content coding, one exact "bytes A-B/T" range
// that starts at the staged length, ends at the recorded last byte, carries the
// recorded total, and a Content-Length equal to the range size.
func adoptedRangeAccepted(rec ResumeAdoptionRecord, status int, validator, contentEncoding, contentRange string, contentLength int64) bool {
	if status != 206 || !rec.usable() || validator != rec.Validator {
		return false
	}
	if ce := strings.ToLower(strings.TrimSpace(contentEncoding)); ce != "" && ce != "identity" {
		return false
	}
	rest, ok := strings.CutPrefix(contentRange, "bytes ")
	if !ok {
		return false
	}
	span, totalText, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	fromText, toText, ok := strings.Cut(span, "-")
	if !ok {
		return false
	}
	from, e1 := strconv.ParseInt(fromText, 10, 64)
	to, e2 := strconv.ParseInt(toText, 10, 64)
	total, e3 := strconv.ParseInt(totalText, 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || strconv.FormatInt(from, 10) != fromText || strconv.FormatInt(to, 10) != toText || strconv.FormatInt(total, 10) != totalText {
		return false
	}
	return from == rec.Bytes && total == rec.Total && to == total-1 && contentLength == to-from+1
}

// adoptedResumeFallbackName is where a refused adoption goes: a fresh staged file in stageDir, held by handle. The owner's
// file is not touched.
func adoptedResumeFallbackName(stageDir string) (*stagedAdoption, error) {
	f, e := os.CreateTemp(stageDir, "fresh-*.part")
	if e != nil {
		return nil, e
	}
	return &stagedAdoption{Path: filepath.Clean(f.Name()), f: f}, nil
}

// appendAdoptedBody writes the 206 body through the staged handle and checks the byte counts. The file must be exactly
// rec.Bytes long before the first byte, the body exactly Total-Bytes long (one extra byte read is an error), and the file
// exactly Total long afterwards. On failure the file is emptied through the handle and abandoned, never removed by path.
func appendAdoptedBody(rec ResumeAdoptionRecord, staged *stagedAdoption, body io.Reader) error {
	if staged == nil || staged.f == nil || staged.Abandoned {
		return errors.New("No staged copy")
	}
	if !rec.usable() {
		return staged.abandon(errors.New("No usable Sail record for this partial"))
	}
	st, e := staged.f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != rec.Bytes {
		return staged.abandon(errors.New("The staged copy is not the recorded length"))
	}
	if _, e = staged.f.Seek(0, io.SeekEnd); e != nil {
		return staged.abandon(e)
	}
	want := rec.Total - rec.Bytes
	n, e := io.Copy(staged.f, io.LimitReader(body, want+1))
	if e != nil {
		return staged.abandon(e)
	}
	if n != want {
		return staged.abandon(errors.New("The server sent a different number of bytes than it announced"))
	}
	if e = staged.f.Sync(); e != nil {
		return staged.abandon(e)
	}
	if st, e = staged.f.Stat(); e != nil || st.Size() != rec.Total {
		return staged.abandon(errors.New("The resumed file is not the announced size"))
	}
	return nil
}
