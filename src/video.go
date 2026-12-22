package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type VideoInfo struct {
	VideoFormatInfo
	Title    string            `json:"title"`
	AgeLimit int               `json:"age_limit"`
	IsLive   bool              `json:"is_live"`
	Formats  []VideoFormatInfo `json:"formats"`
}

func toolPath(name string) string {
	exe, _ := os.Executable()
	if root := os.Getenv("SAIL_VIDEO_TOOLS"); root != "" {
		return filepath.Join(root, name)
	}
	if b, e := os.ReadFile(filepath.Join(filepath.Dir(exe), "tools.path")); e == nil {
		root := strings.TrimSpace(string(b))
		if filepath.IsAbs(root) {
			return filepath.Join(root, name)
		}
	}
	return filepath.Join(filepath.Dir(exe), "tools", name)
}
func ytBinary() string {
	if runtime.GOOS == "windows" {
		return toolPath("yt-dlp.exe")
	}
	return toolPath("yt-dlp")
}
func videoArgs() []string {
	js := "deno:" + toolPath("deno.exe")
	if runtime.GOOS != "windows" {
		js = "node:/usr/bin/node"
	}
	return videoArgsForRuntime(js, toolPath("."))
}
func videoArgsForRuntime(js, ffmpeg string) []string {
	return []string{"--ignore-config", "--no-plugin-dirs", "--downloader", "m3u8:native", "--downloader", "dash:native", "--postprocessor-args", "ffmpeg:-protocol_whitelist file,pipe", "--no-playlist", "--no-exec", "--no-update", "--no-warnings", "--encoding", "utf-8", "--js-runtimes", js, "--ffmpeg-location", ffmpeg, "--no-allow-unplayable-formats", "--socket-timeout", "20", "--retries", "2", "--abort-on-unavailable-fragments"}
}
func (a *App) videoAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Sail") != "1" {
		http.Error(w, "Forbidden", 403)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+a.host && !strings.HasPrefix(o, "chrome-extension://") && !strings.HasPrefix(o, "moz-extension://") {
		http.Error(w, "Forbidden", 403)
		return
	}
	a.mu.Lock()
	quotaError := a.downloadQuotaExternalToolError()
	if strings.HasSuffix(r.URL.Path, "stream-add") && a.downloadQuotaCommitError == nil {
		quotaError = nil // stream jobs are counted by the quota (gateway), unlike the other video tools
	}
	if quotaError == nil {
		a.quotaExternalOperations++
	}
	a.mu.Unlock()
	if quotaError != nil {
		http.Error(w, quotaError.Error(), 400)
		return
	}
	defer func() { a.mu.Lock(); a.quotaExternalOperations--; a.mu.Unlock() }()
	var q struct {
		URL        string
		Inspection string
		ChoiceID   string
		Height     int
		Name       string
		AudioOnly  bool
		VideoStart string
		VideoEnd   string
		// View is the quality window asking for the format list, when there is one. It lets a failed
		// inspection free exactly the candidate that window was showing (see clearPendingVideoFailed).
		View string
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if e := json.NewDecoder(r.Body).Decode(&q); e != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	q.URL = strings.TrimSpace(q.URL)
	if e := validateURL(q.URL); e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if strings.HasSuffix(r.URL.Path, "stream-add") {
		a.streamAdd(w, q.URL, q.Name)
		return
	}
	rt, runtimeErr := a.videoToolRuntime()
	if runtimeErr != nil {
		http.Error(w, "Some video tools are missing or damaged. Press Download tools in the banner or in External tools to repair them.", 400)
		return
	}
	defer rt.release()
	if _, e := os.Stat(rt.YT); e != nil {
		http.Error(w, "Video tools are not installed. Open External tools and download them.", 400)
		return
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{"deno.exe", "ffmpeg.exe", "ffprobe.exe"} {
			if _, e := os.Stat(func() string {
				if name == "deno.exe" {
					return rt.Deno
				}
				return filepath.Join(rt.FFmpeg, name)
			}()); e != nil {
				http.Error(w, "Video tool missing: "+name+". Open External tools and download them.", 400)
				return
			}
		}
	}
	if strings.HasSuffix(r.URL.Path, "video-info") {
		ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
		defer cancel()
		args := append(rt.args(), "--skip-download", "--dump-single-json", "--", q.URL)
		cmd := exec.CommandContext(ctx, rt.YT, args...)
		configureVideoProcess(cmd)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		sailLogC("VIDEO", "tool yt-dlp: reading video information for %s", q.URL)
		out, e := cmd.Output()
		if e != nil {
			msg := stderr.String()
			if len(msg) > 1800 {
				msg = msg[len(msg)-1800:]
			}
			sailLogC("VIDEO", "tool yt-dlp video information failed: %v | %s", e, msg)
			a.clearPendingVideoFailed(q.View, q.URL)
			http.Error(w, friendlyVideoError(msg), 400)
			return
		}
		var info VideoInfo
		if e = json.Unmarshal(out, &info); e != nil {
			a.clearPendingVideoFailed(q.View, q.URL)
			http.Error(w, "Invalid media metadata", 400)
			return
		}
		if reason := unsupportedVideoMetadata(info); reason != "" {
			a.clearPendingVideoFailed(q.View, q.URL)
			http.Error(w, reason, 400)
			return
		}
		choices, e := buildVideoChoices(info)
		if e != nil {
			// No playable formats at all (empty format list): same dead candidate as an unsupported site.
			a.clearPendingVideoFailed(q.View, q.URL)
			http.Error(w, e.Error(), 400)
			return
		}
		inspection := cacheVideoInspection(a, q.URL, choices)
		jsonOut(w, map[string]interface{}{"title": info.Title, "choices": choices, "inspection": inspection, "inspectedURL": q.URL})
		return
	}
	acceptance := "video-choice:" + q.Inspection + ":" + q.ChoiceID
	// A successful persisted acceptance is idempotent even after inspection cache expiry.
	a.mu.Lock()
	for _, existing := range a.state.Jobs {
		if existing.RequestID == acceptance && existing.URL == q.URL {
			a.clearPendingVideoURL(q.URL)
			jsonOut(w, map[string]string{"id": existing.ID})
			a.mu.Unlock()
			return
		}
	}
	a.mu.Unlock()
	secStart, secEnd, secErr := normalizeSection(q.VideoStart, q.VideoEnd)
	if secErr != nil {
		http.Error(w, secErr.Error(), 400)
		return
	}
	choice, e := inspectChoice(a, q.URL, q.Inspection, q.ChoiceID)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// Recheck under the mutation lock for simultaneous identical requests.
	for _, existing := range a.state.Jobs {
		if existing.RequestID == acceptance && existing.URL == q.URL {
			a.clearPendingVideoURL(q.URL)
			jsonOut(w, map[string]string{"id": existing.ID})
			return
		}
	}
	outputExt := choice.Ext
	if choice.AudioOnly {
		outputExt = "mp3"
	} else if len(choice.FormatIDs) > 1 {
		outputExt = "mkv"
	}
	j := &Job{VideoOutputExt: outputExt, RequestID: acceptance, VideoFormat: choice.Format, VideoFormatIDs: choice.FormatIDs, VideoChoiceLabel: choice.Label, VideoEstimate: choice.EstSize, VideoAudioKnown: choice.HasAudio, ID: randomID(8), URL: q.URL, Name: choice.Label, Status: "pending", QueueID: "main", Decision: "awaiting", Folder: a.nextDownloadFolder(), Total: -1, Source: "yt-dlp video", VideoHeight: choice.Height, AudioOnly: choice.AudioOnly, VideoName: videoBaseName(q.Name), VideoStart: secStart, VideoEnd: secEnd, IsVideo: true, ETA: -1}
	j.TempFolder = a.state.TemporaryFolder
	a.suggestJobCategory(j, true)
	a.state.Jobs = append(a.state.Jobs, j)
	if e := a.save(); e != nil {
		a.state.Jobs = a.state.Jobs[:len(a.state.Jobs)-1]
		http.Error(w, e.Error(), 400)
		return
	}
	a.clearPendingVideoURL(q.URL)
	jsonOut(w, map[string]string{"id": j.ID})
}
func (a *App) videoDownload(ctx context.Context, j *Job) error {
	rt, e := a.videoToolRuntime()
	if e != nil {
		return errors.New("Some video tools are missing or damaged. Press Download tools in the banner or in External tools to repair them.")
	}
	defer rt.release()
	a.mu.Lock()
	finalFolder := a.jobFolder(j)
	folder := a.videoWorkFolder(j)
	limit := a.jobSpeedLimit(j)
	referrer := j.Referrer
	a.mu.Unlock()
	if e := os.MkdirAll(folder, 0700); e != nil {
		return e
	}
	if j.AudioOnly {
		a.mu.Lock()
		j.Source = "yt-dlp MP3"
		a.mu.Unlock()
	}
	if j.VideoFormat == "" || len(j.VideoFormatIDs) == 0 {
		return errors.New("Inspect this URL again before choosing a format.")
	}
	// Source state may change while a reviewed job is queued or scheduled.
	current, e := extractVideoInfoWithRuntime(ctx, j.URL, rt, referrer)
	if e != nil {
		return e
	}
	if e = verifySelectedFormats(current, j.VideoFormatIDs); e != nil {
		return e
	}
	format := j.VideoFormat
	template := "%(title).120B.%(ext)s"
	if j.VideoName != "" {
		template = strings.ReplaceAll(j.VideoName, "%", "%%") + ".%(ext)s"
	}
	template = strings.TrimSuffix(template, ".%(ext)s") + strings.ReplaceAll(sectionSuffix(j.VideoStart, j.VideoEnd), "%", "%%") + ".%(ext)s"
	args := append(videoReferrerArgs(rt.args(), referrer), "--newline", "--progress", "--windows-filenames", "--no-overwrites", "--concurrent-fragments", "4", "--format", format, "--merge-output-format", "mkv", "--paths", folder, "--output", template, "--print", "after_move:SAIL_FILE_JSON:%(filepath)j", "--print-to-file", "after_move:%(filepath)j", filepath.Join(folder, ".sail-output.jsonl"), "--progress-template", "download:SAIL_PROGRESS:%(progress)j")
	if j.AudioOnly {
		args = append(args, "--extract-audio", "--audio-format", "mp3", "--audio-quality", "2")
	}
	if arg := sectionArg(j.VideoStart, j.VideoEnd); arg != "" {
		args = append(args, "--download-sections", arg)
	}
	if limit > 0 {
		args = append(args, "--limit-rate", strconv.FormatInt(limit, 10))
	}
	if sponsorBlockEnabled.Load() {
		args = append(args, "--sponsorblock-remove", "sponsor,selfpromo,interaction")
	}
	args = append(args, "--", j.URL)
	cmd := exec.CommandContext(ctx, rt.YT, args...)
	configureVideoProcess(cmd)
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	sailLogC("VIDEO", "tool yt-dlp: download starting for %s", j.URL)
	if e = cmd.Start(); e != nil {
		sailLogC("VIDEO", "tool yt-dlp could not start: %v", e)
		return e
	}
	scanner := bufio.NewScanner(pipe)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	final := ""
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "SAIL_PROGRESS:") {
			a.applyVideoProgress(j, strings.TrimPrefix(line, "SAIL_PROGRESS:"))
		}

		if strings.HasPrefix(line, "SAIL_FILE_JSON:") {
			var path string
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "SAIL_FILE_JSON:")), &path) == nil {
				final = path
			}
		}
	}
	e = cmd.Wait()
	if e != nil {
		if ctx.Err() != nil {
			// Pause or cancel stops the tool, which then exits with status 1 and no message. That is not a failure.
			sailLogC("VIDEO", "tool yt-dlp: stopped on request")
			return ctx.Err()
		}
		msg := stderr.String()
		if strings.TrimSpace(msg) == "" {
			msg = "The video tool stopped without giving a reason (" + e.Error() + ")."
			sailLogC("VIDEO", "tool yt-dlp download failed: %v | no message on stderr", e)
			return errors.New(msg)
		}
		if len(msg) > 1800 {
			msg = msg[len(msg)-1800:]
		}
		sailLogC("VIDEO", "tool yt-dlp download failed: %v | %s", e, msg)
		return errors.New(friendlyVideoError(msg))
	}
	return a.finishVideoOutput(ctx, j, folder, finalFolder, final, rt)
}

