package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Subtitles from the web for the player. The user brings his own key for each service (SubSource, SubDL,
// OpenSubtitles); Sail ships none. Keys are stored sealed (Windows DPAPI) in the Sail data folder and are never
// sent back to the page. A search uses the video's file name only.

var (
	subSourceBase = "https://api.subsource.net/api/v1"
	subDLBase     = "https://api.subdl.com/api/v1"
	subDLDownload = "https://dl.subdl.com"
	openSubBase   = "https://api.opensubtitles.com/api/v1"
	subUserAgent  = "Sail v0.9.0"
)

const maxSubBytes = 5 << 20

// subMaxPages is how many result pages one service is asked for per language.
const subMaxPages = 5

type subKeys struct{ SubSource, SubDL, OpenSubtitles string }

var subServices = []string{"subsource", "subdl", "opensubtitles"}

func subKeysFile(dir string) string { return filepath.Join(dir, "subtitle-keys.dat") }

func loadSubKeys(dir string) subKeys {
	var k subKeys
	b, err := os.ReadFile(subKeysFile(dir))
	if err != nil {
		return k
	}
	if p, err := unprotectLocal(b); err == nil {
		_ = json.Unmarshal(p, &k)
	}
	return k
}

func saveSubKeys(dir string, k subKeys) error {
	b, _ := json.Marshal(k)
	sealed, err := protectLocal(b)
	if err != nil {
		return err
	}
	tmp := subKeysFile(dir) + ".tmp"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, subKeysFile(dir))
}

func (k subKeys) get(service string) string {
	switch service {
	case "subsource":
		return k.SubSource
	case "subdl":
		return k.SubDL
	case "opensubtitles":
		return k.OpenSubtitles
	}
	return ""
}

func (k *subKeys) set(service, v string) bool {
	switch service {
	case "subsource":
		k.SubSource = v
	case "subdl":
		k.SubDL = v
	case "opensubtitles":
		k.OpenSubtitles = v
	default:
		return false
	}
	return true
}

var subKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._\-]{8,200}$`)

// subLang holds the names each service uses for one language.
type subLang struct{ Code, SubSource, SubDL, OpenSub string }

var subLangs = []subLang{
	{"en", "english", "EN", "en"},
	{"ar", "arabic", "AR", "ar"},
	{"fa", "farsi_persian", "FA", "fa"},
	{"de", "german", "DE", "de"},
	{"es", "spanish", "ES", "es"},
	{"fr", "french", "FR", "fr"},
	{"pt", "portuguese", "PT", "pt-PT"},
	{"ru", "russian", "RU", "ru"},
	{"tr", "turkish", "TR", "tr"},
	{"it", "italian", "IT", "it"},
	{"hi", "hindi", "HI", "hi"},
	{"id", "indonesian", "ID", "id"},
}

func findSubLang(code string) subLang {
	for _, l := range subLangs {
		if l.Code == code {
			return l
		}
	}
	return subLangs[0]
}

func validSubLang(code string) bool {
	for _, l := range subLangs {
		if l.Code == code {
			return true
		}
	}
	return false
}

// subQuery is what a file name says about the video.
type subQuery struct {
	Title           string
	Year            int
	Season, Episode int
}

var (
	reSxxExx = regexp.MustCompile(`(?i)\bs(\d{1,2})[ ._-]?e(\d{1,3})\b`)
	reNxNN   = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{2,3})\b`)
	reYear   = regexp.MustCompile(`[ ._(\[]((?:19|20)\d{2})(?:[ ._)\]]|$)`)
	reJunk   = regexp.MustCompile(`(?i)\b(2160p|1080p|720p|480p|4k|uhd|bluray|blu-ray|brrip|bdrip|webrip|web-dl|webdl|web|hdtv|hdrip|dvdrip|x264|x265|h264|h265|hevc|av1|10bit|aac|ac3|dts|ddp?5?\.?1?|atmos|remux|proper|repack|extended|unrated|multi)\b`)
)

