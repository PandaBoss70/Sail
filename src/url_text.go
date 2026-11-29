package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Sail text interchange is UTF-8, one complete URL per exported line. It is NOT
// another program's export file, a job/state backup, an HTML parser, or a partial-download migration.
// Import also finds HTTP(S) URL tokens in ordinary prose. Whitespace, ASCII double
// quotes, angle brackets and backticks delimit tokens. It deliberately never
// strips punctuation, decodes HTML entities, percent-decodes, sorts query keys,
// removes fragments or otherwise rewrites a signed URL. Review punctuation in
// prose before accepting. A leading UTF-8 BOM and CRLF line endings are allowed.
type URLTextLimits struct {
	MaxBytes int // 0 => 1 MiB, hard maximum 8 MiB
	MaxURLs  int // counts occurrences including duplicates/rejections; 0 => 1000
}
type URLTextRejection struct {
	Line   int    `json:"line"`
	Column int    `json:"column"`
	URL    string `json:"url"`
	Reason string `json:"reason"`
}
type URLTextDuplicate struct {
	Line   int    `json:"line"`
	Column int    `json:"column"`
	URL    string `json:"url"`
}
type URLTextReview struct {
	URLs        []string           `json:"urls"` // first-seen order, byte-identical, exact duplicates removed
	Rejected    []URLTextRejection `json:"rejected"`
	Duplicates  []URLTextDuplicate `json:"duplicates"`
	Occurrences int                `json:"occurrences"`
}

func normalizedURLTextLimits(l URLTextLimits) (URLTextLimits, error) {
	if l.MaxBytes == 0 {
		l.MaxBytes = 1 << 20
	}
	if l.MaxURLs == 0 {
		l.MaxURLs = SailBatchMaximum
	}
	if l.MaxBytes < 1 || l.MaxBytes > 8<<20 || l.MaxURLs < 1 || l.MaxURLs > SailBatchMaximum {
		return l, errors.New("Invalid URL text limits")
	}
	return l, nil
}
func textURLDelimiter(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\v' || b == '\f' || b == '<' || b == '>' || b == '"' || b == '`'
}
func hasURLPrefix(s string, i int) bool {
	return len(s)-i >= 7 && strings.EqualFold(s[i:i+7], "http://") || len(s)-i >= 8 && strings.EqualFold(s[i:i+8], "https://")
}

// ParseURLText returns candidates for explicit review, never starts downloads.
// Hard bound/cancellation/encoding failures return no partial result.
func ParseURLText(ctx context.Context, text string, limits URLTextLimits) (URLTextReview, error) {
	empty := URLTextReview{}
	if ctx == nil {
		return empty, errors.New("A cancellation context is required")
	}
	if e := ctx.Err(); e != nil {
		return empty, e
	}
	l, e := normalizedURLTextLimits(limits)
	if e != nil {
		return empty, e
	}
	if len(text) > l.MaxBytes {
		return empty, errors.New("URL text exceeds the byte limit")
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return empty, errors.New("URL text must be valid UTF-8 without NUL bytes")
	}
	text = strings.TrimPrefix(text, "\ufeff")
	out := URLTextReview{URLs: []string{}, Rejected: []URLTextRejection{}, Duplicates: []URLTextDuplicate{}}
	seen := map[string]bool{}
	line, column := 1, 1
	for i := 0; i < len(text); {
		if i%1024 == 0 {
			if e := ctx.Err(); e != nil {
				return empty, e
			}
		}
		if !hasURLPrefix(text, i) {
			_, n := utf8.DecodeRuneInString(text[i:])
			if text[i] == '\n' {
				line++
				column = 1
			} else {
				column++
			}
			i += n
			continue
		}
		// Do not turn the suffix of another scheme/token into a new URL.
		if i > 0 && !textURLDelimiter(text[i-1]) && text[i-1] != '(' && text[i-1] != '[' && text[i-1] != '=' && text[i-1] != ':' {
			i++
			column++
			continue
		}
		end := i
		for end < len(text) && !textURLDelimiter(text[end]) {
			if end%1024 == 0 {
				if e := ctx.Err(); e != nil {
					return empty, e
				}
			}
			end++
		}
		raw := text[i:end]
		out.Occurrences++
		if out.Occurrences > l.MaxURLs {
			return empty, errors.New("URL text exceeds the candidate limit")
		}
		if e := ValidateSailListURL(raw); e != nil {
			out.Rejected = append(out.Rejected, URLTextRejection{line, column, raw, e.Error()})
		} else if seen[raw] {
			out.Duplicates = append(out.Duplicates, URLTextDuplicate{line, column, raw})
		} else {
			seen[raw] = true
			out.URLs = append(out.URLs, raw)
		}
		column += utf8.RuneCountInString(raw)
		i = end
	}
	if e := ctx.Err(); e != nil {
		return empty, e
	}
	return out, nil
}

// ExportURLText does not deduplicate or reorder the explicitly selected URLs.
// Complete validation occurs before creating output; any invalid URL aborts.
// URLs may still contain private query tokens. Callers must treat the resulting
// text as sensitive and obtain a destination/audience decision before sharing.
func ExportURLText(ctx context.Context, urls []string, limits URLTextLimits) (string, error) {
	if ctx == nil {
		return "", errors.New("A cancellation context is required")
	}
	if e := ctx.Err(); e != nil {
		return "", e
	}
	l, e := normalizedURLTextLimits(limits)
	if e != nil {
		return "", e
	}
	if len(urls) > l.MaxURLs {
		return "", errors.New("URL text exceeds the candidate limit")
	}
	bytes := 0
	for i, raw := range urls {
		if e := ctx.Err(); e != nil {
			return "", e
		}
		if e := ValidateSailListURL(raw); e != nil {
			return "", fmt.Errorf("Invalid export URL %d: %w", i+1, e)
		}
		bytes += len(raw) + 1
		if bytes > l.MaxBytes {
			return "", errors.New("URL text exceeds the byte limit")
		}
	}
	if len(urls) == 0 {
		return "", nil
	}
	return strings.Join(urls, "\n") + "\n", nil
}
