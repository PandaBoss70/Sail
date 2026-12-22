package main

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// releaseName is one torrent or video file name split into the fields Sail works with, so each job
// reads its own field instead of the whole string. Title (and Year, when the name carries one) is
// what the metadata search asks for; Season and Episode fill the per-episode rows; Quality, Source,
// Codec, Audio and Group are kept for display only and never reach a search.
type releaseName struct {
	Title    string
	Year     int
	Season   int
	Episode  int
	Episode2 int    // the last episode of a range (S01E01E02), 0 when there is a single episode
	Quality  string // 2160p, 1080p, 720p ...
	Source   string // WEB-DL, WEBRip, BluRay, HDTV ...
	Codec    string // x264, x265, HEVC, AV1 ...
	Audio    string // AAC51, DDP51, DTS, TrueHD ...
	Group    string // the release group after the last dash
	// Adult releases carry no movie title: the site name, a release date and the performers are the
	// whole identity. Site and Performers hold that reading, and the date is kept apart from them.
	Adult      bool
	Site       string
	Performers string
	SceneTitle string // adult scene title alone, split from performers at the spaced dash
	Date       string
	// Rest is everything after the site and the release date, in the order the site wrote it: the film
	// words, the cast, or the cast and then the film words. It is what the search is asked with, because
	// a name's own words identify the scene and the cast on its own does not.
	Rest string
	// SitePrefix is true when the name carried its site in front of the title (a bracketed studio, a host
	// address, a spaced dash), which is what makes a name worth asking the scene source with when it has
	// no release date. A bare "xxx" mark alone never does: that is also how a film called xXx is written.
	SitePrefix bool
	// Scene is true for a site-date-cast name even without an adult mark in it (a file inside a torrent
	// usually drops the XXX tag). It only lets the adult source be asked; it never marks the release adult.
	Scene bool
}

// IsSeries reports whether the name carries a season or an episode marker.
func (r releaseName) IsSeries() bool { return r.Season > 0 || r.Episode > 0 }

// Query is the text the metadata search asks for: the title alone. The year travels beside it as the
// provider's own year field, and the season and episode are matched against the result, because a
// provider that only knows titles returns nothing for "Reacher S04E04".
func (r releaseName) Query() string { return r.Title }

var (
	reReleaseExt = regexp.MustCompile(`(?i)\.(mkv|mp4|avi|webm|mov|m4v|m2ts|ts|wmv|flv|mpg|mpeg|iso|srt|ass|ssa|vtt|sub|nfo|torrent)$`)
	reBracketed  = regexp.MustCompile(`[\[\(\{]([^\]\)\}]*)[\]\)\}]`)
	reSeasonEp   = regexp.MustCompile(`(?i)\bS(\d{1,2})[ ._-]*E(\d{1,3})(?:[ ._-]*E(\d{1,3}))?`)
	reAltEp      = regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{1,3})\b`)
	reSeasonWord = regexp.MustCompile(`(?i)\bseason[ ._-]*(\d{1,2})\b`)
	// A pack names its season without an episode ("Fear.the.Walking.Dead.S03.Complete.720p"): that S03 is the
	// season, and leaving it in the title makes the metadata search ask for a title no provider knows.
	reBareSeason = regexp.MustCompile(`(?i)\bS(\d{1,2})\b`)
	reEpisodeWrd = regexp.MustCompile(`(?i)\bepisode[ ._-]*(\d{1,3})\b`)
	reGroupTail  = regexp.MustCompile(`\s*-\s*([A-Za-z][A-Za-z0-9]{0,23})\s*$`)
	reDashDigits = regexp.MustCompile(`\s*-\s*(\d{1,4})\s*$`)
	reH264       = regexp.MustCompile(`(?i)\bH\.(26[45])\b`)
	reAudioCh    = regexp.MustCompile(`(?i)\b(ddp|dd|aac|ac3|eac3|dts)[ .]?([257])\.([01])\b`)
	reChannels   = regexp.MustCompile(`\b([257])\.([01])\b`)
	reSeparators = regexp.MustCompile(`[._+\-]+`)
	reSpaces     = regexp.MustCompile(`\s+`)
	reYearToken  = regexp.MustCompile(`^(19|20)\d{2}$`)
	reAdultMark  = regexp.MustCompile(`(?i)(^|[^a-z])xxx([^a-z]|$)`)
	reAdultDate  = regexp.MustCompile(`\b(\d{2})[.\-](\d{2})[.\-](\d{2})\b`)
	reAdultDate4 = regexp.MustCompile(`\b(\d{2})[.\-](\d{2})[.\-](\d{4})\b`)
	// A site or studio stands in front of the title in adult file names: bracketed, as a host name, or
	// before a spaced dash. Each shape is matched on its own so the title in the middle stays the title.
	reLeadBracket = regexp.MustCompile(`^[\[\(\{]([^\]\)\}]{1,40})[\]\)\}]`)
	reLeadHost    = regexp.MustCompile(`(?i)^([a-z0-9][a-z0-9-]{0,30}\.(?:com|net|org|xxx|tv|co|me|cc|io|xyz))[^a-z0-9]`)
	reLeadDash    = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]{0,30}?)\s+-\s+(.+)$`)
)

