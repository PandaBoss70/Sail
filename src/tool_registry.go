package main

import (
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type ManagedToolSelection map[string]string

// Registry holds only immutable, validated package-directory identifiers. A read
// lease spans a whole inspection/download, so switching cannot split a job.
type ToolRegistry struct {
	mu        sync.RWMutex
	installMu sync.Mutex
	root      string
	selected  ManagedToolSelection
}

func validManagedPackageID(id string) bool {
	return regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(id)
}
func openToolRegistry(root string) (*ToolRegistry, error) {
	r := &ToolRegistry{root: root, selected: ManagedToolSelection{}}
	b, e := os.ReadFile(filepath.Join(root, "active.json"))
	if os.IsNotExist(e) {
		return r, nil
	}
	if e != nil {
		return nil, e
	}
	if len(b) > 8192 || json.Unmarshal(b, &r.selected) != nil || r.selected == nil {
		return nil, errors.New("Invalid managed tools registry")
	}
	for group, id := range r.selected {
		if toolProviders[group] == "" || !validManagedPackageID(id) {
			return nil, errors.New("Invalid managed tools registry")
		}
	}
	for group, id := range r.selected {
		dir := filepath.Join(root, "packages", group, id)
		if e := r.validatePackagePath(group, id); e != nil {
			return nil, e
		}
		if e := verifyToolPackageReceipt(group, id, dir); e != nil {
			return nil, e
		}
		if e := validateManagedToolDirectory(group, dir); e != nil {
			return nil, e
		}
	}
	return r, nil
}
func (r *ToolRegistry) validatePackagePath(group, id string) error {
	for _, p := range []string{r.root, filepath.Join(r.root, "packages"), filepath.Join(r.root, "packages", group), filepath.Join(r.root, "packages", group, id)} {
		if e := rejectToolReparse(p); e != nil {
			return e
		}
		st, e := os.Lstat(p)
		if e != nil {
			return e
		}
		if !st.IsDir() {
			return errors.New("Invalid managed tool directory")
		}
	}
	return nil
}
func (r *ToolRegistry) acquire() (ManagedToolSelection, func()) {
	r.mu.RLock()
	snapshot := ManagedToolSelection{}
	for k, v := range r.selected {
		snapshot[k] = v
	}
	var once sync.Once
	return snapshot, func() { once.Do(r.mu.RUnlock) }
}

// A managed runtime caller must use this checked lease, not acquire directly.
// This detects changed files before launch; it does not defend against another
// process with this user's write access racing the subsequent process start.
func (r *ToolRegistry) acquireVerified() (ManagedToolSelection, func(), error) {
	snapshot, release := r.acquire()
	for group, id := range snapshot {
		if e := r.validatePackagePath(group, id); e != nil {
			release()
			return nil, func() {}, e
		}
		dir := filepath.Join(r.root, "packages", group, id)
		if e := verifyToolPackageReceipt(group, id, dir); e != nil {
			release()
			return nil, func() {}, e
		}
		if e := validateManagedToolDirectory(group, dir); e != nil {
			release()
			return nil, func() {}, e
		}
	}
	return snapshot, release, nil
}
func (r *ToolRegistry) switchSelection(next ManagedToolSelection) error {
	return r.switchSelectionIfCurrent(next, "")
}
func (r *ToolRegistry) switchSelectionIfCurrent(next ManagedToolSelection, expected string) error {
	if !r.mu.TryLock() {
		return errors.New("External tools are in use. Try again after video work finishes")
	}
	defer r.mu.Unlock()
	if expected != "" && settingsToken(r.selected) != expected {
		return errors.New("Settings changed in another window. Cancel to reload saved values before applying.")
	}
	selected := ManagedToolSelection{}
	for group, id := range next {
		if toolProviders[group] == "" || !validManagedPackageID(id) {
			return errors.New("Invalid managed tool selection")
		}
		dir := filepath.Join(r.root, "packages", group, id)
		if e := r.validatePackagePath(group, id); e != nil {
			return e
		}
		if e := verifyToolPackageReceipt(group, id, dir); e != nil {
			return e
		}
		if e := validateManagedToolDirectory(group, dir); e != nil {
			return e
		}
		selected[group] = id
	}
	b, e := json.Marshal(selected)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(r.root, 0700); e != nil {
		return e
	}
	temp, e := os.CreateTemp(r.root, ".active-")
	if e != nil {
		return e
	}
	path := temp.Name()
	defer os.Remove(path)
	if _, e = temp.Write(b); e == nil {
		e = temp.Sync()
	}
	ce := temp.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = replaceLicenseFile(path, filepath.Join(r.root, "active.json")); e != nil {
		return e
	}
	r.selected = selected
	return nil
}
func validateManagedToolDirectory(group, dir string) error {
	names := []string{"yt-dlp.exe"}
	if group == "deno" {
		names = []string{"deno.exe"}
	}
	if group == "ffmpeg" {
		names = []string{"ffmpeg.exe", "ffprobe.exe"}
	}
	if group == "m3u8dl" {
		names = []string{"n_m3u8dl-re.exe"}
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		name := entry.Name()
		lower := strings.ToLower(name)
		allowed := false
		if group == "ffmpeg" {
			allowed = lower == "receipt.dpapi" || lower == "ffmpeg.exe" || lower == "ffprobe.exe" || lower == "license" || lower == "readme.txt" || regexp.MustCompile(`^(avcodec|avdevice|avfilter|avformat|avutil|swresample|swscale|postproc)-[0-9]+\.dll$`).MatchString(lower)
		} else if group == "deno" {
			allowed = lower == "receipt.dpapi" || lower == "deno.exe" || lower == "license"
		} else if group == "m3u8dl" {
			allowed = lower == "receipt.dpapi" || lower == "n_m3u8dl-re.exe" || lower == "license"
		} else if group == "yt-dlp" {
			allowed = lower == "receipt.dpapi" || lower == "yt-dlp.exe" || lower == "license" || lower == "third-party-licenses.txt"
		}
		if !allowed || name != lower || entry.IsDir() {
			return errors.New("Unexpected managed tool file")
		}
		p := filepath.Join(dir, name)
		if e := rejectToolReparse(p); e != nil {
			return e
		}
		st, e := os.Lstat(p)
		if e != nil || !st.Mode().IsRegular() {
			return errors.New("Invalid managed tool file")
		}
	}
	for _, name := range names {
		p := filepath.Join(dir, name)
		if e := rejectToolReparse(p); e != nil {
			return e
		}
		st, e := os.Lstat(p)
		if e != nil {
			return e
		}
		if !st.Mode().IsRegular() {
			return errors.New("Invalid managed tool file")
		}
		if e = validateToolPE(p); e != nil {
			return e
		}
	}
	if group == "ffmpeg" {
		if st, e := os.Stat(filepath.Join(dir, "license")); e != nil || st.Size() == 0 {
			return errors.New("External tool license is missing")
		}
		entries, e := os.ReadDir(dir)
		if e != nil {
			return e
		}
		families := map[string]bool{"avcodec": false, "avdevice": false, "avfilter": false, "avformat": false, "avutil": false, "swresample": false, "swscale": false}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".dll") {
				continue
			}
			p, e := pe.Open(filepath.Join(dir, entry.Name()))
			if e != nil {
				return errors.New("Invalid external tool library")
			}
			_, is64 := p.OptionalHeader.(*pe.OptionalHeader64)
			valid := p.Machine == pe.IMAGE_FILE_MACHINE_AMD64 && is64 && p.Characteristics&pe.IMAGE_FILE_DLL != 0 && len(p.Sections) > 0
			p.Close()
			if !valid {
				return errors.New("Invalid external tool library")
			}
			family := strings.SplitN(entry.Name(), "-", 2)[0]
			if _, ok := families[family]; ok {
				families[family] = true
			}
		}
		for _, present := range families {
			if !present {
				return errors.New("External tool library set is incomplete")
			}
		}
	}
	return nil
}

