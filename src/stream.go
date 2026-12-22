package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// Stream jobs download an HLS (.m3u8) or DASH (.mpd) manifest with N_m3u8DL-RE. They are video jobs (IsVideo), so
// review, queueing, the byte-quota block and the no-resume rules of video jobs apply unchanged. The user chooses this
// path explicitly; Sail never falls back to it automatically.
//
// Protection: Sail passes no keys, key files or decryption engines, and refuses before starting the tool when a
// playlist declares licence-based protection (see stream_protection.go). Ordinary HLS AES-128, where the key address
// is inside the playlist, is decrypted by the tool itself as part of normal playback; that is not DRM. Every request
// the tool makes goes through a loopback guard proxy that refuses non-public destinations (stream_guard.go). The
// finished file is probed and test-decoded before it is saved, so unplayable output is never reported as complete.
const streamExtractor = "m3u8dl"

// streamBoundaryEnforced says whether stream jobs may be added and run. It stays false. The real tool fetches a literal
// IP address (including 127.0.0.1 and private addresses) directly, not through the guard proxy. Sail now closes that
// gap another way (stream_gateway.go): the tool is given only a loopback gateway address, Sail fetches every playlist,
// key and segment itself and rewrites each address in the playlist, and anything it cannot rewrite is refused. That is
// proven against fixtures and a fake tool only. The real binary has never been run against it, so the gate stays off.
var streamBoundaryEnforced = false

var errStreamUnavailable = errors.New("Stream downloads are turned off in this build until they can be made safe. Nothing was added.")

func streamBinary() string {
	if runtime.GOOS == "windows" {
		return toolPath("n_m3u8dl-re.exe")
	}
	return toolPath("N_m3u8DL-RE")
}

// streamArgs builds the complete argument list. The URL is the only positional value and is validated http(s), so it
// can never be read as an option. Referer is passed only when the job has one.
func streamArgs(rt *VideoToolRuntime, j *Job, folder, tmp, name, proxy string, limit int64) []string {
	ffmpeg := "ffmpeg"
	if runtime.GOOS == "windows" {
		ffmpeg += ".exe"
	}
	args := []string{j.URL, "--save-dir", folder, "--tmp-dir", tmp, "--save-name", name, "--auto-select", "--thread-count", "4",
		"--no-log", "--write-meta-json", "false", "--disable-update-check", "--use-system-proxy", "false", "--custom-proxy", proxy, "--no-ansi-color",
		"--ffmpeg-binary-path", filepath.Join(rt.FFmpeg, ffmpeg), "-M", "format=mkv"}
	if j.Referrer != "" && validateURL(j.Referrer) == nil {
		args = append(args, "-H", "Referer: "+j.Referrer)
	}
	if limit > 0 {
		kb := limit / 1024
		if kb < 1 {
			kb = 1
		}
		args = append(args, "-R", strconv.FormatInt(kb, 10)+"K")
	}
	return args
}

var streamProgressRE = regexp.MustCompile(`([0-9]+)/([0-9]+)\s+([0-9.]+)%\s*([0-9.]+)\s*([KMGT]?i?B)`)

// parseStreamProgress reads one progress line of N_m3u8DL-RE: "n/m 12.34% 105.57KB". It returns the downloaded size
// in bytes. Segment counts alone do not say how many bytes remain, so no total or ETA is invented.
func parseStreamProgress(line string) (int64, bool) {
	m := streamProgressRE.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	v, e := strconv.ParseFloat(m[4], 64)
	if e != nil || v < 0 {
		return 0, false
	}
	mult := map[string]float64{"B": 1, "KB": 1 << 10, "KiB": 1 << 10, "MB": 1 << 20, "MiB": 1 << 20, "GB": 1 << 30, "GiB": 1 << 30, "TB": 1 << 40, "TiB": 1 << 40}[m[5]]
	if mult == 0 {
		return 0, false
	}
	return int64(v * mult), true
}

var streamURLRE = regexp.MustCompile(`https?://[^\s"']+`)

// redactStreamText keeps only the host of any address in tool output. Stream links often carry signed tokens.
func redactStreamText(s string) string {
	return streamURLRE.ReplaceAllStringFunc(s, func(m string) string {
		if u, e := url.Parse(m); e == nil && u.Hostname() != "" {
			return u.Scheme + "://" + u.Host + "/…"
		}
		return "(address hidden)"
	})
}

