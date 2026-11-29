package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Local real protocol fixture. It records the requested destination but relays
// only to the test origin, so unknown hostnames cannot leave the test process.
func testSOCKS5Proxy(t *testing.T, origin string, reject bool) (string, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	var connections, remoteNames atomic.Int32
	var mu sync.Mutex
	open := map[net.Conn]bool{}
	var wg sync.WaitGroup
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			client, e := ln.Accept()
			if e != nil {
				return
			}
			connections.Add(1)
			mu.Lock()
			open[client] = true
			mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { client.Close(); mu.Lock(); delete(open, client); mu.Unlock() }()
				client.SetDeadline(time.Now().Add(10 * time.Second))
				var head [2]byte
				if _, e := io.ReadFull(client, head[:]); e != nil {
					return
				}
				if head[0] != 5 {
					return
				}
				methods := make([]byte, int(head[1]))
				if _, e := io.ReadFull(client, methods); e != nil {
					return
				}
				if reject {
					client.Write([]byte{5, 255})
					return
				}
				client.Write([]byte{5, 0})
				var request [4]byte
				if _, e := io.ReadFull(client, request[:]); e != nil {
					return
				}
				if request[0] != 5 || request[1] != 1 {
					return
				}
				var host string
				switch request[3] {
				case 1:
					address := make([]byte, 4)
					io.ReadFull(client, address)
					host = net.IP(address).String()
				case 4:
					address := make([]byte, 16)
					io.ReadFull(client, address)
					host = net.IP(address).String()
				case 3:
					var size [1]byte
					io.ReadFull(client, size[:])
					address := make([]byte, int(size[0]))
					io.ReadFull(client, address)
					host = string(address)
					remoteNames.Add(1)
				default:
					return
				}
				var port [2]byte
				if _, e := io.ReadFull(client, port[:]); e != nil {
					return
				}
				if host != "socks-origin.invalid" || binary.BigEndian.Uint16(port[:]) == 0 {
					return
				}
				up, e := net.DialTimeout("tcp", origin, time.Second)
				if e != nil {
					return
				}
				defer up.Close()
				client.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 1})
				client.SetDeadline(time.Time{})
				copied := make(chan struct{})
				go func() {
					io.Copy(up, client)
					if tcp, ok := up.(*net.TCPConn); ok {
						tcp.CloseWrite()
					}
					close(copied)
				}()
				io.Copy(client, up)
				client.Close()
				<-copied
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-done
		mu.Lock()
		for conn := range open {
			conn.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return "socks5://" + ln.Addr().String(), &connections, &remoteNames
}

func TestSOCKS5CapturedDirectFixedDynamicExactRemoteDNS(t *testing.T) {
	payload := bytes.Repeat([]byte("socks-five"), 180000)
	var originHits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		w.Header().Set("ETag", `"socks"`)
		http.ServeContent(w, r, "file", time.Time{}, bytes.NewReader(payload))
	}))
	defer origin.Close()
	for _, mode := range []string{"direct", "fixed", "dynamic"} {
		t.Run(mode, func(t *testing.T) {
			proxy, hits, names := testSOCKS5Proxy(t, strings.TrimPrefix(origin.URL, "http://"), false)
			a := testApp(t)
			a.state.MaxConnections = 1
			if mode != "direct" {
				a.state.MaxConnections = 4
			}
			j := &Job{ID: randomID(8), URL: "http://socks-origin.invalid/file", Name: mode + ".bin", Folder: t.TempDir(), Status: "paused", Proxy: DownloadProxy{Mode: "manual", URL: proxy}}
			a.state.Jobs = []*Job{j}
			if mode == "dynamic" {
				if e := a.prepareDynamicJob(j); e != nil {
					t.Fatal(e)
				}
			}
			j.Running = true
			j.Status = "downloading"
			a.download(context.Background(), j)
			if j.Status != "complete" {
				t.Fatal(j.Status, j.Error)
			}
			path, _ := a.paths(j)
			got, _ := os.ReadFile(path)
			if !bytes.Equal(got, payload) || hits.Load() < 1 || names.Load() != hits.Load() {
				t.Fatal("proxy/DNS mismatch", hits.Load(), names.Load())
			}
		})
	}
	if originHits.Load() < 3 {
		t.Fatal("origin unused")
	}
}