const videoCheckCopyFailed = "The downloaded video could not be checked because a working copy could not be made. The file was kept where it is and was not changed."

const videoChangedInPlace = "The downloaded video changed while it was being checked. The file was kept where it is and was not changed by Sail."

// noTempVideoCheckError names what really went wrong. Cancellation and deadline errors pass through untouched.
func noTempVideoCheckError(ctx context.Context, ve error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(ve, context.Canceled) || errors.Is(ve, context.DeadlineExceeded) {
		return ve
	}
	switch ve.Error() {
	case workingCopyFailed:
		return errors.New(videoCheckCopyFailed)
	case toolOutputChangedMessage:
		return errors.New(videoChangedInPlace)
	}
	return errors.New(videoUnplayableInPlace)
}

const videoUnplayableInPlace = "The downloaded video could not be played back to check it. The file was kept where it is and was not changed."

// videoVerifier returns the playback check for a produced video, or nil when no tool runtime is available.
func videoVerifier(ctx context.Context, rt *VideoToolRuntime) func(*os.File, bool) error {
	if rt == nil {
		return nil
	}
	return func(f *os.File, seekable bool) error { return verifyStreamOutputHandle(ctx, rt, f, seekable) }
}

// finishVideoOutput confirms the reported output file and publishes it. final is the path the tool reported.
func (a *App) finishVideoOutput(ctx context.Context, j *Job, folder, finalFolder, final string, rt *VideoToolRuntime) error {
	if data, e := os.ReadFile(filepath.Join(folder, ".sail-output.jsonl")); e == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var path string
			if json.Unmarshal([]byte(line), &path) == nil {
				final = path
			}
		}
	}
	if final == "" {
		return errors.New("video process exited without a confirmed output file; preserve the Video folder for inspection")
	}
	clean := filepath.Clean(final)
	rel, e := filepath.Rel(folder, clean)
	if e != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return errors.New("output path escaped video folder")
	}
	if ordinaryHandlePublish && folder == finalFolder {
		// The output stays where it is, so it is judged on a no-follow open: a link is never accepted as the finished video.
		f, oe := openOutputForCheck(clean)
		if oe != nil {
			return fmt.Errorf("The reported video is not a regular file: %w; preserve the Video folder for inspection", oe)
		}
		// Played back through the same handle. Nothing is published, so nothing is removed or changed: on a failure the
		// file stays where it is and the job reports it.
		if rt != nil {
			var ve error
			if verifyByCopy {
				// Windows: the tools read a separate held copy so a trailing-index file can be checked; the file itself is only read.
				sum, _, de := handleDigest(ctx, f)
				if de != nil {
					ve = de
				} else {
					ve = a.verifyThroughHeldCopy(ctx, j, f, sum, clean, videoVerifier(ctx, rt))
				}
			} else {
				ve = verifyStreamOutputHandle(ctx, rt, f, runtime.GOOS == "linux")
			}
			if ve != nil {
				f.Close()
				return noTempVideoCheckError(ctx, ve)
			}
		}
		f.Close()
	}
	st, e := os.Stat(clean)
	if e != nil || st.Size() == 0 {
		if e != nil {
			return fmt.Errorf("cannot access reported final video path: %w; preserve the Video folder, do not re-download yet", e)
		}
		return errors.New("reported final video is empty; preserve the Video folder for inspection")
	}
	outName := freeFileName(finalFolder, filepath.Base(clean))
	if ordinaryHandlePublish && folder != finalFolder {
		a.mu.Lock()
		j.Name = outName
		j.TotalEstimated, j.SpeedKnown, j.ETA, j.VideoStage = false, false, -1, ""
		a.mu.Unlock()
		return a.publishProducedHandle(ctx, j, clean, filepath.Join(finalFolder, outName), videoVerifier(ctx, rt))
	}
	a.mu.Lock()
	j.Name = outName
	j.Done = st.Size()
	j.Total = st.Size()
	j.TotalEstimated = false
	j.SpeedKnown = false
	j.ETA = -1
	j.VideoStage = ""
	a.mu.Unlock()
	if folder != finalFolder {
		if e := a.publishFile(ctx, j, clean, filepath.Join(finalFolder, outName)); e != nil {
			return e
		}
		// The work folder only held this download's working files.
		os.RemoveAll(folder)
	}
	return nil
}

