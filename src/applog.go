package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// One application log for the whole program, including the separate window processes and the video tools.
// File: sail.log in the data folder, rotated to sail.log.1 at about 1 MB. Secrets are masked before anything is written.
const appLogName = "sail.log"
const appLogLimit = 1 << 20

var (
	appLogMu  sync.Mutex
	appLogDir string
	maskHex   = regexp.MustCompile(`[A-Fa-f0-9]{24,}`)
	maskQuery = regexp.MustCompile(`(https?://[^\s?"'<>]+)\?[^\s"'<>]*`)
	maskUser  = regexp.MustCompile(`(://)[^/\s@:]+(:[^/\s@]*)?@`)
	maskKV    = regexp.MustCompile(`(?i)\b(password|passwd|token|secret|cookie|authorization|apikey|api_key|key)(=|:\s*)[^\s,;&"']+`)
	// Extra masking (only ever hides more): quoted values, auth headers, whole cookie headers, spaced passwords and user names in paths.
	maskQuotedD  = regexp.MustCompile(`(?i)(["']?\b(?:password|passwd|token|secret|cookie|authorization|apikey|api_key|key|access_token|refresh_token|client_secret)["']?\s*[:=]\s*)"(?:[^"\\]|\\.)*"`)
	maskQuotedS  = regexp.MustCompile(`(?i)(["']?\b(?:password|passwd|token|secret|cookie|authorization|apikey|api_key|key|access_token|refresh_token|client_secret)["']?\s*[:=]\s*)'[^']*'`)
	maskAuth     = regexp.MustCompile(`(?i)\b((?:proxy-)?auth(?:orization)?\s*[:=]\s*)(?:(?:bearer|basic|digest|negotiate)\s+)?[^\s,;"']+`)
	maskBearer   = regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9._~+/=-]{16,}`)
	maskCookieHd = regexp.MustCompile(`(?i)\b((?:set-)?cookie\s*:\s*)[^\r\n]+`)
	maskPassRest = regexp.MustCompile(`(?i)\b(password|passwd)(\s*[:=]\s*)[^\r\n"']+`)
	maskWinUser  = regexp.MustCompile(`(?i)\b([A-Z]:[\\/]+Users[\\/]+)[^\\/"'<>|:*?\r\n]+`)
	maskUnixUser = regexp.MustCompile(`(/(?:home|Users)/)[^/\s"'<>:]+`)
	osUserOnce   sync.Once
	osUserMask   *regexp.Regexp
)

// osUserRegexp matches the signed-in account name anywhere in a line, so it is hidden even outside a Users or home path.
func osUserRegexp() *regexp.Regexp {
	osUserOnce.Do(func() {
		name := os.Getenv("USERNAME")
		if name == "" {
			name = os.Getenv("USER")
		}
		low := strings.ToLower(name)
		if len(name) < 3 || low == "root" || low == "admin" || low == "administrator" || low == "user" {
			return
		}
		osUserMask = regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(name) + `\b`)
	})
	return osUserMask
}

func setAppLogDir(dir string) {
	appLogMu.Lock()
	appLogDir = dir
	appLogMu.Unlock()
}

// maskSecrets removes private links, tokens, credentials and account names in paths from a log line. File names, folder names, host names and e-mail addresses are kept.
func maskSecrets(s string) string {
	s = maskUser.ReplaceAllString(s, "${1}***@")
	s = maskQuotedD.ReplaceAllString(s, `${1}"***"`)
	s = maskQuotedS.ReplaceAllString(s, `${1}'***'`)
	s = maskCookieHd.ReplaceAllString(s, "${1}***")
	s = maskAuth.ReplaceAllString(s, "${1}***")
	s = maskBearer.ReplaceAllString(s, "${1} ***")
	s = maskPassRest.ReplaceAllString(s, "${1}${2}***")
	s = maskWinUser.ReplaceAllString(s, "${1}<user>")
	s = maskUnixUser.ReplaceAllString(s, "${1}<user>")
	if re := osUserRegexp(); re != nil {
		s = re.ReplaceAllString(s, "<user>")
	}
	s = maskQuery.ReplaceAllString(s, "${1}?(query hidden)")
	s = maskKV.ReplaceAllString(s, "${1}${2}***")
	s = maskHex.ReplaceAllString(s, "(hidden)")
	return s
}

