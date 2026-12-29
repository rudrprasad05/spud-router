package render

import (
	"regexp"
	"strconv"
	"testing"

	"github.com/rudrprasad05/spud-router/internal/config"
)

// tc keeps a burst as time in a 32-bit field of 64 ns ticks. Older versions refuse more.
func TestBurstsFit(t *testing.T) {
	r := Resolved{Nets: []Net{{Network: config.Network{ID: "home"}, Link: "lan0"}}}
	r.Config.Limits = []config.Limit{{Target: "network:home", Down: 8000, Up: 2000}}
	q := queue("lan0", 0, r, func(d, _ int) int { return d }, []int{0}, "dual-dsthost")
	found := regexp.MustCompile(`rate (\d+)kbit ceil (\d+)kbit burst (\d+) cburst (\d+)`).FindAllStringSubmatch(q, -1)
	if len(found) < 4 {
		t.Fatalf("classes missing:\n%s", q)
	}
	for _, m := range found {
		n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
		if n(3)*8/n(1) > 274_000 || n(4)*8/n(2) > 274_000 { // bytes*8/kbit = ms
			t.Errorf("too much: %s", m[0])
		}
	}
}