func parseSubQuery(file string) subQuery {
	name := path.Base(strings.ReplaceAll(file, "\\", "/"))
	name = strings.TrimSuffix(name, filepath.Ext(name))
	var q subQuery
	cut := len(name)
	if m := reSxxExx.FindStringSubmatchIndex(name); m != nil {
		q.Season, _ = strconv.Atoi(name[m[2]:m[3]])
		q.Episode, _ = strconv.Atoi(name[m[4]:m[5]])
		cut = m[0]
	} else if m := reNxNN.FindStringSubmatchIndex(name); m != nil {
		q.Season, _ = strconv.Atoi(name[m[2]:m[3]])
		q.Episode, _ = strconv.Atoi(name[m[4]:m[5]])
		cut = m[0]
	}
	if m := reYear.FindStringSubmatchIndex(name); m != nil && m[0] < cut {
		q.Year, _ = strconv.Atoi(name[m[2]:m[3]])
		cut = m[0]
	}
	title := name[:cut]
	if cut == len(name) {
		if m := reJunk.FindStringIndex(title); m != nil {
			title = title[:m[0]]
		}
	}
	title = strings.NewReplacer(".", " ", "_", " ", "-", " ", "[", " ", "]", " ", "(", " ", ")", " ").Replace(title)
	q.Title = strings.Join(strings.Fields(title), " ")
	return q
}