func friendlyStreamError(msg string) string {
	s := strings.ToLower(msg)
	switch {
	case strings.Contains(s, "403") || strings.Contains(s, "401"):
		return "The source denied access. Nothing was saved."
	case strings.Contains(s, "ffmpeg"):
		return "The media merge tool could not run. Nothing was saved. Check the video tools."
	case strings.Contains(s, "timed out") || strings.Contains(s, "timeout"):
		return "The source connection timed out. Nothing was saved. You may retry later."
	case strings.Contains(s, "drm") || strings.Contains(s, "widevine") || strings.Contains(s, "playready") || strings.Contains(s, "cenc") || strings.Contains(s, "sample-aes"):
		return "This stream uses protection that needs a licence. Sail does not download it."
	case strings.Contains(s, "blocked"):
		return "The stream asked for an address Sail does not allow (not a public internet address). Nothing was saved."
	}
	return "The stream could not be downloaded. Nothing was saved. Try a public .m3u8 or .mpd link."
}

func splitProgress(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// streamAdd creates a reviewed stream job. The caller passed the same invitation, origin and quota checks as video-add.
func (a *App) streamAdd(w http.ResponseWriter, rawURL, name string) {
	if !streamBoundaryEnforced {
		http.Error(w, errStreamUnavailable.Error(), 400)
		return
	}
	rt, e := a.videoToolRuntime()
	if e != nil {
		http.Error(w, "Some video tools are missing or damaged. Press Download tools in the banner or in External tools to repair them.", 400)
		return
	}
	defer rt.release()
	if _, e := os.Stat(rt.M3U8); e != nil {
		http.Error(w, "The stream tool is not installed. Install N_m3u8DL-RE in External tools first.", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	acceptance := "stream:" + rawURL
	for _, existing := range a.state.Jobs {
		if existing.RequestID == acceptance && existing.URL == rawURL && existing.Status != "complete" && existing.Status != "canceled" {
			a.clearPendingVideoURL(rawURL)
			jsonOut(w, map[string]string{"id": existing.ID})
			return
		}
	}
	j := &Job{VideoOutputExt: "mkv", RequestID: acceptance, ID: randomID(8), URL: rawURL, Name: "Stream", Status: "pending", QueueID: "main", Decision: "awaiting", Folder: a.nextDownloadFolder(), Total: -1, Source: "Stream (N_m3u8DL-RE)", VideoName: videoBaseName(name), IsVideo: true, Extractor: streamExtractor, ETA: -1}
	j.TempFolder = a.state.TemporaryFolder
	a.suggestJobCategory(j, true)
	a.state.Jobs = append(a.state.Jobs, j)
	if e := a.save(); e != nil {
		a.state.Jobs = a.state.Jobs[:len(a.state.Jobs)-1]
		http.Error(w, e.Error(), 400)
		return
	}
	a.clearPendingVideoURL(rawURL)
	jsonOut(w, map[string]string{"id": j.ID})
}

func (a *App) streamDownload(ctx context.Context, j *Job) error {
	if !streamBoundaryEnforced {
		return errStreamUnavailable
	}
	rt, e := a.videoToolRuntime()
	if e != nil {
		return errors.New("Some video tools are missing or damaged. Press Download tools in the banner or in External tools to repair them.")
	}
	defer rt.release()
	if _, e := os.Stat(rt.M3U8); e != nil {
		return errors.New("The stream tool is not installed. Install N_m3u8DL-RE in External tools first.")
	}
	a.mu.Lock()
	finalFolder := a.jobFolder(j)
	folder := a.videoWorkFolder(j)
	limit := a.jobSpeedLimit(j)
	name := j.VideoName
	a.mu.Unlock()
	if name == "" {
		name = "stream-" + j.ID
	}
	if e := os.MkdirAll(folder, 0700); e != nil {
		return e
	}
	// Fail closed on protected streams before the tool runs, reading playlists through the same destination policy.
	if e := checkStreamProtection(ctx, guardedHTTPClient(), j.URL, j.Referrer); e != nil {
		return e
	}
	gw, rootURL, e := startStreamGateway(j.URL, j.Referrer)
	if e != nil {
		return e
	}
	defer gw.Close()
	// Every playlist, key and segment byte comes through this client, so the direct-file quota counts stream bytes exactly.
	gw.client = a.attachDownloadQuota(gw.client, j)
	if e := gw.precheck(ctx); e != nil {
		return e
	}
	guard, e := startStreamGuard(gw.Addr())
	if e != nil {
		return e
	}
	defer guard.Close()
	jc := *j
	jc.URL = rootURL // the tool is given only the gateway address; it has no outside address to reach
	// Everything the tool writes goes into directories this operation created. Only those are ever removed.
	stage, e := os.MkdirTemp(folder, ".sail-stream-")
	if e != nil {
		return e
	}
	defer a.releaseStreamStage(j, stage)
	outDir, tmp := filepath.Join(stage, "out"), filepath.Join(stage, "tmp")
	if e := os.Mkdir(outDir, 0700); e != nil {
		return e
	}
	cmd := exec.CommandContext(ctx, rt.M3U8, streamArgs(rt, &jc, outDir, tmp, name, guard.URL(), limit)...)
	configureVideoProcess(cmd)
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	var tail bytes.Buffer
	cmd.Stderr = &tail
	sailLogC("STREAM", "tool stream downloader: starting")
	if e = cmd.Start(); e != nil {
		sailLogC("STREAM", "tool stream downloader could not start: %v", e)
		return e
	}
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 4096), 1<<20)
	sc.Split(splitProgress)
	var last []string
	for sc.Scan() {
		line := sc.Text()
		if n, ok := parseStreamProgress(line); ok {
			a.mu.Lock()
			j.Done, j.Total, j.TotalEstimated, j.SpeedKnown, j.ETA = n, -1, false, false, -1
			j.VideoStage = "Downloading media stream"
			a.mu.Unlock()
		} else if t := strings.TrimSpace(line); t != "" {
			last = append(last, t)
			if len(last) > 12 {
				last = last[1:]
			}
		}
	}
	if e = cmd.Wait(); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sailLogC("STREAM", "tool stream downloader failed: %v | %s", e, redactStreamText(strings.Join(last, "\n")+tail.String()))
		return errors.New(friendlyStreamError(redactStreamText(strings.Join(last, "\n") + tail.String())))
	}
	return a.finishStreamOutput(ctx, rt, j, outDir, folder, finalFolder)
}

