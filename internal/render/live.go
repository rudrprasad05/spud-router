package render

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/config"
)

// The top eight bits of a packet mark say through which internet card a connection came in,
// so its answers leave the same way. The other bits belong to other programs, such as Tailscale.
const (
	MarkShift = 24
	MarkMask  = 0xff000000
)

// Mark is the packet mark of the internet card at position i.
func Mark(i int) uint32 { return uint32(i+1) << MarkShift }

type liveSet struct {
	name, typ string
	elems     []string
}

// addresses returns the current addresses of a device target.
func (r Resolved) addresses(id string) []string {
	if ip, ok := strings.CutPrefix(id, "ip:"); ok {
		return []string{ip}
	}
	return r.Live.Devices[id]
}

// liveSets are the parts of the table that change while the configuration stays the same.
func liveSets(r Resolved) []liveSet {
	var macs, ips, links, stopped, own, classes []string
	add := func(l *[]string, v string) {
		for _, o := range *l {
			if o == v {
				return
			}
		}
		*l = append(*l, v)
	}
	for _, t := range r.Live.Paused {
		kind, id := config.Target(t)
		if kind == "network" {
			for _, n := range r.Nets {
				if n.ID == id {
					add(&links, fmt.Sprintf("%q", n.Link))
				}
			}
			continue
		}
		if !strings.HasPrefix(id, "ip:") {
			add(&macs, id)
		}
		for _, ip := range r.addresses(id) {
			add(&ips, ip)
		}
	}
	for _, l := range r.Links {
		if l.Address != "" {
			add(&own, l.Address)
		}
		for _, s := range r.Live.Stopped {
			if s == l.Interface {
				add(&stopped, fmt.Sprintf("%q", s))
			}
		}
	}
	used := map[string]bool{}
	own1st := deviceClasses(r)
	// A device behind a repeater keeps its own limit, even if the repeater has one as well.
	slices.SortStableFunc(own1st, func(a, b class) int {
		return cmp.Compare(btoi(!strings.HasPrefix(a.id, "ip:")), btoi(!strings.HasPrefix(b.id, "ip:")))
	})
	for _, c := range own1st {
		for _, ip := range r.addresses(c.id) {
			if !used[ip] { // two devices cannot share a map key
				used[ip] = true
				classes = append(classes, fmt.Sprintf("%s : %x:%x", ip, Handle, c.minor))
			}
		}
	}
	for _, l := range []*[]string{&macs, &ips, &links, &stopped, &own, &classes} {
		sort.Strings(*l)
	}
	return []liveSet{
		{"paused_mac", "ether_addr", macs}, {"paused_ip", "ipv4_addr", ips}, {"paused_net", "ifname", links},
		{"stopped_wan", "ifname", stopped}, {"wan_ip", "ipv4_addr", own}, {"known_mac", "ether_addr", known(r)}, {"device_class", "ipv4_addr : classid", classes},
	}
}

func known(r Resolved) []string {
	if !r.Config.AskNew {
		return nil
	}
	return r.Live.Known
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Sets renders a transaction that updates only the live parts, so counters keep running.
func Sets(r Resolved) string {
	var b strings.Builder
	for _, l := range liveSets(r) {
		kind := "set"
		if strings.Contains(l.typ, ":") {
			kind = "map"
		}
		fmt.Fprintf(&b, "flush %s inet %s %s\n", kind, Table, l.name)
		if len(l.elems) > 0 {
			fmt.Fprintf(&b, "add element inet %s %s { %s }\n", Table, l.name, strings.Join(l.elems, ", "))
		}
	}
	return b.String()
}

// marks remembers the internet card a connection from outside used. Only needed with several.
func marks(b *strings.Builder, r Resolved) {
	if len(r.Links) < 2 {
		return
	}
	p := func(f string, a ...any) { fmt.Fprintf(b, f+"\n", a...) }
	p("\tchain mark_in {\n\t\ttype filter hook prerouting priority mangle + 5; policy accept;")
	for i, l := range r.Links {
		p("\t\tiifname %q ct state new ct mark set ct mark and 0x%08x or 0x%08x", l.Interface, ^uint32(MarkMask), Mark(i))
	}
	restore := "ct mark and 0x%08x != 0 meta mark set ct mark and 0x%08x"
	p("\t\tiifname != @wan "+restore+"\n\t}", uint32(MarkMask), uint32(MarkMask))
	p("\tchain mark_out {\n\t\ttype route hook output priority mangle + 5; policy accept;")
	p("\t\t"+restore+"\n\t}", uint32(MarkMask), uint32(MarkMask))
}
