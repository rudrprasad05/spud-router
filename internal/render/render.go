// Package render turns a validated config into an nftables ruleset and a dnsmasq config.
// It is pure: no system access, so its output can be shown before anything is applied.
package render

import (
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/names"
)

// Table is the only nftables table this program owns.
const Table = "spudrouter"

// Resolved is a config with hardware addresses mapped to the interface names in use now.
type Resolved struct {
	Ports             []PortMap // ports that devices opened for themselves
	Filter, FilterTag string    // file with blocked names for dnsmasq
	Config            config.Config
	WAN               []string // connected internet cards, sorted by name
	Links             []Link   // the same cards with their settings, in priority order
	Nets              []Net
	// Trusted are the host's own container networks and tunnels. Any other interface without a
	// role is treated like the internet, so a card nobody configured is never let in.
	Trusted []string
	Tunnels []string // the tunnels among them
	Live    Runtime
}

// Link is a connected internet card.
type Link struct {
	config.WAN
	Interface string
	Gateway   string
	Subnet    string // its own network, for example 203.0.113.0/24
	Address   string
	Tunnel    *config.Tunnel // a VPN provider instead of a card
}

// Runtime is what changes without the owner editing anything: the connection in use, and who
// is cut off right now. It is kept on disk so a restart does not forget it.
type Runtime struct {
	Active  string              `json:"active"`  // internet card in use; empty leaves the host's own choice
	Usable  []string            `json:"usable"`  // internet cards that reach the internet
	Stopped []string            `json:"stopped"` // internet cards whose data plan is used up
	Paused  []string            `json:"paused"`  // targets a schedule cuts off now
	Devices map[string][]string `json:"devices"` // addresses of devices named in limits, schedules and blocks
	Known   []string            `json:"known"`   // hardware addresses let in while new devices have to wait
}

// PortMap is a port that a device opened for itself.
type PortMap struct {
	Proto  string `json:"proto"`
	Port   int    `json:"port"`
	IP     string `json:"ip"`
	ToPort int    `json:"toPort"`
}

type Net struct {
	config.Network
	Parent string // interface name of the card
	Link   string // interface that carries this network (the card, or its VLAN link)
}

func LinkName(parent string, vlan int) string {
	if vlan == 0 {
		return parent
	}
	if n := fmt.Sprintf("%s.%d", parent, vlan); len(n) <= 15 {
		return n
	}
	return fmt.Sprintf("%s.%d", parent[len(parent)-9:], vlan) // the end differs between USB cards
}

// VPNLink is the WireGuard interface of this router.
const VPNLink = "spudvpn"

// TunnelName is the interface of a VPN provider.
func TunnelName(t config.Tunnel) string { return TunnelPrefix + t.ID }

const TunnelPrefix = "spudc-"

// WireGuard renders the settings of the VPN for the wg tool.
func WireGuard(c config.Config, private string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nListenPort = %d\n", private, c.VPN.Port)
	for _, p := range c.VPN.Peers {
		if !p.Off {
			fmt.Fprintf(&b, "[Peer]\nPublicKey = %s\nAllowedIPs = %s\n", p.Key, strings.Join(append([]string{p.IP + "/32"}, p.Networks...), ", "))
		}
	}
	return b.String()
}

// trustedNames covers container networks and tunnels that appear after the rules were written.
var trustedNames = []string{"docker*", "br-*", "podman*", "cni*", "virbr*", "lxcbr*", "lxdbr*", "incusbr*", "tailscale*", "zt*"}

// private are the ranges behind an internet card that belong to somebody's network, not to the internet.
const private = "10.0.0.0/8, 100.64.0.0/10, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16"

// trusted returns interface patterns that may talk to the router and the home networks.
func (r Resolved) trusted() string {
	l := append([]string{}, trustedNames...)
	for _, n := range r.Trusted {
		if !slices.ContainsFunc(trustedNames, func(p string) bool { return strings.HasPrefix(n, strings.TrimSuffix(p, "*")) }) {
			l = append(l, n)
		}
	}
	return quoted(l)
}

func quoted(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = strconv.Quote(n)
	}
	return strings.Join(q, ", ")
}

