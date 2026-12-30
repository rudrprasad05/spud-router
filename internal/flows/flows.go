// Package flows shows which connections devices have open now.
package flows

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// Flow sums all connections of a device to one place.
type Flow struct {
	IP    string `json:"ip"`   // of the device
	To    string `json:"to"`   // address on the other side
	Name  string `json:"name"` // what that address calls itself, if known
	Proto string `json:"proto"`
	Port  int    `json:"port"`
	In    bool   `json:"in"` // opened from the other side
	Count int    `json:"count"`
	Down  uint64 `json:"down"`
	Up    uint64 `json:"up"`
}

const most = 300

// List returns the connections of these addresses, the busiest first.
func List(ips []string) ([]Flow, error) {
	l, err := netlink.ConntrackTableList(netlink.ConntrackTable, unix.AF_INET)
	if err != nil {
		return nil, err
	}
	return sum(l, ips), nil
}

func sum(l []*netlink.ConntrackFlow, ips []string) []Flow {
	type key struct {
		ip, to, proto string
		port          int
		in            bool
	}
	m := map[key]*Flow{}
	for _, f := range l {
		proto := map[uint8]string{unix.IPPROTO_TCP: "tcp", unix.IPPROTO_UDP: "udp", unix.IPPROTO_ICMP: "icmp"}[f.Forward.Protocol]
		k := key{proto: cmp.Or(proto, "other")}
		down, up := f.Reverse.Bytes, f.Forward.Bytes
		// With a port forward the device appears only in the answer's direction.
		if src := f.Forward.SrcIP.String(); slices.Contains(ips, src) {
			k.ip, k.to, k.port = src, f.Forward.DstIP.String(), int(f.Forward.DstPort)
		} else if dst := f.Reverse.SrcIP.String(); slices.Contains(ips, dst) {
			k.ip, k.to, k.port, k.in = dst, f.Forward.SrcIP.String(), int(f.Reverse.SrcPort), true
			down, up = up, down
		} else {
			continue
		}
		if proto == "icmp" || proto == "" {
			k.port = 0
		}
		x := m[k]
		if x == nil {
			x = &Flow{IP: k.ip, To: k.to, Proto: k.proto, Port: k.port, In: k.in}
			m[k] = x
		}
		x.Count++
		x.Down += down
		x.Up += up
	}
	out := []Flow{}
	for _, f := range m {
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b Flow) int {
		return cmp.Or(cmp.Compare(b.Down+b.Up, a.Down+a.Up), cmp.Compare(b.Count, a.Count), cmp.Compare(a.To, b.To), cmp.Compare(a.Port, b.Port))
	})
	return out[:min(len(out), most)]
}

// Names looks up what addresses call themselves, and remembers it.
type Names struct {
	mu sync.Mutex
	m  map[string]string
}

// Fill adds the names it knows and looks up a few of the others within the time given.
func (n *Names) Fill(ctx context.Context, l []Flow, wait time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	n.mu.Lock()
	if n.m == nil || len(n.m) > 5000 {
		n.m = map[string]string{}
	}
	var ask []string
	for _, f := range l {
		a, err := netip.ParseAddr(f.To)
		if _, ok := n.m[f.To]; !ok && err == nil && a.IsGlobalUnicast() && !a.IsPrivate() && len(ask) < 40 && !slices.Contains(ask, f.To) {
			ask = append(ask, f.To)
		}
	}
	n.mu.Unlock()
	var wg sync.WaitGroup
	for _, ip := range ask {
		wg.Go(func() {
			r, err := net.DefaultResolver.LookupAddr(ctx, ip)
			if ctx.Err() != nil {
				return // not answered in time: ask again later
			}
			name := ""
			if err == nil && len(r) > 0 {
				name = strings.TrimSuffix(r[0], ".")
			}
			n.mu.Lock()
			n.m[ip] = name
			n.mu.Unlock()
		})
	}
	wg.Wait()
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := range l {
		l[i].Name = n.m[l[i].To]
	}
}