func number(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, e := n.Float64()
		return f, e == nil
	case string:
		f, e := strconv.ParseFloat(n, 64)
		return f, e == nil
	}
	return 0, false
}
func (a *App) applyVideoProgress(j *Job, line string) {
	var p struct {
		Status     string      `json:"status"`
		Downloaded interface{} `json:"downloaded_bytes"`
		Total      interface{} `json:"total_bytes"`
		Estimate   interface{} `json:"total_bytes_estimate"`
		Speed      interface{} `json:"speed"`
		ETA        interface{} `json:"eta"`
		Info       struct {
			ID    string `json:"format_id"`
			Video string `json:"vcodec"`
			Audio string `json:"acodec"`
		} `json:"info_dict"`
	}
	if json.Unmarshal([]byte(line), &p) != nil {
		return
	}
	done, ok := number(p.Downloaded)
	if !ok || done < 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	j.Done = int64(done)
	j.Total = -1
	j.TotalEstimated = false
	if total, ok := number(p.Total); ok && total > 0 {
		j.Total = int64(total)
	} else if total, ok := number(p.Estimate); ok && total > 0 {
		j.Total = int64(total)
		j.TotalEstimated = true
	}
	speed, known := number(p.Speed)
	j.SpeedKnown = known && speed >= 0
	j.Speed = int64(speed)
	j.ETA = -1
	if eta, ok := number(p.ETA); ok && eta >= 0 {
		j.ETA = int64(eta)
	}
	stage := "Downloading media stream"
	if p.Info.Video == "none" {
		stage = "Downloading audio"
	} else if p.Info.Audio == "none" {
		stage = "Downloading video"
	}
	if p.Info.ID != "" {
		stage += " · " + p.Info.ID
	}
	if p.Status == "finished" {
		stage = "Stream complete. Downloading remaining streams or merging"
		j.SpeedKnown = false
		j.ETA = -1
	}
	j.VideoStage = stage
}

