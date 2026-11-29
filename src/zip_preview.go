package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
)

const zipPreviewBudget int64 = 8 * 1024 * 1024
const zipPreviewLimit = 10000

var errZIPPreview = errors.New("ZIP preview requires an unchanged standard ZIP with byte-range support")

type ZIPPreviewEntry struct {
	Name                 string
	Compressed, Size     uint64
	Modified             string
	Directory, Encrypted bool
}
type ZIPPreview struct {
	Entries   []ZIPPreviewEntry
	Size      int64
	BytesRead int64
}
type remoteZIPReader struct {
	ctx                            context.Context
	client                         *http.Client
	url, etag, referrer, userAgent string
	total, used                    int64
	requests                       int
	mu                             sync.Mutex
}

func (r *remoteZIPReader) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := int64(len(p))
	if n == 0 {
		return 0, nil
	}
	if off < 0 || off > r.total || n > r.total-off {
		return 0, errZIPPreview
	}
	if r.requests >= 64 || n > zipPreviewBudget-r.used {
		return 0, errors.New("ZIP preview exceeds its safe metadata limit")
	}
	r.requests++
	r.used += n
	req, e := http.NewRequestWithContext(r.ctx, "GET", r.url, nil)
	if e != nil {
		return 0, e
	}
	setDownloadReferrer(req, r.referrer)
	setDownloadUserAgent(req, r.userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("If-Match", r.etag)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	resp, e := r.client.Do(req)
	if e != nil {
		return 0, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("ETag") != r.etag || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, r.total) || resp.ContentLength != n || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") || resp.Header.Get("Content-Encoding") != "" {
		return 0, errZIPPreview
	}
	got, e := io.ReadFull(resp.Body, p)
	if e != nil {
		return got, errZIPPreview
	}
	var extra [1]byte
	if count, _ := resp.Body.Read(extra[:]); count != 0 {
		return got, errZIPPreview
	}
	return got, nil
}
func previewRemoteZIP(ctx context.Context, raw, referrer, userAgent string, policies ...DownloadProxy) (*ZIPPreview, error) {
	proxy := DownloadProxy{}
	if len(policies) > 0 {
		proxy = policies[0]
	}
	return previewRemoteZIPClient(ctx, transferClientForProxy(proxy), raw, referrer, userAgent)
}

