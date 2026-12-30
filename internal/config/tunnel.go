package config

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// Tunnel is a WireGuard connection to a VPN provider. It is used only by devices and networks
// that a Path sends there. Its private key is not part of the configuration.
type Tunnel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Address  string `json:"address"`
	Endpoint string `json:"endpoint"`
	Key      string `json:"key"` // public key of the provider's server
	Own      string `json:"own"` // our public key, which names the stored private one
	DNS      string `json:"dns"` // the provider's DNS server; empty uses this router's
	MTU      int    `json:"mtu"`
}

// Path is how a Path names this tunnel in place of a card.
func (t Tunnel) Path() string { return "vpn:" + t.ID }

const maxTunnels = 4

func (c Config) validateTunnels(bad func(string, ...any)) {
	seen := map[string]bool{}
	if len(c.Tunnels) > maxTunnels {
		bad("at most %d VPN providers are possible", maxTunnels)
	}
	for _, t := range c.Tunnels {
		if !idRE.MatchString(t.ID) || len(t.ID) > 8 || seen[t.ID] {
			bad("VPN provider id %q is not usable or used twice", t.ID)
		}
		if !ValidLabel(t.Name) || seen["name "+t.Name] {
			bad("VPN provider name %q is not usable or used twice", t.Name)
		}
		seen[t.ID], seen["name "+t.Name] = true, true
		p, err := netip.ParsePrefix(t.Address)
		if err != nil || !p.Addr().Is4() {
			bad("%s: %q is not an IPv4 address", t.Name, t.Address)
		}
		for _, n := range c.Networks {
			if err == nil && n.Prefix().IsValid() && n.Prefix().Contains(p.Addr()) {
				bad("%s uses an address inside %s. Give that network another range.", t.Name, n.Name)
			}
		}
		if !ValidKey(t.Key) || !ValidKey(t.Own) || seen["key "+t.Own] {
			bad("%s: its keys are not valid or used twice", t.Name)
		}
		seen["key "+t.Own] = true
		if !validEndpoint(t.Endpoint) {
			bad("%s: %q is not a server with a port", t.Name, t.Endpoint)
		}
		if _, err := IPv4(t.DNS); t.DNS != "" && err != nil {
			bad("%s: DNS server: %v", t.Name, err)
		}
		if t.MTU < 1200 || t.MTU > 1500 {
			bad("%s: the packet size must be between 1200 and 1500", t.Name)
		}
	}
}

func validEndpoint(s string) bool {
	h, p, err := net.SplitHostPort(s)
	n, e := strconv.Atoi(p)
	if err != nil || e != nil || !validPort(n) {
		return false
	}
	_, err = netip.ParseAddr(h)
	return err == nil || domainRE.MatchString(strings.ToLower(h))
}

// ParseTunnel reads a file made for the WireGuard app. It returns the private keys apart.
func ParseTunnel(file string) (t Tunnel, private, shared string, err error) {
	t.MTU = 1420
	section, peers, all := "", 0, false
	for s := bufio.NewScanner(strings.NewReader(file)); s.Scan(); {
		l, _, _ := strings.Cut(s.Text(), "#")
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		if strings.HasPrefix(l, "[") {
			if section = strings.ToLower(strings.Trim(l, "[]")); section == "peer" {
				peers++
			}
			continue
		}
		k, v, _ := strings.Cut(l, "=")
		v = strings.TrimSpace(v)
		four := func(prefix bool) string {
			for x := range strings.SplitSeq(v, ",") {
				x = strings.TrimSpace(x)
				a, _, _ := strings.Cut(x, "/")
				if _, err := IPv4(a); err == nil {
					if prefix {
						return a + "/32"
					}
					return a
				}
			}
			return ""
		}
		switch section + " " + strings.ToLower(strings.TrimSpace(k)) {
		case "interface privatekey":
			private = v
		case "interface address":
			if a := four(true); a != "" {
				t.Address = a
			}
		case "interface dns":
			t.DNS = four(false)
		case "interface mtu":
			if t.MTU, err = strconv.Atoi(v); err != nil {
				return t, "", "", fmt.Errorf("the MTU %q is not a number", v)
			}
		case "peer publickey":
			t.Key = v
		case "peer presharedkey":
			shared = v
		case "peer endpoint":
			t.Endpoint = strings.ToLower(v)
		case "peer allowedips":
			all = strings.Contains(strings.ReplaceAll(v, " ", ""), "0.0.0.0/0") || strings.Contains(v, "0.0.0.0/1")
		}
	}
	switch {
	case private == "" || t.Key == "":
		err = errors.New("this is not a WireGuard file: it needs [Interface] with PrivateKey and [Peer] with PublicKey")
	case !ValidKey(private) || shared != "" && !ValidKey(shared):
		err = errors.New("a key in this file is damaged")
	case peers != 1:
		err = errors.New("only files with one [Peer] can be used")
	case t.Address == "":
		err = errors.New("this file has no IPv4 address")
	case !all:
		err = errors.New("this file does not lead to the whole internet (AllowedIPs has no 0.0.0.0/0)")
	}
	return t, private, shared, err
}
