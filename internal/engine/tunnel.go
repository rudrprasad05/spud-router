package engine

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/vishvananda/netlink"
)

// fresh is how old the last key exchange of a working tunnel can be: WireGuard makes a new one
// every two minutes while packets flow, and we send one every 25 seconds.
const fresh = 190 * time.Second

type secret struct {
	Private string `json:"private"`
	Shared  string `json:"shared,omitempty"`
}

// secrets are the private keys of VPN providers, by our public key. They are not in backups.
func (e *Engine) secrets() map[string]secret {
	m := map[string]secret{}
	_, _ = events.ReadJSON(e.path("tunnels.json"), &m)
	return m
}

// ImportTunnel reads a provider's file, keeps its keys here, and returns the rest for the draft.
func (e *Engine) ImportTunnel(file string) (config.Tunnel, error) {
	t, private, shared, err := config.ParseTunnel(file)
	if err != nil {
		return t, err
	}
	raw, _ := base64.StdEncoding.DecodeString(private)
	k, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return t, errors.New("the private key in this file is damaged")
	}
	t.Own = base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.secrets()
	m[t.Own] = secret{private, shared}
	return t, events.WriteJSON(e.path("tunnels.json"), m)
}

// resolveEndpoint finds the server's address. Names can change theirs, so this runs again when a
// tunnel is silent.
func resolveEndpoint(ctx context.Context, s string) (string, error) {
	h, port, err := net.SplitHostPort(s)
	if err != nil {
		return "", err
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return s, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", h)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(ips[0].Unmap().String(), port), nil
}

func (e *Engine) tunnelConf(ctx context.Context, t config.Tunnel) (string, error) {
	k, ok := e.secrets()[t.Own]
	if !ok {
		return "", errors.New("its private key is missing; import the provider's file again")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nPersistentKeepalive = 25\n", k.Private, t.Key)
	if k.Shared != "" {
		fmt.Fprintf(&b, "PresharedKey = %s\n", k.Shared)
	}
	// Without an answer from DNS the tunnel waits silently, and RefreshTunnels tries again.
	if a, err := resolveEndpoint(ctx, t.Endpoint); err == nil {
		fmt.Fprintf(&b, "Endpoint = %s\n", a)
	}
	return b.String(), nil
}

func (e *Engine) ensureTunnel(ctx context.Context, t config.Tunnel, want *owned) error {
	name := render.TunnelName(t)
	conf, err := e.tunnelConf(ctx, t)
	if err != nil {
		return err
	}
	if err := e.wireguard(name, t.MTU, want); err != nil {
		return err
	}
	if out, err := run(ctx, conf, "wg", "syncconf", name, "/dev/stdin"); err != nil {
		return fmt.Errorf("WireGuard refused its settings: %s", out)
	}
	l, err := netlink.LinkByName(name)
	if err != nil {
		return err
	}
	have, err := netlink.AddrList(l, netlink.FAMILY_V4)
	if err != nil {
		return err
	}
	ok := false
	for _, a := range have {
		if a.IPNet.String() == t.Address {
			ok = true
		} else if err := netlink.AddrDel(l, &a); err != nil {
			return err
		}
	}
	if !ok {
		a, err := netlink.ParseAddr(t.Address)
		if err != nil {
			return err
		}
		if err := netlink.AddrAdd(l, a); err != nil {
			return err
		}
	}
	return netlink.LinkSetUp(l)
}

func (e *Engine) tunnelDrift(ctx context.Context, c config.Config) string {
	for _, t := range c.Tunnels {
		name := render.TunnelName(t)
		_, l, err := dump(ctx, name)
		if err != nil || len(l) != 1 || l[0].Key != t.Key {
			return "the connection to " + t.Name + " was removed by another program"
		}
		if x, err := netlink.LinkByName(name); err != nil || x.Attrs().Flags&net.FlagUp == 0 {
			return "the connection to " + t.Name + " was switched off by another program"
		}
	}
	return ""
}

// Tunnels returns the state of each VPN provider by its path name.
func (e *Engine) Tunnels(ctx context.Context) map[string]Remote {
	out := map[string]Remote{}
	c := e.Active()
	if c.Mode != config.ModeManaged {
		return out
	}
	for _, t := range c.Tunnels {
		if _, l, err := dump(ctx, render.TunnelName(t)); err == nil && len(l) == 1 {
			out[t.Path()] = l[0]
		}
	}
	return out
}

// Alive reports whether the other end answered lately.
func (r Remote) Alive() bool { return time.Since(time.Unix(r.Handshake, 0)) < fresh }

// RefreshTunnels looks up the server names of silent tunnels again.
func (e *Engine) RefreshTunnels(ctx context.Context) {
	states := e.Tunnels(ctx)
	for _, t := range e.Active().Tunnels {
		if s, ok := states[t.Path()]; !ok || s.Alive() {
			continue
		}
		a, err := resolveEndpoint(ctx, t.Endpoint)
		if err == nil && a != states[t.Path()].Endpoint {
			_, _ = run(ctx, "", "wg", "set", render.TunnelName(t), "peer", t.Key, "endpoint", a)
		}
	}
}
