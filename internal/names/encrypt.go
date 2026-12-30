// Package names adds to dnsmasq what it cannot do itself: encrypted questions to the internet
// and lists of names that get no answer.
package names

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"sync"
	"time"
)

// Local is where dnsmasq reaches the encrypting forwarder.
const (
	Local = "127.8.4.80"
	Port  = "5300"
)

const (
	dialTime   = 3 * time.Second
	answerTime = 4 * time.Second
	idleFor    = 8 * time.Second // servers close quiet connections soon
	maxIdle    = 8
)

// Encryptor sends DNS questions over TLS (RFC 7858).
type Encryptor struct {
	mu     sync.Mutex
	up     []string // addresses, most wanted first
	idle   map[string][]idleConn
	stop   func()
	port   string      // of the servers; tests change it
	config *tls.Config // for tests
}

type idleConn struct {
	net.Conn
	since time.Time
}

func NewEncryptor() *Encryptor { return &Encryptor{idle: map[string][]idleConn{}, port: "853"} }

// Set starts, changes or, without servers, stops the forwarder.
func (e *Encryptor) Set(up []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.up = append([]string{}, up...)
	if len(up) == 0 {
		if e.stop != nil {
			e.stop()
			e.stop = nil
		}
		for _, l := range e.idle {
			for _, c := range l {
				c.Close()
			}
		}
		e.idle = map[string][]idleConn{}
		return nil
	}
	if e.stop != nil {
		return nil
	}
	at := net.JoinHostPort(Local, Port)
	u, err := net.ListenPacket("udp4", at)
	if err != nil {
		return err
	}
	t, err := net.Listen("tcp4", at)
	if err != nil {
		u.Close()
		return err
	}
	e.stop = func() { u.Close(); t.Close() }
	go e.udp(u)
	go e.tcp(t)
	return nil
}

func (e *Encryptor) udp(l net.PacketConn) {
	busy := make(chan struct{}, 256)
	for {
		b := make([]byte, 4096)
		n, from, err := l.ReadFrom(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		select {
		case busy <- struct{}{}:
		default:
			continue // dnsmasq asks again
		}
		go func() {
			defer func() { <-busy }()
			a, err := e.Ask(b[:n])
			if err != nil {
				return
			}
			if len(a) > 1232 { // too long for one datagram: ask again over TCP
				a = append([]byte{}, a[:12]...)
				a[2] |= 2
				copy(a[6:], []byte{0, 0, 0, 0, 0, 0})
				q := question(b[:n])
				a = append(a, q...)
			}
			_, _ = l.WriteTo(a, from)
		}()
	}
}

// question returns the question section of a message with one question.
func question(b []byte) []byte {
	i := 12
	for i < len(b) && b[i] != 0 {
		i += int(b[i]) + 1
	}
	if i+5 > len(b) {
		return nil
	}
	return b[12 : i+5]
}

func (e *Encryptor) tcp(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go func() {
			defer c.Close()
			for {
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				q, err := read(c)
				if err != nil {
					return
				}
				a, err := e.Ask(q)
				if err != nil || write(c, a) != nil {
					return
				}
			}
		}()
	}
}

func read(c io.Reader) ([]byte, error) {
	var n uint16
	if err := binary.Read(c, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	b := make([]byte, n)
	_, err := io.ReadFull(c, b)
	return b, err
}

func write(c io.Writer, b []byte) error {
	_, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
	return err
}

// Ask sends one question to the first server that answers. It never falls back to plain text.
func (e *Encryptor) Ask(q []byte) ([]byte, error) {
	if len(q) < 12 {
		return nil, errors.New("not a question")
	}
	e.mu.Lock()
	up := append([]string{}, e.up...)
	e.mu.Unlock()
	err := errors.New("no server")
	for _, s := range up {
		var a []byte
		for {
			c, old := e.take(s)
			if c == nil {
				if c, err = e.dial(s); err != nil {
					break
				}
			}
			_ = c.SetDeadline(time.Now().Add(answerTime))
			if err = write(c, q); err == nil {
				a, err = read(c)
			}
			if err == nil && (len(a) < 12 || a[0] != q[0] || a[1] != q[1]) {
				err = errors.New("the answer does not fit")
			}
			if err == nil {
				e.give(s, c)
				return a, nil
			}
			c.Close()
			if !old { // a used connection may just have been closed by the server
				break
			}
		}
	}
	return nil, err
}

func (e *Encryptor) dial(s string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dialTime)
	defer cancel()
	conf := &tls.Config{ServerName: s, MinVersion: tls.VersionTLS12} // the certificate names the address
	if e.config != nil {
		conf = e.config
	}
	return (&tls.Dialer{Config: conf}).DialContext(ctx, "tcp", net.JoinHostPort(s, e.port))
}

func (e *Encryptor) take(s string) (net.Conn, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for l := e.idle[s]; len(l) > 0; l = e.idle[s] {
		c := l[len(l)-1]
		e.idle[s] = l[:len(l)-1]
		if time.Since(c.since) < idleFor {
			return c.Conn, true
		}
		c.Close()
	}
	return nil, false
}

func (e *Encryptor) give(s string, c net.Conn) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stop == nil && e.config == nil || len(e.idle[s]) >= maxIdle {
		c.Close()
		return
	}
	e.idle[s] = append(e.idle[s], idleConn{c, time.Now()})
}

// Test asks each server one question over TLS and returns those that do not answer.
func Test(servers []string) []string {
	q := []byte{0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1} // name servers of the root
	bad := make([]string, len(servers))
	var wg sync.WaitGroup
	for i, s := range servers {
		wg.Go(func() {
			e := NewEncryptor()
			e.up = []string{s}
			if _, err := e.Ask(q); err != nil {
				bad[i] = s
			}
		})
	}
	wg.Wait()
	return slices.DeleteFunc(bad, func(s string) bool { return s == "" })
}
