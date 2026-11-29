package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// Standalone preflight. No bytes accepted until all metadata can bind the fixed
// final URL and strong identity. Request carries captured UA/referrer policy.
func probeDynamicResource(ctx context.Context, client *http.Client, newRequest func(context.Context) (*http.Request, error)) (string, int64, string, error) {
	return probeDynamicResourceDate(ctx, client, newRequest, nil)
}
func probeDynamicResourceDate(ctx context.Context, client *http.Client, newRequest func(context.Context) (*http.Request, error), modified *string) (string, int64, string, error) {
	request, e := newRequest(ctx)
	if e != nil {
		return "", 0, "", e
	}
	request.Method = "HEAD"
	request.Header.Set("Accept-Encoding", "identity")
	response, e := client.Do(request)
	if e != nil {
		return "", 0, "", proxyRefusalError(e)
	}
	defer response.Body.Close()
	if response.StatusCode == 407 {
		return "", 0, "", errProxyLoginRefused
	}
	if response.StatusCode == 502 || response.StatusCode == 503 || response.StatusCode == 504 {
		return "", 0, "", dynamicHTTPStatusError{Status: response.StatusCode, RetryAfter: response.Header.Get("Retry-After")}
	}
	if response.StatusCode != 200 || response.ContentLength < 1024*1024 || !strings.EqualFold(response.Header.Get("Accept-Ranges"), "bytes") || !strongDynamicETag(response.Header.Get("ETag")) || response.Header.Get("Content-Encoding") != "" || response.Request == nil || response.Request.URL == nil {
		return "", 0, "", errors.New("Server does not support validated dynamic ranges")
	}
	if modified != nil {
		*modified = response.Header.Get("Last-Modified")
	}
	return response.Request.URL.String(), response.ContentLength, response.Header.Get("ETag"), nil
}
