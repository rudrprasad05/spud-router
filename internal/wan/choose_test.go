package wan

import (
	"testing"
	"time"
)

func TestChoose(t *testing.T) {
	up := func(n string) Health { return Health{Name: n, Ready: true, Internet: true} }
	a, b := up("a"), up("b")
	mod := func(h Health, f func(*Health)) Health { f(&h); return h }
	down := func(h Health) Health { return mod(h, func(h *Health) { h.Internet = false }) }
	slow := func(h Health) Health { return mod(h, func(h *Health) { h.Slow = true }) }
	over := func(h Health) Health { return mod(h, func(h *Health) { h.Over = true }) }
	stop := func(h Health) Health { return mod(over(h), func(h *Health) { h.Stop = true }) }
	held := func(h Health) Health { return mod(h, func(h *Health) { h.Held = true }) }
	gone := func(h Health) Health { return mod(down(h), func(h *Health) { h.Ready = false }) }
	for name, tc := range map[string]struct {
		l            []Health
		pin, cur, is string
	}{
		"priority":              {[]Health{a, b}, "", "b", "a"},
		"failover":              {[]Health{down(a), b}, "", "a", "b"},
		"slow":                  {[]Health{slow(a), b}, "", "a", "b"},
		"slow but only one":     {[]Health{slow(a), down(b)}, "", "a", "a"},
		"both slow":             {[]Health{slow(a), slow(b)}, "", "b", "a"},
		"by hand":               {[]Health{a, b}, "b", "a", "b"},
		"by hand though slow":   {[]Health{a, slow(b)}, "b", "a", "b"},
		"by hand but dead":      {[]Health{a, down(b)}, "b", "b", "a"},
		"plan used up":          {[]Health{over(a), b}, "", "a", "b"},
		"plan used up, only":    {[]Health{over(a), down(b)}, "", "a", "a"},
		"slow beats over":       {[]Health{over(a), slow(b)}, "", "a", "b"},
		"stopped is never used": {[]Health{stop(a), slow(b)}, "a", "a", "b"},
		"all dead stays":        {[]Health{down(a), down(b)}, "", "b", "b"},
		"unplugged":             {[]Health{down(a), gone(b)}, "", "b", "a"},
		"held back":             {[]Health{held(a), b}, "", "b", "b"},
		"held, others dead":     {[]Health{held(a), down(b)}, "", "b", "a"},
		"held beats slow":       {[]Health{held(a), slow(b)}, "", "b", "a"},
		"held but in use":       {[]Health{held(a), b}, "", "a", "a"},
		"held but by hand":      {[]Health{held(a), b}, "a", "b", "a"},
		"nothing":               {[]Health{gone(a), gone(b)}, "", "b", ""},
	} {
		if got := Choose(tc.l, tc.pin, tc.cur); got != tc.is {
			t.Errorf("%s: %q, want %q", name, got, tc.is)
		}
	}
}

func TestHoldGrows(t *testing.T) {
	l, now := &link{}, time.Now()
	last := time.Duration(-1)
	for i := range 8 {
		l.downs = append(l.downs, now)
		l.hold(now, 0)
		wait := l.held.Sub(now)
		if i == 0 && wait != 0 || i > 0 && wait <= last && wait != holdMax || wait > holdMax {
			t.Errorf("failure %d waits %s after %s", i+1, wait, last)
		}
		last = wait
	}
	if l.hold(now.Add(forgetAfter+time.Minute), 0); len(l.downs) != 0 {
		t.Error("old failures must be forgotten")
	}
	if l.hold(now, 10); l.held.Sub(now) != 10*time.Minute {
		t.Error("the owner's wait is the least")
	}
}