// appLogMem keeps the newest lines in memory next to the file. A log file that cannot be written (a full or failing
// disk, a folder the program may not write to) used to make every log line disappear without a trace, so the log view
// in the window showed nothing at all and a failure left no evidence anywhere. The lines are kept per data folder and
// the log view falls back to them when the file has not kept up.
const appLogMemLines = 600

var appLogMem struct {
	sync.Mutex
	entries []appLogEntry
}

type appLogEntry struct {
	dir, line string
}

func appLogMemAdd(dir, line string) {
	appLogMem.Lock()
	defer appLogMem.Unlock()
	appLogMem.entries = append(appLogMem.entries, appLogEntry{dir: dir, line: line})
	if n := len(appLogMem.entries) - appLogMemLines; n > 0 {
		appLogMem.entries = append([]appLogEntry(nil), appLogMem.entries[n:]...)
	}
}

// appLogMemFor returns the remembered lines for one data folder, oldest first.
func appLogMemFor(dir string) []string {
	appLogMem.Lock()
	defer appLogMem.Unlock()
	var out []string
	for _, e := range appLogMem.entries {
		if e.dir == dir {
			out = append(out, e.line)
		}
	}
	return out
}

func writeAppLog(dir, line string) {
	if dir == "" {
		return
	}
	line = maskSecrets(strings.ReplaceAll(strings.ReplaceAll(line, "\r", " "), "\n", " | "))
	if len(line) > 1500 {
		line = line[:1500] + "..."
	}
	full := time.Now().Format("2006-01-02 15:04:05.000") + " [" + procTag + "] " + line
	appLogMemAdd(dir, full)
	appLogMu.Lock()
	defer appLogMu.Unlock()
	path := filepath.Join(dir, appLogName)
	if st, e := os.Stat(path); e == nil && st.Size() > appLogLimit {
		os.Remove(path + ".1")
		os.Rename(path, path+".1")
	}
	f, e := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		appLogMemAdd(dir, time.Now().Format("2006-01-02 15:04:05.000")+" ["+procTag+"] [APP] the log file could not be written: "+e.Error())
		return
	}
	defer f.Close()
	if _, e := f.WriteString(full + "\n"); e != nil {
		appLogMemAdd(dir, time.Now().Format("2006-01-02 15:04:05.000")+" ["+procTag+"] [APP] the log file could not be written: "+e.Error())
	}
}

// captureStderr points standard error at the application log, so a panic or a fatal runtime error that no recover can
// catch is still written down. A GUI build has no console: without this, such a crash is completely silent.
func captureStderr(dir string) {
	if dir == "" {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, appLogName), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	os.Stderr = f
	log.SetOutput(f)
	setStderrHandle(f)
}

// procTag tells the main program apart from separate window processes in the shared file.
var procTag = "main"

// sailLogC writes one line to the application log, tagged with the part of the program it comes from, so a problem can be
// traced to its component: APP, PORT, EXTENSION, BROWSER, DOWNLOAD, QUEUE, WINDOW, VIDEO, STREAM, TOOLS, CONVERT, SHRINK,
// PACK, SCAN, POWER, UPDATER. The tag is written as [COMPONENT] right after the process tag.
func sailLogC(component, format string, args ...interface{}) {
	appLogMu.Lock()
	dir := appLogDir
	appLogMu.Unlock()
	writeAppLog(dir, "["+component+"] "+sprintf(format, args...))
}

// sailLog writes one line to the application log under the general APP tag.
func sailLog(format string, args ...interface{}) { sailLogC("APP", format, args...) }

// The Developer Log view shows only the newest lines. Handing the page the whole previous and current
// log (about 2 MB once the file has rotated) left the text box blank in the window even though the file
// on disk was full, and Refresh repeated the same oversized reply. Copy log still copies everything.
const (
	appLogViewBytes = 256 << 10
	appLogViewLines = 1500
)