// tagQuality, tagSource, tagCodec and tagAudio are the unambiguous release tags: one of these ends
// the title, because no title carries "1080p" or "x264" as a word. tagNoise is dropped wherever it
// appears. Short words that are also common title words (max, hd, sd, ts, ma, cr) are deliberately
// absent, so "Mad Max" keeps its Max.
var (
	tagQuality = map[string]bool{"2160p": true, "1080p": true, "1080i": true, "720p": true, "576p": true, "480p": true, "4320p": true, "4k": true, "8k": true, "uhd": true, "fhd": true}
	tagSource  = map[string]bool{"web": true, "webdl": true, "webrip": true, "bluray": true, "brrip": true, "bdrip": true, "bdremux": true, "remux": true, "hdtv": true, "pdtv": true, "dvdrip": true, "dvd": true, "dvdscr": true, "hdrip": true, "hdcam": true, "cam": true, "telesync": true, "telecine": true, "amzn": true, "dsnp": true, "hmax": true, "atvp": true, "pcok": true, "hulu": true, "itunes": true, "nf": true, "dl": true, "ray": true}
	tagCodec   = map[string]bool{"x264": true, "x265": true, "h264": true, "h265": true, "264": true, "265": true, "hevc": true, "avc": true, "av1": true, "vp9": true, "xvid": true, "divx": true, "10bit": true, "8bit": true, "hi10p": true}
	tagAudio   = map[string]bool{"aac": true, "aac20": true, "aac51": true, "ac3": true, "ac351": true, "eac3": true, "dd": true, "dd20": true, "dd51": true, "ddp": true, "ddp20": true, "ddp51": true, "dts": true, "dtshd": true, "dtsx": true, "truehd": true, "atmos": true, "flac": true, "mp3": true, "opus": true, "lpcm": true, "pcm": true, "20": true, "51": true, "71": true, "10": true}
	tagNoise   = map[string]bool{"proper": true, "repack": true, "rerip": true, "extended": true, "unrated": true, "remastered": true, "restored": true, "theatrical": true, "uncut": true, "multi": true, "multisub": true, "dual": true, "dubbed": true, "subbed": true, "sub": true, "subs": true, "internal": true, "limited": true, "complete": true, "final": true, "readnfo": true, "nfofix": true, "swesub": true, "hdr": true, "hdr10": true, "sdr": true, "dv": true, "dolby": true, "vision": true, "directors": true, "director": true, "xxx": true, "cut": true, "fullhd": true, "retail": true, "ntb": true}
)

func isReleaseTag(t string) bool {
	return tagQuality[t] || tagSource[t] || tagCodec[t] || tagAudio[t]
}