// finishStreamOutput takes the one file the stream tool produced in outDir, verifies it, and publishes it.
func (a *App) finishStreamOutput(ctx context.Context, rt *VideoToolRuntime, j *Job, outDir, folder, finalFolder string) error {
	entries, e := os.ReadDir(outDir)
	if e != nil {
		return e
	}
	produced := ""
	for _, en := range entries {
		if produced != "" || !en.Type().IsRegular() || strings.HasPrefix(en.Name(), ".") {
			return errors.New("The stream tool produced an unexpected result. Nothing was saved.")
		}
		produced = filepath.Join(outDir, en.Name())
	}
	if produced == "" {
		return errors.New("The stream tool finished without an output file. Nothing was saved.")
	}
	if ordinaryHandlePublish {
		a.mu.Lock()
		j.Name = freeFileName(finalFolder, filepath.Base(produced))
		j.TotalEstimated, j.SpeedKnown, j.ETA, j.VideoStage = false, false, -1, ""
		a.mu.Unlock()
		return a.publishProducedHandle(ctx, j, produced, filepath.Join(finalFolder, j.Name), func(f *os.File, seekable bool) error { return verifyStreamOutputHandle(ctx, rt, f, seekable) })
	}
	if e := verifyStreamOutput(ctx, rt, produced); e != nil {
		return e
	}
	final := filepath.Join(folder, filepath.Base(produced))
	if _, e := os.Lstat(final); e == nil {
		return errors.New("A file with this name already exists in the stream folder. Nothing was overwritten.")
	}
	if e := os.Rename(produced, final); e != nil {
		return e
	}
	st, e := os.Stat(final)
	if e != nil {
		return e
	}
	outName := freeFileName(finalFolder, filepath.Base(final))
	a.mu.Lock()
	j.Name = outName
	j.Done, j.Total, j.TotalEstimated, j.SpeedKnown, j.ETA, j.VideoStage = st.Size(), st.Size(), false, false, -1, ""
	a.mu.Unlock()
	if folder != finalFolder {
		return a.publishFile(ctx, j, final, filepath.Join(finalFolder, outName))
	}
	return nil
}

// verifyStreamOutput refuses output that does not play: it needs a readable audio or video stream with a known codec,
// a positive duration, and the first seconds must decode without errors. A non-empty file is not proof of success.
func verifyStreamOutput(ctx context.Context, rt *VideoToolRuntime, path string) error {
	return verifyStreamInput(ctx, rt, path, nil, nil)
}

