package wan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Settings say what the checks talk to. Tests point them at a fake internet.
type Settings struct {
	Ping  []string // addresses that answer pings; empty turns pings off
	Check []string // pages that answer 204 without content
	Down  string   // download test address; %d is the number of bytes
	Up    string   // upload test address
}

func Defaults() Settings {
	return Settings{
		Ping:  []string{"1.1.1.1", "9.9.9.9"},
		Check: []string{"http://cp.cloudflare.com/generate_204", "http://connectivitycheck.gstatic.com/generate_204"},
		Down:  "https://speed.cloudflare.com/__down?bytes=%d",
		Up:    "https://speed.cloudflare.com/__up",
	}
}

// client only talks through one network card, whatever the routes say.
func client(ifname string) *http.Client {
	bind := func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) { err = unix.BindToDevice(int(fd), ifname) }); e != nil {
			return e
		}
		return err
	}
	d := &net.Dialer{Timeout: 4 * time.Second, Control: bind}
	// The house's own DNS server may use another connection, so ask public ones directly.
	servers, n := []string{"1.1.1.1:53", "8.8.8.8:53"}, 0
	d.Resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		n++
		u := net.Dialer{Timeout: 2 * time.Second, Control: bind}
		return u.DialContext(ctx, "udp4", servers[n%len(servers)])
	}}
	return &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return d.DialContext(ctx, "tcp4", addr)
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// errPortal means that the provider answered instead of the internet.
var errPortal = errors.New("the provider shows its own page instead of the internet; its data may be used up")

// web reports whether the real internet answers. An open port or a ping is not enough: a
// provider that has cut the line off often still answers those.
func web(ctx context.Context, ifname string, pages []string) error {
	c := client(ifname)
	defer c.CloseIdleConnections()
	var last error
	portal := false
	for _, p := range pages {
		cx, cancel := context.WithTimeout(ctx, 3*time.Second)
		req, err := http.NewRequestWithContext(cx, http.MethodGet, p, nil)
		if err != nil {
			cancel()
			return err
		}
		r, err := c.Do(req)
		if err == nil {
			r.Body.Close()
			cancel()
			if r.StatusCode == http.StatusNoContent {
				return nil
			}
			portal = true // one page may be blocked or broken, so ask the others too
			continue
		}
		cancel()
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		last = err
	}
	if portal {
		return errPortal
	}
	return last
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// measure moves data for at most limit and returns kbit/s. counter reads the card's own byte
// counter, so traffic of the house during the test counts as proof of speed too.
func (s Settings) measure(ctx context.Context, ifname string, upload bool, size int64, limit time.Duration, counter func() uint64) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, limit+6*time.Second)
	defer cancel()
	c := client(ifname)
	defer c.CloseIdleConnections()
	var began time.Time
	var from uint64
	start := func() { began, from = time.Now(), counter() }
	result := func(moved int64) (int, error) {
		dt := time.Since(began).Seconds()
		n := max(float64(moved), float64(counter()-from))
		if began.IsZero() || n == 0 {
			return 0, errors.New("the test server sent no data")
		}
		return int(n * 8 / 1000 / max(dt, 0.001)), nil
	}
	if upload {
		cx, stop := context.WithTimeout(ctx, limit)
		defer stop()
		r := &counted{r: io.LimitReader(zeros{}, size), first: start}
		req, err := http.NewRequestWithContext(cx, http.MethodPost, s.Up, r)
		if err != nil {
			return 0, err
		}
		req.ContentLength = size
		sent := int64(0) // bytes handed to the kernel may still wait there, so only a full transfer counts
		resp, err := c.Do(req)
		if err == nil {
			sent = size
			resp.Body.Close()
			if resp.StatusCode >= 300 {
				return 0, fmt.Errorf("the test server answered %s", resp.Status)
			}
		} else if cx.Err() == nil {
			return 0, err
		}
		return result(sent)
	}
	addr := s.Down
	if strings.Contains(addr, "%d") {
		addr = fmt.Sprintf(addr, size)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("the test server answered %s", resp.Status)
	}
	start()
	stop := time.AfterFunc(limit, cancel)
	defer stop.Stop()
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, size))
	return result(n)
}

type counted struct {
	r     io.Reader
	n     int64
	first func()
}

func (c *counted) Read(p []byte) (int, error) {
	if c.n == 0 && c.first != nil {
		c.first()
		c.first = nil
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