func set(b *strings.Builder, name, typ string, elems []string, kind ...string) {
	k := "set"
	if len(kind) > 0 {
		k = kind[0]
	}
	fmt.Fprintf(b, "\t%s %s {\n\t\ttype %s\n", k, name, typ)
	if len(elems) > 0 {
		fmt.Fprintf(b, "\t\telements = { %s }\n", strings.Join(elems, ", "))
	}
	b.WriteString("\t}\n")
}

// NFT renders one atomic transaction that replaces only our own table.
func NFT(r Resolved) string {
	var macs, ips, lans, subnets []string
	for _, d := range r.Config.Blocked {
		if ip, ok := strings.CutPrefix(d, "ip:"); ok {
			ips = append(ips, ip)
		} else {
			macs = append(macs, d)
		}
	}
	for _, n := range r.Nets {
		lans = append(lans, n.Link)
		subnets = append(subnets, n.Prefix().Masked().String())
	}
	sort.Strings(macs)
	sort.Strings(ips)

	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	// Declaring the table first makes the delete valid when it does not exist yet.
	p("table inet %s {}\ndelete table inet %s\ntable inet %s {", Table, Table, Table)
	names := func(l []string) []string {
		if len(l) == 0 {
			return nil
		}
		return []string{quoted(l)}
	}
	set(&b, "wan", "ifname", names(r.WAN))
	set(&b, "lan", "ifname", names(lans))
	set(&b, "blocked_mac", "ether_addr", macs)
	set(&b, "blocked_ip", "ipv4_addr", ips)
	if r.Config.DNS.Force {
		set(&b, "dns_server", "ipv4_addr", dnsServers(r.Config))
	}
	if r.Unfiltered() {
		var macs, ips, nets []string
		for _, t := range r.Config.DNS.Filter.Free {
			kind, id := config.Target(t)
			if ip, ok := strings.CutPrefix(id, "ip:"); ok {
				ips = append(ips, ip)
			} else if kind == "device" {
				macs = append(macs, id)
			}
			for _, n := range r.Nets {
				if kind == "network" && n.ID == id {
					nets = append(nets, n.Link)
				}
			}
		}
		set(&b, "free_mac", "ether_addr", macs)
		set(&b, "free_ip", "ipv4_addr", ips)
		set(&b, "free_net", "ifname", names(nets))
	}
	for _, l := range liveSets(r) {
		if strings.Contains(l.typ, ":") {
			set(&b, l.name, l.typ, l.elems, "map")
		} else {
			set(&b, l.name, l.typ, l.elems)
		}
	}
	for _, s := range []string{"up", "down"} {
		p("\tset %s {\n\t\ttype ifname . ipv4_addr\n\t\tsize 16384\n\t\tflags dynamic,timeout\n\t\ttimeout 2h\n\t}", s)
	}

	p("\tmap device_seen {\n\t\ttype ipv4_addr : classid\n\t\tsize 4096\n\t\tflags dynamic,timeout\n\t\ttimeout 1h\n\t}")

	if r.Config.Shield.On() {
		for _, s := range shieldSets {
			p("\tset %s {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\tauto-merge\n\t}", s)
		}
		p("\tcounter shield_in { }\n\tcounter shield_out { }")
	}

	marks(&b, r)

	p("\tchain input {\n\t\ttype filter hook input priority filter - 5; policy accept;")
	for _, n := range r.Nets {
		if n.VPN() { // the panel trusts these addresses, so they must have come through the tunnel
			p("\t\tiifname != { \"lo\", %q } ip saddr %s counter drop", n.Link, n.Prefix().Masked())
			for _, s := range r.Config.Sites() {
				p("\t\tiifname != { \"lo\", %q } ip saddr %s counter drop", n.Link, s)
			}
		}
	}
	p("\t\tiifname @lan ether saddr @blocked_mac drop")
	p("\t\tiifname @lan ip saddr @blocked_ip drop")
	p("\t\tct state established,related accept")
	p("\t\tiifname \"lo\" accept")
	p("\t\tiifname @wan jump from_wan")
	rules(p, r, true)
	for _, n := range r.Nets {
		if n.Access != config.AccessFull {
			p("\t\tiifname %q jump to_router", n.Link)
		}
	}
	p("\t\tiifname @lan accept")
	p("\t\tiifname { %s } accept", r.trusted())
	p("\t\tjump from_wan\n\t}") // unknown cards

	p("\tchain from_wan {")
	p("\t\tct state invalid drop")
	shieldIn(p, r, "")
	p("\t\tmeta l4proto { icmp, ipv6-icmp } accept")
	p("\t\tudp sport 67 udp dport 68 accept")
	p("\t\tudp sport 547 udp dport 546 accept")
	for _, o := range r.Config.Open() {
		p("\t\t%s dport %d accept", o.Proto, o.Port)
	}
	p("\t\tcounter drop\n\t}")

	// Restricted networks may use DHCP, DNS and ping on the router, nothing else.
	p("\tchain to_router {")
	for _, n := range r.Nets {
		if n.Discover {
			p("\t\tiifname %q udp dport 5353 accept", n.Link)
		}
	}
	p("\t\tudp dport { 53, 67 } accept\n\t\ttcp dport 53 accept")
	if r.Unfiltered() {
		p("\t\tmeta l4proto { tcp, udp } th dport %d accept", OpenPort)
	}
	p("\t\tmeta l4proto { icmp, ipv6-icmp } accept")
	p("\t\tcounter drop\n\t}")

	p("\tchain forward {\n\t\ttype filter hook forward priority filter - 5; policy accept;")
	p("\t\tiifname @lan ether saddr @blocked_mac drop")
	p("\t\tiifname @lan ip saddr @blocked_ip drop")
	p("\t\toifname @lan ip daddr @blocked_ip drop")
	// Schedules and used-up data plans must also end connections that are open already.
	p("\t\toifname @wan ether saddr @paused_mac drop")
	p("\t\toifname @wan ip saddr @paused_ip drop")
	p("\t\tiifname @wan ip daddr @paused_ip drop")
	p("\t\tiifname @paused_net oifname @wan drop")
	p("\t\tiifname @wan oifname @paused_net drop")
	p("\t\toifname @stopped_wan drop")
	p("\t\tiifname @stopped_wan drop")
	strict(p, r)
	if r.Config.AskNew { // before open connections, so taking the permission away works at once
		p("\t\tiifname @lan ether saddr != @known_mac counter drop")
	}
	p("\t\tct state established,related accept")
	p("\t\tiifname @wan ct state invalid drop")
	shieldIn(p, r, "iifname @wan ")
	if len(r.Config.Shield.Lists) > 0 {
		p("\t\toifname @wan ip daddr @bad_ip counter name shield_out drop")
	}
	if len(subnets) > 0 {
		// A made-up source address would leave without address translation.
		p("\t\tiifname @lan oifname @wan ip saddr != { %s } counter drop", strings.Join(subnets, ", "))
	}
	// Port forwards, and container ports the owner published with Docker.
	if r.Config.CloseContainers { // our own forwards lead to home networks, Docker's to containers
		p("\t\tiifname @wan oifname @lan ct status dnat accept")
		for _, o := range r.Config.ContainerPorts {
			p("\t\tiifname @wan ct status dnat meta l4proto %s ct original proto-dst %d accept", o.Proto, o.Port)
		}
	} else {
		p("\t\tiifname @wan ct status dnat accept")
	}
	p("\t\tiifname @wan counter drop")
	if r.Config.DNS.Force { // DNS over TLS would pass by; devices then use plain DNS, which comes here
		p("\t\tiifname @lan oifname @wan ip saddr != @dns_server meta l4proto { tcp, udp } th dport 853 counter reject")
	}
	hair := slices.ContainsFunc(r.Config.Forwards, func(f config.Forward) bool { return !f.Off }) && len(subnets) > 0
	rules(p, r, false)
	for _, n := range r.Nets {
		if n.Access != config.AccessFull {
			// The DNS server these devices were given may be a container on this router, or
			// another device at home.
			p("\t\tiifname %q ct status dnat ct original ip daddr %s ct original proto-dst 53 accept", n.Link, n.Prefix().Addr())
			for _, d := range n.DHCP.DNS {
				p("\t\tiifname %q ip daddr %s meta l4proto { tcp, udp } th dport 53 accept", n.Link, d)
			}
		}
		switch n.Access {
		case config.AccessInternet:
			if hair { // a forwarded port is public, so guests may use it too
				p("\t\tiifname %q ct status dnat ct original ip daddr @wan_ip accept", n.Link)
			}
			p("\t\tiifname %q oifname @wan ip daddr { %s } counter drop", n.Link, private)
			p("\t\tiifname %q oifname @wan accept", n.Link)
			p("\t\tiifname %q counter drop", n.Link)
		case config.AccessIsolated:
			p("\t\tiifname %q counter drop", n.Link)
		}
	}
	p("\t\tiifname @lan accept")
	p("\t\tiifname { %s } accept", r.trusted())
	p("\t\tcounter drop\n\t}") // unknown cards

	// Runs after every filter, so only traffic that really passed is counted.
	p("\tchain account {\n\t\ttype filter hook forward priority filter + 10; policy accept;")
	p("\t\tiifname @lan oifname @wan update @up { oifname . ip saddr counter }")
	p("\t\tiifname @wan oifname @lan update @down { iifname . ip daddr counter }")
	// Lines such as PPPoE carry smaller packets than the home network.
	p("\t\toifname @wan tcp flags syn tcp option maxseg size set rt mtu")
	for _, n := range r.Nets {
		if n.VPN() {
			p("\t\toifname %q tcp flags syn tcp option maxseg size set rt mtu", n.Link)
		}
	}
	classify(p, r)
	p("\t}")

	p("\tchain dstnat {\n\t\ttype nat hook prerouting priority dstnat - 5; policy accept;")
	tunnelDNS(p, r)
	unfiltered(p, r)
	if r.Config.DNS.Force { // questions to servers at home are the owner's choice and stay as they are
		p("\t\tiifname @lan ip saddr != @dns_server ip daddr != { %s } fib daddr type != local meta l4proto { tcp, udp } th dport 53 redirect to :53", private)
	}
	for _, f := range r.Config.Forwards {
		if f.Off {
			continue
		}
		from, ports, to := "", strconv.Itoa(f.Port), fmt.Sprintf("%s:%d", f.ToIP, f.ToPort)
		if f.Source != "" {
			from = "ip saddr " + source(f.Source) + " "
		}
		if f.PortEnd > 0 { // without a port the original one is kept
			ports, to = fmt.Sprintf("%d-%d", f.Port, f.PortEnd), f.ToIP
		}
		for _, proto := range config.Protos(f.Proto) {
			p("\t\tiifname @wan %s%s dport %s dnat ip to %s", from, proto, ports, to)
			if hair {
				p("\t\tiifname @lan ip daddr @wan_ip %s dport %s dnat ip to %s", proto, ports, to)
			}
		}
	}
	if autoPorts(r) {
		p("\t\tiifname @wan dnat ip to meta l4proto . th dport map @auto_port")
	}
	p("\t}")
	p("\tchain srcnat {\n\t\ttype nat hook postrouting priority srcnat - 5; policy accept;")
	if len(subnets) > 0 {
		p("\t\tip saddr { %s } oifname @wan masquerade", strings.Join(subnets, ", "))
	}
	if hair {
		// Without this the device would answer its neighbour directly, from the wrong address.
		p("\t\toifname @lan ct status dnat ct original ip daddr @wan_ip ip saddr { %s } masquerade", strings.Join(subnets, ", "))
	}
	p("\t}\n}")
	return b.String()
}