// normalizeRelease turns the remaining separators into spaces and folds the tag spellings that carry
// their own dots, so "H.264" and "DDP5.1" arrive as one word each.
func normalizeRelease(s string) string {
	s = reH264.ReplaceAllString(s, "h$1")
	s = reAudioCh.ReplaceAllString(s, "$1$2$3")
	s = reChannels.ReplaceAllString(s, "$1$2")
	return reSeparators.ReplaceAllString(s, " ")
}

// parseReleaseName splits a torrent name or video file name into its fields. It never returns an
// empty title: worst case it is the cleaned name.
func parseReleaseName(name string) releaseName {
	var r releaseName
	base := filepath.Base(strings.TrimSpace(name))
	if reReleaseExt.MatchString(base) {
		base = base[:len(base)-len(filepath.Ext(base))]
	}
	// A tracker's own name is written in front of the release often enough ("TORRENTGALAXY Reacher
	// S04E04") that it is never part of the title. It comes off first, before the adult reading below.
	if _, afterSite := leadingSiteWord(base); afterSite != "" {
		base = afterSite
	}
	// The site or studio in front of the title comes off first, so the title in the middle is the title
	// and the front junk never reaches it.
	marked := reAdultMark.MatchString(base)
	site, rest, hostSite := adultPrefix(base)
	if site != "" {
		r.Site = site
		r.SitePrefix = true
		base = rest
	}
	// A site in front of a real title is a studio-style adult release only when the name says so another
	// way too: the adult mark, a release date, or a host-style address. A bare bracketed or dashed prefix
	// is also what an uploader tag looks like, and that must not turn an ordinary release adult.
	studioMark := hostSite || reAdultDate.MatchString(base) || reAdultDate4.MatchString(base) || (marked && !regexp.MustCompile(`(?i)^xxx[ ._-]+(19|20)\d{2}\b`).MatchString(base))
	if studioMark && site != "" {
		// "Performer - Scene Title (date) rq": split at the spaced dash before separators are
		// normalized away, so performers and title stay separate fields.
		if i := strings.Index(base, " - "); i > 0 {
			r.Performers = strings.TrimSpace(base[:i])
			t := base[i+3:]
			t = reAdultDate4.ReplaceAllString(t, " ")
			t = reAdultDate.ReplaceAllString(t, " ")
			t = reBracketed.ReplaceAllString(t, " ")
			r.SceneTitle = cleanAdultQuery(strings.Join(strings.Fields(normalizeRelease(t)), " "))
		}
	}
	// Bracket groups are dropped, but a group that holds a tag, a year or a season marker is kept as
	// a token, because that is where the quality or the episode often sits: [1080p], (2021), [S01E01].
	var kept []string
	s := reBracketed.ReplaceAllStringFunc(base, func(m string) string {
		inner := strings.Trim(m, "[](){}")
		for _, t := range strings.Fields(normalizeRelease(inner)) {
			lt := strings.ToLower(t)
			if isReleaseTag(lt) || reYearToken.MatchString(lt) || reSeasonEp.MatchString(t) || reAltEp.MatchString(t) {
				kept = append(kept, t)
			}
		}
		return " "
	})
	for _, k := range kept {
		if reSeasonEp.MatchString(k) || reAltEp.MatchString(k) {
			s = s + " " + k // [S01E01] is an episode marker, not bracket junk
		}
	}
	r.Adult = studioMark
	if r.Adult {
		// Full dates first: "[Site] Performer - Title (05.05.2018) rq" (live case).
		if m := reAdultDate4.FindStringSubmatchIndex(s); m != nil {
			r.Date = s[m[2]:m[3]] + "." + s[m[4]:m[5]] + "." + s[m[6]:m[7]][2:]
			r.Year, _ = strconv.Atoi(s[m[6]:m[7]])
			s = s[:m[0]] + " " + s[m[1]:]
			r.Scene = true
		}
		// Site, release date, performers: the first token is the site, a numeric group is the date, and
		// what is left between the date and the tags is the cast.
		if r.Date == "" {
			if m := reAdultDate.FindStringSubmatchIndex(s); m != nil {
				r.Date = s[m[2]:m[3]] + "." + s[m[4]:m[5]] + "." + s[m[6]:m[7]]
				s = s[:m[0]] + " " + s[m[1]:]
				// A site, a release date and the cast is a scene release, mark or no mark.
				r.Scene = true
			}
		}
	}
	// Season and episode come out first. Everything after the marker is the episode's own name and
	// the release tags, so it can never become part of the show title.
	head, tail := s, ""
	if m := reSeasonEp.FindStringSubmatchIndex(s); m != nil {
		r.Season, _ = strconv.Atoi(s[m[2]:m[3]])
		r.Episode, _ = strconv.Atoi(s[m[4]:m[5]])
		if m[6] >= 0 {
			r.Episode2, _ = strconv.Atoi(s[m[6]:m[7]])
		}
		head, tail = s[:m[0]], s[m[1]:]
	} else if m := reAltEp.FindStringSubmatchIndex(s); m != nil {
		r.Season, _ = strconv.Atoi(s[m[2]:m[3]])
		r.Episode, _ = strconv.Atoi(s[m[4]:m[5]])
		head, tail = s[:m[0]], s[m[1]:]
	} else if m := reBareSeason.FindStringSubmatchIndex(s); m != nil {
		r.Season, _ = strconv.Atoi(s[m[2]:m[3]])
		head, tail = s[:m[0]], s[m[1]:]
	} else if m := reSeasonWord.FindStringSubmatchIndex(s); m != nil {
		r.Season, _ = strconv.Atoi(s[m[2]:m[3]])
		head, tail = s[:m[0]], s[m[1]:]
		if e := reEpisodeWrd.FindStringSubmatchIndex(tail); e != nil {
			r.Episode, _ = strconv.Atoi(tail[e[2]:e[3]])
			tail = tail[:e[0]] + " " + tail[e[1]:]
		}
	}
	// The release group is the last dash word, unless it is a tag continuation (WEB-DL, DTS-HD, H.264)
	// or a bare number, which is an absolute episode number in anime names.
	groupOn := tail
	if strings.TrimSpace(groupOn) == "" {
		groupOn = head
	}
	if m := reGroupTail.FindStringSubmatchIndex(groupOn); m != nil && !r.Adult && len(groupOn[m[2]:m[3]]) >= 3 && strings.ContainsAny(groupOn[:m[0]], " ._-") {
		g := groupOn[m[2]:m[3]]
		if !isReleaseTag(strings.ToLower(g)) && !reYearToken.MatchString(g) && !tagNoise[strings.ToLower(g)] && !containerWord[strings.ToLower(g)] {
			r.Group = g
			if strings.TrimSpace(tail) != "" {
				tail = tail[:m[0]]
			} else {
				head = head[:m[0]]
			}
		}
	} else if m := reDashDigits.FindStringSubmatchIndex(groupOn); m != nil && r.Season == 0 && r.Episode == 0 {
		if n, _ := strconv.Atoi(groupOn[m[2]:m[3]]); n > 0 && n < 1900 {
			r.Episode = n
			if strings.TrimSpace(tail) != "" {
				tail = tail[:m[0]]
			} else {
				head = head[:m[0]]
			}
		}
	}
	titleTokens := strings.Fields(normalizeRelease(head))
	tagTokens := append(strings.Fields(normalizeRelease(head+" "+tail)), kept...)
	// The title ends at the first quality, source, codec or audio tag, or at the year when the name
	// already carries a title word. Everything after that is a tag and stays out of the search.
	cut := len(titleTokens)
	for i, t := range titleTokens {
		lt := strings.ToLower(t)
		if lt == "web" {
			// "Charlotte's Web" is a title; WEB is a source only next to DL/Rip/a codec or after quality.
			next := ""
			if i+1 < len(titleTokens) {
				next = strings.ToLower(titleTokens[i+1])
			}
			if next != "dl" && next != "rip" && !tagCodec[next] && !tagAudio[next] {
				continue
			}
		}
		if isReleaseTag(lt) {
			cut = i
			break
		}
		if reYearToken.MatchString(lt) && i+1 < len(titleTokens) && reYearToken.MatchString(strings.ToLower(titleTokens[i+1])) {
			continue // year in the title itself ("Blade Runner 2049 2017"): the second year is the release year
		}
		if reYearToken.MatchString(lt) && hasWord(titleTokens[:i]) {
			r.Year, _ = strconv.Atoi(lt)
			cut = i
			break
		}
	}
	var title []string
	for _, t := range titleTokens[:cut] {
		lt := strings.ToLower(t)
		if tagNoise[lt] && !(lt == "xxx" && len(title) == 0) && lt != "final" && lt != "complete" && lt != "extended" && lt != "director" && lt != "directors" && lt != "cut" {
			continue
		}
		title = append(title, t)
	}
	if len(title) == 0 {
		for _, t := range tagTokens {
			lt := strings.ToLower(t)
			if isReleaseTag(lt) || tagNoise[lt] || reYearToken.MatchString(lt) {
				continue
			}
			title = append(title, t)
		}
	}
	r.Title = strings.TrimSpace(reSpaces.ReplaceAllString(strings.Join(title, " "), " "))
	r.Title = strings.Trim(r.Title, "- ._")
	if r.Title == "" {
		r.Title = strings.TrimSpace(reSpaces.ReplaceAllString(normalizeRelease(base), " "))
	}
	// The tags themselves are display only: the first of each kind is the one worth showing.
	for _, t := range tagTokens {
		lt := strings.ToLower(t)
		switch {
		case tagQuality[lt] && r.Quality == "":
			r.Quality = t
		case tagSource[lt] && r.Source == "":
			r.Source = t
		case tagCodec[lt] && r.Codec == "":
			r.Codec = t
		case tagAudio[lt] && r.Audio == "":
			r.Audio = t
		}
		if r.Year == 0 && reYearToken.MatchString(lt) && !strings.EqualFold(strings.TrimSpace(r.Title), t) {
			r.Year, _ = strconv.Atoi(lt)
		}
	}
	if r.Adult {
		// "[Site] Alena Croft - Sneaky Mom 2 rq": performers before the spaced dash, scene title
		// after it, quality shorthand (rq/hq/lq/mq) dropped. Title becomes the scene title alone,
		// which is what providers answer (live: bare title 8 candidates, full string 0).
		if r.SceneTitle != "" {
			r.Title = r.SceneTitle
			r.Rest = r.SceneTitle
			r.Scene = true
			return r
		}
		r.Title = cleanAdultQuery(r.Title)
		words := strings.Fields(r.Title)
		if r.Site == "" && len(words) > 0 {
			// No site in front: the first word is the site, which on these sites is also the series word,
			// and everything after it is the scene's own words.
			r.Site = words[0]
			words = words[1:]
		}
		r.Rest = strings.Join(words, " ")
		if r.Scene {
			// Only a site-date-cast name carries a cast line; a studio release in front of a real title
			// does not.
			r.Performers = r.Rest
		}
	}
	return r
}

