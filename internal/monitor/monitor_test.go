package monitor

import (
	"testing"
	"time"

	"github.com/rudrprasad05/spud-router/internal/netstate"
)

func TestHistorySurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	m, now := Open(dir, 10*time.Second), time.Unix(1_800_000_000, 0)
	for i := range 3 * 360 { // three hours, 100 bytes a second
		m.Sample([]netstate.Interface{{Name: "wan0", RxBytes: uint64(i) * 1000, TxBytes: uint64(i) * 500}}, now.Add(time.Duration(i)*10*time.Second))
	}
	if n := len(m.Series("24h").Times); n < 150 {
		t.Errorf("%d minutes", n)
	}
	s := Open(dir, 10*time.Second).Series("30d")
	if len(s.Times) < 2 || len(s.Times) > 3 {
		t.Fatalf("%d hours", len(s.Times))
	}
	if got := *s.Rx["wan0"][0]; got != 100 {
		t.Errorf("%v bytes a second", got)
	}
}
