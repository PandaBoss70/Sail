package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Download-plan interchange, not backup or resume migration. No file bytes,
// paths, cookies, headers, proxy, validators, ownership or armed schedules.
// Export is explicit because source URLs/descriptions may contain private data.
type portableSailDownloadPlan struct{ URL, Name, Description string }
type portableSailPlans struct {
	Format  string
	Version int
	Plans   []portableSailDownloadPlan
}

func normalizePortablePlans(v portableSailPlans) (portableSailPlans, error) {
	bad := errors.New("Invalid Sail download plans file")
	if v.Format != "Sail download plans" || v.Version != 1 || len(v.Plans) == 0 || len(v.Plans) > 1000 {
		return v, bad
	}
	seen := map[string]bool{}
	for i, plan := range v.Plans {
		if strings.IndexFunc(plan.URL, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) >= 0 || ValidateSailListURL(plan.URL) != nil || len(plan.URL) > SailURLMaximumBytes || seen[plan.URL] || plan.Name == "" || len(plan.Name) > 240 || !utf8.ValidString(plan.Name) || safeName(plan.Name) != plan.Name || len(plan.Description) > 4096 || !utf8.ValidString(plan.Description) {
			return v, bad
		}
		for _, r := range plan.Description {
			if unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && r != '\n' && r != '\t') {
				return v, bad
			}
		}
		if strings.IndexFunc(plan.Name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
			return v, bad
		}
		seen[plan.URL] = true
		v.Plans[i] = plan
	}
	return v, nil
}
func decodePortablePlans(raw []byte) (portableSailPlans, error) {
	var out portableSailPlans
	bad := errors.New("Invalid Sail download plans file")
	if len(raw) > 4<<20 {
		return out, errors.New("Sail download plans exceed 4 MiB; select fewer entries or shorten descriptions")
	}
	if !utf8.Valid(raw) || !portableJSONScalars(raw) || !strictPortableJSON(raw) {
		return out, bad
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil {
		return out, bad
	}
	var extra interface{}
	if decoder.Decode(&extra) != io.EOF {
		return out, bad
	}
	return normalizePortablePlans(out)
}
func encodePortablePlans(plans []portableSailDownloadPlan) ([]byte, error) {
	value, e := normalizePortablePlans(portableSailPlans{Format: "Sail download plans", Version: 1, Plans: plans})
	if e != nil {
		return nil, e
	}
	raw, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return nil, e
	}
	if len(raw) > 4<<20 {
		return nil, errors.New("Sail download plans exceed 4 MiB; select fewer entries or shorten descriptions")
	}
	return raw, nil
}

// Caller holds App.mu. Only explicitly selected direct entries are read; no
// implicit all-jobs export and no creation of authority/receipt from old state.
func (a *App) portableDownloadPlans(ids []string) ([]byte, error) {
	plans, e := a.selectedPortableDownloadPlans(ids)
	if e != nil {
		return nil, e
	}
	return encodePortablePlans(plans)
}
func (a *App) selectedPortableDownloadPlans(ids []string) ([]portableSailDownloadPlan, error) {
	bad := errors.New("Choose eligible direct downloads for plan export")
	if len(ids) == 0 || len(ids) > 1000 {
		return nil, bad
	}
	seen := map[string]bool{}
	plans := make([]portableSailDownloadPlan, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, bad
		}
		seen[id] = true
		var found *Job
		for _, job := range a.state.Jobs {
			if job.ID == id {
				found = job
				break
			}
		}
		if found == nil || found.IsVideo || found.Dynamic != nil || found.Status == "canceled" {
			return nil, bad
		}
		plans = append(plans, portableSailDownloadPlan{URL: found.URL, Name: found.Name, Description: found.Description})
	}
	return plans, nil
}

// encoding/json replaces lone UTF-16 surrogates. Interchange promises exact
// text, so reject malformed scalar escapes before decoding can change it.
func portableJSONScalars(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		n, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if n >= 0xdc00 && n <= 0xdfff {
			return false
		}
		if n >= 0xd800 && n <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if e != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}