// AdultName is an adult name's own identity with the technical tags gone: the site, the release date and
// the rest of the words exactly as the site wrote them. It never comes down to a bare performer name,
// because the site and the date stay in front of the cast.
func (r releaseName) AdultName() string {
	var parts []string
	if r.Site != "" {
		parts = append(parts, strings.Join(strings.Fields(strings.ReplaceAll(r.Site, ".", " ")), " "))
	}
	if r.Date != "" {
		parts = append(parts, r.Date)
	}
	if r.Rest != "" {
		parts = append(parts, r.Rest)
	}
	if len(parts) == 0 {
		return r.Title
	}
	return strings.Join(parts, " ")
}

// hasWord reports whether any token before the year looks like part of a title, so a name that is
// only a number (1923, 1917, 2012) keeps its number as the title instead of reading it as a year.
func hasWord(tokens []string) bool {
	for _, t := range tokens {
		lt := strings.ToLower(t)
		if !isReleaseTag(lt) && (!tagNoise[lt] || lt == "xxx") {
			return true
		}
	}
	return false
}

// tagPhrase reports whether every word of s is a release tag, a noise word or a year, which is what a
// bracketed quality or episode marker looks like and what a site name never does.
func tagPhrase(s string) bool {
	f := strings.Fields(normalizeRelease(s))
	if len(f) == 0 {
		return true
	}
	for _, t := range f {
		lt := strings.ToLower(t)
		if !isReleaseTag(lt) && !tagNoise[lt] && !reYearToken.MatchString(lt) {
			return false
		}
	}
	return true
}

