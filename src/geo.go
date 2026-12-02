package main

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sort"
	"sync"
)

// Country data: DB-IP.com "IP to Country Lite" (CC BY 4.0, https://db-ip.com) packed to a small table,
// and the 4x3 flags of the flag-icons project (MIT). Both are built into Sail; no lookup leaves this computer.
//
//go:embed geodata/geoip.bin.gz
var geoIPGz []byte

//go:embed geodata/flags.json.gz
var flagsGz []byte

type geoTable struct {
	ccs    []string
	s4     []uint32
	k4     []uint16
	s6     []uint64
	k6     []uint16
	loaded bool
}

var geo struct {
	sync.Once
	t     geoTable
	flags map[string]string
}

func loadGeo() {
	geo.Do(func() {
		if zr, err := gzip.NewReader(bytes.NewReader(geoIPGz)); err == nil {
			if b, err := io.ReadAll(zr); err == nil && len(b) > 15 && string(b[:5]) == "SGEO1" {
				nc := int(binary.BigEndian.Uint16(b[5:]))
				n4 := int(binary.BigEndian.Uint32(b[7:]))
				n6 := int(binary.BigEndian.Uint32(b[11:]))
				p := 15
				if len(b) >= p+nc*2+n4*6+n6*10 {
					for i := 0; i < nc; i++ {
						c := b[p : p+2]
						if c[0] == 0 {
							geo.t.ccs = append(geo.t.ccs, "")
						} else {
							geo.t.ccs = append(geo.t.ccs, string(c))
						}
						p += 2
					}
					for i := 0; i < n4; i++ {
						geo.t.s4 = append(geo.t.s4, binary.BigEndian.Uint32(b[p:]))
						geo.t.k4 = append(geo.t.k4, binary.BigEndian.Uint16(b[p+4:]))
						p += 6
					}
					for i := 0; i < n6; i++ {
						geo.t.s6 = append(geo.t.s6, binary.BigEndian.Uint64(b[p:]))
						geo.t.k6 = append(geo.t.k6, binary.BigEndian.Uint16(b[p+8:]))
						p += 10
					}
					geo.t.loaded = true
				}
			}
		}
		if zr, err := gzip.NewReader(bytes.NewReader(flagsGz)); err == nil {
			if b, err := io.ReadAll(zr); err == nil {
				_ = json.Unmarshal(b, &geo.flags)
			}
		}
	})
}

// countryOf returns the lower-case two-letter country code of a public address, or "".
func countryOf(host string) string {
	ip := net.ParseIP(host)
	if ip == nil || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return ""
	}
	loadGeo()
	t := &geo.t
	if !t.loaded {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		x := binary.BigEndian.Uint32(v4)
		i := sort.Search(len(t.s4), func(i int) bool { return t.s4[i] > x }) - 1
		if i >= 0 {
			return t.ccs[t.k4[i]]
		}
		return ""
	}
	x := binary.BigEndian.Uint64(ip.To16()[:8])
	i := sort.Search(len(t.s6), func(i int) bool { return t.s6[i] > x }) - 1
	if i >= 0 {
		return t.ccs[t.k6[i]]
	}
	return ""
}

// serveFlag writes the flag of ?c=xx as an SVG image.
func serveFlag(w http.ResponseWriter, r *http.Request) {
	loadGeo()
	c := r.URL.Query().Get("c")
	svg, ok := geo.flags[c]
	if !ok || len(c) != 2 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Write([]byte(svg))
}
