// Package config holds the router's declarative configuration. Every value that
// reaches nftables or dnsmasq is validated here, so rendering never has to escape.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the container has no time zone files
)

const (
	ModeObserve = "observe" // look, never touch
	ModeManaged = "managed" // this program owns its firewall table, VLANs and DHCP

	RoleWAN    = "wan"
	RoleLAN    = "lan"
	RoleIgnore = "ignore"

	AccessFull     = "full"     // internet, router and every other network
	AccessInternet = "internet" // internet only (guests)
	AccessIsolated = "isolated" // nothing beyond its own network (cameras, IoT)

	ServiceBuiltin  = "builtin"  // served by the bundled dnsmasq
	ServiceExternal = "external" // another server (Technitium, Pi-hole, …) does it
	ServiceOff      = "off"

	AtLimitSwitch = "switch" // prefer another connection when the data plan is used up
	AtLimitStop   = "stop"   // also cut home devices off from this one

	minRate = 64         // kbit/s; below this nothing works at all
	maxRate = 10_000_000 // kbit/s

	maxLimits = 1000
)

type Config struct {
	Revision     int               `json:"revision"`
	Mode         string            `json:"mode"`
	Domain       string            `json:"domain"`
	DNS          DNS               `json:"dns"`
	Interfaces   map[string]string `json:"interfaces"` // hardware address -> role
	Networks     []Network         `json:"networks"`
	Reservations []Reservation     `json:"reservations"`
	Forwards     []Forward         `json:"forwards"`
	OpenPorts    []OpenPort        `json:"openPorts"`
	Rules        []Rule            `json:"rules"` // exceptions between networks; the first match decides
	// CloseContainers keeps ports that Docker publishes away from the internet, except ContainerPorts.
	CloseContainers bool       `json:"closeContainers"`
	ContainerPorts  []OpenPort `json:"containerPorts"`
	// AskNew gives devices no internet until the owner marks them as known.
	AskNew    bool       `json:"askNew"`
	VPN       VPN        `json:"vpn"`
	Tunnels   []Tunnel   `json:"tunnels"`
	Shield    Shield     `json:"shield"`
	Blocked   []string   `json:"blocked"` // device ids: a MAC, or "ip:<address>"
	WANs      []WAN      `json:"wans"`    // internet connections, most wanted first
	Paths     []Path     `json:"paths"`
	Balance   bool       `json:"balance"` // spread devices without a path over all connections that work
	Limits    []Limit    `json:"limits"`
	Schedules []Schedule `json:"schedules"`
	Timezone  string     `json:"timezone"` // for schedules and data plans; empty is UTC
	// FailbackMinutes is how long a connection must work again before it replaces another one.
	FailbackMinutes int `json:"failbackMinutes"`
}

// WAN holds the owner's wishes for one internet card. Rates are in kbit/s, 0 is no limit.
type WAN struct {
	MAC  string `json:"mac"`
	Name string `json:"name"`
	Down int    `json:"down"`
	Up   int    `json:"up"`
	// MinDown is the slowest acceptable download speed before another connection is used.
	MinDown  int    `json:"minDown"`
	DataGB   int    `json:"dataGb"`   // data plan per month, 0 is unlimited
	ResetDay int    `json:"resetDay"` // 1 to 28
	AtLimit  string `json:"atLimit"`
	// SharesWith is the card whose data plan also covers this connection.
	SharesWith string `json:"sharesWith"`
}

// Path sends the internet traffic of a target through one connection.
type Path struct {
	Target string `json:"target"`
	WAN    string `json:"wan"`
	Only   bool   `json:"only"` // no internet at all while that connection is down
}

// Limit caps the internet speed of a target: "device:<id>" or "network:<id>".
type Limit struct {
	Target string `json:"target"`
	Down   int    `json:"down"`
	Up     int    `json:"up"`
}