// siteWords are the tracker and site names that turn up in front of a release name. Only a word from this
// list comes off the front: an ordinary title can be written in capitals too ("INTERSTELLAR 2014"), so the
// shape of the first word never decides on its own.
var siteWords = map[string]bool{
	"torrentgalaxy": true, "tgx": true, "1337x": true, "rarbg": true, "eztv": true, "eztvx": true,
	"yts": true, "yify": true, "limetorrents": true, "thepiratebay": true, "piratebay": true, "tpb": true,
	"kickasstorrents": true, "kickass": true, "katcr": true, "nyaa": true, "nyaasi": true, "torrentz": true,
	"torrentz2": true, "zooqle": true, "magnetdl": true, "torlock": true, "glodls": true, "glotorrents": true,
	"extratorrent": true, "extratorrents": true, "solidtorrents": true, "btdig": true, "bitsearch": true,
	"torrentdownloads": true, "isohunt": true, "monova": true, "torrentfunk": true, "seedpeer": true,
}

// leadingSiteWord takes a site name off the front of a name and returns it with the rest of the name. It
// matches only a word from siteWords, and only when something is left after it, so a name that is nothing
// but a site keeps its only word.
func leadingSiteWord(base string) (site, rest string) {
	f := strings.Fields(base)
	if len(f) < 2 {
		return "", ""
	}
	first := strings.Trim(f[0], "[](){}:,")
	if !siteWords[strings.ToLower(first)] {
		return "", ""
	}
	rest = strings.TrimSpace(base[len(f[0]):])
	if rest == "" {
		return "", ""
	}
	return first, rest
}