var shieldSets = []string{"bad_ip", "bad_in", "only_in"}

// shieldIn refuses new connections from listed addresses and countries. Neighbours behind the
// provider's router have private addresses, which belong to no country.
func shieldIn(p func(string, ...any), r Resolved, from string) {
	s := r.Config.Shield
	if len(s.Lists) > 0 {
		p("\t\t%sip saddr @bad_ip counter name shield_in drop", from)
	}
	if len(s.Block) > 0 {
		p("\t\t%sip saddr @bad_in counter name shield_in drop", from)
	}
	if len(s.Only) > 0 {
		p("\t\t%sudp sport != 67 ip saddr != { %s } ip saddr != @only_in counter name shield_in drop", from, private)
		p("\t\t%smeta l4proto != udp ip saddr != { %s } ip saddr != @only_in counter name shield_in drop", from, private)
	}
}

func autoPorts(r Resolved) bool {
	return slices.ContainsFunc(r.Nets, func(n Net) bool { return n.AutoPorts })
}

// dnsServers lists servers at home, which must reach their own upstream servers.
func dnsServers(c config.Config) (out []string) {
	for _, n := range c.Networks {
		out = append(out, n.DHCP.DNS...)
	}
	for _, z := range c.DNS.Zones {
		out = append(out, z.Server)
	}
	out = append(out, c.DNS.Upstreams...)
	slices.Sort(out)
	return slices.Compact(out)
}