// Schedule switches the internet off for its targets between From and To.
type Schedule struct {
	Name    string   `json:"name"`
	Targets []string `json:"targets"`
	Days    []int    `json:"days"` // days on which it starts; 0 is Sunday
	From    string   `json:"from"` // 21:00
	To      string   `json:"to"`   // 07:00; earlier than From means the next day
}

type DNS struct {
	Mode      string   `json:"mode"`
	Upstreams []string `json:"upstreams"`
	// Records answer for names of the owner. "*.home.lan" covers everything below home.lan.
	Records []Record `json:"records"`
	// Zones send questions about one domain to another server.
	Zones []Zone `json:"zones"`
	// Encrypt sends questions to the upstream servers over TLS, and never in plain text.
	Encrypt bool `json:"encrypt"`
	// Force answers questions here that devices send to other servers.
	Force  bool   `json:"force"`
	Filter Filter `json:"filter"`
}

type Record struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
}

type Zone struct {
	Domain string `json:"domain"`
	Server string `json:"server"`
}

type Network struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent"` // hardware address of the card, so roles survive renames
	VLAN   int    `json:"vlan"`   // 0 is untagged
	// Address is the router's own address with prefix, for example 192.168.1.1/24.
	Address string `json:"address"`
	Access  string `json:"access"`
	DHCP    DHCP   `json:"dhcp"`
	// Discover shares announcements of printers, speakers and screens with other such networks.
	Discover bool `json:"discover"`
	// AutoPorts lets devices here open ports to the internet for themselves (UPnP, NAT-PMP).
	AutoPorts bool `json:"autoPorts"`
}

type DHCP struct {
	Mode         string   `json:"mode"`
	Start        string   `json:"start"`
	End          string   `json:"end"`
	LeaseMinutes int      `json:"leaseMinutes"`
	DNS          []string `json:"dns"` // empty hands out the router's address
}

type Reservation struct {
	MAC  string `json:"mac"`
	IP   string `json:"ip"`
	Name string `json:"name"`
}

type Forward struct {
	Name    string `json:"name"`
	Proto   string `json:"proto"` // tcp, udp or both
	Port    int    `json:"port"`
	PortEnd int    `json:"portEnd"` // last port of a range, or 0
	ToIP    string `json:"toIp"`
	ToPort  int    `json:"toPort"` // the same as Port for a range
	Source  string `json:"source"` // only from this address or network; empty is everybody
	Off     bool   `json:"off"`
}

func (f Forward) last() int { return max(f.Port, f.PortEnd) }

// Protos lists the protocols of a forward or rule.
func Protos(p string) []string {
	if p == "both" {
		return []string{"tcp", "udp"}
	}
	return []string{p}
}

const (
	RuleAllow = "allow"
	RuleDeny  = "deny"

	ToInternet = "internet"
	ToRouter   = "router"
)

// Rule allows or denies new connections from a network, before its access level applies.
type Rule struct {
	Name   string `json:"name"`
	Action string `json:"action"`
	From   string `json:"from"`   // network id
	FromIP string `json:"fromIp"` // one address or a smaller network in it; empty is all
	To     string `json:"to"`     // network id, "internet" or "router"
	ToIP   string `json:"toIp"`
	Proto  string `json:"proto"` // any, tcp, udp, both or icmp
	Ports  string `json:"ports"` // such as "80, 443, 8000-8100"; empty is all
	Off    bool   `json:"off"`
}

// ParsePorts reads a list of ports and ranges.
func ParsePorts(s string) ([]string, error) {
	var out []string
	last := 0
	var spans [][2]int
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		a, b, isRange := strings.Cut(p, "-")
		x, e1 := strconv.Atoi(strings.TrimSpace(a))
		y := x
		var e2 error
		if isRange {
			y, e2 = strconv.Atoi(strings.TrimSpace(b))
		}
		if e1 != nil || e2 != nil || !validPort(x) || !validPort(y) || y < x {
			return nil, fmt.Errorf("%q is not a port or a range such as 8000-8100", p)
		}
		spans = append(spans, [2]int{x, y})
	}
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] })
	for _, s := range spans {
		if s[0] <= last {
			return nil, fmt.Errorf("port %d is listed twice", s[0])
		}
		if last = s[1]; s[0] == s[1] {
			out = append(out, strconv.Itoa(s[0]))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", s[0], s[1]))
		}
	}
	return out, nil
}

