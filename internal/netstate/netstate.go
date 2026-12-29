// Package netstate reads the host's network cards, addresses and routes. It never changes them.
package netstate

import (
	"bufio"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

type Interface struct {
	Index     int      `json:"index"`
	Name      string   `json:"name"`
	MAC       string   `json:"mac"`
	Kind      string   `json:"kind"` // ethernet | wifi | vlan | bridge | container | tunnel | other
	Bus       string   `json:"bus"`  // pci | usb | platform …
	Driver    string   `json:"driver"`
	Up        bool     `json:"up"` // has a carrier
	SpeedMbps int      `json:"speedMbps"`
	MTU       int      `json:"mtu"`
	Addresses []string `json:"addresses"`
	Gateway   string   `json:"gateway"`
	Metric    int      `json:"metric"`
	// HasDefault is set when the host routes the internet through this card.
	HasDefault bool   `json:"hasDefault"`
	RxBytes    uint64 `json:"rxBytes"`
	TxBytes    uint64 `json:"txBytes"`
	Errors     uint64 `json:"errors"`
	// Suggested is what the card looks like from its routes; Role is what is configured, else Suggested.
	Suggested string `json:"suggested"`
	Role      string `json:"role"`
	Master    string `json:"master"` // the bond or bridge this card belongs to
	Parent    string `json:"parent"` // the interface below a VLAN or macvlan
}

// Physical reports whether the interface is a card a person could assign a role to.
func (i Interface) Physical() bool {
	switch i.Kind {
	case "ethernet", "wifi", "bond", "bridge":
		return i.Master == ""
	}
	return false
}

func (i Interface) Prefixes() []netip.Prefix {
	var out []netip.Prefix
	for _, a := range i.Addresses {
		if p, err := netip.ParsePrefix(a); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func readSys(name, file string) string {
	b, _ := os.ReadFile(filepath.Join("/sys/class/net", name, file))
	return strings.TrimSpace(string(b))
}

func kind(l netlink.Link) string {
	n := l.Attrs().Name
	switch l.Type() {
	case "vlan":
		return "vlan"
	case "bridge":
		if n == "docker0" || strings.HasPrefix(n, "br-") {
			return "container"
		}
		for _, p := range []string{"virbr", "lxcbr", "lxdbr", "incusbr", "podman", "cni"} {
			if strings.HasPrefix(n, p) {
				return "container"
			}
		}
		return "bridge"
	case "bond":
		return "bond"
	case "macvlan", "ipvlan":
		return "macvlan"
	case "veth":
		// Real cards never use veth. Test namespaces do, and name them like cards.
		if os.Getenv("SPUDROUTER_VETH_AS_CARD") == "1" {
			return "ethernet"
		}
		return "container"
	case "tun", "wireguard", "ipip", "sit", "gre":
		return "tunnel"
	}
	if _, err := os.Stat(filepath.Join("/sys/class/net", n, "device")); err != nil {
		return "other"
	}
	if _, err := os.Stat(filepath.Join("/sys/class/net", n, "phy80211")); err == nil {
		return "wifi"
	}
	return "ethernet"
}

// List returns every interface except loopback, with roles from cfg applied.
func List(cfg config.Config) ([]Interface, error) {
	links, err := netlink.LinkList()
	if err != nil {
		return nil, fmt.Errorf("list network cards: %w", err)
	}
	routes, err := netlink.RouteList(nil, netlink.FAMILY_V4)
	if err != nil {
		return nil, fmt.Errorf("list routes: %w", err)
	}
	type gw struct {
		ip     string
		metric int
	}
	gws := map[int]gw{}
	for _, r := range routes {
		if r.Dst != nil && r.Dst.String() != "0.0.0.0/0" {
			continue
		}
		if old, ok := gws[r.LinkIndex]; ok && old.metric <= r.Priority {
			continue
		}
		g := gw{metric: r.Priority}
		if r.Gw != nil {
			g.ip = r.Gw.String()
		}
		gws[r.LinkIndex] = g
	}
	names := map[int]string{}
	for _, l := range links {
		names[l.Attrs().Index] = l.Attrs().Name
	}
	out := []Interface{}
	for _, l := range links {
		a := l.Attrs()
		if a.Flags&unix.IFF_LOOPBACK != 0 {
			continue
		}
		i := Interface{
			Index: a.Index, Name: a.Name, MAC: a.HardwareAddr.String(), Kind: kind(l), MTU: a.MTU,
			Up:        a.RawFlags&unix.IFF_LOWER_UP != 0 && a.RawFlags&unix.IFF_UP != 0,
			Addresses: []string{}, Master: names[a.MasterIndex],
		}
		if a.ParentIndex != a.Index && i.Kind != "container" && i.Kind != "ethernet" {
			i.Parent = names[a.ParentIndex]
		}
		// Some systems make up a new address for Wi-Fi on every start. The built-in one stays, so
		// it names the card, unless the owner's settings already use the other one.
		if p := a.PermHWAddr.String(); (i.Kind == "ethernet" || i.Kind == "wifi") && len(a.PermHWAddr) == 6 && cfg.Interfaces[i.MAC] == "" {
			i.MAC = p
		}
		if a.Statistics != nil {
			i.RxBytes, i.TxBytes = a.Statistics.RxBytes, a.Statistics.TxBytes
			i.Errors = a.Statistics.RxErrors + a.Statistics.TxErrors
		}
		if d, err := os.Readlink(filepath.Join("/sys/class/net", a.Name, "device/subsystem")); err == nil {
			i.Bus = filepath.Base(d)
		}
		if d, err := os.Readlink(filepath.Join("/sys/class/net", a.Name, "device/driver")); err == nil {
			i.Driver = filepath.Base(d)
		}
		if s, err := strconv.Atoi(readSys(a.Name, "speed")); err == nil && s > 0 {
			i.SpeedMbps = s
		}
		addrs, _ := netlink.AddrList(l, netlink.FAMILY_V4)
		for _, ad := range addrs {
			i.Addresses = append(i.Addresses, ad.IPNet.String())
		}
		g, hasGW := gws[a.Index]
		if hasGW {
			i.Gateway, i.Metric, i.HasDefault = g.ip, g.metric, true
		}
		if i.Physical() {
			switch {
			case hasGW:
				i.Suggested = config.RoleWAN
			case len(i.Addresses) > 0:
				i.Suggested = config.RoleLAN
			}
			i.Role = i.Suggested
			if r := cfg.Interfaces[i.MAC]; r != "" {
				i.Role = r
			}
		}
		out = append(out, i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Index < out[b].Index })
	return out, nil
}

// PortInUse reports whether any UDP socket on this host is bound to port.
func PortInUse(port int) bool {
	want := fmt.Sprintf(":%04X", port)
	for _, f := range []string{"/proc/net/udp", "/proc/net/udp6"} {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		s := bufio.NewScanner(fh)
		for s.Scan() {
			// Resolver stubs on 127.0.0.0/8 (…7F, little endian) do not conflict.
			if c := strings.Fields(s.Text()); len(c) > 1 && strings.HasSuffix(c[1], want) &&
				!strings.HasSuffix(c[1], "7F"+want) {
				fh.Close()
				return true
			}
		}
		fh.Close()
	}
	return false
}

// CanManage reports whether the process holds CAP_NET_ADMIN. Without it the kernel refuses
// every change, so observe mode is enforced from outside this program.
func CanManage() bool { return Holds(unix.CAP_NET_ADMIN) }

// Holds reports whether the process has a kernel capability.
func Holds(capability int) bool {
	b, _ := os.ReadFile("/proc/self/status")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "CapEff:"); ok {
			n, _ := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			return n&(1<<capability) != 0
		}
	}
	return false
}

func Forwarding() bool {
	b, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	return strings.TrimSpace(string(b)) == "1"
}

// Connections returns tracked and maximum connection counts; ok is false if unavailable.
func Connections() (used, limit int, ok bool) {
	u, e1 := os.ReadFile("/proc/sys/net/netfilter/nf_conntrack_count")
	m, e2 := os.ReadFile("/proc/sys/net/netfilter/nf_conntrack_max")
	if e1 != nil || e2 != nil {
		return 0, 0, false
	}
	used, _ = strconv.Atoi(strings.TrimSpace(string(u)))
	limit, _ = strconv.Atoi(strings.TrimSpace(string(m)))
	return used, limit, true
}

// StrictPaths lists the cards on which the kernel drops packets that arrive from an address it
// would not answer through the same card.
func StrictPaths(names []string) []string {
	read := func(n string) string {
		b, _ := os.ReadFile("/proc/sys/net/ipv4/conf/" + n + "/rp_filter")
		return strings.TrimSpace(string(b))
	}
	var out []string
	for _, n := range names { // the kernel uses the higher of both values
		if max(read("all"), read(n)) == "1" {
			out = append(out, n)
		}
	}
	return out
}

// Counter reads a card's received or sent bytes.
func Counter(name string, rx bool) uint64 {
	f := "statistics/tx_bytes"
	if rx {
		f = "statistics/rx_bytes"
	}
	n, _ := strconv.ParseUint(readSys(name, f), 10, 64)
	return n
}
