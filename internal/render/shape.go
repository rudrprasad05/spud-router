package render

import (
	"fmt"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/config"
)

// Handle names our queues, so another program's queue is never mistaken for ours.
const Handle = 0x5d0

// Class numbers inside a queue. Devices and networks use the same number on every card.
const (
	minorRoot    = 1
	minorDefault = 2
	minorNet     = 0x100  // a network's limit
	minorNetRest = 0x400  // its devices without a limit of their own
	minorDevice  = 0x1000 // a device's own limit
	unlimited    = 10_000_000
)

type class struct {
	id       string // device id
	minor    int
	down, up int
}

func deviceClasses(r Resolved) []class {
	var out []class
	for i, l := range r.Config.Limits {
		if kind, id := config.Target(l.Target); kind == "device" {
			out = append(out, class{id, minorDevice + i, l.Down, l.Up})
		}
	}
	return out
}

func (r Resolved) netLimit(id string) (l config.Limit) {
	for _, l := range r.Config.Limits {
		if l.Target == "network:"+id {
			return l
		}
	}
	return l
}

// network returns the index of the network a device is in now, or -1.
func (r Resolved) network(id string) int {
	for _, ip := range r.addresses(id) {
		for i, n := range r.Nets {
			if a, err := config.IPv4(ip); err == nil && n.Prefix().Contains(a) {
				return i
			}
		}
	}
	return -1
}

// classify sorts forwarded internet traffic into the classes that Shape creates.
func classify(p func(string, ...any), r Resolved) {
	for i, n := range r.Nets {
		if l := r.netLimit(n.ID); l.Down+l.Up > 0 {
			p("\t\tiifname %q oifname @wan meta priority set %x:%x", n.Link, Handle, minorNetRest+i)
			p("\t\tiifname @wan oifname %q meta priority set %x:%x", n.Link, Handle, minorNetRest+i)
		}
	}
	if len(deviceClasses(r)) > 0 {
		// A limited device that takes another address stays in its class from the first packet.
		for _, c := range deviceClasses(r) {
			if !strings.HasPrefix(c.id, "ip:") {
				p("\t\tiifname @lan oifname @wan ether saddr %s update @device_seen { ip saddr : %x:%x }", c.id, Handle, c.minor)
			}
		}
		p("\t\toifname @wan meta priority set ip saddr map @device_seen")
		p("\t\tiifname @wan meta priority set ip daddr map @device_seen")
		p("\t\toifname @wan meta priority set ip saddr map @device_class")
		p("\t\tiifname @wan meta priority set ip daddr map @device_class")
	}
}

// Shaping is the wanted state of the traffic queues.
type Shaping struct {
	Root    map[string]string // interface -> tc commands that build its outgoing queue
	Ingress map[string]string // internet card -> tc commands for its incoming queue
	IFB     map[string]string // internet card -> helper interface its incoming traffic passes
}

func IFBName(wan string) string {
	if n := "spudq-" + wan; len(n) <= 15 {
		return n
	}
	return "spudq" + wan[len(wan)-10:]
}

func leaf(minor, kbit int) string {
	// A full packet takes 24 ms at 500 kbit/s. With the usual 5 ms goal fq_codel would drop everything.
	target := max(5, 1514*8*3/2/max(kbit, 1))
	return fmt.Sprintf("parent %x:%x fq_codel limit 1000 quantum 300 target %dms interval %dms", Handle, minor, target, max(100, 5*target))
}

// queue builds one outgoing HTB tree: card limit, then network, then device. A child only
// borrows from its parent, so the strictest limit on the way always wins.
func queue(dev string, root int, r Resolved, dir func(down, up int) int, nets []int, fair string) string {
	var b strings.Builder
	add := func(parent, minor, rate, ceil int) {
		if ceil == 0 {
			ceil = unlimited
		}
		// 10 ms worth, each for its own speed: tc cannot store more than 274 s worth.
		burst := func(kbit int) int { return max(3200, min(kbit, 1_000_000)*125/100) }
		at := fmt.Sprintf("parent %x:", Handle)
		if parent != 0 {
			at += fmt.Sprintf("%x", parent)
		}
		fmt.Fprintf(&b, "class add dev %s %s classid %x:%x htb rate %dkbit ceil %dkbit burst %d cburst %d quantum 1514\n",
			dev, at, Handle, minor, min(rate, ceil), ceil, burst(min(rate, ceil)), burst(ceil))
	}
	fmt.Fprintf(&b, "qdisc add dev %s root handle %x: htb default %x\n", dev, Handle, minorDefault)
	if root == 0 {
		root = unlimited
	}
	add(0, minorRoot, root, root)
	const small = 8 // kbit/s that is guaranteed; the rest is borrowed
	add(minorRoot, minorDefault, small, 0)
	fmt.Fprintf(&b, "qdisc add dev %s parent %x:%x cake unlimited besteffort %s nat\n", dev, Handle, minorDefault, fair)
	limited := map[int]bool{}
	for _, i := range nets {
		if l := r.netLimit(r.Nets[i].ID); l.Down+l.Up > 0 {
			limited[i] = true
			add(minorRoot, minorNet+i, small, dir(l.Down, l.Up))
			add(minorNet+i, minorNetRest+i, small, dir(l.Down, l.Up))
			fmt.Fprintf(&b, "qdisc add dev %s parent %x:%x cake unlimited besteffort %s nat\n", dev, Handle, minorNetRest+i, fair)
		}
	}
	for _, c := range deviceClasses(r) {
		parent, at := minorRoot, r.network(c.id)
		mine := false
		for _, i := range nets {
			mine = mine || i == at || at < 0 // seen nowhere yet: ready wherever it appears
		}
		if !mine {
			continue
		}
		if at >= 0 && limited[at] {
			parent = minorNet + at
		}
		rate := dir(c.down, c.up)
		add(parent, c.minor, small, rate)
		if rate == 0 {
			rate = unlimited
		}
		fmt.Fprintf(&b, "qdisc add dev %s %s\n", dev, leaf(c.minor, rate))
	}
	return b.String()
}

// Shape plans the queues. Cards without any limit keep the host's own queue.
func Shape(r Resolved) Shaping {
	s := Shaping{map[string]string{}, map[string]string{}, map[string]string{}}
	down := func(d, _ int) int { return d }
	up := func(_, u int) int { return u }
	all, anyUp := []int{}, false
	for i, n := range r.Nets {
		all = append(all, i)
		need := false
		if l := r.netLimit(n.ID); l.Down+l.Up > 0 {
			need, anyUp = need || l.Down > 0, anyUp || l.Up > 0
		}
		for _, c := range deviceClasses(r) {
			if at := r.network(c.id); at == i || at < 0 {
				need, anyUp = need || c.down > 0, anyUp || c.up > 0
			}
		}
		if need {
			s.Root[n.Link] = queue(n.Link, 0, r, down, []int{i}, "dual-dsthost")
		}
	}
	for _, l := range r.Links {
		if l.Up > 0 || anyUp {
			s.Root[l.Interface] = queue(l.Interface, l.Up, r, up, all, "dual-srchost")
		}
		if l.Down > 0 {
			q := IFBName(l.Interface)
			s.IFB[l.Interface] = q
			s.Ingress[l.Interface] = fmt.Sprintf("qdisc replace dev %s root cake bandwidth %dkbit besteffort ingress dual-dsthost nat\n"+
				"qdisc add dev %s handle ffff: ingress\n"+
				"filter add dev %s parent ffff: protocol all matchall action mirred egress redirect dev %s\n",
				q, l.Down, l.Interface, l.Interface, q)
		}
	}
	return s
}