// ParseSource reads an IPv4 address or network in the form nftables expects.
func ParseSource(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil && a.Is4() {
		return netip.PrefixFrom(a, 32), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() || p != p.Masked() {
		return p, fmt.Errorf("%q is not an address or a network such as 198.51.100.0/24", s)
	}
	return p, nil
}

// OpenPort is a service on the router itself that the internet side may reach.
type OpenPort struct {
	Name  string `json:"name"`
	Proto string `json:"proto"`
	Port  int    `json:"port"`
}

func Default() Config {
	return Normalize(Config{
		Mode:   ModeObserve,
		Domain: "lan",
		DNS:    DNS{Mode: ServiceBuiltin, Upstreams: []string{"1.1.1.1", "9.9.9.9"}},
	})
}

// Normalize replaces nil collections (so JSON never contains null) and lower-cases addresses.
func Normalize(c Config) Config {
	ifs := map[string]string{}
	for k, v := range c.Interfaces {
		ifs[strings.ToLower(k)] = v
	}
	c.Interfaces = ifs
	c.DNS.Upstreams = append([]string{}, c.DNS.Upstreams...)
	c.Networks = append([]Network{}, c.Networks...)
	for i := range c.Networks {
		c.Networks[i].Parent = strings.ToLower(c.Networks[i].Parent)
		c.Networks[i].DHCP.DNS = append([]string{}, c.Networks[i].DHCP.DNS...)
	}
	c.Reservations = append([]Reservation{}, c.Reservations...)
	for i := range c.Reservations {
		c.Reservations[i].MAC = strings.ToLower(c.Reservations[i].MAC)
	}
	c.Forwards = append([]Forward{}, c.Forwards...)
	c.OpenPorts = append([]OpenPort{}, c.OpenPorts...)
	c.Rules = append([]Rule{}, c.Rules...)
	c.ContainerPorts = append([]OpenPort{}, c.ContainerPorts...)
	c.DNS.Records = append([]Record{}, c.DNS.Records...)
	for i := range c.DNS.Records {
		c.DNS.Records[i].Name = strings.ToLower(strings.TrimSpace(c.DNS.Records[i].Name))
	}
	c.DNS.Filter = c.DNS.Filter.normalize()
	c.DNS.Zones = append([]Zone{}, c.DNS.Zones...)
	for i := range c.DNS.Zones {
		c.DNS.Zones[i].Domain = strings.ToLower(strings.TrimSpace(c.DNS.Zones[i].Domain))
	}
	c.VPN.Peers = append([]Peer{}, c.VPN.Peers...)
	for i, p := range c.VPN.Peers {
		c.VPN.Peers[i].Networks = append([]string{}, p.Networks...)
	}
	c.Tunnels = append([]Tunnel{}, c.Tunnels...)
	c.Shield = c.Shield.normalize()
	c.Blocked = append([]string{}, c.Blocked...)
	for i := range c.Blocked {
		c.Blocked[i] = strings.ToLower(c.Blocked[i])
	}
	c.Paths = append([]Path{}, c.Paths...)
	c.WANs = append([]WAN{}, c.WANs...)
	for i := range c.WANs {
		w := &c.WANs[i]
		w.MAC = strings.ToLower(w.MAC)
		if w.ResetDay == 0 {
			w.ResetDay = 1
		}
		if w.AtLimit == "" {
			w.AtLimit = AtLimitSwitch
		}
	}
	c.Limits = append([]Limit{}, c.Limits...)
	c.Schedules = append([]Schedule{}, c.Schedules...)
	for i := range c.Schedules {
		c.Schedules[i].Targets = append([]string{}, c.Schedules[i].Targets...)
		c.Schedules[i].Days = append([]int{}, c.Schedules[i].Days...)
	}
	return c
}

// Links returns every internet card in priority order. Cards without settings come last.
func (c Config) Links() []WAN {
	out, seen := []WAN{}, map[string]bool{}
	for _, w := range c.WANs {
		if c.Interfaces[w.MAC] == RoleWAN {
			out, seen[w.MAC] = append(out, w), true
		}
	}
	var rest []string
	for mac, r := range c.Interfaces {
		if r == RoleWAN && !seen[mac] {
			rest = append(rest, mac)
		}
	}
	sort.Strings(rest)
	for _, mac := range rest {
		out = append(out, WAN{MAC: mac, ResetDay: 1, AtLimit: AtLimitSwitch})
	}
	return out
}

func (c Config) Location() *time.Location {
	if l, err := time.LoadLocation(c.Timezone); err == nil {
		return l
	}
	return time.UTC
}

func minutes(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	return t.Hour()*60 + t.Minute(), err == nil && len(s) == 5
}

// ActiveAt reports whether the schedule applies at t, read as wall-clock time.
func (s Schedule) ActiveAt(t time.Time) bool {
	from, ok1 := minutes(s.From)
	to, ok2 := minutes(s.To)
	if !ok1 || !ok2 {
		return false
	}
	now, day := t.Hour()*60+t.Minute(), int(t.Weekday())
	if from < to {
		return slices.Contains(s.Days, day) && now >= from && now < to
	}
	return slices.Contains(s.Days, day) && now >= from || slices.Contains(s.Days, (day+6)%7) && now < to
}

// Target splits "device:<id>" or "network:<id>".
func Target(t string) (kind, id string) { kind, id, _ = strings.Cut(t, ":"); return kind, id }

// ValidTarget reports whether t names a device, or a network of this configuration.
func (c Config) ValidTarget(t string) bool {
	kind, id := Target(t)
	return kind == "device" && validDevice(id) || kind == "network" && slices.ContainsFunc(c.Networks, func(n Network) bool { return n.ID == id })
}

func validDevice(id string) bool {
	if ip, ok := strings.CutPrefix(id, "ip:"); ok {
		_, err := IPv4(ip)
		return err == nil
	}
	return macRE.MatchString(id)
}

var (
	idRE     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,15}$`)
	hostRE   = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	domainRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
	macRE    = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
	labelRE  = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._()'-]{0,39}$`)
)