func source(s string) string {
	p, _ := config.ParseSource(s)
	if p.Bits() == 32 {
		return p.Addr().String()
	}
	return p.String()
}

// rules renders the owner's exceptions: those to the router itself, or all others.
func rules(p func(string, ...any), r Resolved, router bool) {
	link := func(id string) string {
		for _, n := range r.Nets {
			if n.ID == id {
				return n.Link
			}
		}
		return ""
	}
	for _, x := range r.Config.Rules {
		from := link(x.From)
		if x.Off || from == "" || router != (x.To == config.ToRouter) {
			continue
		}
		m := fmt.Sprintf("iifname %q", from)
		if x.FromIP != "" {
			m += " ip saddr " + source(x.FromIP)
		}
		switch x.To {
		case config.ToRouter:
		case config.ToInternet:
			m += " oifname @wan"
		default:
			to := link(x.To)
			if to == "" {
				continue // its card is not plugged in
			}
			m += fmt.Sprintf(" oifname %q", to)
		}
		if x.ToIP != "" {
			m += " ip daddr " + source(x.ToIP)
		}
		switch ports, _ := config.ParsePorts(x.Ports); {
		case x.Proto == "icmp":
			m += " meta l4proto icmp"
		case x.Proto == "any":
		case len(ports) > 0:
			m += fmt.Sprintf(" meta l4proto { %s } th dport { %s }", strings.Join(config.Protos(x.Proto), ", "), strings.Join(ports, ", "))
		default:
			m += fmt.Sprintf(" meta l4proto { %s }", strings.Join(config.Protos(x.Proto), ", "))
		}
		p("\t\t%s counter %s", m, map[string]string{config.RuleAllow: "accept", config.RuleDeny: "drop"}[x.Action])
	}
}

