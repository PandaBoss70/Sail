package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestOrdinaryFileLifecycleVariants(t *testing.T) {
	data := bytes.Repeat([]byte("file-content-"), 1000)
	for _, kind := range []string{"head405", "chunked", "redirect", "unexpected206", "truncated206", "chunked206"} {
		t.Run(kind, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "HEAD" {
					if kind == "head405" {
						w.WriteHeader(405)
						return
					}
					w.Header().Set("Content-Length", fmt.Sprint(len(data)))
					return
				}
				if kind == "redirect" && r.URL.Path != "/actual" {
					http.Redirect(w, r, "/actual", 302)
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				if kind == "unexpected206" || kind == "truncated206" || kind == "chunked206" {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", func() int {
						if kind == "unexpected206" {
							return len(data)/2 - 1
						}
						return len(data) - 1
					}(), len(data)))
					w.WriteHeader(206)
					if kind == "chunked206" {
						w.(http.Flusher).Flush()
						w.Write(data)
						return
					}
					w.Write(data[:len(data)/2])
					return
				}
				if kind == "chunked" {
					w.(http.Flusher).Flush()
				} else {
					w.Header().Set("Content-Length", fmt.Sprint(len(data)))
				}
				w.Write(data)
			}))
			defer s.Close()
			a := testApp(t)
			a.state.MaxConnections = 1
			j := &Job{ID: "variant", URL: s.URL, Name: "actual.bin", Status: "downloading", Running: true}
			a.state.Jobs = []*Job{j}
			a.download(context.Background(), j)
			if kind == "unexpected206" || kind == "truncated206" {
				if j.Status == "complete" {
					t.Fatal("incomplete partial response falsely completed")
				}
				return
			}
			if j.Status != "complete" {
				t.Fatal(j.Status, j.Error)
			}
			dest, _ := a.paths(j)
			b, e := os.ReadFile(dest)
			if e != nil || !bytes.Equal(data, b) {
				t.Fatal("wrong completed bytes", e)
			}
		})
	}
}