func ValidMAC(s string) bool   { return macRE.MatchString(s) }
func ValidLabel(s string) bool { return labelRE.MatchString(s) }

// IPv4 accepts only plain dotted IPv4.
func IPv4(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(s)
	if err != nil || !a.Is4() {
		return a, fmt.Errorf("%q is not an IPv4 address", s)
	}
	return a, nil
}

// Broadcast returns the last address of an IPv4 prefix.
func Broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	m := net.CIDRMask(p.Bits(), 32)
	for i := range b {
		b[i] |= ^m[i]
	}
	return netip.AddrFrom4(b)
}

// Host reports whether a is a usable host address in p.
func Host(p netip.Prefix, a netip.Addr) bool {
	return p.Contains(a) && a != p.Masked().Addr() && a != Broadcast(p)
}

func (n Network) Prefix() netip.Prefix { p, _ := netip.ParsePrefix(n.Address); return p }

func validProto(p string) bool { return p == "tcp" || p == "udp" }
func validPort(p int) bool     { return p >= 1 && p <= 65535 }

// Validate returns every problem at once, worded for the person who typed the value.
func (c Config) Validate() error {
	var errs []error
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }

	if c.Mode != ModeObserve && c.Mode != ModeManaged {
		bad("unknown mode %q", c.Mode)
	}
	if len(c.Domain) > 100 || !domainRE.MatchString(c.Domain) {
		bad("local domain %q is not a valid name", c.Domain)
	}
	if c.DNS.Mode != ServiceBuiltin && c.DNS.Mode != ServiceExternal {
		bad("unknown DNS mode %q", c.DNS.Mode)
	}
	for _, u := range c.DNS.Upstreams {
		if _, err := IPv4(u); err != nil {
			bad("DNS upstream: %v", err)
		}
	}
	if c.DNS.Mode == ServiceBuiltin && len(c.DNS.Upstreams) == 0 {
		bad("built-in DNS needs at least one upstream server")
	}
	for mac, role := range c.Interfaces {
		if !macRE.MatchString(mac) {
			bad("%q is not a hardware address", mac)
		}
		if role != RoleWAN && role != RoleLAN && role != RoleIgnore {
			bad("unknown role %q for %s", role, mac)
		}
	}

	ids, links := map[string]bool{}, map[string]string{}
	for i, n := range c.Networks {
		if !idRE.MatchString(n.ID) || ids[n.ID] {
			bad("network id %q is invalid or used twice", n.ID)
		}
		ids[n.ID] = true
		if !ValidLabel(n.Name) {
			bad("network name %q is not usable", n.Name)
		}
		if n.VPN() {
			if n.VLAN != 0 || n.DHCP.Mode != ServiceOff {
				bad("%s: a VPN has no VLAN and no DHCP", n.Name)
			}
		} else if !macRE.MatchString(n.Parent) {
			bad("%s: choose a network card", n.Name)
		} else if r := c.Interfaces[n.Parent]; r != RoleLAN {
			bad("%s: its network card must have the LAN role", n.Name)
		}
		if n.VLAN < 0 || n.VLAN > 4094 {
			bad("%s: VLAN must be between 1 and 4094, or 0 for untagged", n.Name)
		}
		key := fmt.Sprintf("%s/%d", n.Parent, n.VLAN)
		if o := links[key]; o != "" {
			bad("%s and %s use the same card and VLAN", o, n.Name)
		}
		links[key] = n.Name
		if n.Access != AccessFull && n.Access != AccessInternet && n.Access != AccessIsolated {
			bad("%s: unknown access level %q", n.Name, n.Access)
		}
		if n.AutoPorts && n.Access != AccessFull {
			bad("%s: devices may only open ports in a network with full access", n.Name)
		}
		p, err := netip.ParsePrefix(n.Address)
		if err != nil || !p.Addr().Is4() || p.Bits() < 16 || p.Bits() > 30 {
			bad("%s: %q must be an IPv4 address with a prefix from /16 to /30", n.Name, n.Address)
			continue
		}
		if !p.Addr().IsPrivate() {
			bad("%s: %s is not a private address", n.Name, p.Addr())
		}
		if !Host(p, p.Addr()) {
			bad("%s: %s is the network or broadcast address, not a host address", n.Name, p.Addr())
		}
		for _, o := range c.Networks[:i] {
			if op := o.Prefix(); op.IsValid() && op.Overlaps(p) {
				bad("%s and %s have overlapping addresses", o.Name, n.Name)
			}
		}
		for _, d := range n.DHCP.DNS {
			if _, err := IPv4(d); err != nil {
				bad("%s: DNS server: %v", n.Name, err)
			}
		}
		switch n.DHCP.Mode {
		case ServiceExternal, ServiceOff:
		case ServiceBuiltin:
			s, e1 := IPv4(n.DHCP.Start)
			e, e2 := IPv4(n.DHCP.End)
			switch {
			case e1 != nil || e2 != nil || !Host(p, s) || !Host(p, e):
				bad("%s: the DHCP range must be inside %s", n.Name, p.Masked())
			case e.Less(s):
				bad("%s: the DHCP range ends before it starts", n.Name)
			case !p.Addr().Less(s) && !e.Less(p.Addr()):
				bad("%s: the DHCP range includes the router's own address", n.Name)
			}
			if n.DHCP.LeaseMinutes < 2 || n.DHCP.LeaseMinutes > 43200 {
				bad("%s: lease time must be between 2 minutes and 30 days", n.Name)
			}
		default:
			bad("%s: unknown DHCP mode %q", n.Name, n.DHCP.Mode)
		}
	}

	macs, ips, names := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range c.Reservations {
		if !macRE.MatchString(r.MAC) {
			bad("reservation: %q is not a hardware address", r.MAC)
		}
		if macs[r.MAC] {
			bad("%s is reserved twice", r.MAC)
		}
		macs[r.MAC] = true
		if r.Name != "" {
			if !hostRE.MatchString(r.Name) {
				bad("reservation name %q may only use letters, digits and dashes", r.Name)
			}
			if l := strings.ToLower(r.Name); names[l] {
				bad("two reservations are called %q", r.Name)
			} else {
				names[l] = true
			}
		}
		a, err := IPv4(r.IP)
		if err != nil {
			bad("reservation: %v", err)
			continue
		}
		if ips[r.IP] {
			bad("%s is reserved twice", r.IP)
		}
		ips[r.IP] = true
		if n := c.networkOf(a); n == nil {
			bad("reserved address %s is not in any network", a)
		} else if n.Prefix().Addr() == a {
			bad("%s is the router's own address", a)
		}
	}

	names = map[string]bool{}
	for _, r := range c.DNS.Records {
		if n := strings.TrimPrefix(r.Name, "*."); len(n) > 200 || !domainRE.MatchString(n) {
			bad("DNS name %q is not valid", r.Name)
		}
		if _, err := IPv4(r.IP); err != nil {
			bad("DNS name %s: %v", r.Name, err)
		}
		if names[r.Name+" "+r.IP] {
			bad("DNS name %s is listed twice", r.Name)
		}
		names[r.Name+" "+r.IP] = true
	}
	names = map[string]bool{}
	for _, z := range c.DNS.Zones {
		if len(z.Domain) > 200 || !domainRE.MatchString(z.Domain) || names[z.Domain] {
			bad("DNS domain %q is not valid or listed twice", z.Domain)
		}
		names[z.Domain] = true
		if _, err := IPv4(z.Server); err != nil {
			bad("DNS server for %s: %v", z.Domain, err)
		}
	}
	names = map[string]bool{}
	for _, o := range c.ContainerPorts {
		k := fmt.Sprintf("%s/%d", o.Proto, o.Port)
		if !validProto(o.Proto) || !validPort(o.Port) || names[k] {
			bad("container port %s is not valid or listed twice", k)
		}
		names[k] = true
	}
	names = map[string]bool{}
	c.validateVPN(bad)
	c.validateTunnels(bad)
	c.Shield.validate(bad)
	c.DNS.Filter.validate(bad)
	for _, r := range c.Rules {
		if names[r.Name] {
			bad("two rules are called %q", r.Name)
		}
		names[r.Name] = true
		c.validateRule(r, ids, bad)
	}

	for i, f := range c.Forwards {
		if !ValidLabel(f.Name) {
			bad("port forward name %q is not usable", f.Name)
		}
		if f.Proto != "both" && !validProto(f.Proto) || !validPort(f.Port) || !validPort(f.ToPort) {
			bad("%s: choose TCP or UDP and ports from 1 to 65535", f.Name)
		}
		if f.PortEnd != 0 && (!validPort(f.PortEnd) || f.PortEnd <= f.Port) {
			bad("%s: the port range ends before it starts", f.Name)
		} else if f.PortEnd != 0 && f.ToPort != f.Port {
			bad("%s: a range keeps its port numbers on the device", f.Name)
		}
		if f.Source != "" {
			if _, err := ParseSource(f.Source); err != nil {
				bad("%s: %v", f.Name, err)
			}
		}
		if a, err := IPv4(f.ToIP); err != nil {
			bad("%s: %v", f.Name, err)
		} else if c.networkOf(a) == nil {
			bad("%s: %s is not in any network", f.Name, a)
		}
		for _, o := range c.Forwards[:i] {
			if !f.Off && !o.Off && f.Source == o.Source && sharedProto(f.Proto, o.Proto) && f.Port <= o.last() && o.Port <= f.last() {
				bad("%s and %s forward the same port", o.Name, f.Name)
			}
		}
	}
	for _, o := range c.Open() {
		if !ValidLabel(o.Name) || !validProto(o.Proto) || !validPort(o.Port) {
			bad("open port %q: needs a name, TCP or UDP, and a port from 1 to 65535", o.Name)
		}
		for _, f := range c.Forwards {
			if !f.Off && sharedProto(f.Proto, o.Proto) && f.Port <= o.Port && o.Port <= f.last() {
				bad("port %s/%d is both forwarded and open on the router", o.Proto, o.Port)
			}
		}
	}
	if c.FailbackMinutes < 0 || c.FailbackMinutes > 24*60 {
		bad("the wait before switching back must be between 0 and 1440 minutes")
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil || c.Timezone == "Local" {
		bad("unknown time zone %q", c.Timezone)
	}
	target := func(where, t string) {
		if kind, id := Target(t); kind == "device" && validDevice(id) || kind == "network" && ids[id] {
			return
		}
		bad("%s: %q is not a device or network", where, t)
	}
	rate := func(where string, v int) {
		if v != 0 && (v < minRate || v > maxRate) {
			bad("%s: a speed must be between 0.064 and 10000 Mbit/s", where)
		}
	}
	seen := map[string]bool{}
	for _, w := range c.WANs {
		label := w.Name
		if label == "" {
			label = w.MAC
		} else if !ValidLabel(w.Name) {
			bad("connection name %q is not usable", w.Name)
		}
		if !macRE.MatchString(w.MAC) || seen[w.MAC] {
			bad("connection %s: its card is invalid or listed twice", label)
		}
		seen[w.MAC] = true
		rate(label, w.Down)
		rate(label, w.Up)
		rate(label, w.MinDown)
		if w.Down != 0 && w.MinDown > w.Down {
			bad("%s: the minimum speed is above its own speed limit", label)
		}
		if w.DataGB < 0 || w.DataGB > 1_000_000 {
			bad("%s: the data plan must be between 0 and 1000000 GB", label)
		}
		if w.ResetDay < 1 || w.ResetDay > 28 {
			bad("%s: the reset day must be between 1 and 28", label)
		}
		if w.AtLimit != AtLimitSwitch && w.AtLimit != AtLimitStop {
			bad("%s: unknown action %q for a used-up data plan", label, w.AtLimit)
		}
		if w.SharesWith != "" {
			i := slices.IndexFunc(c.WANs, func(o WAN) bool { return o.MAC == w.SharesWith })
			if i < 0 || w.SharesWith == w.MAC || c.WANs[i].SharesWith != "" {
				bad("%s: it can only share the data plan of a connection that has its own", label)
			}
		}
	}
	seen = map[string]bool{}
	for _, p := range c.Paths {
		target("connection choice", p.Target)
		if c.Interfaces[p.WAN] != RoleWAN && !slices.ContainsFunc(c.Tunnels, func(t Tunnel) bool { return t.Path() == p.WAN }) {
			bad("the connection chosen for %s is not an internet connection", p.Target)
		}
		if seen[p.Target] {
			bad("%s has two connections chosen", p.Target)
		}
		seen[p.Target] = true
	}
	seen = map[string]bool{}
	for _, l := range c.Limits {
		target("speed limit", l.Target)
		rate("speed limit", l.Down)
		rate("speed limit", l.Up)
		if l.Down == 0 && l.Up == 0 {
			bad("the speed limit for %s has no speed", l.Target)
		}
		if seen[l.Target] {
			bad("%s has two speed limits", l.Target)
		}
		seen[l.Target] = true
	}
	if len(c.Limits) > maxLimits {
		bad("at most %d speed limits are possible", maxLimits)
	}
	seen = map[string]bool{}
	for _, t := range c.DNS.Filter.Free {
		target("exception from blocking", t)
		if seen[t] {
			bad("%s is listed twice as an exception from blocking", t)
		}
		seen[t] = true
	}
	seen = map[string]bool{}
	for _, v := range c.Schedules {
		if !ValidLabel(v.Name) || seen[v.Name] {
			bad("schedule name %q is not usable or used twice", v.Name)
		}
		seen[v.Name] = true
		if len(v.Targets) == 0 || len(v.Days) == 0 {
			bad("%s: choose at least one device or network, and one day", v.Name)
		}
		for _, t := range v.Targets {
			target(v.Name, t)
		}
		for _, d := range v.Days {
			if d < 0 || d > 6 {
				bad("%s: unknown day %d", v.Name, d)
			}
		}
		_, ok1 := minutes(v.From)
		_, ok2 := minutes(v.To)
		if !ok1 || !ok2 || v.From == v.To {
			bad("%s: choose two different times, such as 21:00 and 07:00", v.Name)
		}
	}
	for _, b := range c.Blocked {
		if ip, ok := strings.CutPrefix(b, "ip:"); ok {
			if _, err := IPv4(ip); err != nil {
				bad("blocked device: %v", err)
			}
		} else if !macRE.MatchString(b) {
			bad("blocked device %q is not a hardware address", b)
		}
	}
	return errors.Join(errs...)
}

