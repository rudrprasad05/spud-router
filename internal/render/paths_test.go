package render

import (
	"strings"
	"testing"

	"github.com/rudrprasad05/spud-router/internal/config"
)

func twoLines() Resolved {
	r := Resolved{Links: []Link{{WAN: config.WAN{MAC: "a"}, Interface: "wan0"}, {WAN: config.WAN{MAC: "b"}, Interface: "wan1"}}}
	r.Live.Usable = []string{"wan0", "wan1"}
	return r
}

func count(l []string, i int) (n int) {
	for _, s := range l {
		if strings.HasSuffix(s, mark(i)) {
			n++
		}
	}
	return n
}

func mark(i int) string { return []string{"0x01000000", "0x02000000"}[i] }

func TestShares(t *testing.T) {
	r := twoLines()
	if l := shares(r); len(l) != slots || count(l, 0) != slots/2 {
		t.Errorf("equal lines: %v", l)
	}
	r.Links[0].Down, r.Links[1].Down = 90_000, 30_000
	if l := shares(r); len(l) != slots || count(l, 0) != slots*3/4 {
		t.Errorf("by speed: %d of %d", count(l, 0), len(l))
	}
	r.Live.Stopped = []string{"wan1"}
	if l := shares(r); l != nil {
		t.Errorf("one line left: %v", l)
	}
}

func TestPathsFallBackUnlessStrict(t *testing.T) {
	r := twoLines()
	r.Config.Paths = []config.Path{{Target: "device:02:00:00:00:00:01", WAN: "b"}, {Target: "device:ip:192.168.50.9", WAN: "b", Only: true}}
	r.Live.Usable = []string{"wan0"}
	l := paths(r)
	if len(l[0].elems) != 0 || len(l[1].elems) != 1 {
		t.Errorf("a dead line must be skipped unless strict: %v", l)
	}
	r.Links = r.Links[:1]
	var b strings.Builder
	strict(func(f string, a ...any) { b.WriteString(f) }, r)
	if strings.Contains(b.String(), "oifname !=") || !strings.Contains(b.String(), "drop") {
		t.Errorf("without the card nothing may leave: %s", b.String())
	}
}
