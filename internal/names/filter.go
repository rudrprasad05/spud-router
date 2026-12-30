package names

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
)

const (
	refresh  = 24 * time.Hour
	again    = 15 * time.Minute // after a list could not be loaded
	maxBytes = 60 << 20
	maxNames = 2_000_000
)

// ListState is one block list as the panel shows it.
type ListState struct {
	URL   string `json:"url"`
	Names int    `json:"names"`
	At    int64  `json:"at"` // last time it was loaded
	Error string `json:"error"`
}

// Filter keeps the block lists fresh and writes them in the form dnsmasq reads.
type Filter struct {
	mu     sync.Mutex
	round  sync.Mutex
	dir    string // cached lists
	out    string // the combined file
	tag    string // changes with its contents
	names  int
	states map[string]ListState
	tried  map[string]time.Time
	last   string // settings the file was made from
}

func NewFilter(data string) *Filter {
	f := &Filter{dir: filepath.Join(data, "filter"), out: filepath.Join(data, "dnsmasq", "filter.conf"),
		states: map[string]ListState{}, tried: map[string]time.Time{}}
	if b, err := os.ReadFile(f.out); err == nil { // the last lists protect from the first second
		f.tag = tag(b)
	}
	return f
}

func tag(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:8]) }

func (f *Filter) cache(u string) string { return filepath.Join(f.dir, tag([]byte(u))+".txt") }

// Current returns the file for dnsmasq and a tag for its contents, or nothing.
func (f *Filter) Current() (path, version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tag == "" {
		return "", ""
	}
	return f.out, f.tag
}

// State lists what the panel shows.
func (f *Filter) State(c config.Filter) (names int, l []ListState) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l = []ListState{}
	for _, u := range c.Lists {
		s := f.states[u]
		s.URL = u
		l = append(l, s)
	}
	return f.names, l
}

// Update loads lists that are old and rewrites the file. It reports whether dnsmasq has to
// read it again. A list that cannot be loaded keeps its last contents.
func (f *Filter) Update(ctx context.Context, c config.Filter) (bool, error) {
	f.round.Lock()
	defer f.round.Unlock()
	if !c.On() {
		f.mu.Lock()
		defer f.mu.Unlock()
		had := f.tag != ""
		f.tag, f.names, f.last = "", 0, ""
		_ = os.Remove(f.out)
		return had, nil
	}
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		return false, err
	}
	fresh := false
	for _, u := range c.Lists {
		st, err := os.Stat(f.cache(u))
		if err == nil && time.Since(st.ModTime()) < refresh || time.Since(f.tried[u]) < again {
			continue
		}
		f.tried[u] = time.Now()
		err = f.load(ctx, u)
		f.mu.Lock()
		s := f.states[u]
		if s.Error = ""; err != nil {
			s.Error = err.Error()
		}
		f.states[u] = s
		f.mu.Unlock()
		fresh = fresh || err == nil
	}
	key := fmt.Sprint(c)
	if !fresh && key == f.last {
		return false, nil
	}
	b, n, err := f.combine(c)
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(f.out+".new", b, 0o644); err != nil {
		return false, err
	}
	if err := os.Rename(f.out+".new", f.out); err != nil {
		return false, err
	}
	f.last = key
	f.mu.Lock()
	defer f.mu.Unlock()
	was := f.tag
	f.tag, f.names = tag(b), n
	return f.tag != was, nil
}

var client = &http.Client{Timeout: 2 * time.Minute}

// Fetch downloads a list.
func Fetch(ctx context.Context, u string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(r)
	if err != nil {
		var e *url.Error
		if errors.As(err, &e) {
			err = e.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("the server answered %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBytes {
		return nil, errors.New("the list is too large")
	}
	return b, nil
}

func (f *Filter) load(ctx context.Context, u string) error {
	b, err := Fetch(ctx, u)
	if err != nil {
		return err
	}
	if n := 0; parse(b, func(string) { n++ }) != nil || n == 0 {
		return errors.New("this is not a list of names")
	}
	tmp := f.cache(u) + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.cache(u))
}

var nameRE = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)+[a-z0-9-]{2,}$`)

// parse reads the usual formats: plain names, hosts files, and simple rules of ad blockers.
func parse(b []byte, add func(string)) error {
	s := bufio.NewScanner(bytes.NewReader(b))
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		l := strings.TrimSpace(s.Text())
		if l == "" || strings.ContainsAny(l[:1], "#!;[") || strings.HasPrefix(l, "@@") {
			continue
		}
		l, _, _ = strings.Cut(l, " #")
		if w := strings.Fields(l); len(w) >= 2 && (w[0] == "0.0.0.0" || w[0] == "127.0.0.1" || w[0] == "::" || w[0] == "::1") {
			l = w[1]
		} else if x, ok := strings.CutPrefix(l, "||"); ok {
			x, rest, _ := strings.Cut(x, "^")
			if rest != "" { // applies to some requests only, which a name cannot tell
				continue
			}
			l = x
		}
		l = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(l)), "*.")
		if len(l) <= 253 && nameRE.MatchString(l) && !ipLike(l) {
			add(l)
		}
	}
	return s.Err()
}

func ipLike(s string) bool { return strings.Trim(s, "0123456789.") == "" }

// combine writes one line for each blocked name. dnsmasq then also refuses everything below it,
// so names below a blocked one are left out. The longest match wins, which makes exceptions work.
func (f *Filter) combine(c config.Filter) ([]byte, int, error) {
	all, allow := map[string]bool{"use-application-dns.net": true}, map[string]bool{} // asks browsers to use this server
	for _, n := range c.Allow {
		allow[n] = true
	}
	for _, u := range c.Lists {
		b, err := os.ReadFile(f.cache(u))
		if err != nil {
			continue
		}
		n := 0
		_ = parse(b, func(s string) {
			if n++; len(all) < maxNames && !allow[s] {
				all[s] = true
			}
		})
		st, _ := os.Stat(f.cache(u))
		f.mu.Lock()
		s := f.states[u]
		s.Names = n
		if st != nil {
			s.At = st.ModTime().Unix()
		}
		f.states[u] = s
		f.mu.Unlock()
	}
	for _, n := range c.Block {
		all[n] = true
	}
	names := make([]string, 0, len(all))
	for n := range all {
		covered := false
		for up := n; !covered; {
			_, rest, ok := strings.Cut(up, ".")
			if !ok {
				break
			}
			covered, up = all[rest], rest
		}
		if !covered {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	var b bytes.Buffer
	for _, n := range names {
		fmt.Fprintf(&b, "server=/%s/\n", n)
	}
	for _, n := range c.Allow {
		fmt.Fprintf(&b, "server=/%s/#\n", n)
	}
	return b.Bytes(), len(names), nil
}

// Run keeps the file in step with the settings. changed is called when dnsmasq has to read it.
func (f *Filter) Run(ctx context.Context, settings func() config.Filter, changed func()) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		if again, err := f.Update(ctx, settings()); err == nil && again {
			changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
