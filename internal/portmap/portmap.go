// Package portmap lets devices open ports to the internet for themselves, as consoles, games and
// file sharing do. It speaks UPnP and NAT-PMP, only in networks where the owner allowed it, and a
// device can only open ports to itself.
package portmap

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/render"
)

const (
	maxDevice = 40
	maxTotal  = 400
	maxLease  = 7 * 24 * time.Hour // also for programs that ask for "forever"
)

var (
	errTaken   = errors.New("this port is in use")
	errRefused = errors.New("not allowed")
)

// Grant is a port a device opened.
type Grant struct {
	render.PortMap
	Name  string `json:"name"`
	Until int64  `json:"until"`
}

// Network is where devices may ask.
type Network struct {
	Link   string
	Prefix netip.Prefix // the router's address with prefix
}

type Manager struct {
	mu     sync.Mutex
	path   string
	grants []Grant
	log    *events.Log
	served map[Network]func()
	start  time.Time
	uuid   string

	// Taken reports ports that the owner or another program uses. Apply puts the grants into the
	// firewall. External is this router's address on the internet side.
	Taken    func(proto string, port int) bool
	Apply    func() error
	External func() netip.Addr
}

func Open(data string, log *events.Log) *Manager {
	m := &Manager{path: filepath.Join(data, "ports.json"), log: log, served: map[Network]func(){}, start: time.Now(), uuid: id(data)}
	_, _ = events.ReadJSON(m.path, &m.grants)
	return m
}

// Ports returns what the firewall lets in now.
func (m *Manager) Ports() []render.PortMap {
	out := []render.PortMap{}
	for _, g := range m.List() {
		out = append(out, g.PortMap)
	}
	return out
}

func (m *Manager) List() []Grant {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Grant{}
	for _, g := range m.grants {
		if m.allowed(g.IP) && time.Now().Unix() < g.Until {
			out = append(out, g)
		}
	}
	return out
}

// allowed reports whether the address is still in a network whose devices may open ports.
func (m *Manager) allowed(ip string) bool {
	a, err := netip.ParseAddr(ip)
	for n := range m.served {
		if err == nil && n.Prefix.Contains(a) && a != n.Prefix.Addr() {
			return true
		}
	}
	return false
}

// add opens a port to the device that asked.
func (m *Manager) add(from netip.Addr, proto string, port, to int, name string, lease time.Duration) error {
	if port < 1024 || port > 65535 || to < 1 || to > 65535 || proto != "tcp" && proto != "udp" {
		return errRefused // low ports belong to well-known services
	}
	if m.Taken(proto, port) {
		return errTaken
	}
	if lease <= 0 || lease > maxLease {
		lease = maxLease
	}
	m.mu.Lock()
	ip := from.Unmap().String()
	if !m.allowed(ip) {
		m.mu.Unlock()
		return errRefused
	}
	old := slices.Clone(m.grants)
	i := slices.IndexFunc(m.grants, func(g Grant) bool { return g.Proto == proto && g.Port == port })
	mine := 0
	for _, g := range m.grants {
		if g.IP == ip {
			mine++
		}
	}
	name = clean(name)
	g := Grant{render.PortMap{Proto: proto, Port: port, IP: ip, ToPort: to}, name, time.Now().Add(lease).Unix()}
	fresh := false
	switch {
	case i >= 0 && m.grants[i].IP != ip && time.Now().Unix() < m.grants[i].Until:
		m.mu.Unlock()
		return errTaken
	case i >= 0:
		fresh = m.grants[i].PortMap != g.PortMap
		m.grants[i] = g
	case mine >= maxDevice || len(m.grants) >= maxTotal:
		m.mu.Unlock()
		return errRefused
	default:
		m.grants, fresh = append(m.grants, g), true
	}
	m.mu.Unlock()
	if !fresh {
		return m.save()
	}
	if err := m.Apply(); err != nil {
		m.mu.Lock()
		m.grants = old
		m.mu.Unlock()
		return err
	}
	m.log.Add("info", "security", ip+" opened port "+proto+"/"+itoa(port)+" to the internet"+suffix(name)+".")
	return m.save()
}

func suffix(name string) string {
	if name == "" {
		return ""
	}
	return " for " + name
}

// remove closes a port. from is the asking device, or invalid when the owner closes it.
func (m *Manager) remove(from netip.Addr, proto string, port int) bool {
	m.mu.Lock()
	n := len(m.grants)
	m.grants = slices.DeleteFunc(m.grants, func(g Grant) bool {
		return g.Proto == proto && (g.Port == port || port == 0 && from.IsValid()) && (!from.IsValid() || g.IP == from.Unmap().String())
	})
	gone := n != len(m.grants)
	m.mu.Unlock()
	if gone {
		_ = m.Apply()
		_ = m.save()
	}
	return gone
}

// Close closes a port on the owner's word.
func (m *Manager) Close(proto string, port int) bool { return m.remove(netip.Addr{}, proto, port) }

func (m *Manager) save() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return events.WriteJSON(m.path, m.grants)
}

// Set serves these networks and stops serving others.
func (m *Manager) Set(want []Network) {
	m.mu.Lock()
	changed := false
	for n, stop := range m.served {
		if !slices.Contains(want, n) {
			stop()
			delete(m.served, n)
			changed = true
		}
	}
	for _, n := range want {
		if m.served[n] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		if err := m.serve(ctx, n); err != nil {
			cancel() // tried again at the next round
			continue
		}
		m.served[n], changed = cancel, true
	}
	kept := len(m.grants)
	m.grants = slices.DeleteFunc(m.grants, func(g Grant) bool { return time.Now().Unix() >= g.Until })
	changed = changed || kept != len(m.grants)
	m.mu.Unlock()
	if changed {
		_ = m.Apply()
		_ = m.save()
	}
}

func (m *Manager) serve(ctx context.Context, n Network) error {
	if err := m.natpmp(ctx, n); err != nil {
		return err
	}
	return m.upnp(ctx, n)
}

// listen opens a UDP port on one interface only.
func listen(ctx context.Context, link, addr string, group net.IP) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: control(link, group)}
	c, err := lc.ListenPacket(ctx, "udp4", addr)
	if err != nil {
		return nil, err
	}
	go func() { <-ctx.Done(); c.Close() }()
	return c.(*net.UDPConn), nil
}
