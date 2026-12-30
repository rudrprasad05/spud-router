// Package monitor samples interface traffic and internet latency into bounded history.
package monitor

import (
	"context"
	"encoding/json"
	"github.com/rudrprasad05/spud-router/internal/events"
	"math"
	"math/rand/v2"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/render"
	"golang.org/x/sys/unix"
)

type Series struct {
	Times []int64               `json:"times"` // ms
	Rx    map[string][]*float64 `json:"rx"`    // bytes per second by interface; null is no data
	Tx    map[string][]*float64 `json:"tx"`
}

type sample struct {
	at     int64
	rx, tx map[string]float64
}

type Latency struct {
	Interface string  `json:"interface"`
	Target    string  `json:"target"`
	Millis    float64 `json:"ms"`
	Loss      float64 `json:"loss"` // percent of the last 30 probes
	At        int64   `json:"at"`
	results   []bool
}

type Monitor struct {
	mu       sync.Mutex
	fine     []sample // every tick, last 10 minutes
	coarse   []sample // every minute, last 24 hours
	prev     map[string][2]uint64
	prevAt   time.Time
	minute   []sample
	latency  map[string]*Latency
	hour     []sample // minutes of the current hour
	month    []sample // every hour, last 31 days, kept on disk
	path     string
	fineKeep int
}

// point is a sample as it is stored.
type point struct {
	At int64              `json:"at"`
	Rx map[string]float64 `json:"rx"`
	Tx map[string]float64 `json:"tx"`
}

// Open continues the history in dir.
func Open(dir string, tick time.Duration) *Monitor {
	m := New(tick)
	m.path = filepath.Join(dir, "traffic.json")
	var l []point
	if _, err := events.ReadJSON(m.path, &l); err != nil {
		events.SetAside(m.path)
	}
	for _, p := range l {
		m.month = append(m.month, sample{p.At, p.Rx, p.Tx})
	}
	return m
}

func (m *Monitor) save() {
	if m.path == "" {
		return
	}
	l := make([]point, len(m.month))
	round := func(in map[string]float64) map[string]float64 {
		out := map[string]float64{}
		for k, v := range in {
			out[k] = math.Round(v)
		}
		return out
	}
	for i, s := range m.month {
		l[i] = point{s.at, round(s.rx), round(s.tx)}
	}
	_ = events.WriteJSON(m.path, l)
}

func New(tick time.Duration) *Monitor {
	return &Monitor{prev: map[string][2]uint64{}, latency: map[string]*Latency{}, fineKeep: int(10 * time.Minute / tick)}
}

func (m *Monitor) Sample(ifs []netstate.Interface, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := sample{now.UnixMilli(), map[string]float64{}, map[string]float64{}}
	dt := now.Sub(m.prevAt).Seconds()
	cur := map[string][2]uint64{}
	for _, i := range ifs {
		if i.Kind == "container" {
			continue
		}
		cur[i.Name] = [2]uint64{i.RxBytes, i.TxBytes}
		// A lower counter means the card was replugged: skip one sample.
		if p, ok := m.prev[i.Name]; ok && dt > 0 && i.RxBytes >= p[0] && i.TxBytes >= p[1] {
			s.rx[i.Name] = float64(i.RxBytes-p[0]) / dt
			s.tx[i.Name] = float64(i.TxBytes-p[1]) / dt
		}
	}
	m.prev, m.prevAt = cur, now
	if len(s.rx) == 0 {
		return
	}
	m.fine = push(m.fine, s, m.fineKeep)
	m.minute = append(m.minute, s)
	if s.at-m.minute[0].at >= 60_000 {
		a := average(m.minute)
		m.coarse = push(m.coarse, a, 24*60)
		m.minute = nil
		if m.hour = append(m.hour, a); a.at-m.hour[0].at >= 3_540_000 {
			m.month = push(m.month, average(m.hour), 31*24)
			m.hour = nil
			m.save()
		}
	}
}

func push(l []sample, s sample, keep int) []sample {
	l = append(l, s)
	if len(l) > keep {
		l = append([]sample{}, l[len(l)-keep:]...)
	}
	return l
}

func average(l []sample) sample {
	out := sample{l[len(l)-1].at, map[string]float64{}, map[string]float64{}}
	n := map[string]float64{}
	for _, s := range l {
		for k := range s.rx {
			out.rx[k] += s.rx[k]
			out.tx[k] += s.tx[k]
			n[k]++
		}
	}
	for k := range n {
		out.rx[k] /= n[k]
		out.tx[k] /= n[k]
	}
	return out
}

