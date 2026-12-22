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
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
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

// subLangMatches verifies a provider's own language field against the language that was asked
// for. Providers are queried per language but do not always honour it, and a wrong-language row
// filed under the user's language is worse than no row. An empty field cannot be verified and
// is kept (some answers omit it); a named different language is dropped. Spellings differ per
// service ("arabic", "AR", "ara", "Arabic", "pt-PT"), so every known spelling of the wanted
// language counts. Portuguese is the exception: Sail asks OpenSubtitles for pt-PT only, so a
// pt-BR answer is a different subtitle, not a match.
func subLangMatches(returned string, lang subLang) bool {
	r := strings.ToLower(strings.TrimSpace(returned))
	if r == "" {
		return true
	}
	r = strings.ReplaceAll(r, "_", "-")
	if lang.Code == "pt" && strings.HasPrefix(r, "pt-") {
		return r == "pt-pt"
	}
	accepted := map[string]bool{
		lang.Code: true, strings.ToLower(lang.SubSource): true,
		strings.ToLower(lang.SubDL): true, strings.ToLower(lang.OpenSub): true,
	}
	if d := subLangDisplay[lang.Code]; d != "" {
		accepted[strings.ToLower(d)] = true
		for alias, disp := range subLangDisplay {
			if disp == d {
				accepted[alias] = true
			}
		}
	}
	if accepted[r] {
		return true
	}
	// A regional variant of the wanted language ("en-us", "es-419") is still that language.
	if i := strings.Index(r, "-"); i > 0 && accepted[r[:i]] {
		return true
	}
	return false
}

