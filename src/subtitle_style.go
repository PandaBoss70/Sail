package main

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Subtitle appearance for the player. The default font is Arial: it ships with every supported Windows and
// covers Latin, Arabic, Hebrew, Cyrillic and Greek. For scripts it lacks (Chinese, Hindi and others) the player's
// text engine falls back to another installed font by itself, so no letter turns into an empty box.
const defaultSubFont = "Arial"

var subColorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func orColor(v, def string) string {
	if subColorRe.MatchString(v) {
		return strings.ToUpper(v)
	}
	return def
}

func clampInt(v, lo, hi, def int) int {
	if v == 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// cleanSubStyle keeps the appearance values in range and fills the defaults.
func (s TorrentSettings) cleanSubStyle() TorrentSettings {
	s.SubFont = strings.TrimSpace(s.SubFont)
	if len(s.SubFont) > 80 || strings.ContainsAny(s.SubFont, ",\r\n\"") {
		s.SubFont = ""
	}
	s.SubSize = clampInt(s.SubSize, 20, 100, 36)
	if s.SubRaise < 0 {
		s.SubRaise = 0
	}
	if s.SubRaise > 60 {
		s.SubRaise = 60
	}
	s.SubOutlineWidth = clampInt(s.SubOutlineWidth, 1, 10, 3)
	s.SubTextColor = orColor(s.SubTextColor, "#FFFFFF")
	s.SubOutlineColor = orColor(s.SubOutlineColor, "#000000")
	s.SubBackColor = orColor(s.SubBackColor, "#000000")
	s.SubTextOpacity = clampInt(s.SubTextOpacity, 10, 100, 100)
	s.SubBackOpacity = clampInt(s.SubBackOpacity, 5, 100, 60)
	return s
}

func alphaHex(color string, opacityPct int) string {
	a := opacityPct * 255 / 100
	return fmt.Sprintf("#%02X%s", a, strings.TrimPrefix(color, "#"))
}

// subStyleArgs turns the settings into player options. They style plain subtitles (.srt, .vtt); a styled .ass
// file keeps the look its author gave it.
func subStyleArgs(s TorrentSettings) []string {
	s = s.cleanSubStyle()
	font := s.SubFont
	if font == "" {
		font = defaultSubFont
	}
	args := []string{
		"--sub-font=" + font,
		fmt.Sprintf("--sub-font-size=%d", s.SubSize),
		fmt.Sprintf("--sub-pos=%d", 100-s.SubRaise),
		"--sub-color=" + alphaHex(s.SubTextColor, s.SubTextOpacity),
	}
	switch {
	case s.SubBox:
		args = append(args, "--sub-border-style=background-box", "--sub-back-color="+alphaHex(s.SubBackColor, s.SubBackOpacity), "--sub-border-size=1.5", "--sub-border-color="+alphaHex(s.SubBackColor, s.SubBackOpacity))
	case s.NoSubOutline:
		args = append(args, "--sub-border-size=0", "--sub-shadow-offset=0")
	default:
		args = append(args, fmt.Sprintf("--sub-border-size=%d", s.SubOutlineWidth), "--sub-border-color="+alphaHex(s.SubOutlineColor, 100))
	}
	if s.SubShadow && !s.SubBox {
		args = append(args, "--sub-shadow-offset=2", "--sub-shadow-color=#B3000000")
	}
	return args
}

// fallbackFonts is shown where the installed fonts cannot be listed.
var fallbackFonts = []string{"Arial", "Segoe UI", "Tahoma", "Calibri", "Verdana", "Times New Roman", "Courier New", "Consolas", "Trebuchet MS", "Sakkal Majalla", "Traditional Arabic", "Simplified Arabic", "Microsoft YaHei", "Nirmala UI"}

func uniqueSortedFonts(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range in {
		f = strings.TrimSpace(f)
		if f == "" || seen[strings.ToLower(f)] || len(f) > 80 || strings.ContainsAny(f, ",\"") {
			continue
		}
		seen[strings.ToLower(f)] = true
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

var fontSuffixRe = regexp.MustCompile(`(?i)\s*\((truetype|opentype|all res|vga res|8514 res)\)\s*$`)

// fontNamesFromRegistryValueNames turns names such as "Arial (TrueType)" or "Cambria & Cambria Math (TrueType)" into
// family names.
func fontNamesFromRegistryValueNames(names []string) []string {
	var out []string
	for _, n := range names {
		n = fontSuffixRe.ReplaceAllString(n, "")
		for _, part := range strings.Split(n, " & ") {
			out = append(out, part)
		}
	}
	return uniqueSortedFonts(out)
}

// installedFonts is replaced on Windows by a registry reader.
var installedFonts = func() []string { return uniqueSortedFonts(fallbackFonts) }

// withArial keeps Arial in the list even when the registry does not name it.
func withArial(in []string) []string { return uniqueSortedFonts(append(in, "Arial")) }
