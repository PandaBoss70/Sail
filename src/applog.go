package main

import (
	"fmt"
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

// readAppLog returns the previous and current log, newest last.
func readAppLog(dir string) string {
	var out strings.Builder
	for _, n := range []string{appLogName + ".1", appLogName} {
		if b, e := os.ReadFile(filepath.Join(dir, n)); e == nil {
			out.Write(b)
		}
	}
	text := out.String()
	mem := appLogMemFor(dir)
	if len(mem) == 0 {
		return text
	}
	newest := mem[len(mem)-1]
	if strings.Contains(text, newest) {
		return text
	}
	if text == "" {
		return "The log file is empty, so this session's lines are shown from memory:\n" + strings.Join(mem, "\n") + "\n"
	}
	return text + "\n(the log file did not keep up; this session's lines follow)\n" + strings.Join(mem, "\n") + "\n"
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

var quietRoutes = map[string]bool{"extension-log": true, "state": true, "view-loaded": true, "language": false, "download-quota-status": true, "grabber": true, "credentials": true, "app-log": true}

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
	sailLogC(comp, "%s", line)
}

func sprintf(format string, args ...interface{}) string { return fmt.Sprintf(format, args...) }
