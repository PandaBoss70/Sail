package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// errContentEncoding is returned when a server sends the file compressed even though Sail asked for
// the file itself (Accept-Encoding: identity). Saving that body under the file's name would produce
// a damaged file that looks complete, so the transfer stops instead.
var errContentEncoding = errors.New("The server sent the file compressed even though Sail asked for the file itself, so the download was stopped to avoid saving a damaged file")

// nonIdentityContentEncoding reports whether a response body is compressed in a way Sail did not
// ask for. A body the transport already decompressed (Uncompressed) no longer matches the lengths
// and ranges the headers describe, so it is treated the same way.
func nonIdentityContentEncoding(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	if resp.Uncompressed {
		return true
	}
	for _, value := range resp.Header.Values("Content-Encoding") {
		for _, token := range strings.Split(value, ",") {
			token = strings.TrimSpace(token)
			if token != "" && !strings.EqualFold(token, "identity") {
				return true
			}
		}
	}
	return false
}

// parseContentRange parses "bytes <start>-<end>/<total>". The total is -1 when the server sends
// "bytes <start>-<end>/*" (it does not know or will not say the full size).
func parseContentRange(value string) (start, end, total int64, ok bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "bytes ") {
		return 0, 0, 0, false
	}
	span, size, found := strings.Cut(strings.TrimSpace(value[len("bytes "):]), "/")
	if !found {
		return 0, 0, 0, false
	}
	first, last, found := strings.Cut(span, "-")
	if !found {
		return 0, 0, 0, false
	}
	var e error
	if start, e = strconv.ParseInt(strings.TrimSpace(first), 10, 64); e != nil || start < 0 {
		return 0, 0, 0, false
	}
	if end, e = strconv.ParseInt(strings.TrimSpace(last), 10, 64); e != nil || end < start {
		return 0, 0, 0, false
	}
	if strings.TrimSpace(size) == "*" {
		return start, end, -1, true
	}
	if total, e = strconv.ParseInt(strings.TrimSpace(size), 10, 64); e != nil || total <= end {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

// parseUnsatisfiableRange parses the Content-Range of a 416 answer, "bytes */<total>".
func parseUnsatisfiableRange(value string) (total int64, ok bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "bytes */") {
		return 0, false
	}
	total, e := strconv.ParseInt(strings.TrimSpace(value[len("bytes */"):]), 10, 64)
	if e != nil || total < 0 {
		return 0, false
	}
	return total, true
}