// score ranks a candidate name against the file name: shared words count, so a matching release tag wins.
// Words are Unicode letters/digits, so an Arabic (or any non-Latin) release name scores instead of
// always ranking last at zero.
func subScore(file, cand string) int {
	words := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}) {
			if utf8.RuneCountInString(w) > 1 {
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
		if !subLangMatches(d.Language, lang) {
			continue // the service answered in another language than the one asked for
		}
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
			Status    *bool  `json:"status"`
			Error     string `json:"error"`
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
		// SubDL answers HTTP 200 with status:false for a wrong key. That is an error, not "no
		// results": only the key check used to look at status, so a bad key showed an empty panel.
		if res.Status != nil && !*res.Status {
			if page > 1 {
				break
			}
			e := strings.ToLower(res.Error)
			if strings.Contains(e, "key") || strings.Contains(e, "auth") || strings.Contains(e, "token") || strings.Contains(e, "unauthor") {
				return nil, errors.New("SubDL did not accept the key. Check it in Settings.")
			}
			if strings.Contains(e, "can't find") || strings.Contains(e, "not found") || strings.Contains(e, "no subtitle") {
				return nil, nil // SubDL simply does not know this title: no results, not a failure
			}
			if res.Error != "" {
				return nil, fmt.Errorf("SubDL answered with an error: %s", res.Error)
			}
			return nil, errors.New("SubDL answered with an error.")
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
			if !subLangMatches(s.Lang, lang) {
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
					Language        string `json:"language"`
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
			if !subLangMatches(d.Attributes.Language, lang) {
				continue
			}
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

// subServiceDeadline bounds one service's whole search (all its pages) for one language. The
// services and the languages are asked in parallel, each under its own deadline, so one slow
// provider can no longer eat the shared budget and silently starve the rest. A variable so a
// test can shrink it.
var subServiceDeadline = 20 * time.Second

// searchSubtitles asks every service that has a key, in parallel. A service that fails is skipped; its message
// is returned only when no service gave anything, so one bad key does not hide good results from the others.
// Results keep service order, so the panel order does not depend on who answered first.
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
	type result struct {
		cands []subCand
		err   error
	}
	results := make([]result, len(subServices))
	var wg sync.WaitGroup
	have := false
	for i, s := range subServices {
		k := keys.get(s)
		if k == "" {
			continue
		}
		have = true
		wg.Add(1)
		go func(i int, s, k string) {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(ctx, subServiceDeadline)
			defer cancel()
			c, err := fns[s](sctx, k, q, lang, file)
			results[i] = result{c, err}
		}(i, s, k)
	}
	wg.Wait()
	var all []subCand
	var firstErr error
	for _, r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		all = append(all, r.cands...)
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

// subtitleTextUTF8 returns the subtitle as UTF-8 text. UTF-16 (either byte order, with BOM) is
// decoded; bytes that are not valid UTF-8 are read in the legacy Windows code page of the
// subtitle's language — Windows-1256 for Arabic/Farsi, the encoding most legacy Arabic SRTs are
// actually in — instead of being handed to mpv as mojibake. Valid UTF-8 passes through (BOM
// stripped). The second result is false for binary data that is not text at all.
func subtitleTextUTF8(b []byte, langCode string) ([]byte, bool) {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF) {
		le := b[0] == 0xFF
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if le {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			}
		}
		return []byte(string(utf16.Decode(u))), true
	}
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(b) {
		return b, !bytes.ContainsRune(b, 0)
	}
	var cm *charmap.Charmap
	switch strings.ToLower(langCode) {
	case "ar", "fa":
		cm = charmap.Windows1256
	case "ru":
		cm = charmap.Windows1251
	case "tr":
		cm = charmap.Windows1254
	default:
		cm = charmap.Windows1252
	}
	out, err := cm.NewDecoder().Bytes(b)
	if err != nil {
		return nil, false
	}
	return out, !bytes.ContainsRune(out, 0)
}

var (
	reSubSRTTiming = regexp.MustCompile(`(?m)^\d{1,2}:\d{2}:\d{2}[,.]\d{1,3}\s*-->`)
	reSubMicroDVD  = regexp.MustCompile(`^\{\d+\}\{\d+\}`)
)

// sniffSubtitle identifies a downloaded subtitle by its content, not by what the provider named
// it: a raw ASS/VTT answer used to be cached as subtitle.srt, and an HTML error page served
// with HTTP 200 was cached and handed to the player as a subtitle. It returns the real
// extension and the bytes converted to UTF-8. nameExt is the extension the provider claimed
// ("" for a raw answer); it is only a fallback for text whose format cannot be told apart.
// An error means the download is not a usable subtitle.
func sniffSubtitle(b []byte, nameExt, langCode string) (string, []byte, error) {
	text, ok := subtitleTextUTF8(b, langCode)
	if !ok || len(bytes.TrimSpace(text)) == 0 {
		return "", nil, errors.New("The subtitle download was not a subtitle file.")
	}
	head := strings.ToLower(string(text[:min(len(text), 4096)]))
	trimmed := strings.TrimSpace(head)
	if strings.HasPrefix(trimmed, "<") || strings.HasPrefix(trimmed, "{") && strings.Contains(head, "\"error\"") {
		return "", nil, errors.New("The subtitle service sent an error page instead of a subtitle.")
	}
	switch {
	case strings.HasPrefix(trimmed, "webvtt"):
		return ".vtt", text, nil
	case strings.Contains(head, "[script info]") || strings.Contains(head, "[events]") && strings.Contains(head, "dialogue:"):
		return ".ass", text, nil
	case reSubSRTTiming.Match(text):
		return ".srt", text, nil
	case reSubMicroDVD.MatchString(trimmed):
		return ".sub", text, nil
	}
	// A .sub that is not MicroDVD text is the binary half of a VobSub pair; without its .idx
	// the player cannot use it, so say so instead of caching a file that shows nothing.
	if nameExt == ".sub" {
		return "", nil, errors.New("That subtitle needs its matching .idx file, which the download did not include.")
	}
	if subtitleExts[nameExt] {
		return nameExt, text, nil
	}
	// Plain text with no timing the sniffer knows: keep it as SRT rather than dropping a
	// subtitle a provider really sent; mpv is lenient about SRT variants.
	return ".srt", text, nil
}

// pickSubtitleFile returns the subtitle inside a zip. In a season pack it takes the file for the
// wanted episode; among equals it prefers a file naming the wanted language, then a text format
// over .sub. A pack whose files all carry other episodes' markers has nothing for this episode.
func pickSubtitleFile(zr *zip.Reader, q subQuery, langCode string) (name string, data []byte, err error) {
	extRank := map[string]int{".srt": 0, ".ass": 1, ".ssa": 1, ".vtt": 2, ".sub": 3}
	lang := findSubLang(langCode)
	var best *zip.File
	bestScore := -1 << 30
	for _, f := range zr.File {
		ext := strings.ToLower(path.Ext(f.Name))
		if f.FileInfo().IsDir() || !subtitleExts[ext] || f.UncompressedSize64 > maxSubBytes {
			continue
		}
		score := -extRank[ext]
		if q.Season > 0 {
			if m := reSxxExx.FindStringSubmatch(f.Name); m != nil {
				s, _ := strconv.Atoi(m[1])
				e, _ := strconv.Atoi(m[2])
				if s != q.Season || e != q.Episode {
					continue // another episode's file, never this one's subtitle
				}
				score += 100
			}
		}
		// A multi-language pack: the file that names the wanted language wins over the first.
		base := strings.ToLower(path.Base(f.Name))
		for _, tok := range []string{"." + lang.Code + ".", "_" + lang.Code + ".", "." + strings.ToLower(lang.SubSource) + ".", "." + strings.ToLower(subLangDisplay[lang.Code]) + "."} {
			if strings.Contains(base, tok) {
				score += 10
				break
			}
		}
		if score > bestScore {
			best, bestScore = f, score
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
	ext, text, err := sniffSubtitle(data, strings.ToLower(path.Ext(best.Name)), langCode)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimSuffix(path.Base(best.Name), path.Ext(best.Name)) + ext, text, nil
}

func subFromArchiveOrText(b []byte, q subQuery, langCode string) (string, []byte, error) {
	if len(b) > 4 && b[0] == 'P' && b[1] == 'K' {
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return "", nil, errors.New("The subtitle download could not be opened.")
		}
		return pickSubtitleFile(zr, q, langCode)
	}
	ext, text, err := sniffSubtitle(b, "", langCode)
	if err != nil {
		return "", nil, err
	}
	return "subtitle" + ext, text, nil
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
		return subFromArchiveOrText(b, q, c.Lang)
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
		return subFromArchiveOrText(b, q, c.Lang)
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
		ext, text, err := sniffSubtitle(b, strings.ToLower(path.Ext(name)), c.Lang)
		if err != nil {
			return "", nil, err
		}
		if !subtitleExts[strings.ToLower(path.Ext(name))] {
			name = "subtitle" + ext
		} else {
			name = strings.TrimSuffix(name, path.Ext(name)) + ext
		}
		return name, text, nil
	}
	return "", nil, errors.New("Unknown subtitle service")
}

// subtitle cache: candidates found for the video that is playing, so the player's key can step through them.
type subSession struct {
	File  string
	Lang  string
	Cands []subCand
	gen   int64 // the search generation that owns this session; see beginSubSearch
}

var subSessions struct {
	sync.Mutex
	m   map[string]*subSession
	gen int64
}

// beginSubSearch starts a fresh, empty session for the file now playing and returns its generation. Every
// launch and every episode hop begins one, so results from an earlier episode or playback can never be
// reused, and a slow search that finishes after a hop finds its generation superseded and publishes nothing.
func beginSubSearch(hash, file, lang string) int64 {
	subSessions.Lock()
	defer subSessions.Unlock()
	if subSessions.m == nil {
		subSessions.m = map[string]*subSession{}
	}
	subSessions.gen++
	gen := subSessions.gen
	subSessions.m[hash] = &subSession{File: file, Lang: lang, gen: gen}
	return gen
}

// subSearchCurrent reports whether gen still owns the session for hash and file.
func subSearchCurrent(hash, file string, gen int64) bool {
	subSessions.Lock()
	defer subSessions.Unlock()
	ss := subSessions.m[hash]
	return ss != nil && ss.gen == gen && ss.File == file
}

// publishSubCands stores a finished search's candidates only if its generation still owns the session.
func publishSubCands(hash, file, lang string, gen int64, cands []subCand) bool {
	subSessions.Lock()
	defer subSessions.Unlock()
	ss := subSessions.m[hash]
	if ss == nil || ss.gen != gen || ss.File != file {
		return false
	}
	ss.Lang = lang
	ss.Cands = cands
	return true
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

// subSessionSnapshot copies the session's file and candidates under the lock. Readers used to
// take the session pointer and read its candidate slice unlocked while a refresh appended to
// it — a data race, and a pick could read a half-grown list.
func subSessionSnapshot(hash string) (file string, cands []subCand, ok bool) {
	subSessions.Lock()
	defer subSessions.Unlock()
	ss := subSessions.m[hash]
	if ss == nil {
		return "", nil, false
	}
	return ss.File, append([]subCand(nil), ss.Cands...), true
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
	file, cands, ok := subSessionSnapshot(hash)
	if !ok || k < 0 || k >= len(cands) {
		return "", errors.New("no more subtitles")
	}
	c := cands[k]
	dir := a.subtitleDir()
	base := safeHashPart(hash) + "-" + subFileKey(file) + "-" + subCandKey(c)
	if p := cachedSubtitle(dir, base); p != "" {
		return p, nil
	}
	// One download per cache entry at a time: two rapid picks of the same row used to fetch
	// twice and write the same final path at once, truncating the file the player was reading.
	// A waiter re-checks the cache once the first pick lands.
	for {
		subFetchMu.Lock()
		if wait, busy := subFetchInFlight[base]; busy {
			subFetchMu.Unlock()
			select {
			case <-wait:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			if p := cachedSubtitle(dir, base); p != "" {
				return p, nil
			}
			continue
		}
		done := make(chan struct{})
		subFetchInFlight[base] = done
		subFetchMu.Unlock()
		defer func() {
			subFetchMu.Lock()
			delete(subFetchInFlight, base)
			close(done)
			subFetchMu.Unlock()
		}()
		break
	}
	name, data, err := downloadSubtitle(ctx, loadSubKeys(a.dir), c, file)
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
	// Atomic: write beside the final name and rename, so the player never reads a half file.
	tmp := fmt.Sprintf("%s.tmp-%d-%d", p, os.Getpid(), time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return p, nil
}

// subFetchInFlight is the singleflight table for subtitle downloads, keyed by cache base name.
var (
	subFetchMu       sync.Mutex
	subFetchInFlight = map[string]chan struct{}{}
)

// subCandKey names one result in the subtitle cache. It is built from the provider, the language,
// the provider's own id for the result and its name, so the same subtitle found again by a later
// search is the same cache entry, while a different upload that happens to carry the same release
// name never serves (or is served) the other's cached file.
func subCandKey(c subCand) string {
	sum := sha256.Sum256([]byte(strings.ToLower(c.Service) + "|" + strings.ToLower(c.Lang) + "|" +
		strings.TrimSpace(c.ID) + "|" + strings.ToLower(strings.TrimSpace(c.Name))))
	return hex.EncodeToString(sum[:8])
}

// subFileKey separates one episode's cached subtitle from another's: the same result name found for two
// episodes of a pack is two different files, and one episode must never play the other's subtitle.
func subFileKey(file string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(file))))
	return hex.EncodeToString(sum[:8])
}

// cachedSubtitle returns the cached file for base, or "" when it is not there.
// cachedSubtitleExts is the cache lookup order: fixed, so the same cache always serves the
// same file (map iteration used to pick a random extension when several existed).
var cachedSubtitleExts = []string{".srt", ".ass", ".ssa", ".vtt", ".sub"}

func cachedSubtitle(dir, base string) string {
	for _, ext := range cachedSubtitleExts {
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
	return a.subtitleCandidatesGen(hash, file, beginSubSearch(hash, file, ""))
}

func (a *App) subtitleCandidatesGen(hash, file string, gen int64) (cands []subCand, note string) {
	a.mu.Lock()
	cfg := a.state.TorrentCfg
	a.mu.Unlock()
	keys := loadSubKeys(a.dir)
	if cfg.NoSubAuto || (keys == subKeys{}) {
		return nil, ""
	}
	langs := subLangCodesFromCfg(cfg)
	lang := langs[0]
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	all, firstErr := searchSubtitlesLangs(ctx, keys, file, langs)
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
	if !publishSubCands(hash, file, lang, gen, all) {
		sailLogC("SUBS", "a subtitle search for an earlier episode finished after a hop; its results were dropped")
		return nil, "stale"
	}
	sailLogC("SUBS", "the subtitle search listed %d result(s) for %v; nothing downloaded", len(all), langs)
	return all, ""
}

// dedupeSubCands drops results Sail cannot name and repeats of one subtitle (same provider, same language, same
// name), so the panel shows one row per real result. The order is kept: full subtitles before hearing-impaired
// ones, best match first.
// searchSubtitlesLangs asks for every language in parallel under the caller's budget. Languages
// used to be searched one after another, so the first could spend the whole 25 s and the rest
// were silently never asked. Results keep language order; the first language's error wins.
func searchSubtitlesLangs(ctx context.Context, keys subKeys, file string, langs []string) ([]subCand, error) {
	return searchSubtitlesLangsWith(ctx, keys, file, langs, searchSubtitles)
}

func searchSubtitlesLangsWith(ctx context.Context, keys subKeys, file string, langs []string,
	search func(context.Context, subKeys, string, string) ([]subCand, error)) ([]subCand, error) {
	type result struct {
		cands []subCand
		err   error
	}
	results := make([]result, len(langs))
	var wg sync.WaitGroup
	for i, l := range langs {
		wg.Add(1)
		go func(i int, l string) {
			defer wg.Done()
			c, err := search(ctx, keys, file, l)
			results[i] = result{c, err}
		}(i, l)
	}
	wg.Wait()
	var all []subCand
	var firstErr error
	for i, r := range results {
		if r.err != nil {
			sailLogC("SUBS", "subtitle search failed (language %s): %v", langs[i], r.err)
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		all = append(all, r.cands...)
	}
	return all, firstErr
}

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

// subCandIdentity is what makes two results the same subtitle: the provider, the language, the
// provider's own id for the result and its name. Two uploads with the same release name are two
// subtitles, not one row.
func subCandIdentity(c subCand) string {
	return strings.ToLower(c.Service) + "|" + strings.ToLower(c.Lang) + "|" + strings.TrimSpace(c.ID) + "|" +
		strings.ToLower(strings.TrimSpace(c.Name))
}

// subListPerSite is how many results one search asks a provider for; the panel scrolls through all of them.
const subListPerSite = 1000

// subLangsFromCfg lists the subtitle languages the user picked, as the player's subtitle panel shows them.
// The names must be display names ("Arabic"): the skin matches them against the track names it reads from
// mpv and against the online results, which are grouped by the same names.
// subLangCodesFromCfg lists the user's subtitle language codes, first choice first, duplicates
// and unknown codes dropped. The search and its refresh ask in these codes; the panel shows the
// display names subLangsFromCfg makes of them.
func subLangCodesFromCfg(cfg TorrentSettings) []string {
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
	return codes
}

func subLangsFromCfg(cfg TorrentSettings) []string {
	codes := subLangCodesFromCfg(cfg)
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
	return a.refreshSubtitleListWith(hash, file, langs, searchSubtitles)
}

func (a *App) refreshSubtitleListWith(hash, file string, langs []string,
	search func(context.Context, subKeys, string, string) ([]subCand, error)) int {
	keys := loadSubKeys(a.dir)
	ss := getSubSession(hash)
	if ss == nil || keys == (subKeys{}) {
		return 0
	}
	if f, _, ok := subSessionSnapshot(hash); !ok || f != file {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	fresh, _ := searchSubtitlesLangsWith(ctx, keys, file, langs, search)
	subSessions.Lock()
	defer subSessions.Unlock()
	if subSessions.m[hash] != ss {
		return 0 // a hop replaced the session while this refresh searched
	}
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
	if ss == nil {
		return map[string][]mpvSubOnline{}
	}
	return subOnlineFromCands(ss.Cands)
}

func subOnlineFromCands(cands []subCand) map[string][]mpvSubOnline {
	online := map[string][]mpvSubOnline{}
	for k, c := range cands {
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
		// The badge is the subtitle format when the result name carries one; a release name
		// ending in .mkv is not a format, and the real format is only known once the file is
		// downloaded and sniffed, so anything else reads SRT.
		fmtExt := "SRT"
		if e := strings.ToLower(path.Ext(c.Name)); subtitleExts[e] {
			fmtExt = strings.ToUpper(strings.TrimPrefix(e, "."))
		}
		online[d] = append(online[d], mpvSubOnline{Name: c.Name, Note: note, Fmt: fmtExt, ID: k})
	}
	return online
}

// streamSubtitlesLive keeps the player's subtitle files current while a stream is open.
func (a *App) streamSubtitlesLive(hash, file string, langs []string, files []mpvSubFile) {
	a.streamSubtitlesLiveGen(hash, file, langs, files, beginSubSearch(hash, file, ""))
}

// streamSubtitlesLiveGen is streamSubtitlesLive for a search whose generation was begun when the launch or
// hop was scheduled. If a hop superseded it while the providers were being asked, nothing is written: the
// panel already belongs to the episode now on screen, and this search's rows are for the one before.
func (a *App) streamSubtitlesLiveGen(hash, file string, langs []string, files []mpvSubFile, gen int64) {
	cands, note := a.subtitleCandidatesGen(hash, file, gen)
	if note == "stale" || !subSearchCurrent(hash, file, gen) {
		return
	}
	var online map[string][]mpvSubOnline
	if f, snap, ok := subSessionSnapshot(hash); ok && f == file {
		online = subOnlineFromCands(snap)
		cands = snap
	}
	dir := mpvPlayerDir()
	_ = writeMpvSubsFileNote(dir, langs, files, online, note)
	writeMpvSubList(dir, cands, nil)
	// The skin read the panel once when it loaded; the results arrive after that, so it is told to read again.
	playerCommandFn("script-message", "sail-subs")
	a.refreshSubtitlesDuringPlayback(hash, file, langs, files, gen)
}

// subRefreshInterval/subRefreshRounds: how long the panel list keeps filling after the first
// search, as the guide promises ("keeps filling for about two minutes"). Variables so a test
// can shrink them.
var (
	subRefreshInterval = 30 * time.Second
	subRefreshRounds   = 4
)

// refreshSubtitlesDuringPlayback re-asks the providers a few times after the first search and
// appends only new rows, so results a slow provider had not listed yet still arrive. It stops
// the moment its generation is superseded (a hop or a new launch owns the panel then) and
// never downloads anything. Runs in its own goroutine; the first search already returned.
func (a *App) refreshSubtitlesDuringPlayback(hash, file string, langs []string, files []mpvSubFile, gen int64) {
	a.mu.Lock()
	cfg := a.state.TorrentCfg
	a.mu.Unlock()
	if cfg.NoSubAuto || loadSubKeys(a.dir) == (subKeys{}) {
		return
	}
	codes := subLangCodesFromCfg(cfg)
	interval, rounds := subRefreshInterval, subRefreshRounds
	// Captured before the goroutine starts, so it never reads the package globals racily.
	search, cmd, dir := searchSubtitles, playerCommandFn, mpvPlayerDir()
	go func() {
		for i := 0; i < rounds; i++ {
			time.Sleep(interval)
			if !subSearchCurrent(hash, file, gen) {
				return
			}
			if a.refreshSubtitleListWith(hash, file, codes, search) == 0 {
				continue
			}
			if !subSearchCurrent(hash, file, gen) {
				return
			}
			f, snap, ok := subSessionSnapshot(hash)
			if !ok || f != file {
				return
			}
			_ = writeMpvSubsFileNote(dir, langs, files, subOnlineFromCands(snap), "")
			writeMpvSubList(dir, snap, nil)
			cmd("script-message", "sail-subs")
		}
	}()
}
