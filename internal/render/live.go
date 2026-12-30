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
	live := paths(r)
	if autoPorts(r) {
		l := liveSet{name: "auto_port", typ: "inet_proto . inet_service : ipv4_addr . inet_service"}
		for _, m := range r.Ports {
			l.elems = append(l.elems, fmt.Sprintf("%s . %d : %s . %d", m.Proto, m.Port, m.IP, m.ToPort))
		}
		live = append(live, l)
	}
	return append(live, []liveSet{
		{"paused_mac", "ether_addr", macs}, {"paused_ip", "ipv4_addr", ips}, {"paused_net", "ifname", links},
		{"stopped_wan", "ifname", stopped}, {"wan_ip", "ipv4_addr", own}, {"known_mac", "ether_addr", known(r)}, {"device_class", "ipv4_addr : classid", classes},
	}...)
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

// slots is how finely devices are spread over several connections.
const slots = 32

// usable reports whether new connections may be sent through the internet card at position i.
func (r Resolved) usable(i int) bool {
	return slices.Contains(r.Live.Usable, r.Links[i].Interface) && !slices.Contains(r.Live.Stopped, r.Links[i].Interface)
}

// link returns the position of an internet card, or -1 while it is unplugged.
func (r Resolved) link(mac string) int {
	return slices.IndexFunc(r.Links, func(l Link) bool { return l.MAC == mac })
}

// paths fills the maps from devices and networks to the mark of the connection they should use.
func paths(r Resolved) []liveSet {
	var macs, ips, nets, spread []string
	for _, p := range r.Config.Paths {
		i := r.link(p.WAN)
		if i < 0 || !p.Only && !r.usable(i) {
			continue // the connection in use takes over; "only" is enforced in the forward chain
		}
		kind, id := config.Target(p.Target)
		mark := fmt.Sprintf(" : 0x%08x", Mark(i))
		if kind == "network" {
			for _, n := range r.Nets {
				if n.ID == id {
					nets = append(nets, fmt.Sprintf("%q", n.Link)+mark)
				}
			}
		} else if ip, ok := strings.CutPrefix(id, "ip:"); ok {
			ips = append(ips, ip+mark)
		} else {
			macs = append(macs, id+mark)
		}
	}
	if r.Config.Balance {
		spread = shares(r)
	}
	for _, l := range [][]string{macs, ips, nets} {
		sort.Strings(l)
	}
	return []liveSet{{"path_mac", "ether_addr : mark", macs}, {"path_ip", "ipv4_addr : mark", ips}, {"path_net", "ifname : mark", nets}, {"path_spread", "mark : mark", spread}}
}

// tunnelMarks lists the marks of VPN providers that have a DNS server.
func tunnelMarks(r Resolved) (out []string) {
	for i, l := range r.Links {
		if l.Tunnel != nil && l.Tunnel.DNS != "" {
			out = append(out, fmt.Sprintf("0x%08x", Mark(i)))
		}
	}
	return out
}

func tunnelDNS(p func(string, ...any), r Resolved) {
	for i, l := range r.Links {
		if l.Tunnel != nil && l.Tunnel.DNS != "" && len(r.Config.Paths) > 0 {
			p("\t\tiifname @lan ct mark and 0x%08x == 0x%08x meta l4proto { tcp, udp } th dport 53 dnat ip to %s", uint32(MarkMask), Mark(i), l.Tunnel.DNS)
		}
	}
}

// shares divides the slots by the download limits of the connections, or equally if one has none.
func shares(r Resolved) (out []string) {
	var links, weights []int
	total := 0
	for i := range r.Links {
		if r.usable(i) && r.Links[i].Tunnel == nil {
			links, weights = append(links, i), append(weights, r.Links[i].Down)
		}
	}
	if len(links) < 2 {
		return nil
	}
	if slices.Contains(weights, 0) {
		for i := range weights {
			weights[i] = 1
		}
	}
	for _, w := range weights {
		total += w
	}
	sum, k := 0, 0
	for s := range slots {
		for k < len(links)-1 && s*total >= (sum+weights[k])*slots {
			sum += weights[k]
			k++
		}
		out = append(out, fmt.Sprintf("%d : 0x%08x", s, Mark(links[k])))
	}
	return out
}

// strict keeps traffic of "only" targets off every other connection, also in the moment when
// theirs fails.
func strict(p func(string, ...any), r Resolved) {
	for _, x := range r.Config.Paths {
		if !x.Only {
			continue
		}
		but := ""
		if i := r.link(x.WAN); i >= 0 {
			but = fmt.Sprintf("oifname != %q ", r.Links[i].Interface)
		}
		kind, id := config.Target(x.Target)
		if kind == "network" {
			for _, n := range r.Nets {
				if n.ID == id {
					p("\t\tiifname %q oifname @wan %scounter drop", n.Link, but)
				}
			}
		} else if ip, ok := strings.CutPrefix(id, "ip:"); ok {
			p("\t\toifname @wan %sip saddr %s counter drop", but, ip)
		} else {
			p("\t\toifname @wan %sether saddr %s counter drop", but, id)
		}
	}
}

// marks remembers the internet card a connection uses. Only needed with several.
func marks(b *strings.Builder, r Resolved) {
	if len(r.Links) < 2 {
		return
	}
	p := func(f string, a ...any) { fmt.Fprintf(b, f+"\n", a...) }
	p("\tchain mark_in {\n\t\ttype filter hook prerouting priority mangle + 5; policy accept;")
	for i, l := range r.Links {
		p("\t\tiifname %q ct state new ct mark set ct mark and 0x%08x or 0x%08x", l.Interface, ^uint32(MarkMask), Mark(i))
	}
	if r.Config.Balance || len(r.Config.Paths) > 0 {
		p("\t\tiifname @lan ct state new ip daddr != { %s } fib daddr type != local jump choose", private)
	}
	if t := tunnelMarks(r); len(t) > 0 && len(r.Config.Paths) > 0 {
		// Questions to this router go to the provider's DNS server, or they would show where a
		// device really is. For every other connection the router answers, so no mark may stay.
		p("\t\tiifname @lan ct state new meta l4proto { tcp, udp } th dport 53 fib daddr type local jump choose")
		p("\t\tiifname @lan ct state new meta l4proto { tcp, udp } th dport 53 fib daddr type local ct mark != { %s } ct mark set 0", strings.Join(t, ", "))
	}
	restore := "ct mark and 0x%08x != 0 meta mark set ct mark and 0x%08x"
	p("\t\tiifname != @wan "+restore+"\n\t}", uint32(MarkMask), uint32(MarkMask))
	p("\tchain mark_out {\n\t\ttype route hook output priority mangle + 5; policy accept;")
	p("\t\t"+restore+"\n\t}", uint32(MarkMask), uint32(MarkMask))
	// The last match wins: a device's own choice beats that of its network.
	p("\tchain choose {")
	if r.Config.Balance { // one device keeps one connection for each site, so logins stay valid
		p("\t\tct mark set jhash ip saddr . ip daddr mod %d map @path_spread", slots)
	}
	if len(r.Config.Paths) > 0 {
		p("\t\tct mark set iifname map @path_net\n\t\tct mark set ether saddr map @path_mac\n\t\tct mark set ip saddr map @path_ip")
	}
	p("\t}")
}
