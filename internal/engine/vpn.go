package engine

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/vishvananda/netlink"
)

// NewKeys makes a WireGuard key pair.
func NewKeys() (private, public string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	b := base64.StdEncoding
	return b.EncodeToString(k.Bytes()), b.EncodeToString(k.PublicKey().Bytes()), nil
}

type vpnKey struct {
	Private string `json:"private"`
}

// vpnKeys returns the router's own pair and creates it at first use. It is not in backups.
func (e *Engine) vpnKeys() (private, public string, err error) {
	var k vpnKey
	if ok, err := events.ReadJSON(e.path("vpn.json"), &k); err != nil {
		return "", "", err
	} else if ok {
		raw, err := base64.StdEncoding.DecodeString(k.Private)
		if err != nil {
			return "", "", errors.New("the VPN key file is damaged")
		}
		p, err := ecdh.X25519().NewPrivateKey(raw)
		if err != nil {
			return "", "", errors.New("the VPN key file is damaged")
		}
		return k.Private, base64.StdEncoding.EncodeToString(p.PublicKey().Bytes()), nil
	}
	private, public, err = NewKeys()
	if err != nil {
		return "", "", err
	}
	return private, public, events.WriteJSON(e.path("vpn.json"), vpnKey{private})
}

func (e *Engine) VPNPublicKey() (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, p, err := e.vpnKeys()
	return p, err
}

// wireguard creates an interface of ours, or finds it.
func (e *Engine) wireguard(name string, mtu int, want *owned) error {
	l, err := netlink.LinkByName(name)
	if err != nil {
		if !e.owned.hasLink(name) {
			e.owned.Links = append(e.owned.Links, name)
			if err := e.saveOwned(); err != nil {
				return err
			}
		}
		a := netlink.NewLinkAttrs()
		a.Name, a.MTU = name, mtu
		if err := netlink.LinkAdd(&netlink.Wireguard{LinkAttrs: a}); err != nil {
			return fmt.Errorf("the kernel cannot create a WireGuard interface: %w", err)
		}
	} else if l.Type() != "wireguard" || !e.owned.hasLink(name) {
		return fmt.Errorf("%s exists already and is not ours", name)
	} else if l.Attrs().MTU != mtu {
		if err := netlink.LinkSetMTU(l, mtu); err != nil {
			return err
		}
	}
	want.Links = append(want.Links, name)
	return nil
}

// ensureVPN creates the WireGuard interface and gives it its key and devices. ensureNet then
// adds the address and switches it on, as for any network.
func (e *Engine) ensureVPN(ctx context.Context, c config.Config, want *owned) error {
	private, _, err := e.vpnKeys()
	if err != nil {
		return err
	}
	if err := e.wireguard(render.VPNLink, 1420, want); err != nil {
		return err
	}
	// syncconf keeps the sessions of devices that did not change.
	if out, err := run(ctx, render.WireGuard(c, private), "wg", "syncconf", render.VPNLink, "/dev/stdin"); err != nil {
		return fmt.Errorf("WireGuard refused its settings: %s", out)
	}
	return nil
}

// siteProto marks our routes to networks behind remote devices.
const siteProto = 84

func siteRoutes() ([]netlink.Route, netlink.Link, error) {
	l, err := netlink.LinkByName(render.VPNLink)
	if err != nil {
		return nil, nil, err
	}
	rs, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{LinkIndex: l.Attrs().Index, Protocol: siteProto}, netlink.RT_FILTER_OIF|netlink.RT_FILTER_PROTOCOL)
	return rs, l, err
}

// ensureSites routes the networks behind remote devices into the tunnel. The routes disappear
// with the interface.
func ensureSites(c config.Config) error {
	have, l, err := siteRoutes()
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, s := range c.Sites() {
		want[s.String()] = true
		dst := net.IPNet{IP: s.Addr().AsSlice(), Mask: net.CIDRMask(s.Bits(), 32)}
		if err := netlink.RouteReplace(&netlink.Route{LinkIndex: l.Attrs().Index, Dst: &dst, Protocol: siteProto, Scope: netlink.SCOPE_LINK}); err != nil {
			return fmt.Errorf("route to %s: %w", s, err)
		}
	}
	for _, r := range have {
		if r.Dst != nil && !want[r.Dst.String()] {
			if err := netlink.RouteDel(&r); err != nil {
				return err
			}
		}
	}
	return nil
}

// Remote is what the kernel knows about a VPN device.
type Remote struct {
	Key       string `json:"key"`
	Endpoint  string `json:"endpoint"`
	Handshake int64  `json:"handshake"` // unix time, 0 is never
	Down      uint64 `json:"down"`      // received by the device
	Up        uint64 `json:"up"`
	allowed   string
}

func dump(ctx context.Context, name string) (port string, out []Remote, err error) {
	s, err := run(ctx, "", "wg", "show", name, "dump")
	if err != nil {
		return "", nil, err
	}
	port, out = parseDump(s)
	return port, out, nil
}

func parseDump(s string) (port string, out []Remote) {
	for i, l := range strings.Split(s, "\n") {
		f := strings.Split(l, "\t")
		if i == 0 && len(f) >= 3 {
			port = f[2]
		}
		if i == 0 || len(f) < 8 {
			continue
		}
		r := Remote{Key: f[0], Endpoint: strings.Replace(f[2], "(none)", "", 1), allowed: f[3]}
		r.Handshake, _ = strconv.ParseInt(f[4], 10, 64)
		r.Up, _ = strconv.ParseUint(f[5], 10, 64)
		r.Down, _ = strconv.ParseUint(f[6], 10, 64)
		out = append(out, r)
	}
	return port, out
}

// Remotes lists the VPN devices that may connect now.
func (e *Engine) Remotes(ctx context.Context) []Remote {
	if c := e.Active(); c.Mode != config.ModeManaged || c.VPNNetwork() == nil {
		return []Remote{}
	}
	_, l, _ := dump(ctx, render.VPNLink)
	return append([]Remote{}, l...)
}

func (e *Engine) vpnDrift(ctx context.Context, c config.Config) string {
	if c.VPNNetwork() == nil {
		return ""
	}
	port, l, err := dump(ctx, render.VPNLink)
	if err != nil {
		return "the VPN interface was removed by another program"
	}
	have := map[string]string{}
	for _, r := range l {
		have[r.Key] = r.allowed
	}
	n := 0
	for _, p := range c.VPN.Peers {
		if p.Off {
			continue
		}
		n++
		got := strings.Split(have[p.Key], ",")
		slices.Sort(got)
		if all := append([]string{p.IP + "/32"}, p.Networks...); !slices.Equal(got, slices.Sorted(slices.Values(all))) {
			return "the VPN devices were changed by another program"
		}
	}
	if n != len(have) || port != strconv.Itoa(c.VPN.Port) {
		return "the VPN settings were changed by another program"
	}
	if rs, _, err := siteRoutes(); err != nil || len(rs) != len(c.Sites()) {
		return "a route to a network behind the VPN was removed by another program"
	}
	return ""
}
