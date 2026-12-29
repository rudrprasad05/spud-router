// Package usage keeps daily internet totals per connection and per device on disk.
package usage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
)

const (
	keepDevices = 95 * 24 * time.Hour
	keepCards   = 400 * 24 * time.Hour
	dayFormat   = "2006-01-02"
)

// Bytes is received and sent, as seen from the house.
type Bytes struct {
	Down uint64 `json:"down"`
	Up   uint64 `json:"up"`
}

func (b *Bytes) add(o Bytes) { b.Down += o.Down; b.Up += o.Up }

type correction struct {
	Start string `json:"start"` // first day of the plan month it belongs to
	Bytes int64  `json:"bytes"`
}

type data struct {
	Cards   map[string]map[string]Bytes            `json:"cards"`   // day -> card
	Devices map[string]map[string]map[string]Bytes `json:"devices"` // day -> card -> device
	// Correct is what the provider counted beyond our own measurement.
	Correct map[string]correction `json:"correct"`
	Last    map[string]Bytes      `json:"last"` // card counters at the last reading
	Boot    string                `json:"boot"`
}

type Store struct {
	mu   sync.Mutex
	path string
	d    data
	boot string
	now  func() time.Time
}

func bootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "usage.json"), boot: bootID(), now: time.Now}
	b, err := os.ReadFile(s.path)
	if err == nil {
		if json.Unmarshal(b, &s.d) != nil {
			events.SetAside(s.path) // counting starts again; routing must not depend on it
			s.d = data{}
		}
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if s.d.Cards == nil {
		s.d.Cards = map[string]map[string]Bytes{}
	}
	if s.d.Devices == nil {
		s.d.Devices = map[string]map[string]map[string]Bytes{}
	}
	if s.d.Correct == nil {
		s.d.Correct = map[string]correction{}
	}
	if s.d.Last == nil || s.d.Boot != s.boot {
		s.d.Last = map[string]Bytes{} // counters start at zero after a reboot
	}
	return s, err
}

func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Boot = s.boot
	cut := func(keep time.Duration) string { return s.now().Add(-keep).Format(dayFormat) }
	for day := range s.d.Cards {
		if day < cut(keepCards) {
			delete(s.d.Cards, day)
		}
	}
	for day := range s.d.Devices {
		if day < cut(keepDevices) {
			delete(s.d.Devices, day)
		}
	}
	return events.WriteJSON(s.path, s.d)
}

// Card records the kernel counters of an internet card. Counters keep running while this
// program restarts, so nothing is lost during an update.
func (s *Store) Card(mac string, c Bytes, loc *time.Location) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, ok := s.d.Last[mac]
	s.d.Last[mac] = c
	if !ok {
		return
	}
	diff := func(now, old uint64) uint64 {
		if now < old { // the card was plugged in again
			return now
		}
		return now - old
	}
	n := Bytes{diff(c.Down, last.Down), diff(c.Up, last.Up)}
	if n == (Bytes{}) {
		return
	}
	day := s.now().In(loc).Format(dayFormat)
	if s.d.Cards[day] == nil {
		s.d.Cards[day] = map[string]Bytes{}
	}
	v := s.d.Cards[day][mac]
	v.add(n)
	s.d.Cards[day][mac] = v
}

// Device adds bytes a device moved through a card.
func (s *Store) Device(card, id string, n Bytes, loc *time.Location) {
	if n == (Bytes{}) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	day := s.now().In(loc).Format(dayFormat)
	if s.d.Devices[day] == nil {
		s.d.Devices[day] = map[string]map[string]Bytes{}
	}
	if s.d.Devices[day][card] == nil {
		s.d.Devices[day][card] = map[string]Bytes{}
	}
	v := s.d.Devices[day][card][id]
	v.add(n)
	s.d.Devices[day][card][id] = v
}

// Cycle returns the first day of the plan month that contains now, and of the next one.
func Cycle(now time.Time, resetDay int) (start, next time.Time) {
	y, m, d := now.Date()
	if d < resetDay {
		m--
	}
	return time.Date(y, m, resetDay, 0, 0, 0, 0, now.Location()), time.Date(y, m+1, resetDay, 0, 0, 0, 0, now.Location())
}

// Used returns the bytes a card moved in this plan month, corrections included.
func (s *Store) Used(card string, resetDay int, loc *time.Location) (used uint64, next time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used(card, resetDay, loc)
}

func (s *Store) used(card string, resetDay int, loc *time.Location) (uint64, time.Time) {
	start, next := Cycle(s.now().In(loc), resetDay)
	first := start.Format(dayFormat)
	var n int64
	for day, l := range s.d.Cards {
		if day >= first {
			n += int64(l[card].Down + l[card].Up)
		}
	}
	if c := s.d.Correct[card]; c.Start == first {
		n += c.Bytes
	}
	return uint64(max(n, 0)), next
}

// Correct sets what the provider says is used in this plan month.
func (s *Store) Correct(card string, resetDay int, used uint64, loc *time.Location) error {
	s.mu.Lock()
	start, _ := Cycle(s.now().In(loc), resetDay)
	delete(s.d.Correct, card)
	have, _ := s.used(card, resetDay, loc)
	s.d.Correct[card] = correction{start.Format(dayFormat), int64(used) - int64(have)}
	s.mu.Unlock()
	return s.Save()
}

type Day struct {
	Day   string           `json:"day"`
	Cards map[string]Bytes `json:"cards"`
}

type Report struct {
	Days    []Day                       `json:"days"`
	Devices map[string]map[string]Bytes `json:"devices"` // device -> card
}

// Report sums the last n days, today included.
func (s *Store) Report(n int, loc *time.Location) Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().In(loc)
	first := now.AddDate(0, 0, 1-n).Format(dayFormat)
	r := Report{Days: []Day{}, Devices: map[string]map[string]Bytes{}}
	for i := n - 1; i >= 0; i-- {
		day := now.AddDate(0, 0, -i).Format(dayFormat)
		c := map[string]Bytes{}
		for k, v := range s.d.Cards[day] {
			c[k] = v
		}
		r.Days = append(r.Days, Day{day, c})
	}
	sort.Slice(r.Days, func(a, b int) bool { return r.Days[a].Day < r.Days[b].Day })
	for day, cards := range s.d.Devices {
		if day < first {
			continue
		}
		for card, devs := range cards {
			for id, b := range devs {
				if r.Devices[id] == nil {
					r.Devices[id] = map[string]Bytes{}
				}
				v := r.Devices[id][card]
				v.add(b)
				r.Devices[id][card] = v
			}
		}
	}
	return r
}