// openToolRegistryRepairable opens the registry even when a selected package is missing or damaged, so the tools check
// can say which tool is damaged and the repair can install a fresh copy. Launching a tool still uses acquireVerified,
// which checks every package before use. Metadata that cannot be read at all is moved aside (never deleted) and the
// registry starts empty, which is the same outcome as "Restore bundled tools".
func openToolRegistryRepairable(root string) (*ToolRegistry, error) {
	if r, e := openToolRegistry(root); e == nil {
		return r, nil
	} else {
		sailLogC("TOOLS", "tools registry did not open strictly: %v", e)
	}
	path := filepath.Join(root, "active.json")
	r := &ToolRegistry{root: root, selected: ManagedToolSelection{}}
	b, e := os.ReadFile(path)
	valid := e == nil && len(b) <= 8192 && json.Unmarshal(b, &r.selected) == nil && r.selected != nil
	if valid {
		for group, id := range r.selected {
			if toolProviders[group] == "" || !validManagedPackageID(id) {
				valid = false
			}
		}
	}
	if valid {
		return r, nil
	}
	if e := rejectToolReparse(root); e != nil {
		return nil, e
	}
	backup := filepath.Join(root, fmt.Sprintf("quarantined-active-%d.json", time.Now().UnixNano()))
	if e := os.Rename(path, backup); e != nil {
		return nil, e
	}
	sailLogC("TOOLS", "unreadable tools metadata moved aside to %s", filepath.Base(backup))
	return &ToolRegistry{root: root, selected: ManagedToolSelection{}}, nil
}