func TestSOCKS5FailureNeverDirectAndCancel(t *testing.T) {
	proxy, _, _ := testSOCKS5Proxy(t, "127.0.0.1:1", true)
	client := transferClientForProxy(DownloadProxy{Mode: "manual", URL: proxy})
	defer client.CloseIdleConnections()
	if _, e := client.Get("http://socks-origin.invalid/file"); e == nil {
		t.Fatal("proxy failure accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request, _ := http.NewRequestWithContext(ctx, "GET", "http://socks-origin.invalid/file", nil)
	if _, e := client.Do(request); e == nil {
		t.Fatal("cancel ignored")
	}
}

func TestSOCKS5HTTPSCertificateValidation(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("tls-through-socks")) }))
	defer origin.Close()
	proxy, _, _ := testSOCKS5Proxy(t, strings.TrimPrefix(origin.URL, "https://"), false)
	client := transferClientForProxy(DownloadProxy{Mode: "manual", URL: proxy})
	defer client.CloseIdleConnections()
	if response, e := client.Get("https://socks-origin.invalid/file"); e == nil {
		response.Body.Close()
		t.Fatal("untrusted TLS accepted")
	}
	// Trust only this fixture certificate and verify its genuine localhost name,
	// while SOCKS still receives the synthetic requested destination name.
	transport := client.Transport.(*http.Transport)
	config := origin.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	config.ServerName = "example.com"
	transport.TLSClientConfig = config
	response, e := client.Get("https://socks-origin.invalid/file")
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if string(body) != "tls-through-socks" {
		t.Fatal("wrong TLS response")
	}
}

func TestSOCKS5ValidationRejectsCredentialsAndOtherSchemes(t *testing.T) {
	for _, value := range []string{"socks5://user:pass@example.test:1080", "socks5h://example.test", "socks4://example.test:1080", "socks5://example.test:1080/path", "socks5h://example.test:1080?x"} {
		if _, e := normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: value}); e == nil {
			t.Fatal("invalid SOCKS policy accepted", value)
		}
	}
	for _, value := range []string{"socks5://EXAMPLE.test:1080", "socks5h://[::1]:1080"} {
		if _, e := normalizeDownloadProxy(DownloadProxy{Mode: "manual", URL: value}); e != nil {
			t.Fatal(e)
		}
	}
}

func TestSOCKS5CancelDuringHandshake(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, e := ln.Accept()
		if e == nil {
			accepted <- conn
		}
	}()
	client := transferClientForProxy(DownloadProxy{Mode: "manual", URL: "socks5://" + ln.Addr().String()})
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithCancel(context.Background())
	request, _ := http.NewRequestWithContext(ctx, "GET", "http://socks-origin.invalid/file", nil)
	done := make(chan error, 1)
	go func() {
		response, e := client.Do(request)
		if response != nil {
			response.Body.Close()
		}
		done <- e
	}()
	var conn net.Conn
	select {
	case conn = <-accepted:
		defer conn.Close()
	case <-time.After(time.Second):
		cancel()
		t.Fatal("proxy not reached")
	}
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("cancel succeeded unexpectedly")
		}
	case <-time.After(time.Second):
		t.Fatal("SOCKS handshake cancel stuck")
	}
}

