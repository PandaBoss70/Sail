package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// moveExistingAside is the non-destructive form of "replace the file": the existing file keeps all its data and is only renamed
// to a free "(earlier)" name, then the download uses the original name. Nothing is deleted or overwritten.
//
// The move is bound to the pending download's own saved destination: the folder and name in the request must equal the job's
// current folder and name, so the route cannot rename an unrelated file. The confirmation carries the exact file identity
// (size, modification time, mode and the file system's own file id) and both displayed names; any change refuses the move.
// The folder is opened once as a root and every later step is relative to that open handle, so replacing the folder path
// with a link afterwards cannot redirect it. A link in the folder path itself is refused. The new name is created with a hard
// link (it fails if the name exists) and the old name is removed only after the identity is checked again. File system probes
// run outside the global lock under their own workflow lock; the job state is read before and checked again before the change.
// Another process can still touch files in the folder between the steps.
var moveAsideMu sync.Mutex

// moveAsideExecuteSupported stays false until the rename is validated natively on Windows with a handle-bound no-replace
// primitive. Until then the preview works and the move itself is refused, and the review dialog does not show the button.
var moveAsideExecuteSupported = false

var errMoveAsideUnavailable = errors.New("Moving a file aside is not available in this version")

func (a *App) moveAsideJobState(id string) (folder, name string, reserved map[string]bool, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var job *Job
	for _, j := range a.state.Jobs {
		if j.ID == id {
			job = j
		}
	}
	if job == nil || job.Status != "pending" || job.IsVideo {
		return "", "", nil, errors.New("Moving a file aside requires a pending direct download")
	}
	reserved = map[string]bool{}
	for _, j := range a.state.Jobs {
		if j.ID == id {
			continue
		}
		for _, p := range a.jobReservedDestinations(j) {
			reserved[strings.ToLower(filepath.Clean(p))] = true
		}
	}
	return filepath.Clean(a.jobFolder(job)), job.Name, reserved, nil
}

func (a *App) moveExistingAside(id, folder, name, to, identity string, execute bool) (from, newName, ident string, err error) {
	folder = filepath.Clean(strings.TrimSpace(folder))
	if !filepath.IsAbs(folder) {
		return "", "", "", errors.New("Choose an absolute destination folder")
	}
	moveAsideMu.Lock()
	defer moveAsideMu.Unlock()
	jf, jn, reserved, err := a.moveAsideJobState(id)
	if err != nil {
		return "", "", "", err
	}
	if name != jn || !samePath(folder, jf) {
		return "", "", "", errors.New("Moving a file aside works only on this download's saved name and folder. Restore them and try again")
	}
	name = suggestionSafeName(name)
	if name != jn {
		return "", "", "", errors.New("Moving a file aside works only on this download's saved name and folder. Restore them and try again")
	}
	if real, e := filepath.EvalSymlinks(folder); e != nil || !samePath(real, folder) {
		return "", "", "", errors.New("The destination folder path contains a link. Choose the real folder")
	}
	inFolder := func(n string) bool { return reserved[strings.ToLower(filepath.Join(folder, n))] }
	if inFolder(name) {
		return "", "", "", errors.New("Another download in the list uses that file. Choose a different name instead")
	}
	root, e := os.OpenRoot(folder)
	if e != nil {
		return "", "", "", errors.New("The destination folder could not be opened")
	}
	defer root.Close()
	st, e := root.Lstat(name)
	if e != nil || !st.Mode().IsRegular() {
		return "", "", "", errors.New("No regular file with that name exists in the folder")
	}
	curID, e := rootFileIdentity(root, name, st)
	if e != nil {
		return "", "", "", errors.New("The file could not be identified")
	}
	ext := filepath.Ext(name)
	for _, compound := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst"} {
		if strings.HasSuffix(strings.ToLower(name), compound) {
			ext = name[len(name)-len(compound):]
			break
		}
	}
	stem := strings.TrimSuffix(name, ext)
	if r := []rune(stem); len(r) > 100 {
		stem = string(r[:100])
	}
	for n := 1; n <= 100; n++ {
		suffix := " (earlier)"
		if n > 1 {
			suffix = fmt.Sprintf(" (earlier %d)", n)
		}
		candidate := safeName(stem + suffix + ext)
		if inFolder(candidate) {
			continue
		}
		if _, e := root.Lstat(candidate); e == nil || !os.IsNotExist(e) {
			continue
		}
		newName = candidate
		break
	}
	if newName == "" {
		return "", "", "", errors.New("No free earlier-copy name was found")
	}
	if !execute {
		return name, newName, curID, nil
	}
	if !moveAsideExecuteSupported {
		return "", "", "", errMoveAsideUnavailable
	}
	if to != newName || identity == "" || identity != curID {
		return "", "", "", errors.New("The folder changed since the names were shown. Review the names again")
	}
	// Check the job again right before the change: it must still be pending with the same destination.
	jf2, jn2, reserved2, err := a.moveAsideJobState(id)
	if err != nil || jn2 != jn || !samePath(jf2, jf) || reserved2[strings.ToLower(filepath.Join(folder, newName))] {
		return "", "", "", errors.New("The download changed since the names were shown. Review the names again")
	}
	// One atomic no-replace rename: nothing is deleted or overwritten. If a different file was swapped in at the old name in
	// the instant before the rename, that file is the one renamed (its data is still kept); it is put back when possible.
	if e := renameNoReplaceIn(root, folder, name, newName); e != nil {
		return "", "", "", errors.New("Could not move the file aside. Nothing was changed")
	}
	if st2, e := root.Lstat(newName); e != nil {
		return "", "", "", errors.New("The file changed while it was being moved. Check the folder")
	} else if id2, _ := rootFileIdentity(root, newName, st2); id2 != curID {
		if renameNoReplaceIn(root, folder, newName, name) != nil {
			return "", "", "", errors.New("The file changed while it was being moved. Check the folder")
		}
		return "", "", "", errors.New("The file changed while it was being moved. Nothing was changed")
	}
	return name, newName, curID, nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// fileIdentity ties a confirmation to the exact file that was shown.
func fileIdentity(st os.FileInfo, fileID string) string {
	return fmt.Sprintf("%d:%d:%o:%s", st.Size(), st.ModTime().UnixNano(), st.Mode(), fileID)
}

func rootFileIdentity(root *os.Root, name string, st os.FileInfo) (string, error) {
	f, e := root.Open(name)
	if e != nil {
		return "", e
	}
	defer f.Close()
	fst, e := f.Stat()
	if e != nil || !os.SameFile(st, fst) {
		return "", errors.New("file changed")
	}
	id, e := platformFileID(f, fst)
	if e != nil {
		return "", e
	}
	return fileIdentity(fst, id), nil
}
