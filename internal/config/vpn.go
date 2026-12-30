package config

import (
	"encoding/base64"
	"net/netip"
	"slices"
)

// ParentVPN takes the place of a network card for the network of remote devices.
const ParentVPN = "vpn"

func (n Network) VPN() bool { return n.Parent == ParentVPN }

// VPN is the WireGuard server. The router's private key is not part of the configuration.
type VPN struct {
	Port  int    `json:"port"`
	Host  string `json:"host"` // public name or address that devices connect to
	Peers []Peer `json:"peers"`
}

// Peer is one remote device. Its private key exists only on the device itself.
type Peer struct {
	Name string `json:"name"`
	Key  string `json:"key"` // public key
	IP   string `json:"ip"`
	Off  bool   `json:"off"`
	// Networks are behind this device, for example another house with its own router.
	Networks []string `json:"networks"`
}

// VPNNetwork returns the network of remote devices, if there is one.
func (c Config) VPNNetwork() *Network {
	if i := slices.IndexFunc(c.Networks, Network.VPN); i >= 0 {
		return &c.Networks[i]
	}
	return nil
}

// Sites lists the networks behind remote devices.
func (c Config) Sites() (out []netip.Prefix) {
	if c.VPNNetwork() == nil {
		return nil
	}
	for _, p := range c.VPN.Peers {
		for _, s := range p.Networks {
			if n, err := netip.ParsePrefix(s); err == nil && !p.Off {
				out = append(out, n)
			}
		}
	}
	return out
}

// Open lists every port of the router itself that the internet may reach.
func (c Config) Open() []OpenPort {
	if c.VPNNetwork() == nil {
		return c.OpenPorts
	}
	return append(slices.Clone(c.OpenPorts), OpenPort{Name: "VPN", Proto: "udp", Port: c.VPN.Port})
}

func ValidKey(s string) bool {
	b, err := base64.StdEncoding.DecodeString(s)
	return err == nil && len(b) == 32 && base64.StdEncoding.EncodeToString(b) == s
}

func (c Config) validateVPN(bad func(string, ...any)) {
	n := c.VPNNetwork()
	if n == nil {
		return // settings of a removed VPN are kept, and have no effect
	}
	if !validPort(c.VPN.Port) {
		bad("VPN: choose a port from 1 to 65535")
	}
	if _, err := netip.ParseAddr(c.VPN.Host); err != nil && c.VPN.Host != "" && !domainRE.MatchString(c.VPN.Host) {
		bad("VPN: %q is not a public name or address", c.VPN.Host)
	}
	seen, sites := map[string]bool{}, []netip.Prefix{}
	for _, p := range c.VPN.Peers {
		if !ValidLabel(p.Name) || seen[p.Name] {
			bad("VPN device name %q is not usable or used twice", p.Name)
		}
		if !ValidKey(p.Key) || seen[p.Key] {
			bad("%s: its key is not valid or used twice", p.Name)
		}
		a, err := IPv4(p.IP)
		if err != nil || !Host(n.Prefix(), a) || a == n.Prefix().Addr() || seen[p.IP] {
			bad("%s: %q is not a free address in %s", p.Name, p.IP, n.Name)
		}
		seen[p.Name], seen[p.Key], seen[p.IP] = true, true, true
		for _, s := range p.Networks {
			q, err := netip.ParsePrefix(s)
			if err != nil || !q.Addr().Is4() || q != q.Masked() || !q.Addr().IsPrivate() || q.Bits() < 8 {
				bad("%s: %q is not a private network such as 192.168.2.0/24", p.Name, s)
				continue
			}
			for _, o := range c.Networks {
				if a, err := netip.ParsePrefix(o.Address); err == nil && a.Overlaps(q) {
					bad("%s: its network %s overlaps %s. One of the two sides needs other addresses.", p.Name, s, o.Name)
				}
			}
			for _, o := range sites {
				if o.Overlaps(q) {
					bad("%s: its network %s is also behind another device", p.Name, s)
				}
			}
			sites = append(sites, q)
		}
	}
}