func TestSOCKS5CapturedMetadataReplacementZIP(t *testing.T) {
	payload := bytes.Repeat([]byte("socks-metadata"), 10000)
	zipData := zipFixture(t)
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://socks-origin.invalid/file", 302)
			return
		}
		w.Header().Set("ETag", `"socks-metadata"`)
		data := payload
		if r.URL.Path == "/file.zip" {
			data = zipData
		}
		http.ServeContent(w, r, "file", time.Unix(1700000000, 0), bytes.NewReader(data))
	}))
	defer origin.Close()
	proxy, _, _ := testSOCKS5Proxy(t, strings.TrimPrefix(origin.URL, "http://"), false)
	a := testApp(t)
	captured := DownloadProxy{Mode: "manual", URL: proxy}
	j := &Job{ID: randomID(8), URL: "http://socks-origin.invalid/file", Name: "file.bin", Status: "paused", Proxy: captured, ETag: `"socks-metadata"`, Done: 32000, Total: int64(len(payload))}
	a.state.Jobs = []*Job{j}
	a.state.DownloadProxy = DownloadProxy{Mode: "direct"}
	_, part := a.paths(j)
	os.MkdirAll(filepath.Dir(part), 0700)
	os.WriteFile(part, payload[:32000], 0600)
	w := httptest.NewRecorder()
	a.metadata(w, httptest.NewRequest("GET", "http://"+a.host+"/metadata", nil), j.ID)
	if w.Code != 200 || hits.Load() == 0 {
		t.Fatal("metadata", w.Code, hits.Load())
	}
	before := hits.Load()
	if e := a.replaceDownloadAddress(context.Background(), j.ID, "http://socks-origin.invalid/redirect"); e != nil {
		t.Fatal(e)
	}
	if hits.Load()-before != 4 {
		t.Fatal("replacement capture", hits.Load()-before)
	}
	j.URL = "http://socks-origin.invalid/file.zip"
	j.Status = "pending"
	before = hits.Load()
	response := repairRequest(t, a, "zip-preview", map[string]interface{}{"ID": j.ID})
	if response.Code != 200 || hits.Load()-before != 3 || j.Status != "pending" {
		t.Fatal("ZIP captured proxy", response.Code, response.Body.String(), hits.Load()-before)
	}
}

func TestSOCKS5HandshakeTimeoutWithoutTransferDeadline(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, e := ln.Accept()
		if e == nil {
			defer conn.Close()
			io.Copy(io.Discard, conn)
		}
	}()
	start := time.Now()
	if conn, e := dialDownloadSOCKS(context.Background(), ln.Addr().String(), "socks-origin.invalid:80", 40*time.Millisecond); e == nil {
		conn.Close()
		t.Fatal("stalled handshake accepted")
	}
	if time.Since(start) > time.Second {
		t.Fatal("handshake not bounded")
	}
	<-done
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "3")
		w.Write([]byte("a"))
		w.(http.Flusher).Flush()
		time.Sleep(150 * time.Millisecond)
		w.Write([]byte("bc"))
	}))
	defer origin.Close()
	proxy, _, _ := testSOCKS5Proxy(t, strings.TrimPrefix(origin.URL, "http://"), false)
	transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialDownloadSOCKS(ctx, strings.TrimPrefix(proxy, "socks5://"), address, 50*time.Millisecond)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	response, e := client.Get("http://socks-origin.invalid/file")
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	body, e := io.ReadAll(response.Body)
	if e != nil || string(body) != "abc" {
		t.Fatal("setup deadline leaked into transfer", string(body), e)
	}
}

func TestSOCKS5ProductionHandshakeBound(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, e := ln.Accept()
		if e == nil {
			defer conn.Close()
			io.Copy(io.Discard, conn)
		}
	}()
	client := transferClientForProxy(DownloadProxy{Mode: "manual", URL: "socks5://" + ln.Addr().String()})
	defer client.CloseIdleConnections()
	start := time.Now()
	if response, e := client.Get("http://socks-origin.invalid/file"); e == nil {
		response.Body.Close()
		t.Fatal("unanswered handshake accepted")
	}
	elapsed := time.Since(start)
	if elapsed < 19*time.Second || elapsed > 24*time.Second {
		t.Fatal("production setup deadline", elapsed)
	}
	<-done
}