func friendlyVideoError(msg string) string {
	s := strings.ToLower(msg)
	switch {
	case strings.Contains(s, "not a bot") || strings.Contains(s, "sign in to confirm"):
		return "The source requires sign-in or human verification. No confirmed downloadable video was found. Do not retry automatically."
	case strings.Contains(s, "unsupported url"):
		return "This site is not supported by the video tool. If the link is a direct file, add it as a normal download instead."
	case strings.Contains(s, "429") || strings.Contains(s, "too many requests"):
		return "The source is rate-limiting downloads (HTTP 429). Wait a while and retry; partial data is kept."
	case strings.Contains(s, "private video") || strings.Contains(s, "not available") || strings.Contains(s, "unavailable"):
		return "The video is unavailable to the tool or requires access. No download has been confirmed."
	case strings.Contains(s, "ffmpeg") || strings.Contains(s, "ffprobe"):
		return "The media merge or inspection tool could not run. Keep existing files and check the video tools."
	case strings.Contains(s, "403"):
		return "The source denied access (HTTP 403). Keep partial data and do not retry automatically."
	case strings.Contains(s, "timed out") || strings.Contains(s, "timeout"):
		return "The source connection timed out. The result is incomplete. You may retry later."
	case strings.Contains(s, "age-restricted") || strings.Contains(s, "age restricted") || strings.Contains(s, "age restriction") || strings.Contains(s, "age limit") || strings.Contains(s, "age-limit") || strings.Contains(s, "age_limit") || strings.Contains(s, "confirm your age") || strings.Contains(s, "inappropriate for children"):
		return "The video is unavailable to the tool or requires access. No download has been confirmed."
	default:
		return "The video could not be extracted or fully downloaded. Keep existing files. Try a supported public source. Never share the private local connection link."
	}
}

