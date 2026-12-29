package usage

import (
	"testing"
	"time"
)

func TestUsage(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2027, 3, 14, 23, 0, 0, 0, time.UTC)
	open := func() *Store {
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return at }
		return s
	}
	s := open()
	s.Card("a", Bytes{1000, 100}, time.UTC) // baseline
	s.Card("a", Bytes{1500, 150}, time.UTC)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s = open() // the counter ran on while the program was away
	s.Card("a", Bytes{2000, 150}, time.UTC)
	if u, _ := s.Used("a", 1, time.UTC); u != 1050 {
		t.Errorf("used %d after a restart", u)
	}
	s.Card("a", Bytes{10, 0}, time.UTC) // plugged in again
	if u, _ := s.Used("a", 1, time.UTC); u != 1060 {
		t.Errorf("used %d after a counter reset", u)
	}
	if err := s.Correct("a", 1, 5000, time.UTC); err != nil {
		t.Fatal(err)
	}
	s.Card("a", Bytes{20, 0}, time.UTC)
	if u, _ := s.Used("a", 1, time.UTC); u != 5010 {
		t.Errorf("used %d after a correction", u)
	}
	s.Device("a", "x", Bytes{5, 5}, time.UTC)
	at = at.Add(2 * time.Hour) // a new day
	s.Device("a", "x", Bytes{1, 1}, time.UTC)
	if r := s.Report(1, time.UTC); r.Devices["x"]["a"] != (Bytes{1, 1}) || len(r.Days) != 1 {
		t.Errorf("%+v", r)
	}
	if r := s.Report(2, time.UTC); r.Devices["x"]["a"] != (Bytes{6, 6}) {
		t.Errorf("%+v", r)
	}
	at = at.AddDate(0, 1, 0) // a new plan month starts at zero
	if u, _ := s.Used("a", 1, time.UTC); u != 0 {
		t.Errorf("used %d in a new month", u)
	}
	s.d.Last, s.boot = map[string]Bytes{"a": {9999, 0}}, "other"
	_ = s.Save()
	if s = open(); len(s.d.Last) != 0 {
		t.Error("counters from before a reboot must be forgotten")
	}
}

func TestCycle(t *testing.T) {
	for now, want := range map[string][2]string{
		"2027-01-14": {"2026-12-15", "2027-01-15"}, "2027-01-15": {"2027-01-15", "2027-02-15"}, "2026-12-31": {"2026-12-15", "2027-01-15"},
	} {
		n, _ := time.Parse(dayFormat, now)
		if a, b := Cycle(n, 15); a.Format(dayFormat) != want[0] || b.Format(dayFormat) != want[1] {
			t.Errorf("%s: %s to %s", now, a, b)
		}
	}
}
