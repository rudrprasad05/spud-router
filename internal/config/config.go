// Package config holds the router's declarative configuration. Every value that
// reaches nftables or dnsmasq is validated here, so rendering never has to escape.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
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
	Blocked      []string          `json:"blocked"` // device ids: a MAC, or "ip:<address>"
}

type DNS struct {
	Mode      string   `json:"mode"`
	Upstreams []string `json:"upstreams"`
}

type Network struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent"` // hardware address of the card, so roles survive renames
	VLAN   int    `json:"vlan"`   // 0 is untagged
	// Address is the router's own address with prefix, for example 192.168.2.1/24.
	Address string `json:"address"`
	Access  string `json:"access"`
	DHCP    DHCP   `json:"dhcp"`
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
	Name   string `json:"name"`
	Proto  string `json:"proto"`
	Port   int    `json:"port"`
	ToIP   string `json:"toIp"`
	ToPort int    `json:"toPort"`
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
	c.Blocked = append([]string{}, c.Blocked...)
	for i := range c.Blocked {
		c.Blocked[i] = strings.ToLower(c.Blocked[i])
	}
	return c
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
		if !macRE.MatchString(n.Parent) {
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

	fw := map[string]bool{}
	for _, f := range c.Forwards {
		if !ValidLabel(f.Name) {
			bad("port forward name %q is not usable", f.Name)
		}
		if !validProto(f.Proto) || !validPort(f.Port) || !validPort(f.ToPort) {
			bad("%s: choose TCP or UDP and ports from 1 to 65535", f.Name)
		}
		if a, err := IPv4(f.ToIP); err != nil {
			bad("%s: %v", f.Name, err)
		} else if c.networkOf(a) == nil {
			bad("%s: %s is not in any network", f.Name, a)
		}
		k := fmt.Sprintf("%s/%d", f.Proto, f.Port)
		if fw[k] {
			bad("port %s is forwarded twice", k)
		}
		fw[k] = true
	}
	for _, o := range c.OpenPorts {
		if !ValidLabel(o.Name) || !validProto(o.Proto) || !validPort(o.Port) {
			bad("open port %q: needs a name, TCP or UDP, and a port from 1 to 65535", o.Name)
		}
		if fw[fmt.Sprintf("%s/%d", o.Proto, o.Port)] {
			bad("port %s/%d is both forwarded and open on the router", o.Proto, o.Port)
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

func (c Config) networkOf(a netip.Addr) *Network {
	for i := range c.Networks {
		if p := c.Networks[i].Prefix(); p.IsValid() && Host(p, a) {
			return &c.Networks[i]
		}
	}
	return nil
}
