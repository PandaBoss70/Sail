package main

import (
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Smart download rules. A rule is a condition plus an action. Conditions (all that are filled in must hold):
// file extension, site, size above, size below. Actions (any that are filled in are applied): save into a
// folder, put into a queue, start only inside a time window. The first enabled rule that matches wins.
// A rule never moves or changes a file that already exists; it only sets where a new download goes and when it
// may start, and the choice is recorded on the download so it is never a mystery.
type SmartRule struct {
	ID         string
	Name       string
	Enabled    bool
	Extensions []string `json:",omitempty"`
	Sites      []string `json:",omitempty"`
	LargerMB   int64    `json:",omitempty"` // matches only files bigger than this many MB; 0 means no limit
	SmallerMB  int64    `json:",omitempty"` // matches only files smaller than this many MB; 0 means no limit
	Folder     string   `json:",omitempty"`
	QueueID    string   `json:",omitempty"`
	StartFrom  string   `json:",omitempty"` // HH:MM, local time
	StartTo    string   `json:",omitempty"` // HH:MM, local time
}

const maxSmartRules = 100

// defaultSmartRules are the four rules Sail ships with, so the Download rules page is useful from the first
// start instead of empty. The three that decide where a file goes are on; the one that decides when a large
// download may run is off, because it changes when a download happens, not where it goes.
func defaultSmartRules(home string) []SmartRule {
	return []SmartRule{
		{ID: "builtin-video", Name: "Video", Enabled: true, Extensions: []string{"mp4", "mkv", "avi", "mov"}, Folder: filepath.Join(home, "Videos")},
		{ID: "builtin-programs", Name: "Programs and archives", Enabled: true, Extensions: []string{"exe", "msi", "zip", "rar", "7z"}, Folder: filepath.Join(home, "Programs")},
		{ID: "builtin-images", Name: "Images", Enabled: true, Extensions: []string{"jpg", "png", "webp", "gif"}, Folder: filepath.Join(home, "Pictures")},
		{ID: "builtin-large", Name: "Large files at night", Enabled: false, LargerMB: 500, StartFrom: "01:00", StartTo: "07:00"},
	}
}

// seedDefaults places the built-in rules and the default public tracker list on the first start only. A state
// file that already carries them, or that has had them edited away, is left exactly as it is.
func (a *App) seedDefaults(home string) {
	changed := false
	if !a.state.SmartRulesSeeded {
		if len(a.state.SmartRules) == 0 {
			a.state.SmartRules = defaultSmartRules(home)
		}
		a.state.SmartRulesSeeded = true
		changed = true
	}
	if strings.TrimSpace(a.state.TrackerListURL) == "" {
		a.state.TrackerListURL = defaultTrackerListURL
		changed = true
	}
	if changed {
		_ = a.save()
	}
}

func parseClock(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	for i, r := range s {
		if i != 2 && (r < '0' || r > '9') {
			return 0, false
		}
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	if h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func (a *App) normalizeSmartRules(input []SmartRule) ([]SmartRule, error) {
	if len(input) > maxSmartRules {
		return nil, errors.New("Maximum 100 rules")
	}
	out := make([]SmartRule, 0, len(input))
	seen := map[string]bool{}
	for _, r := range input {
		r.ID = strings.TrimSpace(r.ID)
		r.Name = strings.TrimSpace(r.Name)
		r.Folder = strings.TrimSpace(r.Folder)
		r.QueueID = strings.TrimSpace(r.QueueID)
		r.StartFrom = strings.TrimSpace(r.StartFrom)
		r.StartTo = strings.TrimSpace(r.StartTo)
		if r.ID == "" || len(r.ID) > 80 || strings.ContainsAny(r.ID, "/\\ \t\r\n") || seen[r.ID] {
			return nil, errors.New("Invalid or duplicate rule ID")
		}
		seen[r.ID] = true
		if r.Name == "" || len([]rune(r.Name)) > 80 || strings.ContainsAny(r.Name, "\r\n") {
			return nil, errors.New("Enter a rule name, up to 80 characters")
		}
		for _, c := range r.Name {
			if unicode.IsControl(c) {
				return nil, errors.New("Enter a rule name, up to 80 characters")
			}
		}
		if len(r.Extensions) > 100 || len(r.Sites) > 100 {
			return nil, errors.New("Maximum 100 file types and sites per rule")
		}
		exts := []string{}
		extSeen := map[string]bool{}
		for _, ext := range r.Extensions {
			ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
			if ext == "" {
				continue
			}
			if len(ext) > 20 {
				return nil, errors.New("Invalid file type in a rule")
			}
			for _, c := range ext {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
					return nil, errors.New("Use file types without wildcards or paths")
				}
			}
			if !extSeen[ext] {
				extSeen[ext] = true
				exts = append(exts, ext)
			}
		}
		r.Extensions = exts
		sites := []ConnectionRule{}
		for _, s := range r.Sites {
			if strings.TrimSpace(s) != "" {
				sites = append(sites, ConnectionRule{Host: s, Connections: 1})
			}
		}
		norm, e := normalizeConnectionRules(sites)
		if e != nil {
			return nil, e
		}
		r.Sites = []string{}
		for _, n := range norm {
			r.Sites = append(r.Sites, n.Host)
		}
		if r.LargerMB < 0 || r.SmallerMB < 0 || r.LargerMB > 10000000 || r.SmallerMB > 10000000 {
			return nil, errors.New("Enter sizes in megabytes, 0 or more")
		}
		if r.LargerMB > 0 && r.SmallerMB > 0 && r.LargerMB >= r.SmallerMB {
			return nil, errors.New("The larger-than size must be below the smaller-than size")
		}
		if len(r.Extensions) == 0 && len(r.Sites) == 0 && r.LargerMB == 0 && r.SmallerMB == 0 {
			return nil, errors.New("Add at least one condition: file type, site or size")
		}
		if r.Folder != "" && !filepath.IsAbs(r.Folder) {
			return nil, errors.New("Choose an absolute folder for the rule")
		}
		if r.QueueID != "" && a.queueByID(r.QueueID) == nil {
			return nil, errors.New("Queue not found")
		}
		if (r.StartFrom == "") != (r.StartTo == "") {
			return nil, errors.New("Set both start times or neither")
		}
		if r.StartFrom != "" {
			f, ok1 := parseClock(r.StartFrom)
			t, ok2 := parseClock(r.StartTo)
			if !ok1 || !ok2 || f == t {
				return nil, errors.New("Use two different times like 22:00 and 06:00")
			}
		}
		if r.Folder == "" && r.QueueID == "" && r.StartFrom == "" {
			return nil, errors.New("Add at least one action: folder, queue or start time")
		}
		out = append(out, r)
	}
	return out, nil
}

func (a *App) saveSmartRules(input []SmartRule) error {
	normalized, e := a.normalizeSmartRules(input)
	if e != nil {
		return e
	}
	rollback := a.stateRollback()
	a.state.SmartRules = normalized
	if e = a.save(); e != nil {
		rollback()
		return e
	}
	return nil
}

// ruleMatches reports whether a rule's conditions all hold. A size condition needs a known size (size >= 0).
func ruleMatches(r *SmartRule, ext, host string, size int64) bool {
	if !r.Enabled {
		return false
	}
	if len(r.Extensions) > 0 {
		ok := false
		for _, v := range r.Extensions {
			if v == ext {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(r.Sites) > 0 {
		ok := false
		for _, s := range r.Sites {
			if host == s || strings.HasPrefix(s, "*.") && strings.HasSuffix(host, s[1:]) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if r.LargerMB > 0 {
		if size < 0 || size <= r.LargerMB<<20 {
			return false
		}
	}
	if r.SmallerMB > 0 {
		if size < 0 || size >= r.SmallerMB<<20 {
			return false
		}
	}
	return true
}

// matchSmartRule returns the first enabled rule that matches. The caller holds a.mu.
func (a *App) matchSmartRule(rawURL, name string, size int64) *SmartRule {
	if len(a.state.SmartRules) == 0 {
		return nil
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	host := ""
	if u, e := url.Parse(rawURL); e == nil {
		host = strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	}
	for i := range a.state.SmartRules {
		if ruleMatches(&a.state.SmartRules[i], ext, host, size) {
			return &a.state.SmartRules[i]
		}
	}
	return nil
}

// applySmartRules sets the job's folder, queue and start window from the first matching rule and records which
// rule it was. keepFolder and keepQueue leave a value the caller chose explicitly alone. It returns the rule, if
// any. The caller holds a.mu. Only a download that has not been reviewed yet is changed.
func (a *App) applySmartRules(j *Job, size int64, keepFolder, keepQueue bool) *SmartRule {
	if j.Status != "pending" || j.Dynamic != nil {
		return nil
	}
	name := j.Name
	if j.IsVideo {
		if j.VideoOutputExt == "" {
			return nil
		}
		name = j.VideoName + "." + j.VideoOutputExt
	}
	r := a.matchSmartRule(j.URL, name, size)
	if r == nil {
		return nil
	}
	j.RuleID, j.RuleName, j.RuleFrom, j.RuleTo = r.ID, r.Name, r.StartFrom, r.StartTo
	if r.Folder != "" && !keepFolder {
		j.Folder = r.Folder
	}
	if r.QueueID != "" && !keepQueue && a.queueByID(r.QueueID) != nil {
		j.QueueID = r.QueueID
	}
	return r
}

// ruleStartWait says whether a download with a start window has to wait now, and until when.
func ruleStartWait(from, to string, now time.Time) (time.Time, bool) {
	f, ok1 := parseClock(from)
	t, ok2 := parseClock(to)
	if !ok1 || !ok2 || f == t {
		return time.Time{}, false
	}
	cur := now.Hour()*60 + now.Minute()
	inside := false
	if f < t {
		inside = cur >= f && cur < t
	} else {
		inside = cur >= f || cur < t
	}
	if inside {
		return time.Time{}, false
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), f/60, f%60, 0, 0, now.Location())
	if !start.After(now) {
		start = start.AddDate(0, 0, 1)
	}
	return start, true
}

// ruleForReview looks for a rule again once the review window knows the real size and file name. It only acts on
// a pending download that no rule has claimed yet, and returns what the window should show, or nil.
func (a *App) ruleForReview(id, name string, size int64) map[string]interface{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, j := range a.state.Jobs {
		if j.ID != id {
			continue
		}
		if j.RuleID != "" || j.Status != "pending" {
			return nil
		}
		old := j.Name
		if name != "" {
			j.Name = name
		}
		r := a.applySmartRules(j, size, false, false)
		j.Name = old
		if r == nil {
			return nil
		}
		a.save()
		return map[string]interface{}{"Name": r.Name, "Folder": r.Folder, "QueueID": r.QueueID, "StartFrom": r.StartFrom, "StartTo": r.StartTo}
	}
	return nil
}
