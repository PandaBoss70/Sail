package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A web view profile folder left behind by a creation that crashed makes every later window fail the same way, so a
// profile that is known to be bad is retired before the next window is created.
//
// Retiring means: give the old web view processes time to let go of the folder, move the folder aside (a rename works
// even while the folder is still full of files), delete the moved copy in the background, and, when the folder cannot
// be moved at all, open the window on a new folder name instead of repeating the same one. Repeating the same folder
// name is what kept the window from opening run after run, and it is why the recovery used to look like it did
// nothing.

const (
	webViewProfileWait  = 10 * time.Second
	webViewProfilePoll  = 250 * time.Millisecond
	webViewProfileTries = 20
)

// webViewProfilePaths returns the profile folder and the creation marker of one kind of window.
func webViewProfilePaths(dir, kind string) (dataPath, startMarker string) {
	if kind != "main" {
		return filepath.Join(dir, "desktop-webview-aux-"+kind), filepath.Join(dir, "webview-starting-aux-"+kind)
	}
	return filepath.Join(dir, "desktop-webview"), filepath.Join(dir, "webview-starting")
}

// retireWebViewProfile moves a bad profile folder out of the way so a fresh one can be created at the same path. It
// retries while the old web view processes are still closing, and deletes the moved copy in the background. It reports
// whether the original path is free again.
func retireWebViewProfile(dataPath, component, what string, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if _, e := os.Stat(dataPath); os.IsNotExist(e) {
			return true
		}
		aside := dataPath + ".failed-" + time.Now().Format("20060102-150405")
		if e := os.Rename(dataPath, aside); e == nil {
			markProfileRetired(dataPath)
			go os.RemoveAll(aside)
			sailLogC(component, "%s: the old web view profile folder was moved to %s, so the window starts on a clean one", what, filepath.Base(aside))
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(webViewProfilePoll)
	}
}

// freshWebViewProfilePath returns a profile folder name that does not exist yet. It is used when the old folder cannot
// be moved: a new name starts clean even while an old web view process still holds the old folder open.
// retiredProfiles remembers every profile folder this run has given up on. Without it a name could be handed back
// a second later, because the old folder is moved aside and deleted in the background, and the next start would fall
// straight back into the same dead folder.
var retiredProfiles struct {
	sync.Mutex
	paths map[string]bool
}

func markProfileRetired(path string) {
	retiredProfiles.Lock()
	if retiredProfiles.paths == nil {
		retiredProfiles.paths = map[string]bool{}
	}
	retiredProfiles.paths[path] = true
	retiredProfiles.Unlock()
}

func profileWasRetired(path string) bool {
	retiredProfiles.Lock()
	defer retiredProfiles.Unlock()
	return retiredProfiles.paths[path]
}

func freshWebViewProfilePath(dataPath string) string {
	for i := 2; i <= webViewProfileTries; i++ {
		candidate := dataPath + "-" + strconv.Itoa(i)
		if profileWasRetired(candidate) {
			continue
		}
		if _, e := os.Stat(candidate); os.IsNotExist(e) {
			return candidate
		}
	}
	return dataPath + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
}

// deleteWebViewProfileLater keeps trying to delete a folder that could not be moved at the moment it was replaced, so
// it does not stay in the data folder for good. It gives up quietly after a while.
func deleteWebViewProfileLater(dataPath string) {
	go func() {
		for i := 0; i < 20; i++ {
			if e := os.RemoveAll(dataPath); e == nil {
				sailLogC("WINDOW", "the old web view profile folder %s was removed after the window opened", filepath.Base(dataPath))
				return
			}
			time.Sleep(time.Second)
		}
	}()
}

// sweepWebViewProfileLeftovers deletes profile folders that were retired in an earlier run and could not be deleted
// then, so they cannot pile up in the data folder.
func sweepWebViewProfileLeftovers(dir string) {
	ents, e := os.ReadDir(dir)
	if e != nil {
		return
	}
	for _, en := range ents {
		name := en.Name()
		if !en.IsDir() || !strings.HasPrefix(name, "desktop-webview") || !strings.Contains(name, ".failed-") {
			continue
		}
		if os.RemoveAll(filepath.Join(dir, name)) == nil {
			sailLogC("WINDOW", "an old web view profile folder was removed: %s", name)
		}
	}
}
