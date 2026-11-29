package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
)

// mockFTP serves one file. Options simulate a bounce attempt and a server without resume.
func mockFTP(t *testing.T, content []byte, bounce, noRest bool) (addr string, seen *[]string) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ln.Close() })
	var cmds []string
	seen = &cmds
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				fmt.Fprint(c, "220 mock\r\n")
				var dl net.Listener
				rest := 0
				for {
					l, e := r.ReadString('\n')
					if e != nil {
						return
					}
					l = strings.TrimRight(l, "\r\n")
					cmds = append(cmds, l)
					switch {
					case strings.HasPrefix(l, "USER"):
						fmt.Fprint(c, "331 pw\r\n")
					case strings.HasPrefix(l, "PASS"):
						fmt.Fprint(c, "230 ok\r\n")
					case l == "TYPE I":
						fmt.Fprint(c, "200 ok\r\n")
					case strings.HasPrefix(l, "SIZE"):
						fmt.Fprintf(c, "213 %d\r\n", len(content))
					case l == "PASV":
						dl, _ = net.Listen("tcp", "127.0.0.1:0")
						p := dl.Addr().(*net.TCPAddr).Port
						ip := "127,0,0,1"
						if bounce {
							ip = "10,9,9,9"
						}
						fmt.Fprintf(c, "227 Entering Passive Mode (%s,%d,%d)\r\n", ip, p>>8, p&255)
					case strings.HasPrefix(l, "REST"):
						if noRest {
							fmt.Fprint(c, "502 no\r\n")
						} else {
							fmt.Sscanf(l, "REST %d", &rest)
							fmt.Fprint(c, "350 ok\r\n")
						}
					case strings.HasPrefix(l, "RETR"):
						fmt.Fprint(c, "150 go\r\n")
						d, _ := dl.Accept()
						d.Write(content[rest:])
						d.Close()
						dl.Close()
						fmt.Fprint(c, "226 done\r\n")
					case l == "QUIT":
						fmt.Fprint(c, "221 bye\r\n")
						return
					default:
						fmt.Fprint(c, "500 ?\r\n")
					}
				}
			}(c)
		}
	}()
	return ln.Addr().String(), seen
}

func TestFTPClient(t *testing.T) {
	content := bytes.Repeat([]byte("sailftp-"), 40000)
	addr, _ := mockFTP(t, content, false, false)
	ctx := context.Background()
	if n, e := ftpSize(ctx, addr, "pub/a.bin"); e != nil || n != int64(len(content)) {
		t.Fatalf("size %d %v", n, e)
	}
	var b bytes.Buffer
	if n, e := ftpRetrieve(ctx, addr, "pub/a.bin", 0, &b); e != nil || n != int64(len(content)) || !bytes.Equal(b.Bytes(), content) {
		t.Fatalf("retr %d %v", n, e)
	}
	b.Reset()
	if n, e := ftpRetrieve(ctx, addr, "pub/a.bin", 1000, &b); e != nil || n != int64(len(content)-1000) || !bytes.Equal(b.Bytes(), content[1000:]) {
		t.Fatalf("resume %d %v", n, e)
	}
}

func TestFTPClientRefusals(t *testing.T) {
	content := []byte("0123456789")
	ctx := context.Background()
	// Bounce: PASV names another host; the client must still use the control host (it works, and never dials 10.9.9.9).
	addr, _ := mockFTP(t, content, true, false)
	var b bytes.Buffer
	if _, e := ftpRetrieve(ctx, addr, "f", 0, &b); e != nil || b.String() != "0123456789" {
		t.Fatalf("bounce handling: %v %q", e, b.String())
	}
	// No resume support: must fail, never restart from zero.
	addr2, _ := mockFTP(t, content, false, true)
	b.Reset()
	if _, e := ftpRetrieve(ctx, addr2, "f", 4, &b); e == nil || b.Len() != 0 {
		t.Fatalf("no-REST must fail without data: %v %d", e, b.Len())
	}
	// Command injection through the path.
	addr3, seen := mockFTP(t, content, false, false)
	for _, p := range []string{"a\r\nDELE b", "a\nb", "", "x\x00y"} {
		if _, e := ftpRetrieve(ctx, addr3, p, 0, &b); e == nil {
			t.Fatalf("path %q must be refused", p)
		}
	}
	for _, c := range *seen {
		if strings.HasPrefix(c, "DELE") {
			t.Fatal("injected command reached the server")
		}
	}
	// Unreachable server.
	if _, e := ftpSize(ctx, "127.0.0.1:1", "f"); e == nil {
		t.Fatal("expected a connect error")
	}
}
