package main

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"time"
)

// Only connection establishment is bounded. Once the SOCKS5 CONNECT reply is
// validated, clear deadlines so large/slow transfers keep their own policy.
func dialDownloadSOCKS(ctx context.Context, proxy, target string, timeout time.Duration) (net.Conn, error) {
	return dialDownloadSOCKSAuth(ctx, proxy, target, timeout, "", "")
}

// dialDownloadSOCKSAuth is dialDownloadSOCKS with an optional RFC 1929 username and password. With no username only the
// no-authentication method is offered, as before. With one, only username/password is offered, so a proxy cannot talk
// the client into skipping the login, and the login goes to the proxy address alone.
func dialDownloadSOCKSAuth(ctx context.Context, proxy, target string, timeout time.Duration, user, pass string) (conn net.Conn, result error) {
	if e := proxyLoginInvalid(user, pass, false); e != nil {
		return nil, e
	}
	setup, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, e := (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext(setup, "tcp", proxy)
	if e != nil {
		return nil, e
	}
	socket := conn
	success := false
	defer func() {
		if !success {
			socket.Close()
		}
	}()
	if deadline, ok := setup.Deadline(); ok {
		if e = socket.SetDeadline(deadline); e != nil {
			return nil, e
		}
	}
	canceled := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-setup.Done():
			socket.SetDeadline(time.Now())
		case <-canceled:
		}
	}()
	defer func() {
		close(canceled)
		<-watchDone
		if success {
			if e := socket.SetDeadline(time.Time{}); e != nil {
				socket.Close()
				conn = nil
				result = e
			}
		}
	}()
	method := byte(0)
	if user != "" {
		method = 2
	}
	if _, e = conn.Write([]byte{5, 1, method}); e != nil {
		return nil, e
	}
	var reply [2]byte
	if _, e = io.ReadFull(conn, reply[:]); e != nil {
		return nil, e
	}
	if method == 0 && reply != [2]byte{5, 0} {
		return nil, errors.New("SOCKS5 proxy refused unauthenticated access")
	}
	if method == 2 {
		if reply != [2]byte{5, 2} {
			return nil, errors.New("SOCKS5 proxy did not accept a username and password")
		}
		msg := append([]byte{1, byte(len(user))}, user...)
		msg = append(msg, byte(len(pass)))
		msg = append(msg, pass...)
		if _, e = conn.Write(msg); e != nil {
			return nil, e
		}
		var ar [2]byte
		if _, e = io.ReadFull(conn, ar[:]); e != nil {
			return nil, e
		}
		if ar != [2]byte{1, 0} {
			return nil, errors.New("SOCKS5 proxy refused the login")
		}
	}
	host, portText, e := net.SplitHostPort(target)
	if e != nil {
		return nil, e
	}
	port, e := strconv.Atoi(portText)
	if e != nil || port < 1 || port > 65535 {
		return nil, errors.New("Invalid SOCKS5 destination port")
	}
	request := []byte{5, 1, 0}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			request = append(request, 1)
			request = append(request, v4...)
		} else {
			request = append(request, 4)
			request = append(request, ip.To16()...)
		}
	} else {
		if len(host) == 0 || len(host) > 255 {
			return nil, errors.New("Invalid SOCKS5 destination name")
		}
		request = append(request, 3, byte(len(host)))
		request = append(request, []byte(host)...)
	}
	request = append(request, byte(port>>8), byte(port))
	if _, e = conn.Write(request); e != nil {
		return nil, e
	}
	var head [4]byte
	if _, e = io.ReadFull(conn, head[:]); e != nil {
		return nil, e
	}
	if head[0] != 5 || head[1] != 0 || head[2] != 0 {
		return nil, errors.New("SOCKS5 proxy refused the destination")
	}
	size := 0
	switch head[3] {
	case 1:
		size = 4
	case 4:
		size = 16
	case 3:
		var length [1]byte
		if _, e = io.ReadFull(conn, length[:]); e != nil {
			return nil, e
		}
		size = int(length[0])
	default:
		return nil, errors.New("Invalid SOCKS5 proxy reply")
	}
	address := make([]byte, size+2)
	if _, e = io.ReadFull(conn, address); e != nil {
		return nil, e
	}

	if e = setup.Err(); e != nil {
		return nil, e
	}
	success = true
	return conn, nil
}
