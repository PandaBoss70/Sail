package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// checkMetaKey makes one small authenticated call to the service the key belongs to. The key is only
// sent to that service and is never logged or returned. Same result words as the subtitle key check.
func checkMetaKey(ctx context.Context, service, key string) string {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var b []byte
	var code int
	var err error
	switch service {
	case "tmdb":
		b, code, err = metaGet(ctx, tmdbBase+"/search/movie?api_key="+url.QueryEscape(key)+"&query=matrix", nil, 1<<20)
	case "mdblist":
		b, code, err = metaGet(ctx, mdblistBase+"/?apikey="+url.QueryEscape(key)+"&i=tt0133093", nil, 1<<20)
	case "tvdb":
		code := tvdbLoginStatus(ctx, key)
		switch code {
		case 200:
			return keyValid
		case 401, 403:
			return keyInvalid
		}
		return keyUnreachable
	case "fanart":
		b, code, err = metaGet(ctx, fanartBase+"/movies/tt0133093?api_key="+url.QueryEscape(key), nil, 2<<20)
	case "omdb":
		b, code, err = metaGet(ctx, omdbBase+"?apikey="+url.QueryEscape(key)+"&t=matrix&type=movie", nil, 1<<20)
	case "theporndb":
		// The account endpoint is the only one that answers for a signed-in token alone.
		b, code, err = metaGet(ctx, tpdbBase+"/auth/user", map[string]string{"Authorization": "Bearer " + key, "Accept": "application/json"}, 1<<20)
		switch {
		case code == 200:
			return keyValid
		case code == 401:
			return keyInvalid
		case code == 403:
			// A refused token answers with a short JSON message; a blocked request answers HTML.
			if json.Valid(b) || strings.Contains(strings.ToLower(string(b)), "unauthenticated") {
				return keyInvalid
			}
			return keyUnreachable
		}
		return keyUnreachable
	default:
		return keyUnreachable
	}
	if code == 401 || code == 403 {
		return keyInvalid
	}
	if code == 0 || code >= 500 {
		return keyUnreachable
	}
	if code >= 400 {
		// TMDB answers 404 for an unknown movie even with a good key; the checks above use real titles.
		return keyUnreachable
	}
	if err != nil {
		return keyUnreachable
	}
	if service == "omdb" || service == "mdblist" {
		var r struct {
			Response string `json:"Response"`
			Error    string `json:"Error"`
			ErrorMsg string `json:"error"`
		}
		if json.Unmarshal(b, &r) != nil {
			return keyUnreachable
		}
		e := strings.ToLower(r.Error)
		if e == "" {
			e = strings.ToLower(r.ErrorMsg)
		}
		if r.Response == "False" || e != "" {
			if strings.Contains(e, "key") || strings.Contains(e, "auth") || strings.Contains(e, "token") || strings.Contains(e, "invalid") || strings.Contains(e, "limit") {
				return keyInvalid
			}
			return keyUnreachable
		}
	}
	return keyValid
}

// tvdbLoginStatus posts a login with the key and returns only the HTTP status.
func tvdbLoginStatus(ctx context.Context, key string) int {
	req, err := http.NewRequestWithContext(ctx, "POST", tvdbBase+"/login", strings.NewReader(`{"apikey":`+strconvQ(key)+`}`))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", metaUserAgent)
	resp, err := metaHTTP.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode
}