// cleanLogText makes log text safe to show and to copy. Lines Sail writes itself are masked before they
// are written, but standard error is captured into the same file without masking, and an older log may
// predate a masking rule, so the text is masked again on the way out. Bytes that are not valid UTF-8 and
// control characters other than tab and newline are removed: either one can make the page render the
// whole log as nothing.
func cleanLogText(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 0x20 {
			return r
		}
		return -1
	}, s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		// Masking is not stable for an already-hidden query: it would grow a second "(query hidden)".
		line = strings.ReplaceAll(line, "?(query hidden)", "?\x00query-hidden\x00")
		lines[i] = strings.ReplaceAll(maskSecrets(line), "\x00query-hidden\x00", "(query hidden)")
	}
	return strings.Join(lines, "\n")
}

// readAppLogTailBytes returns at most the last maxBytes of one log file, starting at a line boundary.
func readAppLogTailBytes(path string, maxBytes int64) (string, bool, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", false, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return "", false, e
	}
	start := st.Size() - maxBytes
	truncated := start > 0
	if start < 0 {
		start = 0
	}
	b := make([]byte, st.Size()-start)
	if _, e := f.ReadAt(b, start); e != nil && e != io.EOF {
		return "", truncated, e
	}
	text := string(b)
	if truncated {
		// The first line is cut in half; drop it rather than show a fragment.
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		} else {
			text = ""
		}
	}
	return text, truncated, nil
}