// subCand is one subtitle a service offers.
type subCand struct {
	Service string `json:"service"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Lang    string `json:"lang"`
	HI      bool   `json:"hi,omitempty"`
	score   int
}

var subHTTP = &http.Client{Timeout: 25 * time.Second}

func subGet(ctx context.Context, u string, hdr map[string]string, limit int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", subUserAgent)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := subHTTP.Do(req)
	if err != nil {
		return nil, 0, errSubUnreachable
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if int64(len(b)) > limit {
		return nil, resp.StatusCode, errors.New("The subtitle download is too large.")
	}
	return b, resp.StatusCode, nil
}

func subStatusErr(service string, code int) error {
	switch {
	case code == 401 || code == 403:
		return fmt.Errorf("%s did not accept the key. Check it in Settings.", service)
	case code == 429:
		return fmt.Errorf("%s says you used up the limit for now. Try again later.", service)
	case code >= 400:
		return fmt.Errorf("%s answered with an error (%d).", service, code)
	}
	return nil
}

// score ranks a candidate name against the file name: shared words count, so a matching release tag wins.
func subScore(file, cand string) int {
	words := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z') }) {
			if len(w) > 1 {
				m[w] = true
			}
		}
		return m
	}
	a, b := words(file), words(cand)
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return n
}

func searchSubSource(ctx context.Context, key string, q subQuery, lang subLang, file string) ([]subCand, error) {
	h := map[string]string{"X-API-Key": key}
	v := url.Values{"searchType": {"text"}, "q": {strings.ToLower(q.Title)}}
	if q.Season > 0 {
		v.Set("season", strconv.Itoa(q.Season))
	}
	b, code, err := subGet(ctx, subSourceBase+"/movies/search?"+v.Encode(), h, 2<<20)
	if err != nil {
		return nil, err
	}
	if e := subStatusErr("SubSource", code); e != nil {
		return nil, e
	}
	var ms struct {
		Data []struct {
			MovieID     json.Number `json:"movieId"`
			Title       string      `json:"title"`
			ReleaseYear json.Number `json:"releaseYear"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &ms) != nil {
		return nil, errors.New("SubSource sent an answer Sail could not read.")
	}
	id := ""
	for _, m := range ms.Data {
		if !strings.Contains(strings.ToLower(m.Title), strings.ToLower(q.Title)) {
			continue
		}
		if y, _ := m.ReleaseYear.Int64(); q.Year > 0 && y != 0 && int(y) != q.Year {
			continue
		}
		id = m.MovieID.String()
		break
	}
	if id == "" {
		return nil, nil
	}
	sv := url.Values{"language": {lang.SubSource}, "limit": {"100"}, "page": {"1"}, "movieId": {id}}
	if q.Season > 0 {
		sv.Set("seasonNumber", strconv.Itoa(q.Season))
		sv.Set("episodeNumber", strconv.Itoa(q.Episode))
	}
	b, code, err = subGet(ctx, subSourceBase+"/subtitles?"+sv.Encode(), h, 4<<20)
	if err != nil {
		return nil, err
	}
	if e := subStatusErr("SubSource", code); e != nil {
		return nil, e
	}
	var res struct {
		Data []struct {
			SubtitleID      json.Number     `json:"subtitleId"`
			Language        string          `json:"language"`
			ReleaseInfo     json.RawMessage `json:"releaseInfo"`
			HearingImpaired bool            `json:"hearingImpaired"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &res) != nil {
		return nil, errors.New("SubSource sent an answer Sail could not read.")
	}
	var out []subCand
	for _, d := range res.Data {
		name := ""
		var list []string
		if json.Unmarshal(d.ReleaseInfo, &list) == nil {
			name = strings.Join(list, ", ")
		} else {
			_ = json.Unmarshal(d.ReleaseInfo, &name)
		}
		if q.Season > 0 {
			// Keep the right episode or a season pack.
			if m := reSxxExx.FindStringSubmatch(name); m != nil {
				if s, _ := strconv.Atoi(m[1]); s != q.Season {
					continue
				}
				if e, _ := strconv.Atoi(m[2]); e != q.Episode {
					continue
				}
			}
		}
		out = append(out, subCand{Service: "subsource", ID: d.SubtitleID.String(), Name: name, Lang: lang.Code, HI: d.HearingImpaired, score: subScore(file, name)})
	}
	return out, nil
}

func searchSubDL(ctx context.Context, key string, q subQuery, lang subLang, file string) ([]subCand, error) {
	v := url.Values{"api_key": {key}, "film_name": {q.Title}, "languages": {lang.SubDL}, "subs_per_page": {"30"}}
	if q.Season > 0 {
		v.Set("type", "tv")
		v.Set("season_number", strconv.Itoa(q.Season))
		v.Set("episode_number", strconv.Itoa(q.Episode))
	} else {
		v.Set("type", "movie")
	}
	if q.Year > 0 {
		v.Set("year", strconv.Itoa(q.Year))
	}
	var out []subCand
	seen := map[string]bool{}
	for page := 1; page <= subMaxPages; page++ {
		v.Set("page", strconv.Itoa(page))
		b, code, err := subGet(ctx, subDLBase+"/subtitles?"+v.Encode(), nil, 4<<20)
		if err != nil {
			if page > 1 {
				break
			}
			return nil, err
		}
		if e := subStatusErr("SubDL", code); e != nil {
			if page > 1 {
				break
			}
			return nil, e
		}
		var res struct {
			Subtitles []struct {
				ReleaseName string `json:"release_name"`
				Name        string `json:"name"`
				Lang        string `json:"lang"`
				URL         string `json:"url"`
				HI          bool   `json:"hi"`
			} `json:"subtitles"`
		}
		if json.Unmarshal(b, &res) != nil {
			if page > 1 {
				break
			}
			return nil, errors.New("SubDL sent an answer Sail could not read.")
		}
		added := 0
		for _, s := range res.Subtitles {
			if seen[s.URL] {
				continue
			}
			seen[s.URL] = true
			added++
			if !strings.HasPrefix(s.URL, "/subtitle/") || strings.Contains(s.URL, "..") {
				continue
			}
			n := s.ReleaseName
			if n == "" {
				n = s.Name
			}
			out = append(out, subCand{Service: "subdl", ID: s.URL, Name: n, Lang: lang.Code, HI: s.HI, score: subScore(file, n)})
		}
		if added == 0 || len(res.Subtitles) < 30 {
			break
		}
	}
	sailLogC("SUBS", "SubDL %s: %d result(s)", lang.Code, len(out))
	return out, nil
}

func searchOpenSubtitles(ctx context.Context, key string, q subQuery, lang subLang, file string) ([]subCand, error) {
	v := url.Values{"query": {q.Title}, "languages": {lang.OpenSub}}
	if q.Season > 0 {
		v.Set("season_number", strconv.Itoa(q.Season))
		v.Set("episode_number", strconv.Itoa(q.Episode))
	}
	if q.Year > 0 && q.Season == 0 {
		v.Set("year", strconv.Itoa(q.Year))
	}
	var out []subCand
	seen := map[int64]bool{}
	for page := 1; page <= subMaxPages; page++ {
		v.Set("page", strconv.Itoa(page))
		b, code, err := subGet(ctx, openSubBase+"/subtitles?"+v.Encode(), map[string]string{"Api-Key": key}, 4<<20)
		if err != nil {
			if page > 1 {
				break
			}
			return nil, err
		}
		if e := subStatusErr("OpenSubtitles", code); e != nil {
			if page > 1 {
				break
			}
			return nil, e
		}
		var res struct {
			TotalPages int `json:"total_pages"`
			Data       []struct {
				Attributes struct {
					Release         string `json:"release"`
					HearingImpaired bool   `json:"hearing_impaired"`
					Files           []struct {
						FileID   int64  `json:"file_id"`
						FileName string `json:"file_name"`
					} `json:"files"`
				} `json:"attributes"`
			} `json:"data"`
		}
		if json.Unmarshal(b, &res) != nil {
			if page > 1 {
				break
			}
			return nil, errors.New("OpenSubtitles sent an answer Sail could not read.")
		}
		added := 0
		for _, d := range res.Data {
			if len(d.Attributes.Files) == 0 || seen[d.Attributes.Files[0].FileID] {
				continue
			}
			seen[d.Attributes.Files[0].FileID] = true
			added++
			n := d.Attributes.Release
			if n == "" {
				n = d.Attributes.Files[0].FileName
			}
			out = append(out, subCand{Service: "opensubtitles", ID: strconv.FormatInt(d.Attributes.Files[0].FileID, 10), Name: n, Lang: lang.Code, HI: d.Attributes.HearingImpaired, score: subScore(file, n)})
		}
		if added == 0 || page >= res.TotalPages {
			break
		}
	}
	sailLogC("SUBS", "OpenSubtitles %s: %d result(s)", lang.Code, len(out))
	return out, nil
}

// searchSubtitles asks every service that has a key. A service that fails is skipped; its message is returned only
// when no service gave anything, so one bad key does not hide good results from the others.
// searchSubtitles asks the providers for this video in one language. It is a variable so a test can answer
// instead of the network.
var searchSubtitles = func(ctx context.Context, keys subKeys, file, langCode string) ([]subCand, error) {
	q := parseSubQuery(file)
	if q.Title == "" {
		return nil, errors.New("Sail could not tell the title from the file name.")
	}
	lang := findSubLang(langCode)
	type fn func(context.Context, string, subQuery, subLang, string) ([]subCand, error)
	fns := map[string]fn{"subsource": searchSubSource, "subdl": searchSubDL, "opensubtitles": searchOpenSubtitles}
	var all []subCand
	var firstErr error
	have := false
	for _, s := range subServices {
		k := keys.get(s)
		if k == "" {
			continue
		}
		have = true
		c, err := fns[s](ctx, k, q, lang, file)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		all = append(all, c...)
	}
	if !have {
		return nil, errors.New("Add a subtitle key in Settings first.")
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].HI != all[j].HI {
			return !all[i].HI
		}
		return all[i].score > all[j].score
	})
	if len(all) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return all, nil
}

var subtitleExts = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".vtt": true, ".sub": true}

// pickSubtitleFile returns the subtitle inside a zip. In a season pack it takes the file for the wanted episode.
func pickSubtitleFile(zr *zip.Reader, q subQuery) (name string, data []byte, err error) {
	var best *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !subtitleExts[strings.ToLower(path.Ext(f.Name))] || f.UncompressedSize64 > maxSubBytes {
			continue
		}
		if q.Season > 0 {
			if m := reSxxExx.FindStringSubmatch(f.Name); m != nil {
				s, _ := strconv.Atoi(m[1])
				e, _ := strconv.Atoi(m[2])
				if s == q.Season && e == q.Episode {
					best = f
					break
				}
				continue
			}
		}
		if best == nil {
			best = f
		}
	}
	if best == nil {
		return "", nil, errors.New("There was no subtitle file in the download.")
	}
	rc, err := best.Open()
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()
	data, err = io.ReadAll(io.LimitReader(rc, maxSubBytes+1))
	if err != nil || len(data) > maxSubBytes {
		return "", nil, errors.New("The subtitle file is too large.")
	}
	return path.Base(best.Name), data, nil
}

func subFromArchiveOrText(b []byte, q subQuery) (string, []byte, error) {
	if len(b) > 4 && b[0] == 'P' && b[1] == 'K' {
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return "", nil, errors.New("The subtitle download could not be opened.")
		}
		return pickSubtitleFile(zr, q)
	}
	return "subtitle.srt", b, nil
}

// downloadSubtitle fetches one candidate and returns the subtitle file name and bytes.
func downloadSubtitle(ctx context.Context, keys subKeys, c subCand, file string) (string, []byte, error) {
	q := parseSubQuery(file)
	switch c.Service {
	case "subsource":
		b, code, err := subGet(ctx, subSourceBase+"/subtitles/"+url.PathEscape(c.ID)+"/download", map[string]string{"X-API-Key": keys.SubSource}, 8<<20)
		if err != nil {
			return "", nil, err
		}
		if e := subStatusErr("SubSource", code); e != nil {
			return "", nil, e
		}
		return subFromArchiveOrText(b, q)
	case "subdl":
		if !strings.HasPrefix(c.ID, "/subtitle/") || strings.Contains(c.ID, "..") {
			return "", nil, errors.New("Invalid subtitle")
		}
		b, code, err := subGet(ctx, subDLDownload+c.ID, nil, 8<<20)
		if err != nil {
			return "", nil, err
		}
		if e := subStatusErr("SubDL", code); e != nil {
			return "", nil, e
		}
		return subFromArchiveOrText(b, q)
	case "opensubtitles":
		fid, err := strconv.ParseInt(c.ID, 10, 64)
		if err != nil {
			return "", nil, errors.New("Invalid subtitle")
		}
		body, _ := json.Marshal(map[string]interface{}{"file_id": fid})
		req, _ := http.NewRequestWithContext(ctx, "POST", openSubBase+"/download", bytes.NewReader(body))
		req.Header.Set("User-Agent", subUserAgent)
		req.Header.Set("Api-Key", keys.OpenSubtitles)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, err := subHTTP.Do(req)
		if err != nil {
			return "", nil, errSubUnreachable
		}
		rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if e := subStatusErr("OpenSubtitles", resp.StatusCode); e != nil {
			if resp.StatusCode == 406 {
				return "", nil, errors.New("OpenSubtitles: the daily download limit is used up.")
			}
			return "", nil, e
		}
		var dl struct {
			Link     string `json:"link"`
			FileName string `json:"file_name"`
		}
		if json.Unmarshal(rb, &dl) != nil || !strings.HasPrefix(dl.Link, "https://") {
			return "", nil, errors.New("OpenSubtitles sent an answer Sail could not read.")
		}
		b, code, err := subGet(ctx, dl.Link, nil, maxSubBytes)
		if err != nil {
			return "", nil, err
		}
		if e := subStatusErr("OpenSubtitles", code); e != nil {
			return "", nil, e
		}
		name := path.Base(dl.FileName)
		if !subtitleExts[strings.ToLower(path.Ext(name))] {
			name = "subtitle.srt"
		}
		return name, b, nil
	}
	return "", nil, errors.New("Unknown subtitle service")
}

// subtitle cache: candidates found for the video that is playing, so the player's key can step through them.
type subSession struct {
	File  string
	Lang  string
	Cands []subCand
}

var subSessions struct {
	sync.Mutex
	m map[string]*subSession
}

func setSubSession(hash string, s *subSession) {
	subSessions.Lock()
	defer subSessions.Unlock()
	if subSessions.m == nil {
		subSessions.m = map[string]*subSession{}
	}
	subSessions.m[hash] = s
}

func getSubSession(hash string) *subSession {
	subSessions.Lock()
	defer subSessions.Unlock()
	return subSessions.m[hash]
}

func clearOldSubtitleFiles(dir string) {
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 14*24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// subtitleDir is where downloaded subtitles are kept for the player.
func (a *App) subtitleDir() string { return filepath.Join(a.dir, "subtitles") }

// fetchSubtitleFile returns the file for candidate k of the session. A subtitle downloaded before is served
// from the cache, so picking it again costs nothing and still works with no connection; only the first pick of a
// result asks the provider.
func (a *App) fetchSubtitleFile(ctx context.Context, hash string, k int) (string, error) {
	s := getSubSession(hash)
	if s == nil || k < 0 || k >= len(s.Cands) {
		return "", errors.New("no more subtitles")
	}
	c := s.Cands[k]
	dir := a.subtitleDir()
	base := safeHashPart(hash) + "-" + subFileKey(s.File) + "-" + subCandKey(c)
	if p := cachedSubtitle(dir, base); p != "" {
		return p, nil
	}
	name, data, err := downloadSubtitle(ctx, loadSubKeys(a.dir), c, s.File)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	clearOldSubtitleFiles(dir)
	ext := strings.ToLower(path.Ext(name))
	if !subtitleExts[ext] {
		ext = ".srt"
	}
	p := filepath.Join(dir, base+ext)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	return p, nil
}

// subCandKey names one result in the subtitle cache. It is built from the provider, the language and the
// result's own name, so the same subtitle found again by a later search is the same cache entry.
func subCandKey(c subCand) string {
	sum := sha256.Sum256([]byte(strings.ToLower(c.Service) + "|" + strings.ToLower(c.Lang) + "|" +
		strings.ToLower(strings.TrimSpace(c.Name))))
	return hex.EncodeToString(sum[:8])
}

// subFileKey separates one episode's cached subtitle from another's: the same result name found for two
// episodes of a pack is two different files, and one episode must never play the other's subtitle.
func subFileKey(file string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(file))))
	return hex.EncodeToString(sum[:4])
}

// cachedSubtitle returns the cached file for base, or "" when it is not there.
func cachedSubtitle(dir, base string) string {
	for ext := range subtitleExts {
		p := filepath.Join(dir, base+ext)
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p
		}
	}
	return ""
}

func safeHashPart(h string) string {
	if len(h) > 40 {
		h = h[:40]
	}
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' {
			return r
		}
		return -1
	}, h)
}

// torrentSubtitleHTTP serves route "subtitle-auto/<hash>/<n>/sub" for the player's subtitle key.
func (a *App) torrentSubtitleHTTP(w http.ResponseWriter, r *http.Request, route string) {
	parts := strings.Split(strings.TrimPrefix(route, "subtitle-auto/"), "/")
	if len(parts) != 3 || r.Method != "GET" {
		http.NotFound(w, r)
		return
	}
	k, err := strconv.Atoi(parts[1])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	p, err := a.fetchSubtitleFile(ctx, parts[0], k)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, f)
}

// errSubUnreachable is the providers' transport failure: nothing answered, so nothing is known about whether a
// subtitle exists. The panel says that plainly instead of leaving the column empty.
var errSubUnreachable = errors.New("The subtitle service could not be reached.")

// autoSub is one subtitle file Sail downloaded for the player.
type autoSub struct{ Path, Lang, Service string }

// subtitleCandidates asks every configured provider for this video in each of the user's languages and returns
// what they list. It downloads nothing: the panel lists these results and a file is fetched only when the user
// picks that row (see fetchSubtitleFile), so a search never spends a provider's download allowance. The note is
// "" (nothing to say), "none" (the services answered with nothing) or "error" (a search failed).
func (a *App) subtitleCandidates(hash, file string) (cands []subCand, note string) {
	a.mu.Lock()
	cfg := a.state.TorrentCfg
	a.mu.Unlock()
	keys := loadSubKeys(a.dir)
	if cfg.NoSubAuto || (keys == subKeys{}) {
		return nil, ""
	}
	lang := cfg.SubLang
	if !validSubLang(lang) {
		lang = "en"
	}
	langs := []string{lang}
	for _, l := range []string{cfg.SubLang2, cfg.SubLang3} {
		dup := false
		for _, have := range langs {
			dup = dup || have == l
		}
		if l != "" && validSubLang(l) && !dup {
			langs = append(langs, l)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var all []subCand
	var firstErr error
	for _, l := range langs {
		c, err := searchSubtitles(ctx, keys, file, l)
		if err != nil {
			sailLogC("SUBS", "subtitle search failed (language %s): %v", l, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		all = append(all, c...)
	}
	all = dedupeSubCands(all)
	if len(all) == 0 {
		if firstErr != nil {
			// A service that could not be reached is not the same answer as a service that found nothing, and
			// the panel says which one happened.
			if errors.Is(firstErr, errSubUnreachable) || strings.Contains(firstErr.Error(), "could not be reached") {
				sailLogC("SUBS", "the subtitle service could not be reached (languages %v)", langs)
				return nil, "unreachable"
			}
			return nil, "error"
		}
		sailLogC("SUBS", "the subtitle search found nothing (languages %v)", langs)
		return nil, "none"
	}
	setSubSession(hash, &subSession{File: file, Lang: lang, Cands: all})
	sailLogC("SUBS", "the subtitle search listed %d result(s) for %v; nothing downloaded", len(all), langs)
	return all, ""
}

// dedupeSubCands drops results Sail cannot name and repeats of one subtitle (same provider, same language, same
// name), so the panel shows one row per real result. The order is kept: full subtitles before hearing-impaired
// ones, best match first.
func dedupeSubCands(in []subCand) []subCand {
	out := make([]subCand, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, c := range in {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		c.Name = name
		k := subCandIdentity(c)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	return out
}

// subCandIdentity is what makes two results the same subtitle: the provider, the language and the result's name.
func subCandIdentity(c subCand) string {
	return strings.ToLower(c.Service) + "|" + strings.ToLower(c.Lang) + "|" + strings.ToLower(strings.TrimSpace(c.Name))
}

// subListPerSite is how many results one search asks a provider for; the panel scrolls through all of them.
const subListPerSite = 1000

// subLangsFromCfg lists the subtitle languages the user picked, as the player's subtitle panel shows them.
// The names must be display names ("Arabic"): the skin matches them against the track names it reads from
// mpv and against the online results, which are grouped by the same names.
func subLangsFromCfg(cfg TorrentSettings) []string {
	lang := cfg.SubLang
	if !validSubLang(lang) {
		lang = "en"
	}
	codes := []string{lang}
	for _, l := range []string{cfg.SubLang2, cfg.SubLang3} {
		dup := false
		for _, have := range codes {
			dup = dup || have == l
		}
		if l != "" && validSubLang(l) && !dup {
			codes = append(codes, l)
		}
	}
	langs := make([]string, 0, len(codes))
	for _, c := range codes {
		if d := subLangDisplay[c]; d != "" {
			langs = append(langs, d)
		}
	}
	return langs
}

// refreshSubtitleList runs the search again and appends every result the session does not hold yet. The
// list only grows, so the numbers the player already uses stay valid. It returns how many rows were added.
func (a *App) refreshSubtitleList(hash, file string, langs []string) int {
	keys := loadSubKeys(a.dir)
	ss := getSubSession(hash)
	if ss == nil || keys == (subKeys{}) {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var fresh []subCand
	for _, l := range langs {
		c, err := searchSubtitles(ctx, keys, file, l)
		if err != nil {
			continue
		}
		fresh = append(fresh, c...)
	}
	subSessions.Lock()
	defer subSessions.Unlock()
	have := map[string]bool{}
	for _, x := range ss.Cands {
		have[subCandIdentity(x)] = true
	}
	n := 0
	for _, x := range dedupeSubCands(fresh) {
		k := subCandIdentity(x)
		if !have[k] {
			ss.Cands = append(ss.Cands, x)
			have[k] = true
			n++
		}
	}
	return n
}

func subOnlineFromSession(ss *subSession) map[string][]mpvSubOnline {
	online := map[string][]mpvSubOnline{}
	for k, c := range ss.Cands {
		d := subLangDisplay[strings.ToLower(c.Lang)]
		if d == "" {
			d = c.Lang
		}
		note := c.Service
		if c.HI {
			note += " · Hearing impaired"
		}
		// A result whose name carries no episode is for the whole season. It stays in the list, but it says so,
		// and Sail never applies one of those by itself.
		if _, _, ok := episodeMarker(path.Base(c.Name)); !ok {
			note += " · Season pack, not this episode"
		}
		fmtExt := strings.ToUpper(strings.TrimPrefix(strings.ToLower(path.Ext(c.Name)), "."))
		if fmtExt == "" {
			fmtExt = "SRT"
		}
		online[d] = append(online[d], mpvSubOnline{Name: c.Name, Note: note, Fmt: fmtExt, ID: k})
	}
	return online
}

// streamSubtitlesLive keeps the player's subtitle files current while a stream is open.
func (a *App) streamSubtitlesLive(hash, file string, langs []string, files []mpvSubFile) {
	cands, note := a.subtitleCandidates(hash, file)
	var online map[string][]mpvSubOnline
	if ss := getSubSession(hash); ss != nil {
		online = subOnlineFromSession(ss)
		cands = ss.Cands
	}
	dir := mpvPlayerDir()
	_ = writeMpvSubsFileNote(dir, langs, files, online, note)
	writeMpvSubList(dir, cands, nil)
	// The skin read the panel once when it loaded; the results arrive after that, so it is told to read again.
	playerCommandFn("script-message", "sail-subs")
}
