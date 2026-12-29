// Package listener accepts HTTP and HTTPS on one port and remembers through which network
// interface each connection arrived.
package listener

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type conn struct {
	net.Conn
	r     *bufio.Reader
	index int
}

func (c *conn) Read(p []byte) (int, error) { return c.r.Read(p) }

type listener struct {
	net.Listener
	tls  *tls.Config
	out  chan net.Conn
	fail chan error
	busy chan struct{}
}

func Listen(addr string, conf *tls.Config) (net.Listener, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) {
			// Accepted connections inherit these, which makes the kernel tell the interface.
			err = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_PKTINFO, 1)
			_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_2292PKTINFO, 1) // fails on IPv4-only sockets
			_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_RECVPKTINFO, 1)
		}); e != nil {
			return e
		}
		return err
	}}
	l, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return nil, err
	}
	x := &listener{l, conf, make(chan net.Conn), make(chan error, 1), make(chan struct{}, 512)}
	go x.pump()
	return x, nil
}

func (l *listener) pump() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			l.fail <- err
			return
		}
		select {
		case l.busy <- struct{}{}:
		default:
			c.Close()
			continue
		}
		go func() {
			defer func() { <-l.busy }()
			// The first byte tells the two apart: a TLS handshake starts with 22.
			w := &conn{c, bufio.NewReader(c), arrival(c)}
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			b, err := w.r.Peek(1)
			_ = c.SetReadDeadline(time.Time{})
			if err != nil {
				c.Close()
				return
			}
			if b[0] == 22 {
				l.out <- tls.Server(w, l.tls)
				return
			}
			l.out <- w
		}()
	}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.out:
		return c, nil
	case err := <-l.fail:
		l.fail <- err
		return nil, err
	}
}

type key struct{}

// Context stores the arriving interface for Index. Use it as http.Server.ConnContext.
func Context(ctx context.Context, c net.Conn) context.Context {
	if t, ok := c.(*tls.Conn); ok {
		c = t.NetConn()
	}
	if w, ok := c.(*conn); ok {
		return context.WithValue(ctx, key{}, w.index)
	}
	return ctx
}

// Index is the interface a request arrived through; 0 is unknown.
func Index(ctx context.Context) int { i, _ := ctx.Value(key{}).(int); return i }

// arrival asks the kernel through which interface the connection was opened.
func arrival(c net.Conn) int {
	t, ok := c.(*net.TCPConn)
	if !ok {
		return 0
	}
	raw, err := t.SyscallConn()
	if err != nil {
		return 0
	}
	index := 0
	_ = raw.Control(func(fd uintptr) {
		index = pktinfo(fd, unix.IPPROTO_IP, unix.IP_PKTOPTIONS)
		if index == 0 {
			index = pktinfo(fd, unix.IPPROTO_IPV6, unix.IPV6_2292PKTOPTIONS)
		}
	})
	return index
}

func pktinfo(fd uintptr, level, opt int) int {
	b := make([]byte, 512)
	n := uint32(len(b))
	if _, _, e := unix.Syscall6(unix.SYS_GETSOCKOPT, fd, uintptr(level), uintptr(opt), uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)), 0); e != 0 {
		return 0
	}
	l, err := unix.ParseSocketControlMessage(b[:n])
	if err != nil {
		return 0
	}
	for _, m := range l {
		switch {
		case m.Header.Level == unix.IPPROTO_IP && m.Header.Type == unix.IP_PKTINFO && len(m.Data) >= unix.SizeofInet4Pktinfo:
			return int((*unix.Inet4Pktinfo)(unsafe.Pointer(&m.Data[0])).Ifindex)
		case m.Header.Level == unix.IPPROTO_IPV6 && (m.Header.Type == unix.IPV6_PKTINFO || m.Header.Type == unix.IPV6_2292PKTINFO) && len(m.Data) >= unix.SizeofInet6Pktinfo:
			return int((*unix.Inet6Pktinfo)(unsafe.Pointer(&m.Data[0])).Ifindex)
		}
	}
	return 0
}