// User-visible base name, never a destination path or extension directive.
func videoBaseName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, ext := range []string{".mp3", ".mp4", ".mkv", ".webm", ".m4a"} {
		if strings.HasSuffix(strings.ToLower(s), ext) {
			s = s[:len(s)-len(ext)]
			break
		}
	}
	return safeName(s)
}

func unsupportedVideoMetadata(info VideoInfo) string {

	if info.IsLive {
		return "Live streams are not supported in this version."
	}
	return ""
}

func extractVideoInfo(parent context.Context, raw string) (VideoInfo, error) {
	return extractVideoInfoWithRuntime(parent, raw, &VideoToolRuntime{YT: ytBinary(), Deno: toolPath("deno.exe"), FFmpeg: toolPath(".")})
}

// Reading a page through the video tool takes several seconds. The same address read again within ten minutes (the
// quality list, then the download check) reuses the first answer. Failures are never kept. Reads of one address are
// queued so two requests do not run the tool twice.
var videoInfoCache = struct {
	sync.Mutex
	locks map[string]*sync.Mutex
	items map[string]cachedVideoInfo
}{locks: map[string]*sync.Mutex{}, items: map[string]cachedVideoInfo{}}

type cachedVideoInfo struct {
	info VideoInfo
	at   time.Time
}