// Series returns the last ten minutes, or "24h" or "30d".
func (m *Monitor) Series(span string) Series {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.fine
	switch span {
	case "24h":
		src = m.coarse
	case "30d":
		src = m.month
	}
	out := Series{[]int64{}, map[string][]*float64{}, map[string][]*float64{}}
	for i, s := range src {
		out.Times = append(out.Times, s.at)
		for k := range s.rx {
			if out.Rx[k] == nil {
				out.Rx[k], out.Tx[k] = make([]*float64, len(src)), make([]*float64, len(src))
			}
			r, t := s.rx[k], s.tx[k]
			out.Rx[k][i], out.Tx[k][i] = &r, &t
		}
	}
	return out
}

// Flow is traffic between one internet card and one home address.
type Flow struct{ Card, IP string }

// Counters reads bytes per flow from our firewall table. It is empty in observe mode.
func Counters(ctx context.Context) (up, down map[Flow]uint64, ok bool) {
	read := func(set string) (map[Flow]uint64, bool) {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		b, err := exec.CommandContext(c, "nft", "-j", "list", "set", "inet", render.Table, set).Output()
		if err != nil {
			return nil, false
		}
		return parseSet(b)
	}
	u, ok1 := read("up")
	d, ok2 := read("down")
	return u, d, ok1 && ok2
}

func parseSet(b []byte) (map[Flow]uint64, bool) {
	var doc struct {
		Nftables []struct {
			Set *struct {
				Elem []struct {
					Elem struct {
						Val struct {
							Concat []string `json:"concat"`
						} `json:"val"`
						Counter struct {
							Bytes uint64 `json:"bytes"`
						} `json:"counter"`
					} `json:"elem"`
				} `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return nil, false
	}
	out := map[Flow]uint64{}
	for _, n := range doc.Nftables {
		if n.Set != nil {
			for _, e := range n.Set.Elem {
				if c := e.Elem.Val.Concat; len(c) == 2 {
					out[Flow{c[0], c[1]}] = e.Elem.Counter.Bytes
				}
			}
		}
	}
	return out, true
}

// Probe pings target through one interface and records the result.
func (m *Monitor) Probe(ifname, target string) (float64, error) {
	ms, err := ping(ifname, target, 1500*time.Millisecond)
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.latency[ifname]
	if l == nil {
		l = &Latency{Interface: ifname}
		m.latency[ifname] = l
	}
	l.Target = target
	l.At = time.Now().Unix()
	l.results = append(l.results, err == nil)
	if len(l.results) > 30 {
		l.results = l.results[1:]
	}
	if err == nil {
		l.Millis = ms
	}
	lost := 0
	for _, ok := range l.results {
		if !ok {
			lost++
		}
	}
	l.Loss = 100 * float64(lost) / float64(len(l.results))
	return ms, err
}

// Latencies returns results no older than a minute.
func (m *Monitor) Latencies() []Latency {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Latency{}
	for _, l := range m.latency {
		if time.Now().Unix()-l.At < 60 {
			c := *l
			c.results = nil
			out = append(out, c)
		}
	}
	return out
}

func checksum(b []byte) uint16 {
	var s uint32
	for i := 0; i+1 < len(b); i += 2 {
		s += uint32(b[i])<<8 | uint32(b[i+1])
	}
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

func ping(ifname, target string, wait time.Duration) (float64, error) {
	ip := net.ParseIP(strings.TrimSpace(target)).To4()
	if ip == nil {
		return 0, syscall.EINVAL
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.IPPROTO_ICMP)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	if err := unix.BindToDevice(fd, ifname); err != nil {
		return 0, err
	}
	id, seq := uint16(rand.Uint32()), uint16(rand.Uint32())
	p := []byte{8, 0, 0, 0, byte(id >> 8), byte(id), byte(seq >> 8), byte(seq), 's', 'p', 'u', 'd'}
	c := checksum(p)
	p[2], p[3] = byte(c>>8), byte(c)
	start := time.Now()
	if err := unix.Sendto(fd, p, 0, &unix.SockaddrInet4{Addr: [4]byte(ip)}); err != nil {
		return 0, err
	}
	buf := make([]byte, 1500)
	for {
		left := wait - time.Since(start)
		if left <= 0 {
			return 0, syscall.ETIMEDOUT
		}
		tv := unix.NsecToTimeval(left.Nanoseconds())
		if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv); err != nil {
			return 0, err
		}
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n < 28 {
			continue
		}
		h := int(buf[0]&15) * 4
		if n >= h+8 && buf[h] == 0 && buf[h+4] == p[4] && buf[h+5] == p[5] && buf[h+6] == p[6] && buf[h+7] == p[7] {
			return float64(time.Since(start).Microseconds()) / 1000, nil
		}
	}
}
