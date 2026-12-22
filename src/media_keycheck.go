package main

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// checkMetaKey makes one small authenticated call to the service the key belongs to. The key is only
// sent to that service and is never logged or returned. Same result words as the subtitle key check.
func checkMetaKey(ctx context.Context, service, key string) string {
	// Named for the per-request log line; the key travels in the address and is redacted there.
	ctx, cancel := context.WithTimeout(withMetaSource(ctx, service), 12*time.Second)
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
			// A used-up limit says nothing about the key; calling it invalid sends the user to
			// replace a key that works tomorrow.
			if strings.Contains(e, "limit") || strings.Contains(e, "quota") || strings.Contains(e, "too many") {
				return keyUnreachable
			}
			if strings.Contains(e, "key") || strings.Contains(e, "auth") || strings.Contains(e, "token") || strings.Contains(e, "invalid") {
				return keyInvalid
			}
			return keyUnreachable
		}
	}
	if service == "tmdb" || service == "fanart" {
		// Any 200 used to pass, including a block page or a captive portal's HTML. The answer has
		// to be the service's own JSON before the key is called good.
		if !json.Valid(b) {
			return keyUnreachable
		}
	}
	return keyValid
}

// tvdbLoginStatus posts a login with the key and returns only the HTTP status. It goes through
// metaDo like every other metadata request, so the attempt is logged; the key is in the body, which
// the log line never carries.
func tvdbLoginStatus(ctx context.Context, key string) int {
	_, code, _ := metaDo(ctx, "POST", tvdbBase+"/login", map[string]string{
		"Content-Type": "application/json",
	}, []byte(`{"apikey":`+strconvQ(key)+`}`), "", 1<<16)
	return code
}