// verifyStreamOutputHandle checks the bytes behind an already opened file, so the file that is verified is the file that
// gets published, whatever happens to its name. With seekable (Linux, and only when the caller confirmed the file is
// read-only for its owner) the tools reopen it through /dev/fd/3; otherwise they read the bytes from standard input.
func verifyStreamOutputHandle(ctx context.Context, rt *VideoToolRuntime, f *os.File, seekable bool) error {
	st, e := f.Stat()
	if e != nil {
		return errors.New("The downloaded stream could not be played back, so it was not saved.")
	}
	if seekable && verifyByName {
		return verifyStreamByHeldName(ctx, rt, f)
	}
	if runtime.GOOS == "linux" && seekable {
		// The tools reopen the very file behind this handle (seekable, so a trailing index works); no name is involved.
		ro, e := reopenReadOnly(f)
		if e != nil {
			return errors.New("The downloaded stream could not be played back, so it was not saved.")
		}
		defer ro.Close()
		return verifyStreamInput(ctx, rt, "/dev/fd/3", nil, ro)
	}
	return verifyStreamInput(ctx, rt, "pipe:0", func() io.Reader { return io.NewSectionReader(f, 0, st.Size()) }, nil)
}

// verifyByName makes a seekable check read the file by its name (the Windows route, on a held verification copy).
var verifyByName = runtime.GOOS != "linux"

// verifyStreamByHeldName reads the file behind f by its name. The caller holds f open without DELETE access and with
// write sharing denied, so the name cannot be repointed meanwhile; this still checks before and after that the name
// reaches the same file. Not verified on native Windows.
func verifyStreamByHeldName(ctx context.Context, rt *VideoToolRuntime, f *os.File) error {
	bad := errors.New("The downloaded stream could not be played back, so it was not saved.")
	same := func() bool {
		a, e1 := f.Stat()
		b, e2 := os.Stat(f.Name())
		return e1 == nil && e2 == nil && os.SameFile(a, b)
	}
	if !same() {
		return bad
	}
	if e := verifyStreamInput(ctx, rt, "file:"+f.Name(), nil, nil); e != nil {
		return e
	}
	if !same() {
		return bad
	}
	return nil
}

func verifyStreamInput(ctx context.Context, rt *VideoToolRuntime, input string, stdin func() io.Reader, extra *os.File) error {
	bad := errors.New("The downloaded stream could not be played back, so it was not saved.")
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	probe := exec.CommandContext(ctx, filepath.Join(rt.FFmpeg, "ffprobe"+ext), "-v", "error", "-show_entries", "stream=codec_type,codec_name:format=duration", "-of", "json", input)
	if stdin != nil {
		probe.Stdin = stdin()
	}
	if extra != nil {
		probe.ExtraFiles = []*os.File{extra}
	}
	configureVideoProcess(probe)
	out, e := probe.Output()
	if e != nil {
		return bad
	}
	var info struct {
		Streams []struct {
			Type string `json:"codec_type"`
			Name string `json:"codec_name"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if json.Unmarshal(out, &info) != nil {
		return bad
	}
	playable := false
	for _, s := range info.Streams {
		if (s.Type == "video" || s.Type == "audio") && s.Name != "" && s.Name != "unknown" {
			playable = true
		}
	}
	if d, e := strconv.ParseFloat(info.Format.Duration, 64); !playable || e != nil || d <= 0 {
		sailLogC("STREAM", "stream check: ffprobe found no playable stream (playable %v, duration %q)", playable, info.Format.Duration)
		return bad
	}
	dec := exec.CommandContext(ctx, filepath.Join(rt.FFmpeg, "ffmpeg"+ext), "-v", "error", "-xerror", "-t", "10", "-i", input, "-f", "null", "-")
	if stdin != nil {
		dec.Stdin = stdin()
	}
	if extra != nil {
		dec.ExtraFiles = []*os.File{extra}
	}
	configureVideoProcess(dec)
	if msg, e := dec.CombinedOutput(); e != nil || len(bytes.TrimSpace(msg)) > 0 {
		return bad
	}
	return nil
}

// releaseStreamStage ends an operation's stage folder. While the handle-bound route is on, nothing is removed by name:
// the finished output may be what a publish kept, so the whole folder stays and is listed. Otherwise the folder this
// operation created is removed as before.
func (a *App) releaseStreamStage(j *Job, stage string) {
	if !ordinaryHandlePublish {
		os.RemoveAll(stage)
		return
	}
	// Files already listed inside this folder are folded into the folder's single entry.
	a.mu.Lock()
	keep := j.Leftovers[:0:0]
	for _, l := range j.Leftovers {
		if l != stage && !strings.HasPrefix(l, stage+string(filepath.Separator)) {
			keep = append(keep, l)
		}
	}
	j.Leftovers = keep
	a.mu.Unlock()
	a.addLeftovers(j, stage)
}
