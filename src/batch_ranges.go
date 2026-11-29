package main

// Pure URL-list helpers. They never inspect the network, queue jobs, touch files,
// supply credentials or start transfers. Callers must review candidates first.
import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	SailBatchMaximum    = 1000
	SailURLMaximumBytes = 16384
)

// Template has exactly one literal * in its path or query, never its authority.
// Numbers are unsigned decimal integers. Letters are single ASCII A-Z or a-z
// with matching case. Both ranges ascend inclusively. Padding is minimum numeric
// width, not a truncation limit; leading zeros in From/To do not imply padding.
type BatchRangeSpec struct {
	Template string
	Kind     string // "numbers" or "letters"
	From     string
	To       string
	Padding  int // numbers only, 0..32
	Limit    int // 0 defaults to 1000; callers can impose a smaller bound
}
type BatchRangePreview struct {
	Count  int    `json:"count"`
	First  string `json:"first"`
	Second string `json:"second,omitempty"` // empty for a one-item range
	Last   string `json:"last"`
}
type batchRangePlan struct {
	template       string
	start          uint64
	count, padding int
	letters        bool
}

// ValidateSailListURL rejects implicit credentials and ambiguous/control input.
// It preserves the exact URL bytes, including case, escapes, query order and
// fragments. It does not promise that the URL exists or points to a file.
func ValidateSailListURL(raw string) error {
	if raw == "" || len(raw) > SailURLMaximumBytes || !utf8.ValidString(raw) {
		return errors.New("Invalid or overlong HTTP(S) URL")
	}
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 || strings.ContainsAny(raw, "\\<>\"`") {
		return errors.New("URL contains whitespace or unsafe characters")
	}
	u, e := url.Parse(raw)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return errors.New("Use an HTTP(S) URL without embedded credentials")
	}
	if strings.HasSuffix(u.Host, ":") {
		return errors.New("Invalid URL port")
	}
	if p := u.Port(); p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n < 1 || n > 65535 {
			return errors.New("Invalid URL port")
		}
	}
	return nil
}
func compileBatchRange(spec BatchRangeSpec) (batchRangePlan, error) {
	bad := func(msg string) (batchRangePlan, error) { return batchRangePlan{}, errors.New(msg) }
	if spec.Limit < 0 || spec.Limit > SailBatchMaximum {
		return bad("Batch limit must be between 1 and 1000")
	}
	limit := spec.Limit
	if limit == 0 {
		limit = SailBatchMaximum
	}
	if strings.Count(spec.Template, "*") != 1 {
		return bad("Batch template must contain exactly one wildcard (*)")
	}
	if spec.Padding < 0 || spec.Padding > 32 {
		return bad("Numeric padding must be between 0 and 32")
	}
	// Parse with a harmless replacement to establish the wildcard's location.
	candidate := strings.Replace(spec.Template, "*", "0", 1)
	if e := ValidateSailListURL(candidate); e != nil {
		return batchRangePlan{}, e
	}
	authorityStart := strings.Index(spec.Template, "://") + 3
	authorityEnd := len(spec.Template)
	if i := strings.IndexAny(spec.Template[authorityStart:], "/?#"); i >= 0 {
		authorityEnd = authorityStart + i
	}
	wildcard := strings.IndexByte(spec.Template, '*')
	if wildcard < authorityEnd {
		return bad("Batch wildcard cannot change the URL scheme or host")
	}
	if hash := strings.IndexByte(spec.Template, '#'); hash >= 0 && wildcard > hash {
		return bad("Batch wildcard cannot occur in a URL fragment")
	}
	plan := batchRangePlan{template: spec.Template, padding: spec.Padding}
	var end uint64
	switch spec.Kind {
	case "numbers":
		decimal := func(s string) bool {
			if s == "" {
				return false
			}
			for _, r := range s {
				if r < '0' || r > '9' {
					return false
				}
			}
			return true
		}
		if !decimal(spec.From) || !decimal(spec.To) {
			return bad("Numeric bounds must be nonnegative decimal integers")
		}
		var e error
		plan.start, e = strconv.ParseUint(spec.From, 10, 64)
		if e != nil {
			return bad("Numeric range exceeds 64-bit integer bounds")
		}
		end, e = strconv.ParseUint(spec.To, 10, 64)
		if e != nil {
			return bad("Numeric range exceeds 64-bit integer bounds")
		}
	case "letters":
		if spec.Padding != 0 {
			return bad("Letter ranges do not use numeric padding")
		}
		if len(spec.From) != 1 || len(spec.To) != 1 {
			return bad("Letter bounds must be single ASCII letters of the same case")
		}
		a, b := spec.From[0], spec.To[0]
		if !((a >= 'A' && a <= 'Z' && b >= 'A' && b <= 'Z') || (a >= 'a' && a <= 'z' && b >= 'a' && b <= 'z')) {
			return bad("Letter bounds must be single ASCII letters of the same case")
		}
		plan.start, end, plan.letters = uint64(a), uint64(b), true
	default:
		return bad("Choose numeric or letter batch mode")
	}
	if end < plan.start {
		return bad("Batch range must ascend from From to To")
	}
	// Subtract first to avoid overflow for MaxUint64; never allocate on huge input.
	if end-plan.start >= uint64(limit) {
		return bad("Batch range exceeds the candidate limit")
	}
	plan.count = int(end-plan.start) + 1
	return plan, nil
}
func (p batchRangePlan) at(i int) string {
	value := p.start + uint64(i)
	var replacement string
	if p.letters {
		replacement = string(rune(value))
	} else {
		replacement = strconv.FormatUint(value, 10)
		if len(replacement) < p.padding {
			replacement = strings.Repeat("0", p.padding-len(replacement)) + replacement
		}
	}
	return strings.Replace(p.template, "*", replacement, 1)
}

// Preview validates the same plan as expansion without allocating a URL list.
func PreviewBatchRange(spec BatchRangeSpec) (BatchRangePreview, error) {
	plan, e := compileBatchRange(spec)
	if e != nil {
		return BatchRangePreview{}, e
	}
	out := BatchRangePreview{Count: plan.count, First: plan.at(0), Last: plan.at(plan.count - 1)}
	if plan.count > 1 {
		out.Second = plan.at(1)
	}
	for _, raw := range []string{out.First, out.Last} {
		if e := ValidateSailListURL(raw); e != nil {
			return BatchRangePreview{}, e
		}
	}
	return out, nil
}

// Generate is all-or-nothing. Cancellation returns no partial candidate list.
func GenerateBatchRange(ctx context.Context, spec BatchRangeSpec) ([]string, error) {
	if ctx == nil {
		return nil, errors.New("A cancellation context is required")
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	plan, e := compileBatchRange(spec)
	if e != nil {
		return nil, e
	}
	out := make([]string, 0, plan.count)
	for i := 0; i < plan.count; i++ {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		raw := plan.at(i)
		if e := ValidateSailListURL(raw); e != nil {
			return nil, fmt.Errorf("Invalid batch candidate %d: %w", i+1, e)
		}
		out = append(out, raw)
	}
	return out, nil
}