// Rules renders the parts of the ruleset that only change with the configuration or the cards.
// The engine compares it to notice that a card or tunnel came or went.
func Rules(r Resolved) string {
	r.Live, r.Ports = Runtime{}, nil
	r.Links = slices.Clone(r.Links)
	for i := range r.Links {
		r.Links[i].Address = ""
	}
	return NFT(r)
}

// Dynamic names the sets that the kernel fills by itself.
var Dynamic = append([]string{"up", "down", "device_seen"}, shieldSets...)

// LiveNames lists the sets that change while the configuration stays the same.
func LiveNames(r Resolved) (out []string) {
	for _, l := range liveSets(r) {
		out = append(out, l.name)
	}
	return out
}

// NeedsDnsmasq reports whether any built-in service is wanted.
func NeedsDnsmasq(r Resolved) bool {
	if len(r.Nets) == 0 {
		return false
	}
	if r.Config.DNS.Mode == config.ServiceBuiltin {
		return true
	}
	return ServesDHCP(r)
}

func ServesDHCP(r Resolved) bool {
	for _, n := range r.Nets {
		if n.DHCP.Mode == config.ServiceBuiltin {
			return true
		}
	}
	return false
}

func Dnsmasq(r Resolved, dir, user, group string) string {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	p("# Written by spudrouter. Changes made here are overwritten.")
	p("keep-in-foreground\nlog-facility=-\nno-resolv\nno-hosts\nno-poll\nbind-dynamic\nexcept-interface=lo")
	p("user=%s\ngroup=%s", user, group)
	p("pid-file=%s", filepath.Join(dir, "dnsmasq.pid"))
	for _, n := range r.Nets {
		p("interface=%s", n.Link)
		if n.DHCP.Mode != config.ServiceBuiltin {
			p("no-dhcp-interface=%s", n.Link)
		}
	}
	if r.Config.DNS.Mode == config.ServiceBuiltin {
		p("port=53\ndomain-needed\nbogus-priv\nstop-dns-rebind\ncache-size=5000\nexpand-hosts\nlocal=/%s/", r.Config.Domain)
		for _, u := range r.Config.DNS.Upstreams {
			if !r.Config.DNS.Encrypt {
				p("server=%s", u)
			}
		}
		if r.Config.DNS.Encrypt {
			p("server=%s", names.Local+"#"+names.Port)
		}
		if r.Filter != "" {
			p("conf-file=%s # version %s", r.Filter, r.FilterTag)
		}
		for _, z := range r.Config.DNS.Zones {
			// Answers with private addresses are the point of such a server.
			p("server=/%s/%s\nrebind-domain-ok=/%s/", z.Domain, z.Server, z.Domain)
		}
		for _, v := range r.Config.DNS.Records {
			if n, wild := strings.CutPrefix(v.Name, "*."); wild {
				p("address=/%s/%s", n, v.IP)
			} else {
				p("host-record=%s,%s", v.Name, v.IP)
			}
		}
		// Reserved names resolve even before the device asks for its address.
		for _, v := range r.Config.Reservations {
			if v.Name != "" {
				p("host-record=%s,%s.%s,%s", v.Name, v.Name, r.Config.Domain, v.IP)
			}
		}
	} else {
		p("port=0")
	}
	p("domain=%s", r.Config.Domain)
	// Browsers ask "wpad" for a proxy, so a device must not get that name by asking for it.
	p("dhcp-name-match=set:refused,wpad\ndhcp-name-match=set:refused,isatap\ndhcp-ignore-names=tag:refused")
	for _, n := range r.Nets {
		if n.Access != config.AccessFull { // guests cannot take names that home devices look up
			p("dhcp-ignore-names=tag:%s", n.ID)
		}
	}
	if !ServesDHCP(r) {
		return b.String()
	}
	p("dhcp-authoritative\ndhcp-leasefile=%s", filepath.Join(dir, "leases"))
	for _, n := range r.Nets {
		if n.DHCP.Mode != config.ServiceBuiltin {
			continue
		}
		pre := n.Prefix()
		dns := n.DHCP.DNS
		if len(dns) == 0 {
			dns = []string{pre.Addr().String()}
		}
		mask := net.IP(net.CIDRMask(pre.Bits(), 32)).String()
		p("dhcp-range=set:%s,%s,%s,%s,%dm", n.ID, n.DHCP.Start, n.DHCP.End, mask, n.DHCP.LeaseMinutes)
		p("dhcp-option=tag:%s,option:router,%s", n.ID, pre.Addr())
		p("dhcp-option=tag:%s,option:dns-server,%s", n.ID, strings.Join(dns, ","))
	}
	for _, v := range r.Config.Reservations {
		// Skip hosts whose network is absent or served elsewhere.
		a, _ := netip.ParseAddr(v.IP)
		for _, n := range r.Nets {
			if n.DHCP.Mode == config.ServiceBuiltin && n.Prefix().Contains(a) {
				s := v.MAC + "," + v.IP
				if v.Name != "" {
					s += "," + v.Name
				}
				p("dhcp-host=%s", s)
			}
		}
	}
	return b.String()
}