func extractVideoInfoWithRuntime(parent context.Context, raw string, rt *VideoToolRuntime, referrers ...string) (VideoInfo, error) {
	referrer := ""
	if len(referrers) > 0 {
		referrer = referrers[0]
	}
	key := raw + "\n" + referrer
	videoInfoCache.Lock()
	lock := videoInfoCache.locks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		videoInfoCache.locks[key] = lock
	}
	videoInfoCache.Unlock()
	lock.Lock()
	defer lock.Unlock()
	videoInfoCache.Lock()
	for k, v := range videoInfoCache.items {
		if time.Since(v.at) > 10*time.Minute {
			delete(videoInfoCache.items, k)
			delete(videoInfoCache.locks, k)
		}
	}
	if c, ok := videoInfoCache.items[key]; ok {
		videoInfoCache.Unlock()
		sailLogC("VIDEO", "tool yt-dlp: video information for this address was read %d s ago, reusing it", int(time.Since(c.at).Seconds()))
		return c.info, nil
	}
	videoInfoCache.Unlock()
	started := time.Now()
	info, e := readVideoInfo(parent, raw, rt, referrer)
	if e == nil {
		sailLogC("VIDEO", "tool yt-dlp: video information read in %d ms", time.Since(started).Milliseconds())
		videoInfoCache.Lock()
		videoInfoCache.items[key] = cachedVideoInfo{info: info, at: time.Now()}
		videoInfoCache.Unlock()
	}
	return info, e
}

func readVideoInfo(parent context.Context, raw string, rt *VideoToolRuntime, referrer string) (VideoInfo, error) {
	ctx, cancel := context.WithTimeout(parent, 75*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, rt.YT, append(videoReferrerArgs(rt.args(), referrer), "--skip-download", "--dump-single-json", "--", raw)...)
	configureVideoProcess(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, e := cmd.Output()
	if e != nil {
		sailLogC("VIDEO", "tool yt-dlp video information failed: %v | %s", e, stderr.String())
		return VideoInfo{}, errors.New(friendlyVideoError(stderr.String()))
	}
	var info VideoInfo
	if e = json.Unmarshal(out, &info); e != nil {
		return VideoInfo{}, errors.New("Invalid media metadata")
	}
	return info, nil
}

// Referrers remain an explicit per-job choice, never cookies or browser credentials.
func videoReferrerArgs(args []string, referrer string) []string {
	if referrer != "" && validateURL(referrer) == nil {
		return append(args, "--referer", referrer)
	}
	return args
}
