package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
)

type sailSyncCandidateRetained struct {
	ID, Status string
	Size       int64
}

// Bounded, read-only inventory. Every retained entry requires fresh review after
// restart. A marker is private provenance, not ownership/ready/install authority.
func (a *App) retainedSyncCandidates(ctx context.Context) ([]sailSyncCandidateRetained, error) {
	root, e := os.OpenRoot(a.dir)
	if e != nil {
		return nil, errors.New("Synchronization retained stages could not be read")
	}
	defer root.Close()
	directory, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer directory.Close()
	out := make([]sailSyncCandidateRetained, 0)
	visited := 0
	for {
		entries, readErr := directory.ReadDir(128)
		for _, entry := range entries {
			visited++
			if visited > 4096 {
				return nil, errors.New("Synchronization staging folder reached its candidate or entry scan limit")
			}
			name := entry.Name()
			if !strings.HasPrefix(name, "sync-candidate-stage-") {
				continue
			}
			if e = ctx.Err(); e != nil {
				return nil, e
			}
			if len(out) >= 100 {
				return nil, errors.New("Synchronization staging folder reached its candidate or entry scan limit")
			}
			item := sailSyncCandidateRetained{ID: name, Status: "retained-unknown", Size: -1}
			// Require canonical random ID, plain directory and bounded phase records.
			suffix := strings.TrimPrefix(name, "sync-candidate-stage-")
			if len(suffix) != 32 || strings.Trim(suffix, "0123456789abcdef") != "" || !entry.IsDir() {
				out = append(out, item)
				continue
			}
			stage, err := root.OpenRoot(name)
			if err != nil {
				out = append(out, item)
				continue
			}
			phases := []string{"failed-retained", "verified-bytes-needs-review", "incomplete"}
			for _, phase := range phases {
				f, err := stage.Open(phase + ".json")
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					break
				}
				st, err := f.Stat()
				if err != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
					f.Close()
					break
				}
				raw, err := io.ReadAll(io.LimitReader(f, 32769))
				f.Close()
				if err != nil || len(raw) > 32768 {
					break
				}
				var record syncCandidateStageJournal
				d := json.NewDecoder(bytes.NewReader(raw))
				d.DisallowUnknownFields()
				var extra interface{}
				if d.Decode(&record) != nil || d.Decode(&extra) != io.EOF || record.Version != 1 || record.ID != name || record.Status != phase || record.MemberID == "" || record.MemberToken == "" || !validSyncBaseline(record.Baseline.Local) || !syncDurableSourceEligible(record.Baseline.Source) || record.Created.IsZero() {
					break
				}
				item.Status = "retained-incomplete"
				if phase == "failed-retained" {
					item.Status = "retained-failed"
				}
				if phase == "verified-bytes-needs-review" {
					digest, hexErr := hex.DecodeString(record.SHA256)
					policy, policyErr := planSailSyncTransfer(record.Baseline.Source, record.Baseline.Policy.UserAgent, record.Baseline.Policy.Referrer, record.Baseline.Policy.Proxy)
					metadata := http.Header{}
					if record.Baseline.Representation.MediaType != "" {
						metadata.Set("Content-Type", record.Baseline.Representation.MediaType)
					}
					if record.Baseline.Representation.Disposition != "" || record.Baseline.Representation.Filename != "" {
						metadata.Set("Content-Disposition", mime.FormatMediaType(record.Baseline.Representation.Disposition, map[string]string{"filename": record.Baseline.Representation.Filename}))
					}
					representation, repErr := syncRepresentation(metadata)
					dataInfo, dataErr := stage.Lstat("candidate.data")
					if !validSyncIdentity(record.Expected) || record.Size != record.Expected.Size || hexErr != nil || len(digest) != 32 || hex.EncodeToString(digest) != record.SHA256 || policyErr != nil || policy.Policy != record.Baseline.Policy || policy.Policy.Proxy.Mode == "environment" || repErr != nil || representation != record.Baseline.Representation || dataErr != nil || !dataInfo.Mode().IsRegular() || dataInfo.Size() != record.Size {
						item.Status = "retained-unknown"
						break
					}
					item.Status = "retained-bytes-needs-fresh-review"
					item.Size = record.Size
				}
				break
			}
			stage.Close()
			out = append(out, item)
		}
		if readErr == io.EOF {
			return out, nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}