func sharedProto(a, b string) bool { return a == b || a == "both" || b == "both" }

func (c Config) validateRule(r Rule, ids map[string]bool, bad func(string, ...any)) {
	if !ValidLabel(r.Name) {
		bad("rule name %q is not usable", r.Name)
	}
	if r.Action != RuleAllow && r.Action != RuleDeny {
		bad("%s: choose allow or deny", r.Name)
	}
	if !ids[r.From] {
		bad("%s: %q is not a network", r.Name, r.From)
	}
	if !ids[r.To] && r.To != ToInternet && r.To != ToRouter {
		bad("%s: %q is not a network", r.Name, r.To)
	}
	if r.From == r.To {
		bad("%s: devices in one network talk to each other directly, so the router cannot decide about it", r.Name)
	}
	inside := func(ip, network string) {
		p, err := ParseSource(ip)
		if err != nil {
			bad("%s: %v", r.Name, err)
			return
		}
		for _, n := range c.Networks {
			if n.ID == network && !(n.Prefix().Overlaps(p) && p.Bits() >= n.Prefix().Bits()) {
				bad("%s: %s is not in %s", r.Name, ip, n.Name)
			}
		}
	}
	if r.FromIP != "" {
		inside(r.FromIP, r.From)
	}
	if r.ToIP != "" {
		if r.To == ToRouter {
			bad("%s: the router needs no address", r.Name)
		}
		inside(r.ToIP, r.To)
	}
	switch r.Proto {
	case "any", "icmp":
		if strings.TrimSpace(r.Ports) != "" {
			bad("%s: ports need TCP or UDP", r.Name)
		}
	case "tcp", "udp", "both":
		if _, err := ParsePorts(r.Ports); err != nil {
			bad("%s: %v", r.Name, err)
		}
	default:
		bad("%s: unknown protocol %q", r.Name, r.Proto)
	}
}

func (c Config) networkOf(a netip.Addr) *Network {
	for i := range c.Networks {
		if p := c.Networks[i].Prefix(); p.IsValid() && Host(p, a) {
			return &c.Networks[i]
		}
	}
	return nil
}

func ValidHost(s string) bool { return hostRE.MatchString(s) }