// previewRemoteZIPClient reads with a client the caller built, so a saved proxy login is applied (or refused) by the app.
func previewRemoteZIPClient(ctx context.Context, client *http.Client, raw, referrer, userAgent string) (*ZIPPreview, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	defer client.CloseIdleConnections()
	req, e := http.NewRequestWithContext(ctx, "HEAD", raw, nil)
	if e != nil {
		return nil, e
	}
	setDownloadReferrer(req, referrer)
	setDownloadUserAgent(req, userAgent)
	req.Header.Set("Accept-Encoding", "identity")
	resp, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	resp.Body.Close()
	total, etag := resp.ContentLength, resp.Header.Get("ETag")
	if resp.StatusCode != 200 || total < 22 || total > 1<<50 || etag == "" || strings.HasPrefix(etag, "W/") || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) || resp.Header.Get("Content-Encoding") != "" || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return nil, errZIPPreview
	}
	r := &remoteZIPReader{ctx: ctx, client: client, url: resp.Request.URL.String(), etag: etag, referrer: referrer, userAgent: userAgent, total: total}
	tailSize := int64(65557)
	if total < tailSize {
		tailSize = total
	}
	tail := make([]byte, tailSize)
	if _, e = r.ReadAt(tail, total-tailSize); e != nil {
		return nil, e
	}
	end := -1
	for i := len(tail) - 22; i >= 0; i-- {
		if bytes.Equal(tail[i:i+4], []byte{0x50, 0x4b, 0x05, 0x06}) && i+22+int(binary.LittleEndian.Uint16(tail[i+20:])) == len(tail) {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, errZIPPreview
	}
	record := tail[end:]
	disk, centralDisk := binary.LittleEndian.Uint16(record[4:]), binary.LittleEndian.Uint16(record[6:])
	diskEntries, count := binary.LittleEndian.Uint16(record[8:]), binary.LittleEndian.Uint16(record[10:])
	centralSize, centralOffset := int64(binary.LittleEndian.Uint32(record[12:])), int64(binary.LittleEndian.Uint32(record[16:]))
	absoluteEnd := total - tailSize + int64(end)
	if disk != 0 || centralDisk != 0 || diskEntries != count || count == 65535 || centralOffset == 0xffffffff || centralSize == 0xffffffff {
		return nil, errors.New("ZIP64 and multi-disk ZIP preview are not supported")
	}
	if int(count) > zipPreviewLimit || centralSize > zipPreviewBudget-tailSize || centralOffset > absoluteEnd || centralSize != absoluteEnd-centralOffset || count == 0 && absoluteEnd != 0 {
		return nil, errors.New("ZIP preview exceeds its safe metadata limit")
	}
	// Parse only a locally bounded central directory plus original tail. No entry body is opened.
	directory := make([]byte, centralSize)
	if centralSize > 0 {
		if _, e = r.ReadAt(directory, centralOffset); e != nil {
			return nil, e
		}
	}
	pos := 0
	for i := 0; i < int(count); i++ {
		if pos+46 > len(directory) || !bytes.Equal(directory[pos:pos+4], []byte{0x50, 0x4b, 0x01, 0x02}) {
			return nil, errZIPPreview
		}
		nameLen, extraLen, commentLen := int(binary.LittleEndian.Uint16(directory[pos+28:])), int(binary.LittleEndian.Uint16(directory[pos+30:])), int(binary.LittleEndian.Uint16(directory[pos+32:]))
		if binary.LittleEndian.Uint32(directory[pos+20:]) == 0xffffffff || binary.LittleEndian.Uint32(directory[pos+24:]) == 0xffffffff || binary.LittleEndian.Uint32(directory[pos+42:]) == 0xffffffff {
			return nil, errors.New("ZIP64 and multi-disk ZIP preview are not supported")
		}
		if nameLen > 4096 || binary.LittleEndian.Uint16(directory[pos+34:]) != 0 {
			return nil, errZIPPreview
		}
		pos += 46 + nameLen + extraLen + commentLen
		if pos > len(directory) {
			return nil, errZIPPreview
		}
	}
	if pos != len(directory) {
		return nil, errZIPPreview
	}
	local := append(directory, record...)
	binary.LittleEndian.PutUint32(local[len(directory)+16:], 0)
	zr, e := zip.NewReader(bytes.NewReader(local), int64(len(local)))
	if e != nil {
		return nil, errZIPPreview
	}
	if len(zr.File) != int(count) {
		return nil, errZIPPreview
	}
	result := &ZIPPreview{Size: total, BytesRead: r.used, Entries: make([]ZIPPreviewEntry, 0, len(zr.File))}
	labelBytes := 0
	for _, f := range zr.File {
		if len(f.Name) > 4096 || escapedZIPLabelSize(f.Name) > 4096 {
			return nil, errors.New("ZIP preview exceeds its safe metadata limit")
		}
		label := safeZIPLabel(f.Name)
		labelBytes += len(label)
		if len(label) > 4096 || labelBytes > 256*1024 {
			return nil, errors.New("ZIP preview exceeds its safe metadata limit")
		}
		result.Entries = append(result.Entries, ZIPPreviewEntry{Name: label, Compressed: f.CompressedSize64, Size: f.UncompressedSize64, Modified: f.Modified.UTC().Format(time.RFC3339), Directory: f.FileInfo().IsDir(), Encrypted: f.Flags&1 != 0})
	}
	return result, nil
}
func (a *App) zipPreview(w http.ResponseWriter, r *http.Request, id string) {
	a.mu.Lock()
	if a.zipPreviewBusy {
		a.mu.Unlock()
		http.Error(w, "Another ZIP preview is already loading", 409)
		return
	}
	a.zipPreviewBusy = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.zipPreviewBusy = false; a.mu.Unlock() }()
	a.mu.Lock()
	var j *Job
	for _, candidate := range a.state.Jobs {
		if candidate.ID == id {
			j = candidate
			break
		}
	}
	if j == nil || j.PortablePublicOnly || j.IsVideo || j.Status != "pending" {
		a.mu.Unlock()
		http.Error(w, "ZIP preview is available only for pending direct downloads", 400)
		return
	}
	raw, ref, ua := j.URL, j.Referrer, j.UserAgent
	proxy := j.Proxy
	a.mu.Unlock()
	result, e := previewRemoteZIPClient(r.Context(), a.transferClientFor(proxy), raw, ref, ua)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	a.mu.Lock()
	same := a.hasJob(id) && j.URL == raw && j.Referrer == ref && j.UserAgent == ua && j.Proxy == proxy && j.Status == "pending"
	a.mu.Unlock()
	if !same {
		http.Error(w, "Download changed while ZIP preview was loading", 409)
		return
	}
	jsonOut(w, result)
}

// Labels only, not file paths. Make control/directional format characters visible.
func safeZIPLabel(value string) string {
	var out strings.Builder
	for _, c := range value {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c) {
			fmt.Fprintf(&out, "\\u{%04X}", c)
		} else {
			out.WriteRune(c)
		}
	}
	return out.String()
}

func escapedZIPLabelSize(value string) int {
	n := 0
	for _, c := range value {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || unicode.Is(unicode.Zl, c) || unicode.Is(unicode.Zp, c) {
			n += len(fmt.Sprintf("\\u{%04X}", c))
		} else {
			n += len(string(c))
		}
		if n > 4096 {
			return n
		}
	}
	return n
}
