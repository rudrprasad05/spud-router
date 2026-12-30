// Package shield keeps lists of addresses fresh and writes them for the firewall.
package shield

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/names"
	"github.com/rudrprasad05/spud-router/internal/render"
)

const (
	refresh = 24 * time.Hour
	again   = 15 * time.Minute
	most    = 500_000
)

// Zones is where the addresses of a country come from.
var Zones = "https://www.ipdeny.com/ipblocks/data/aggregated/%s-aggregated.zone"

type State struct {
	Source string `json:"source"` // web address or country code
	Count  int    `json:"count"`
	At     int64  `json:"at"`
	Error  string `json:"error"`
}

type Store struct {
	round  sync.Mutex
	mu     sync.Mutex
	dir    string
	last   string
	tried  map[string]time.Time
	states map[string]State
}

func Open(data string) *Store {
	return &Store{dir: filepath.Join(data, "shield"), tried: map[string]time.Time{}, states: map[string]State{}}
}

// File holds the commands that fill the sets.
func (s *Store) File() string { return filepath.Join(s.dir, "sets.nft") }

func (s *Store) cache(src string) string {
	h := sha256.Sum256([]byte(src))
	return filepath.Join(s.dir, hex.EncodeToString(h[:8])+".txt")
}

func address(src string) string {
	if len(src) == 2 {
		return fmt.Sprintf(Zones, src)
	}
	return src
}

func sources(c config.Shield) (out []string) {
	return append(append(append(out, c.Lists...), c.Block...), c.Only...)
}

func (s *Store) State(c config.Shield) []State {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []State{}
	for _, src := range sources(c) {
		st := s.states[src]
		st.Source = src
		out = append(out, st)
	}
	return out
}

// Update reports whether the firewall has to read the file again.
func (s *Store) Update(ctx context.Context, c config.Shield) (bool, error) {
	s.round.Lock()
	defer s.round.Unlock()
	if !c.On() {
		s.last = ""
		_ = os.Remove(s.File())
		return false, nil // without settings the rules do not use the sets
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return false, err
	}
	fresh := false
	for _, src := range sources(c) {
		st, err := os.Stat(s.cache(src))
		if err == nil && time.Since(st.ModTime()) < refresh || time.Since(s.tried[src]) < again {
			continue
		}
		s.tried[src] = time.Now()
		err = s.load(ctx, src)
		s.mu.Lock()
		x := s.states[src]
		if x.Error = ""; err != nil {
			x.Error = err.Error()
		}
		s.states[src] = x
		s.mu.Unlock()
		fresh = fresh || err == nil
	}
	key := fmt.Sprint(c)
	if !fresh && key == s.last {
		return false, nil
	}
	var b strings.Builder
	for _, g := range []struct {
		set string
		src []string
	}{{"bad_ip", c.Lists}, {"bad_in", c.Block}, {"only_in", c.Only}} {
		var all []netip.Prefix
		for _, src := range g.src {
			l := s.read(src)
			all = append(all, l[:min(len(l), most-len(all))]...)
		}
		fmt.Fprintf(&b, "flush set inet %s %s\n", render.Table, g.set)
		for len(all) > 0 {
			n := min(len(all), 1000)
			t := make([]string, n)
			for i, p := range all[:n] {
				t[i] = p.String()
			}
			fmt.Fprintf(&b, "add element inet %s %s { %s }\n", render.Table, g.set, strings.Join(t, ", "))
			all = all[n:]
		}
	}
	if err := os.WriteFile(s.File()+".new", []byte(b.String()), 0o600); err != nil {
		return false, err
	}
	s.last = key
	return true, os.Rename(s.File()+".new", s.File())
}

func (s *Store) load(ctx context.Context, src string) error {
	b, err := names.Fetch(ctx, address(src))
	if err != nil {
		return err
	}
	if len(parse(b)) == 0 {
		return errors.New("this is not a list of addresses")
	}
	tmp := s.cache(src) + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.cache(src))
}

func (s *Store) read(src string) []netip.Prefix {
	b, err := os.ReadFile(s.cache(src))
	if err != nil {
		return nil
	}
	l := parse(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.states[src]
	x.Count = len(l)
	if st, err := os.Stat(s.cache(src)); err == nil {
		x.At = st.ModTime().Unix()
	}
	s.states[src] = x
	return l
}

// reserved ranges appear in some lists, but at home they are the owner's own networks.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("224.0.0.0/3"),
}

func parse(b []byte) (out []netip.Prefix) {
	seen := map[netip.Prefix]bool{}
next:
	for s := bufio.NewScanner(bytes.NewReader(b)); s.Scan(); {
		w := strings.FieldsFunc(s.Text(), func(r rune) bool { return strings.ContainsRune(" \t;#,", r) })
		if len(w) == 0 || strings.ContainsAny(strings.TrimSpace(s.Text())[:1], "#;") {
			continue
		}
		p, err := netip.ParsePrefix(w[0])
		if err != nil {
			a, err := netip.ParseAddr(w[0])
			if err != nil {
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p = p.Masked(); !p.Addr().Is4() || p.Bits() < 6 || seen[p] {
			continue
		}
		for _, r := range reserved {
			if r.Overlaps(p) {
				continue next
			}
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// Run keeps the file in step with the settings.
func (s *Store) Run(ctx context.Context, settings func() config.Shield, changed func()) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		if again, err := s.Update(ctx, settings()); err == nil && again {
			changed()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