// adultPrefix takes a site or studio off the front of an adult file name and returns it with the rest of
// the name. A name only counts as adult-shaped when it carries the adult mark or a release date, so a
// bracketed uploader group on an ordinary release is never read as a site. A host-style address
// ("site.com.Title...") is adult-shaped on its own.
func adultPrefix(base string) (site, rest string, host bool) {
	// An uploader tag rides on a scene series release, so a name that carries an episode marker keeps its
	// first word: that is not where a site goes.
	episodic := reSeasonEp.MatchString(base) || reAltEp.MatchString(base) || reSeasonWord.MatchString(base)
	if m := reLeadHost.FindStringSubmatch(base); m != nil {
		return m[1], strings.TrimSpace(base[len(m[0]):]), true
	}
	if episodic {
		return "", "", false
	}
	if m := reLeadBracket.FindStringSubmatch(base); m != nil {
		if inner := strings.TrimSpace(m[1]); inner != "" && !tagPhrase(inner) {
			return inner, strings.TrimSpace(base[len(m[0]):]), false
		}
	}
	if m := reLeadDash.FindStringSubmatch(base); m != nil {
		if rest := strings.TrimSpace(m[2]); len(strings.Fields(normalizeRelease(rest))) >= 2 {
			return m[1], rest, false
		}
	}
	return "", "", false
}

// containerWord is a file container, not a release group: a name that ends "...x264-MKV" ends with its
// container, so the word after the last dash is not the group.
var containerWord = map[string]bool{"mkv": true, "mp4": true, "avi": true, "m4v": true, "webm": true, "mov": true, "mpg": true, "wmv": true, "flv": true}