// OpenPort is where a second DNS server answers that refuses nothing.
const OpenPort = 5354

// Unfiltered reports whether some devices ask that second server.
func (r Resolved) Unfiltered() bool {
	d := r.Config.DNS
	return d.Mode == config.ServiceBuiltin && len(r.Nets) > 0 && d.Filter.On() && len(d.Filter.Free) > 0
}

func unfiltered(p func(string, ...any), r Resolved) {
	if !r.Unfiltered() {
		return
	}
	for _, who := range []string{"iifname @free_net", "iifname @lan ether saddr @free_mac", "iifname @lan ip saddr @free_ip"} {
		p("\t\t%s fib daddr type local meta l4proto { tcp, udp } th dport 53 redirect to :%d", who, OpenPort)
		if r.Config.DNS.Force {
			p("\t\t%s ip saddr != @dns_server ip daddr != { %s } fib daddr type != local meta l4proto { tcp, udp } th dport 53 redirect to :%d", who, private, OpenPort)
		}
	}
}

// DnsmasqOpen configures the second server. It only answers DNS, and asks the first one for
// the names of home.
func DnsmasqOpen(r Resolved, dir, user, group string) string {
	var nets []Net
	for _, n := range r.Nets {
		n.DHCP.Mode = config.ServiceOff
		nets = append(nets, n)
	}
	first := r.Nets[0].Prefix().Addr()
	r.Nets, r.Filter = nets, ""
	s := Dnsmasq(r, dir, user, group)
	s = strings.Replace(s, "port=53\n", fmt.Sprintf("port=%d\n", OpenPort), 1)
	return strings.Replace(s, fmt.Sprintf("local=/%s/\n", r.Config.Domain), fmt.Sprintf("server=/%[1]s/%[2]s\nrebind-domain-ok=/%[1]s/\n", r.Config.Domain, first), 1)
}
