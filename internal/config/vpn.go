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
}

// VPNNetwork returns the network of remote devices, if there is one.
func (c Config) VPNNetwork() *Network {
	if i := slices.IndexFunc(c.Networks, Network.VPN); i >= 0 {
		return &c.Networks[i]
	}
	return nil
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
	seen := map[string]bool{}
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
	}
}
