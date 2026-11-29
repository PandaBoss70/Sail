package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Removing a download together with its files. Sail only deletes what it can show it created for this job:
//   - the finished file, when this job completed it, it is a plain file in the job's own folder, and its size still matches;
//   - working files named after this job's ID (partial data, segment pieces, staging files), in the job's own folders;
//   - for a video, the job's own working folder.
// Anything else stays, including files Sail kept on purpose for review (Leftovers), links, folders and files that changed.

type deleteResult struct {
	Entries int `json:"Entries"`
	Deleted int `json:"Deleted"`
	Kept    int `json:"Kept"`
}

type filePlan struct {
	files []string // plain files to remove
	trees []string // job-owned working folders to remove
	kept  int      // things Sail did not delete, with the reason counted only
}

func plainFile(p string) (os.FileInfo, bool) {
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	return st, true
}

// Caller holds mu. folders must be absolute and not a volume root.
func usableFolder(p string) (string, bool) {
	if p == "" {
		return "", false
	}
	abs, e := filepath.Abs(p)
	if e != nil || filepath.Dir(abs) == abs {
		return "", false
	}
	return abs, true
}

// Caller holds mu. others are the jobs that stay in the list.
func (a *App) planJobFiles(j *Job, others []*Job) filePlan {
	var p filePlan
	if j.Dynamic != nil || j.PortablePublicOnly || j.PortableRetained {
		p.kept++
		return p
	}
	folder, ok := usableFolder(a.jobFolder(j))
	if !ok {
		p.kept++
		return p
	}
	left := map[string]bool{}
	for _, l := range j.Leftovers {
		left[filepath.Clean(l)] = true
	}
	// The finished file.
	if j.Status == "complete" && !j.Running && j.Name != "" && filepath.Base(j.Name) == j.Name && j.Name != "." && j.Name != ".." {
		final := filepath.Join(folder, j.Name)
		shared := false
		for _, o := range others {
			if o.Status == "complete" && o.Name == j.Name {
				if of, ok := usableFolder(a.jobFolder(o)); ok && of == folder {
					shared = true
				}
			}
		}
		if st, ok := plainFile(final); ok && !left[final] {
			if shared || (!j.IsVideo && j.Total > 0 && st.Size() != j.Total) {
				p.kept++
			} else {
				p.files = append(p.files, final)
			}
		}
	}
	// Working files named after this job.
	dirs := map[string]bool{folder: true}
	if _, part := a.paths(j); part != "" {
		if d, ok := usableFolder(filepath.Dir(part)); ok {
			dirs[d] = true
		}
	}
	if d, ok := usableFolder(j.TempFolder); ok {
		dirs[d] = true
	}
	if d, ok := usableFolder(a.state.TemporaryFolder); ok {
		dirs[d] = true
	}
	prefix := ".sail-" + j.ID
	if len(j.ID) >= 6 {
		for d := range dirs {
			entries, e := os.ReadDir(d)
			if e != nil {
				continue
			}
			for _, en := range entries {
				if !strings.HasPrefix(en.Name(), prefix) {
					continue
				}
				full := filepath.Join(d, en.Name())
				if left[full] {
					p.kept++
					continue
				}
				if _, ok := plainFile(full); ok {
					p.files = append(p.files, full)
				} else {
					p.kept++ // a folder or link with this job's name is left for the user to review
				}
			}
		}
	}
	// A video keeps its pieces in one folder made for this job.
	if j.IsVideo && len(j.ID) >= 6 {
		w := a.videoWorkFolder(j)
		if st, e := os.Lstat(w); e == nil {
			parent := filepath.Dir(w)
			okName := filepath.Base(w) == j.ID || filepath.Base(w) == "Video-"+j.ID
			if st.IsDir() && st.Mode()&os.ModeSymlink == 0 && okName && filepath.Dir(parent) != parent && !left[filepath.Clean(w)] {
				p.trees = append(p.trees, w)
			} else {
				p.kept++
			}
		}
	}
	return p
}

// Caller holds mu. Removes the entries first (kept or rolled back as one save), then deletes only what the plan names.
func (a *App) removeEntriesAndFiles(ids []string) (deleteResult, error) {
	var res deleteResult
	chosen := map[string]bool{}
	for _, id := range ids {
		if id != "" {
			chosen[id] = true
		}
	}
	if len(chosen) == 0 {
		return res, errors.New("Download not found")
	}
	// Plan before anything changes. bulkJobs below refuses running, waiting and protected entries before it changes anything.
	var stay []*Job
	for _, j := range a.state.Jobs {
		if !chosen[j.ID] {
			stay = append(stay, j)
		}
	}
	var plans []filePlan
	for _, j := range a.state.Jobs {
		if chosen[j.ID] {
			plans = append(plans, a.planJobFiles(j, stay))
		}
	}
	if e := a.bulkJobs(ids, "remove"); e != nil {
		return res, e
	}
	res.Entries = len(plans)
	for _, p := range plans {
		res.Kept += p.kept
		for _, f := range p.files {
			if st, ok := plainFile(f); ok && st != nil {
				if os.Remove(f) == nil {
					res.Deleted++
				} else {
					res.Kept++
				}
			}
		}
		for _, t := range p.trees {
			if os.RemoveAll(t) == nil {
				res.Deleted++
			} else {
				res.Kept++
			}
		}
	}
	return res, nil
}
