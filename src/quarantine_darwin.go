//go:build darwin

package main

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// macOS marks files that came from the internet with the extended attribute com.apple.quarantine; Gatekeeper checks a
// marked app, installer package or script the first time it is opened, and Finder shows "downloaded from the internet".
// Browsers set it on their downloads, so Sail does too. The value is "flags;time;agent;" with the flags in hex (0081:
// downloaded, by an app that is not sandboxed, as Chrome writes it), the time as lower-case hex Unix seconds and the
// app's name. The fourth field (the UUID of an entry in the Launch Services quarantine database) is left empty: Sail
// writes no database entry, and macOS accepts the attribute without one.
//
// Every darwin publish primitive (linkStageNoReplace, copyNoReplace, linkPathNoReplace, commitSyncCandidateCopy) sets
// it through a file handle before the file gets its final name. Note for phase 2: the tools installer
// (installDynamicNoReplace) publishes through linkPathNoReplace too, so tools Sail installs and runs itself would be
// marked; that path must clear the attribute or skip it when video tools come to macOS.

const quarantineAttr = "com.apple.quarantine"

// darwinFsetxattr is unix.Fsetxattr; a variable only so a test can make it fail.
var darwinFsetxattr = unix.Fsetxattr

func quarantineValue(now time.Time) string { return fmt.Sprintf("0081;%08x;Sail;", now.Unix()) }

// quarantineFile marks the file open as fd as downloaded. A failure (a volume without extended attributes, for example)
// never fails the download; it is logged.
func quarantineFile(fd int, name string) {
	if e := darwinFsetxattr(fd, quarantineAttr, []byte(quarantineValue(time.Now())), 0); e != nil {
		sailLogC("FILE", "could not mark %s as downloaded from the internet (com.apple.quarantine): %v", name, e)
	}
}
