package main

// Every file Sail writes into its data folder and reads again at the next start goes through this file. A state file
// is never allowed to stop the program: a file that is missing, empty, half written, not JSON, or JSON of the wrong
// shape is moved aside as <name>.corrupt-<stamp>, one clear line goes into the log saying what failed and where the
// copy went, and the program carries on with empty or default state for that file.
//
// Writes are atomic: the bytes go to a temporary file in the same folder, are flushed to the disk, and only then
// replace the real file. A crash during a write therefore leaves either the whole old file or the whole new one.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// corruptCopyPath is the name a bad state file is moved to. The stamp keeps every copy: two broken files in the same
// second get a suffix in quarantineStateFile.
func corruptCopyPath(path string, now time.Time) string {
	return path + ".corrupt-" + now.Format("20060102-150405")
}

// freeCorruptCopyPath returns a copy name that does not exist yet: two broken files within the same second must not
// overwrite each other, because the copy is the only thing left of what the user had.
func freeCorruptCopyPath(path string) string {
	base := corruptCopyPath(path, time.Now())
	dest := base
	for i := 2; i < 100; i++ {
		if _, e := os.Lstat(dest); os.IsNotExist(e) {
			return dest
		}
		dest = base + "-" + strconv.Itoa(i)
	}
	return base + "-" + randomID(2)
}

// quarantineStateFile moves a state file that could not be read aside and writes one log line about it. It returns the
// new path, or "" when the file could not be moved (a permission problem, for example); the caller still carries on
// with default state either way.
func quarantineStateFile(path, component, what string, cause error) string {
	dest := freeCorruptCopyPath(path)
	e := os.Rename(path, dest)
	if e != nil {
		dest = freeCorruptCopyPath(path) + "-" + randomID(2)
		if e = os.Rename(path, dest); e != nil {
			sailLogC(component, "%s: %s could not be read (%v) and could not be moved aside either (%v); Sail starts with default state and the file is left as it is",
				what, filepath.Base(path), cause, e)
			return ""
		}
	}
	sailLogC(component, "%s: %s could not be read (%v); the bad file was kept as %s and Sail starts with default state for it",
		what, filepath.Base(path), cause, filepath.Base(dest))
	return dest
}

// readStateFileJSON reads one JSON state file into v. A missing file is normal: (false, nil). An unreadable, empty or
// unparsable file is quarantined, logged, and reported as (false, err) so the caller starts from defaults; the error is
// information for the caller, never a reason to stop the program. v is only written when the whole file parsed, so a
// half-parsed file never leaves a partially filled value behind.
func readStateFileJSON(path, component, what string, v interface{}) (bool, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		if os.IsNotExist(e) {
			return false, nil
		}
		quarantineStateFile(path, component, what, e)
		return false, e
	}
	text := strings.TrimSpace(string(b))
	if text == "" {
		quarantineStateFile(path, component, what, errors.New("the file is empty"))
		return false, errors.New("the file is empty")
	}
	if text == "null" {
		quarantineStateFile(path, component, what, errors.New("the file holds no state (null)"))
		return false, errors.New("the file holds no state (null)")
	}
	if e = json.Unmarshal(b, v); e != nil {
		quarantineStateFile(path, component, what, e)
		return false, e
	}
	return true, nil
}

// writeStateFileJSON replaces a state file atomically. indent "" writes the compact form; any other value is used as
// the indentation of the pretty form, so the files keep the shape they always had.
func writeStateFileJSON(path string, v interface{}, indent string) error {
	return writeStateFileJSONVia(path+".tmp", path, v, indent)
}

// writeStateFileJSONVia is the same write with a temporary file name the caller chooses: state.json keeps the
// temporary name state.tmp it has always used, and the tests that make that name unwritable still make the save fail.
func writeStateFileJSONVia(tmp, path string, v interface{}, indent string) error {
	var b []byte
	var e error
	if indent == "" {
		b, e = json.Marshal(v)
	} else {
		b, e = json.MarshalIndent(v, "", indent)
	}
	if e != nil {
		return e
	}
	return writeStateFileBytesVia(tmp, path, b)
}

// writeStateFileBytes is the atomic write itself, with the temporary file next to the real one.
func writeStateFileBytes(path string, b []byte) error {
	return writeStateFileBytesVia(path+".tmp", path, b)
}

// writeStateFileBytesVia writes b to tmp, flushes it, closes it, puts it in place of path, and flushes the folder entry
// so the replacement survives a power cut too. The old file is untouched unless every earlier step succeeded.
func writeStateFileBytesVia(tmp, path string, b []byte) error {
	f, e := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(b); e != nil {
		f.Close()
		os.Remove(tmp)
		return e
	}
	// The bytes have to be on the disk before the rename, or a crash can leave a renamed but empty file.
	if e = f.Sync(); e != nil {
		f.Close()
		os.Remove(tmp)
		return e
	}
	if e = f.Close(); e != nil {
		os.Remove(tmp)
		return e
	}
	if e = replaceStateFile(tmp, path); e != nil {
		os.Remove(tmp)
		return e
	}
	syncStateFolder(filepath.Dir(path))
	return nil
}
