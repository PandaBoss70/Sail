package main

// A small anonymous FTP client for plain ftp:// downloads. Standard library only.
// It is not wired into the download engine and stays off (ftpEnabled) until it is.
// Safety rules: no credentials from URLs, no TLS downgrade claims (plain FTP only),
// the data connection always goes to the host the control connection reached (the
// address inside a PASV reply is ignored, which stops FTP bounce redirects), and
// paths with control characters are refused so a name cannot inject FTP commands.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

var ftpEnabled = false

const ftpTimeout = 30 * time.Second

type ftpConn struct {
	c    net.Conn
	text *textproto.Conn
	host string
}

func validFTPPath(p string) error {
	if p == "" || len(p) > 4096 {
		return errors.New("Invalid FTP path")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return errors.New("FTP path contains control characters")
		}
	}
	return nil
}

func ftpDial(ctx context.Context, addr string) (*ftpConn, error) {
	d := net.Dialer{Timeout: ftpTimeout}
	c, e := d.DialContext(ctx, "tcp", addr)
	if e != nil {
		return nil, errors.New("Could not connect to the FTP server")
	}
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	f := &ftpConn{c: c, text: textproto.NewConn(c), host: host}
	// Close the control connection when the caller's context ends. A context that can never end (Background)
	// gets no watcher at all: the goroutine would park on a nil channel and never release anything.
	if done := ctx.Done(); done != nil {
		go func() { <-done; c.Close() }()
	}
	c.SetDeadline(time.Now().Add(ftpTimeout))
	if _, _, e := f.text.ReadResponse(220); e != nil {
		c.Close()
		return nil, errors.New("The FTP server did not greet us")
	}
	if e := f.expect("USER anonymous", 230, 331); e != nil {
		c.Close()
		return nil, errors.New("The FTP server refused anonymous access")
	}
	if e := f.expect("PASS anonymous@", 230, 202); e != nil {
		// 331 path continues here: only success codes are accepted above.
		c.Close()
		return nil, errors.New("The FTP server refused anonymous access")
	}
	if e := f.expect("TYPE I", 200); e != nil {
		c.Close()
		return nil, e
	}
	return f, nil
}

func (f *ftpConn) expect(cmd string, codes ...int) error {
	f.c.SetDeadline(time.Now().Add(ftpTimeout))
	if e := f.text.PrintfLine("%s", cmd); e != nil {
		return e
	}
	code, msg, e := f.text.ReadResponse(0)
	if e != nil && code == 0 {
		return e
	}
	for _, c := range codes {
		if code == c {
			return nil
		}
	}
	return fmt.Errorf("FTP server replied %d %s", code, strings.TrimSpace(msg))
}

func (f *ftpConn) close() {
	f.c.SetDeadline(time.Now().Add(2 * time.Second))
	f.text.PrintfLine("QUIT")
	f.c.Close()
}

// ftpSize returns the file size in bytes from SIZE.
func ftpSize(ctx context.Context, addr, path string) (int64, error) {
	if e := validFTPPath(path); e != nil {
		return 0, e
	}
	f, e := ftpDial(ctx, addr)
	if e != nil {
		return 0, e
	}
	defer f.close()
	f.c.SetDeadline(time.Now().Add(ftpTimeout))
	if e := f.text.PrintfLine("SIZE %s", path); e != nil {
		return 0, e
	}
	code, msg, e := f.text.ReadResponse(0)
	if code != 213 {
		return 0, errors.New("The FTP server did not report a file size")
	}
	n, e := strconv.ParseInt(strings.TrimSpace(msg), 10, 64)
	if e != nil || n < 0 {
		return 0, errors.New("The FTP server sent an invalid file size")
	}
	return n, nil
}

func (f *ftpConn) pasv() (net.Conn, error) {
	f.c.SetDeadline(time.Now().Add(ftpTimeout))
	if e := f.text.PrintfLine("PASV"); e != nil {
		return nil, e
	}
	code, msg, e := f.text.ReadResponse(0)
	if code != 227 || e != nil && code == 0 {
		return nil, errors.New("The FTP server does not offer passive mode")
	}
	i, j := strings.IndexByte(msg, '('), strings.IndexByte(msg, ')')
	if i < 0 || j < i {
		return nil, errors.New("Invalid passive-mode reply")
	}
	p := strings.Split(msg[i+1:j], ",")
	if len(p) != 6 {
		return nil, errors.New("Invalid passive-mode reply")
	}
	hi, e1 := strconv.Atoi(strings.TrimSpace(p[4]))
	lo, e2 := strconv.Atoi(strings.TrimSpace(p[5]))
	if e1 != nil || e2 != nil || hi < 0 || hi > 255 || lo < 0 || lo > 255 || hi<<8|lo < 1 {
		return nil, errors.New("Invalid passive-mode reply")
	}
	// Ignore the address in the reply: always use the control connection's host.
	d := net.Dialer{Timeout: ftpTimeout}
	return d.Dial("tcp", net.JoinHostPort(f.host, strconv.Itoa(hi<<8|lo)))
}

// ftpRetrieve copies the file starting at offset into w and returns the bytes written.
// A server that cannot resume (REST refused) with offset > 0 is an error, never a restart from zero.
func ftpRetrieve(ctx context.Context, addr, path string, offset int64, w io.Writer) (int64, error) {
	if e := validFTPPath(path); e != nil {
		return 0, e
	}
	if offset < 0 {
		return 0, errors.New("Invalid resume offset")
	}
	f, e := ftpDial(ctx, addr)
	if e != nil {
		return 0, e
	}
	defer f.close()
	data, e := f.pasv()
	if e != nil {
		return 0, e
	}
	defer data.Close()
	if offset > 0 {
		if e := f.expect(fmt.Sprintf("REST %d", offset), 350); e != nil {
			return 0, errors.New("The FTP server cannot resume this file")
		}
	}
	f.c.SetDeadline(time.Now().Add(ftpTimeout))
	if e := f.text.PrintfLine("RETR %s", path); e != nil {
		return 0, e
	}
	if code, _, _ := f.text.ReadResponse(0); code != 125 && code != 150 {
		return 0, errors.New("The FTP server refused the download")
	}
	var n int64
	buf := make([]byte, 64*1024)
	br := bufio.NewReader(data)
	for {
		data.SetReadDeadline(time.Now().Add(ftpTimeout))
		k, re := br.Read(buf)
		if k > 0 {
			if _, we := w.Write(buf[:k]); we != nil {
				return n, we
			}
			n += int64(k)
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return n, errors.New("The FTP data connection broke")
		}
	}
	f.c.SetDeadline(time.Now().Add(ftpTimeout))
	if code, _, _ := f.text.ReadResponse(0); code != 226 && code != 250 {
		return n, errors.New("The FTP transfer did not finish cleanly")
	}
	return n, nil
}