func capLogLines(text string, maxLines int) (string, bool) {
	if text == "" {
		return text, false
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) <= maxLines {
		return text, false
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n") + "\n", true
}

// appLogDirFor picks the folder the log view reads. It is the app's data folder, unless that folder has
// no log file and the folder lines are actually being written to does: reading the wrong folder used to
// show an empty log with no explanation while sail.log sat full in the other one.
func appLogDirFor(dir string) string {
	appLogMu.Lock()
	live := appLogDir
	appLogMu.Unlock()
	if live == "" || live == dir {
		return dir
	}
	if dir == "" {
		return live
	}
	if _, e := os.Stat(filepath.Join(dir, appLogName)); e != nil {
		if _, e := os.Stat(filepath.Join(live, appLogName)); e == nil {
			return live
		}
	}
	return dir
}

// readAppLog returns the previous and current log, newest last.
func readAppLog(dir string) string {
	text, _ := readAppLogMode(dir, false)
	return text
}

// readAppLogTail returns the newest lines for the Developer Log view, and whether older lines were left out.
func readAppLogTail(dir string) (string, bool) {
	return readAppLogMode(dir, true)
}

func readAppLogMode(dir string, tail bool) (string, bool) {
	var out strings.Builder
	truncated := false
	if tail {
		text, cut, e := readAppLogTailBytes(filepath.Join(dir, appLogName), appLogViewBytes)
		if e != nil && !os.IsNotExist(e) {
			out.WriteString("(the log file could not be read: " + e.Error() + ")\n")
		}
		truncated = cut
		if strings.Count(text, "\n") < appLogViewLines {
			// A short current file (just rotated, or a fresh start) still has its history in the previous one.
			old, oldCut, oe := readAppLogTailBytes(filepath.Join(dir, appLogName+".1"), appLogViewBytes-int64(len(text)))
			if oe == nil && old != "" {
				truncated = truncated || oldCut
				out.WriteString(old)
				if !strings.HasSuffix(old, "\n") {
					out.WriteString("\n")
				}
			}
		}
		out.WriteString(text)
	} else {
		for _, n := range []string{appLogName + ".1", appLogName} {
			b, e := os.ReadFile(filepath.Join(dir, n))
			if e == nil {
				out.Write(b)
			} else if !os.IsNotExist(e) {
				out.WriteString("(the log file " + n + " could not be read: " + e.Error() + ")\n")
			}
		}
	}
	text := cleanLogText(out.String())
	mem := appLogMemFor(dir)
	if len(mem) > 0 {
		newest := cleanLogText(mem[len(mem)-1])
		if !strings.Contains(text, newest) {
			if tail && len(mem) > appLogViewLines {
				mem = mem[len(mem)-appLogViewLines:]
			}
			joined := cleanLogText(strings.Join(mem, "\n")) + "\n"
			if strings.TrimSpace(text) == "" {
				text = "The log file is empty, so this session's lines are shown from memory:\n" + joined
			} else {
				if !strings.HasSuffix(text, "\n") {
					text += "\n"
				}
				text += "\n(the log file did not keep up; this session's lines follow)\n" + joined
			}
		}
	}
	if tail {
		var cut bool
		text, cut = capLogLines(text, appLogViewLines)
		truncated = truncated || cut
	}
	if strings.TrimSpace(text) == "" {
		// Never hand the page an empty log: a blank box looks like the feature is broken and says
		// nothing about where the file is or whether it exists.
		where := filepath.Join(dir, appLogName)
		if dir == "" {
			where = appLogName
		}
		return "No log lines yet. Sail writes its log to " + where + ". If that file has lines in it, choose Refresh log; if it does not, use Open log folder and check the file there.\n", truncated
	}
	if tail && truncated {
		text = "(showing the newest lines; Copy log copies the whole log)\n" + text
	}
	return text, truncated
}

// A browser extension holding an old connection link asks for state every 1.5 seconds and is refused
// with 404 every time. Logging each refusal filled the log with hundreds of identical lines and pushed
// the lines that matter out of it, so refusals are logged at most once a minute, with a count.
var wrongTokenLog struct {
	sync.Mutex
	last       time.Time
	suppressed int
}

// wrongTokenPath reports whether a refused path starts with a token-shaped segment, which is what a
// saved connection link from another Sail copy or install looks like.
func wrongTokenPath(path string) bool {
	seg, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return connectionTokenPattern.MatchString(seg)
}

func wrongTokenLogDue(now time.Time) (bool, int) {
	wrongTokenLog.Lock()
	defer wrongTokenLog.Unlock()
	if wrongTokenLog.last.IsZero() || now.Sub(wrongTokenLog.last) >= time.Minute {
		n := wrongTokenLog.suppressed
		wrongTokenLog.suppressed = 0
		wrongTokenLog.last = now
		return true, n
	}
	wrongTokenLog.suppressed++
	return false, 0
}

type statusWriter struct {
	http.ResponseWriter
	code int
	body strings.Builder
}

func (s *statusWriter) WriteHeader(c int) {
	s.code = c
	s.ResponseWriter.WriteHeader(c)
}
func (s *statusWriter) Write(b []byte) (int, error) {
	if s.code == 0 {
		s.code = 200
	}
	if s.code >= 400 && s.body.Len() < 300 {
		s.body.Write(b)
	}
	return s.ResponseWriter.Write(b)
}

var quietRoutes = map[string]bool{"extension-log": true, "state": true, "view-loaded": true, "language": false, "download-quota-status": true, "grabber": true, "credentials": true, "app-log": true, "torrents": true, "tools": true}

// loggedHandler records each request to the program's own interface and from the browser extension.
func (a *App) loggedHandler(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w}
	func() {
		defer func() {
			if v := recover(); v != nil {
				sailLog("PANIC in handler: %v\n%s", v, debug.Stack())
				if sw.code == 0 {
					http.Error(sw, "internal error", 500)
				}
			}
		}()
		a.handler(sw, r)
	}()
	route := strings.TrimPrefix(r.URL.Path, "/"+a.token+"/")
	if route == r.URL.Path {
		route = "(wrong token)"
	}
	ext := strings.HasPrefix(r.Header.Get("Origin"), "chrome-extension://") || strings.HasPrefix(r.Header.Get("Origin"), "moz-extension://")
	if sw.code == 0 {
		sw.code = 200
	}
	static := strings.Contains(route, ".") && r.Method == "GET"
	if static && sw.code < 400 {
		return
	}
	if r.Method == "OPTIONS" && route == "state" {
		return
	}
	if quietRoutes[route] && sw.code < 400 {
		return
	}
	who, comp := "app", "UI"
	if ext {
		who, comp = "extension", "EXTENSION"
	}
	line := sprintf("%s %s %s -> %d (%d ms)", who, r.Method, route, sw.code, time.Since(start).Milliseconds())
	if sw.code >= 400 {
		line += " " + strings.TrimSpace(sw.body.String())
	}
	if route == "(wrong token)" {
		due, suppressed := wrongTokenLogDue(time.Now())
		if !due {
			return
		}
		if suppressed > 0 {
			line += sprintf(" (%d similar refused requests in the last minute were not logged)", suppressed)
		}
	}
	sailLogC(comp, "%s", line)
}

func sprintf(format string, args ...interface{}) string { return fmt.Sprintf(format, args...) }
