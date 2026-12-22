package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Results of a key check. "unreachable" covers network failures, rate limits and server errors,
// so a service that is down is never shown as a wrong key.
const (
	keyValid       = "valid"
	keyInvalid     = "invalid"
	keyUnreachable = "unreachable"
)

// checkSubKey sends one small authenticated search to the service the key belongs to. The key is only
// sent to that service and is never logged or returned.
func checkSubKey(ctx context.Context, service, key string) string {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var b []byte
	var code int
	var err error
	switch service {
	case "subsource":
		b, code, err = subGet(ctx, subSourceBase+"/movies/search?searchType=text&q=matrix", map[string]string{"X-API-Key": key}, 1<<20)
	case "subdl":
		v := url.Values{"api_key": {key}, "film_name": {"matrix"}, "type": {"movie"}, "subs_per_page": {"1"}}
		b, code, err = subGet(ctx, subDLBase+"/subtitles?"+v.Encode(), nil, 1<<20)
	case "opensubtitles":
		return checkOpenSubKey(ctx, key)
	default:
		return keyUnreachable
	}
	if code == 0 {
		return keyUnreachable
	}
	if code == 401 || code == 403 {
		return keyInvalid
	}
	if code >= 400 {
		return keyUnreachable
	}
	if err != nil {
		return keyUnreachable
	}
	if service == "subdl" {
		// SubDL answers 200 with status:false and an error text when the key is wrong.
		var r struct {
			Status *bool  `json:"status"`
			Error  string `json:"error"`
		}
		if json.Unmarshal(b, &r) != nil || r.Status == nil {
			return keyUnreachable
		}
		if !*r.Status {
			e := strings.ToLower(r.Error)
			if strings.Contains(e, "key") || strings.Contains(e, "auth") || strings.Contains(e, "token") || strings.Contains(e, "unauthor") {
				return keyInvalid
			}
			return keyUnreachable
		}
	}
	return keyValid
}

func validSubService(s string) bool {
	for _, x := range subServices {
		if x == s {
			return true
		}
	}
	return false
}

// OpenSubtitles accepts any non-empty Api-Key on its search call, so the search cannot tell a wrong key.
// Its download call does check the key: a wrong key is answered with 403 before the file is even looked at.
// Asking for a file that does not exist costs no download quota.
func checkOpenSubKey(ctx context.Context, key string) string {
	req, err := http.NewRequestWithContext(ctx, "POST", openSubBase+"/download", bytes.NewReader([]byte(`{"file_id":1}`)))
	if err != nil {
		return keyUnreachable
	}
	req.Header.Set("User-Agent", subUserAgent)
	req.Header.Set("Api-Key", key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := subHTTP.Do(req)
	if err != nil {
		return keyUnreachable
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode == 403:
		return keyInvalid
	case resp.StatusCode == 400 || resp.StatusCode == 429 || resp.StatusCode >= 500:
		// 401 stays valid: the key was accepted and only the account login is missing, which is
		// how this service answers a good key for a file it will not hand over. A 400 is the
		// request itself being refused, which proves nothing about the key either way.
		return keyUnreachable
	}
	return keyValid
}
