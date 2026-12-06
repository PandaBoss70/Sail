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
	reEpisodeWrd = regexp.MustCompile(`(?i)\bepisode[ ._-]*(\d{1,3})\b`)
	reGroupTail  = regexp.MustCompile(`\s*-\s*([A-Za-z][A-Za-z0-9]{0,23})\s*$`)
	reDashDigits = regexp.MustCompile(`\s*-\s*(\d{1,4})\s*$`)
	reH264       = regexp.MustCompile(`(?i)\bH\.(26[45])\b`)
	reAudioCh    = regexp.MustCompile(`(?i)\b(ddp|dd|aac|ac3|eac3|dts)[ .]?([257])\.([01])\b`)
	reChannels   = regexp.MustCompile(`\b([257])\.([01])\b`)
	reSeparators = regexp.MustCompile(`[._+\-]+`)
	reSpaces     = regexp.MustCompile(`\s+`)
	reYearToken  = regexp.MustCompile(`^(19|20)\d{2}$`)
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
	tagNoise   = map[string]bool{"proper": true, "repack": true, "rerip": true, "extended": true, "unrated": true, "remastered": true, "restored": true, "theatrical": true, "uncut": true, "multi": true, "multisub": true, "dual": true, "dubbed": true, "subbed": true, "sub": true, "subs": true, "internal": true, "limited": true, "complete": true, "final": true, "readnfo": true, "nfofix": true, "swesub": true, "hdr": true, "hdr10": true, "sdr": true, "dv": true, "dolby": true, "vision": true, "directors": true, "director": true, "cut": true, "fullhd": true, "retail": true, "ntb": true}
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
	if m := reGroupTail.FindStringSubmatchIndex(groupOn); m != nil && len(groupOn[m[2]:m[3]]) >= 3 && strings.ContainsAny(groupOn[:m[0]], " ._-") {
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
		if isReleaseTag(lt) {
			cut = i
			break
		}
		if reYearToken.MatchString(lt) && hasWord(titleTokens[:i]) {
			r.Year, _ = strconv.Atoi(lt)
			cut = i
			break
		}
	}
	var title []string
	for _, t := range titleTokens[:cut] {
		if tagNoise[strings.ToLower(t)] {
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
	return r
}

// hasWord reports whether any token before the year looks like part of a title, so a name that is
// only a number (1923, 1917, 2012) keeps its number as the title instead of reading it as a year.
func hasWord(tokens []string) bool {
	for _, t := range tokens {
		lt := strings.ToLower(t)
		if !isReleaseTag(lt) && !tagNoise[lt] {
			return true
		}
	}
	return false
}


// containerWord is a file container, not a release group: a name that ends "...x264-MKV" ends with its
// container, so the word after the last dash is not the group.
var containerWord = map[string]bool{"mkv": true, "mp4": true, "avi": true, "m4v": true, "webm": true, "mov": true, "mpg": true, "wmv": true, "flv": true}
