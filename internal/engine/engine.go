// Package engine applies configurations as transactions. A change goes live, then must be
// confirmed; without confirmation the previous configuration comes back by itself.
package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/mdns"
	"github.com/rudrprasad05/spud-router/internal/names"
	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/render"
)

const (
	keepRevisions = 50
	// Servers ping an address before offering it, which takes up to three seconds.
	probeWait = 4 * time.Second
)

var (
	ErrConflict = errors.New("the configuration changed in the meantime; reload and try again")
	ErrPending  = errors.New("a change is waiting to be confirmed; keep it or undo it first")
	ErrNoChange = errors.New("no change is waiting to be confirmed")
)

type Plan struct {
	Steps    []string `json:"steps"`
	Warnings []string `json:"warnings"`
	Errors   []string `json:"errors"`
	NFT      string   `json:"nft"`
	Dnsmasq  string   `json:"dnsmasq"`
}

type Pending struct {
	Deadline int64         `json:"deadline"`
	Config   config.Config `json:"config"`
}

type Revision struct {
	Revision int           `json:"revision"`
	At       int64         `json:"at"`
	Summary  []string      `json:"summary"`
	Config   config.Config `json:"config"`
}

type Engine struct {
	mu      sync.Mutex
	dir     string
	log     *events.Log
	current config.Config // last confirmed
	pending *Pending
	timer   *time.Timer
	owned   owned
	dns     *dnsmasq
	open    *dnsmasq // refuses nothing, for the devices that are exempt from blocking
	lastErr string
	live    render.Runtime
	queued  map[string]string // tc commands in force by card
	rules   string            // ruleset as rendered at the last execute
	loaded  string            // the same ruleset as the kernel lists it
	faulty  string            // what is wrong now, for the health check
	retry   time.Duration     // wait between attempts after a failure
	retryAt time.Time
	// keepAddrs holds on to replaced router addresses while a change waits to be confirmed.
	keepAddrs bool
	// Addresses looks up a device's current addresses.
	Addresses func(id string) []string
	// Known lists the hardware addresses of accepted devices, and Waiting counts the others.
	Known   func() []string
	Waiting func() int
	// Filter returns the file with blocked names and its version.
	Filter func() (path, version string)
	// Shield is the file with addresses to keep out, and Ports what devices opened for themselves.
	Shield string
	Ports  func() []render.PortMap
	secure *names.Encryptor
	mirror mdns.Reflector
	// Confirm window; tests shorten it.
	Window time.Duration
}

func Open(dir string, log *events.Log) (*Engine, error) {
	for _, d := range []string{"revisions", "dnsmasq", "dnsmasq-open"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	e := &Engine{dir: dir, log: log, current: config.Default(), Window: 60 * time.Second,
		secure: names.NewEncryptor(), dns: &dnsmasq{dir: filepath.Join(dir, "dnsmasq")}, open: &dnsmasq{dir: filepath.Join(dir, "dnsmasq-open")}}
	if b, err := os.ReadFile(e.path("config.json")); err == nil {
		var c config.Config
		bad := json.Unmarshal(b, &c)
		if c = config.Normalize(c); bad == nil {
			bad = c.Validate()
		}
		if bad == nil {
			e.current = c
		} else {
			e.fallBack(bad)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if b, err := os.ReadFile(e.path("owned.json")); err == nil {
		if err := json.Unmarshal(b, &e.owned); err != nil {
			events.SetAside(e.path("owned.json"))
			e.owned = findOwned()
			log.Add("error", "config", "The list of changes to this host was damaged. It was rebuilt from what is there; addresses of home networks may stay after a release.")
		}
	}
	// Losing this file only means that schedules and the connection choice are worked out again.
	if b, err := os.ReadFile(e.path("runtime.json")); err == nil {
		_ = json.Unmarshal(b, &e.live)
	}
	return e, nil
}

// fallBack uses the newest saved revision that still works. Without one, the host's own routing
// stays in charge and the panel shows why.
func (e *Engine) fallBack(why error) {
	events.SetAside(e.path("config.json"))
	for _, r := range e.Revisions() {
		if r.Config.Validate() == nil {
			e.current = r.Config
			_ = events.WriteJSON(e.path("config.json"), r.Config)
			e.log.Add("error", "config", fmt.Sprintf("The configuration file was damaged (%v). Revision %d is used instead.", why, r.Revision))
			return
		}
	}
	e.log.Add("error", "config", fmt.Sprintf("The configuration file was damaged (%v) and no earlier revision works. The host's own routing is used.", why))
}

func (e *Engine) path(f string) string { return filepath.Join(e.dir, f) }

// Start restores the confirmed configuration. A change that was never confirmed before a
// crash or reboot is dropped here.
func (e *Engine) Start() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := os.Stat(e.path("pending.json")); err == nil {
		e.log.Add("warning", "config", "Restarted before a change was confirmed. The previous configuration is back.")
		_ = os.Remove(e.path("pending.json"))
	}
	e.setErr(e.execute(e.current))
	if e.lastErr == "" {
		e.faulty = ""
	}
}

// Health explains what keeps the router from doing its job, or is empty.
func (e *Engine) Health() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lastErr != "" {
		return e.lastErr
	}
	return e.faulty
}

// Stop ends DHCP and DNS. Kernel routing and firewall rules stay, so the internet keeps
// working while the container is replaced.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.timer != nil {
		e.timer.Stop()
	}
	e.dns.stop()
	e.open.stop()
}

// Release returns to observe mode and removes everything this program added to the host. It is
// the way out when the panel cannot be used, so no other process may run the engine meanwhile.
func (e *Engine) Release() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = os.Remove(e.path("pending.json"))
	if e.current.Mode == config.ModeManaged {
		c := e.current
		c.Mode = config.ModeObserve
		c.Revision++
		// Saved first: a restart must not take over again.
		if err := e.commit(c); err != nil {
			return err
		}
		e.log.Add("warning", "config", "Routing was given back to the host with the release command.")
	}
	return e.teardown(context.Background())
}

func (e *Engine) setErr(err error) {
	s := ""
	if err != nil {
		s = err.Error()
	}
	if s == "" {
		e.retry = 0
	} else {
		e.retry = min(max(2*e.retry, 10*time.Second), 5*time.Minute)
		e.retryAt = time.Now().Add(e.retry)
	}
	if s != "" && s != e.lastErr {
		e.log.Add("error", "service", "Could not apply the configuration: "+s)
	}
	if s == "" && e.lastErr != "" {
		e.log.Add("info", "service", "The configuration is active again.")
	}
	e.lastErr = s
}

// Active is the configuration in force now, confirmed or not.
func (e *Engine) Active() config.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.active()
}

func (e *Engine) active() config.Config {
	if e.pending != nil {
		return e.pending.Config
	}
	return e.current
}

type State struct {
	Pending *int64 `json:"pendingDeadline"`
	Error   string `json:"error"`
	DHCP    bool   `json:"dhcpRunning"`
	DNS     bool   `json:"dnsRunning"`
}

func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := State{Error: e.lastErr, DHCP: e.dns.alive() && e.dns.dhcp, DNS: e.dns.alive() && e.dns.dns}
	if e.pending != nil {
		d := e.pending.Deadline
		s.Pending = &d
	}
	return s
}

// SetLive updates what changes without the owner: connection in use, pauses, addresses.
func (e *Engine) SetLive(rt render.Runtime) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if same(rt, e.live) {
		return nil
	}
	e.live = rt
	if err := events.WriteJSON(e.path("runtime.json"), rt); err != nil {
		return err
	}
	c := e.active()
	if c.Mode != config.ModeManaged || !netstate.CanManage() {
		return nil
	}
	r, _, _, err := e.resolve(c)
	if err != nil {
		return err
	}
	ctx := context.Background()
	if err := e.updateSets(ctx, r); err != nil {
		return err
	}
	if err := e.route(r); err != nil {
		return err
	}
	return e.shape(ctx, r) // a device may have moved to another network
}

func (e *Engine) resolve(c config.Config) (render.Resolved, []netstate.Interface, []string, error) {
	ifs, err := netstate.List(c)
	if err != nil {
		return render.Resolved{}, nil, nil, err
	}
	r := render.Resolved{Config: c, Live: e.live}
	r.Live.Devices = maps.Clone(e.live.Devices)
	if r.Live.Devices == nil {
		r.Live.Devices = map[string][]string{}
	}
	if c.AskNew && e.Known != nil {
		r.Live.Known = e.Known()
	}
	for _, l := range c.Limits { // a new limit must work, and be checked, right away
		if kind, id := config.Target(l.Target); kind == "device" && r.Live.Devices[id] == nil && e.Addresses != nil {
			r.Live.Devices[id] = e.Addresses(id)
		}
	}
	byMAC, cards := map[string]string{}, map[string]netstate.Interface{}
	role := map[string]string{}
	for _, i := range ifs {
		if i.Physical() {
			role[i.Name] = c.Interfaces[i.MAC]
		}
	}
	for _, i := range ifs {
		// A tunnel that carries the default route is somebody's internet, not a part of the home.
		if i.Kind == "container" && i.Master == "" || i.Kind == "tunnel" && !i.HasDefault && i.Name != render.VPNLink && !strings.HasPrefix(i.Name, render.TunnelPrefix) || i.Kind == "macvlan" && role[i.Parent] == config.RoleLAN {
			if i.Kind != "container" || !strings.HasPrefix(i.Name, "veth") {
				r.Trusted = append(r.Trusted, i.Name)
			}
			if i.Kind == "tunnel" {
				r.Tunnels = append(r.Tunnels, i.Name)
			}
		}
		if !i.Physical() {
			continue
		}
		byMAC[i.MAC], cards[i.MAC] = i.Name, i
		// Only explicit roles count: a guess must never decide what the firewall trusts.
		if c.Interfaces[i.MAC] == config.RoleWAN {
			r.WAN = append(r.WAN, i.Name)
		}
	}
	sort.Strings(r.WAN)
	sort.Strings(r.Trusted)
	sort.Strings(r.Tunnels)
	for _, w := range c.Links() {
		if i, ok := cards[w.MAC]; ok {
			l := render.Link{WAN: w, Interface: i.Name, Gateway: i.Gateway}
			if p := i.Prefixes(); len(p) > 0 {
				l.Subnet, l.Address = p[0].Masked().String(), p[0].Addr().String()
			}
			r.Links = append(r.Links, l)
		}
	}
	for i, t := range c.Tunnels {
		name, a := render.TunnelName(t), netip.MustParsePrefix(t.Address)
		r.WAN = append(r.WAN, name)
		r.Links = append(r.Links, render.Link{WAN: config.WAN{MAC: t.Path(), Name: t.Name}, Interface: name, Address: a.Addr().String(), Tunnel: &c.Tunnels[i]})
	}
	var missing []string
	for _, n := range c.Networks {
		if n.VPN() {
			r.Nets = append(r.Nets, render.Net{Network: n, Parent: render.VPNLink, Link: render.VPNLink})
			continue
		}
		p, ok := byMAC[n.Parent]
		if !ok {
			missing = append(missing, n.Name)
			continue
		}
		r.Nets = append(r.Nets, render.Net{Network: n, Parent: p, Link: render.LinkName(p, n.VLAN)})
	}
	if e.Ports != nil {
		r.Ports = e.Ports()
	}
	if e.Filter != nil && c.DNS.Filter.On() {
		r.Filter, r.FilterTag = e.Filter()
	}
	return r, ifs, missing, nil
}

// Plan checks a configuration against the live system without changing anything.
func (e *Engine) Plan(ctx context.Context, c config.Config) Plan {
	c = config.Normalize(c)
	found := e.otherServers(ctx, c)
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.plan(ctx, c, found)
}

// otherServers looks for DHCP servers on networks where ours would start to answer. It waits
// for answers, so it does not hold the lock that repairs and failover need.
func (e *Engine) otherServers(ctx context.Context, c config.Config) map[string][]string {
	if c.Mode != config.ModeManaged || c.Validate() != nil || !netstate.CanManage() {
		return nil
	}
	e.mu.Lock()
	r, ifs, _, err := e.resolve(c)
	served := map[string]bool{}
	if e.dns.alive() {
		for _, l := range e.dns.serves {
			served[l] = true
		}
	}
	e.mu.Unlock()
	if err != nil {
		return nil
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	out := map[string][]string{}
	for i, n := range r.Nets {
		if n.DHCP.Mode != config.ServiceBuiltin || served[n.Link] {
			continue
		}
		wg.Go(func() {
			link := n.Link
			if !hasLink(ifs, link) { // a new VLAN: look inside it through a link that exists only now
				var done func()
				var err error
				if link, done, err = probeLink(n.Parent, n.VLAN, i); err != nil {
					return
				}
				defer done()
			}
			if f, _ := ProbeDHCP(ctx, link, probeWait); len(f) > 0 {
				mu.Lock()
				out[n.ID] = f
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}

func (e *Engine) plan(ctx context.Context, c config.Config, found map[string][]string) Plan {
	old := e.active()
	p := Plan{Steps: Describe(old, c), Warnings: []string{}, Errors: []string{}}
	fail := func(f string, a ...any) { p.Errors = append(p.Errors, fmt.Sprintf(f, a...)) }
	warn := func(f string, a ...any) { p.Warnings = append(p.Warnings, fmt.Sprintf(f, a...)) }
	if err := c.Validate(); err != nil {
		p.Errors = strings.Split(err.Error(), "\n")
		return p
	}
	r, ifs, missing, err := e.resolve(c)
	if err != nil {
		fail("%v", err)
		return p
	}
	if c.Mode == config.ModeObserve {
		return p
	}
	if c.AskNew && !old.AskNew && e.Waiting != nil {
		if n := e.Waiting(); n > 0 {
			warn("%d devices are not marked as known and lose the internet. Accept them on the Devices page first if they are yours.", n)
		}
	}
	if c.DNS.Mode == config.ServiceBuiltin && c.DNS.Encrypt && (!old.DNS.Encrypt || !same(old.DNS.Upstreams, c.DNS.Upstreams)) {
		if failed := names.Test(c.DNS.Upstreams); len(failed) == len(c.DNS.Upstreams) {
			fail("None of the upstream DNS servers answers encrypted questions. 1.1.1.1, 8.8.8.8 and 9.9.9.9 do.")
		} else if len(failed) > 0 {
			warn("%s does not answer encrypted questions and will not be used.", strings.Join(failed, ", "))
		}
	}
	if c.DNS.Force && c.DNS.Mode != config.ServiceBuiltin && !netstate.PortInUse(53) {
		fail("Devices cannot be made to use this router's DNS: no DNS server runs on it.")
	}
	for _, t := range c.Tunnels {
		if _, ok := e.secrets()[t.Own]; !ok {
			fail("The private key of %s is not on this router. Remove it and import the provider's file again.", t.Name)
		}
	}
	if len(r.Links)-len(c.Tunnels) < 2 && c.Balance {
		warn("Only one internet connection is plugged in, so there is nothing to spread devices over yet.")
	}
	p.NFT = render.NFT(r)
	if render.NeedsDnsmasq(r) {
		user, group := dnsUser()
		p.Dnsmasq = render.Dnsmasq(r, e.dns.dir, user, group)
	}
	if !netstate.CanManage() {
		fail("The container was started without NET_ADMIN, so the kernel will refuse changes. Start it with the managed compose file.")
		return p
	}
	if !netstate.Forwarding() && enableForwarding() != nil {
		fail("The host does not forward traffic. Run on the host: sudo sysctl -w net.ipv4.ip_forward=1")
	}
	for _, i := range ifs {
		if i.Physical() && i.HasDefault && c.Interfaces[i.MAC] == "" {
			fail("%s is connected to the internet but has no role. Choose Internet or Not used for it under Interfaces.", i.Name)
		}
	}
	if m := moved(e.current, c); m != "" {
		warn("The router moves to %s. Its old address keeps working until you confirm, and you have five times as long for that. Devices follow when they reconnect.", m)
	}
	switch why, bypassed := foreignPolicy(); {
	case why == "":
	case !bypassed:
		warn("%s It decides before this router does, so choosing a connection here has no effect while it runs.", why)
	case old.Mode == config.ModeObserve:
		fail("%s Traffic would go around it after the takeover. Turn it off first.", why)
	default:
		warn("%s This router's own rules go first, so traffic goes around it.", why)
	}
	for _, m := range missing {
		warn("%s: its network card is not plugged in. The network starts when the card returns.", m)
	}
	if len(r.WAN) == len(c.Tunnels) {
		warn("No connected card has the Internet role, so nothing gets internet through this router.")
	} else if old.Mode == config.ModeObserve {
		warn("The internet side loses access to every service on this router, except the ports you open under Firewall.%s", map[bool]string{false: " Ports published by Docker stay reachable."}[c.CloseContainers])
	}
	links := map[string]bool{}
	for _, n := range r.Nets {
		links[n.Link] = true
		for _, i := range ifs {
			if i.Name == n.Link {
				for _, ip := range i.Prefixes() {
					if ip.String() != n.Address {
						if c.Interfaces[i.MAC] == config.RoleLAN && !e.owned.hasAddr(n.Link, ip.String()) {
							warn("%s already has the address %s from the host. It is kept beside %s.", n.Link, ip, n.Address)
						}
					}
				}
				continue
			}
			for _, ip := range i.Prefixes() {
				if ip.Overlaps(n.Prefix()) && !e.owned.hasAddr(i.Name, ip.String()) {
					fail("%s (%s) overlaps %s on %s.", n.Name, n.Prefix().Masked(), ip.Masked(), i.Name)
				}
			}
		}
	}
	for _, s := range c.Sites() { // our route would take over the way to the internet
		for _, i := range ifs {
			for _, ip := range i.Prefixes() {
				if ip.Overlaps(s) {
					fail("The network %s behind a VPN device overlaps %s on %s.", s, ip.Masked(), i.Name)
				}
			}
		}
	}
	if strict := netstate.StrictPaths(r.WAN); len(r.Links) > 1 && len(strict) > 0 {
		warn("The host drops answers on %s while another connection is in use (rp_filter=1), so failover cannot check it. Run on the host: sudo sysctl -w net.ipv4.conf.all.rp_filter=2", strings.Join(strict, ", "))
	}
	for _, m := range e.foreignQueues(ctx, render.Shape(r)) {
		fail("%s", m)
	}
	// Our own dnsmasq is allowed to hold these ports.
	if render.ServesDHCP(r) && !(e.dns.alive() && e.dns.dhcp) {
		if netstate.PortInUse(67) {
			fail("Another program on this router already serves DHCP (port 67). Set DHCP to “Another server”, or stop that program first.")
		}
	}
	for _, n := range r.Nets {
		if f := found[n.ID]; len(f) > 0 {
			fail("%s already has a DHCP server at %s. Two servers hand out conflicting addresses.", n.Name, strings.Join(f, ", "))
		}
	}
	if c.DNS.Mode == config.ServiceBuiltin && len(r.Nets) > 0 && !(e.dns.alive() && e.dns.dns) && netstate.PortInUse(53) {
		fail("Another program on this router already serves DNS (port 53). Set DNS to “Another server”, or stop that program first.")
	}
	if c.VPNNetwork() != nil && (old.VPNNetwork() == nil || old.VPN.Port != c.VPN.Port) && netstate.PortInUse(c.VPN.Port) {
		fail("Another program on this router already uses port %d. Choose another port for the VPN.", c.VPN.Port)
	}
	if len(p.Errors) == 0 {
		if out, err := run(ctx, p.NFT, "nft", "-c", "-f", "-"); err != nil {
			fail("The kernel rejected the firewall rules: %s", out)
		}
		if p.Dnsmasq != "" {
			if err := e.dns.check(ctx, p.Dnsmasq); err != nil {
				fail("The DHCP and DNS settings were rejected: %v", err)
			}
		}
	}
	return p
}

// moved returns the new address of the first network whose router address changes.
func moved(old, c config.Config) string {
	if old.Mode != config.ModeManaged {
		return ""
	}
	for _, n := range c.Networks {
		for _, o := range old.Networks {
			if o.ID == n.ID && o.Address != n.Address {
				return n.Prefix().Addr().String()
			}
		}
	}
	return ""
}

// oldAddrs lists addresses of ours that the current configuration no longer uses.
func (e *Engine) oldAddrs() (out []ownedAddr) {
	for _, a := range e.owned.Addrs {
		used := false
		for _, n := range e.current.Networks {
			used = used || n.Address == a.CIDR
		}
		if !used {
			out = append(out, a)
		}
	}
	return out
}

func hasLink(ifs []netstate.Interface, name string) bool {
	for _, i := range ifs {
		if i.Name == name {
			return true
		}
	}
	return false
}

// Apply makes c active and starts the confirmation countdown.
func (e *Engine) Apply(ctx context.Context, c config.Config) (Plan, error) {
	c = config.Normalize(c)
	found := e.otherServers(ctx, c)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending != nil {
		return Plan{}, ErrPending
	}
	if c.Revision != e.current.Revision {
		return Plan{}, ErrConflict
	}
	p := e.plan(ctx, c, found)
	if len(p.Errors) > 0 {
		return p, errors.New("the change was not applied")
	}
	c.Revision++
	// Observe to observe touches nothing on the host, so there is nothing to confirm.
	if c.Mode == config.ModeObserve && e.current.Mode == config.ModeObserve {
		return p, e.commit(c)
	}
	window := e.Window
	if moved(e.current, c) != "" {
		window *= 5 // the browser may first have to find the router again
	}
	pend := &Pending{Deadline: time.Now().Add(window).Unix(), Config: c}
	if err := events.WriteJSON(e.path("pending.json"), pend); err != nil {
		return p, err
	}
	e.keepAddrs = true // the panel must stay reachable where it was opened, to confirm there
	if err := e.execute(c); err != nil {
		e.keepAddrs = false
		back := e.execute(e.current)
		_ = os.Remove(e.path("pending.json"))
		e.setErr(back)
		e.log.Add("error", "config", "A change failed and was undone: "+err.Error())
		return p, fmt.Errorf("the change failed and was undone: %w", err)
	}
	e.setErr(nil)
	e.pending = pend
	e.timer = time.AfterFunc(window, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.pending == pend {
			e.rollback("Nobody confirmed the change in time. The previous configuration is back.")
		}
	})
	e.log.Add("info", "config", "Change applied, waiting for confirmation: "+strings.Join(p.Steps, "; "))
	return p, nil
}

func (e *Engine) commit(c config.Config) error {
	rev := Revision{Revision: c.Revision, At: time.Now().Unix(), Summary: Describe(e.current, c), Config: c}
	if err := events.WriteJSON(e.path(fmt.Sprintf("revisions/%d.json", c.Revision)), rev); err != nil {
		return err
	}
	if err := events.WriteJSON(e.path("config.json"), c); err != nil {
		return err
	}
	e.current = c
	_ = os.Remove(e.path(fmt.Sprintf("revisions/%d.json", c.Revision-keepRevisions)))
	return nil
}

func (e *Engine) Confirm() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending == nil {
		return ErrNoChange
	}
	if err := e.commit(e.pending.Config); err != nil {
		return err // still pending: the timer restores the old state
	}
	e.timer.Stop()
	e.pending = nil
	_ = os.Remove(e.path("pending.json"))
	e.keepAddrs = false
	if len(e.oldAddrs()) > 0 {
		e.setErr(e.execute(e.current)) // now the old addresses may go
	}
	e.log.Add("info", "config", fmt.Sprintf("Revision %d confirmed.", e.current.Revision))
	return nil
}

func (e *Engine) Rollback() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending == nil {
		return ErrNoChange
	}
	e.rollback("The change was undone.")
	return nil
}

func (e *Engine) rollback(msg string) {
	e.timer.Stop()
	e.pending = nil
	e.keepAddrs = false
	e.setErr(e.execute(e.current))
	_ = os.Remove(e.path("pending.json"))
	e.log.Add("warning", "config", msg)
}

func (e *Engine) Revisions() []Revision {
	files, _ := filepath.Glob(e.path("revisions/*.json"))
	out := []Revision{}
	for _, f := range files {
		var r Revision
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &r) == nil {
			r.Config = config.Normalize(r.Config)
			out = append(out, r)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Revision > out[b].Revision })
	return out
}

// Reconcile repairs drift: a card that came back, a flushed ruleset, a dead DHCP server.
// After a failure it waits longer each time, unless now is set.
func (e *Engine) Reconcile(now bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.active()
	if c.Mode != config.ModeManaged {
		return
	}
	r, ifs, _, err := e.resolve(c)
	if err != nil {
		e.setErr(err)
		return
	}
	why := e.drift(r, ifs)
	e.faulty = why
	if e.lastErr != "" {
		// The last attempt stopped half way. Looking right is not enough; it must run through.
		if !now && time.Now().Before(e.retryAt) {
			return
		}
	} else if why == "" {
		return
	} else {
		e.log.Add("warning", "service", "Repairing: "+why)
	}
	err = e.execute(c)
	e.setErr(err)
	if err == nil {
		e.faulty = ""
	}
}

// Links lists the home networks with the interface each one uses now.
func (e *Engine) Links() []render.Net {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, _, _, err := e.resolve(e.active())
	if err != nil {
		return nil
	}
	return r.Nets
}

func (e *Engine) updateSets(ctx context.Context, r render.Resolved) error {
	if out, err := run(ctx, render.Sets(r), "nft", "-f", "-"); err != nil {
		// The table is missing: the repair that follows puts everything in place.
		return fmt.Errorf("firewall sets: %s", out)
	}
	if l, err := listing(ctx, r); err == nil && e.loaded != "" {
		// Only the sets were written, so rules that changed meanwhile still count as damage.
		rules, _, _ := strings.Cut(e.loaded, setsBelow)
		_, sets, _ := strings.Cut(l, setsBelow)
		e.loaded = rules + setsBelow + sets
	}
	return nil
}

// RefreshPorts puts the ports that devices opened into the firewall.
func (e *Engine) RefreshPorts() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.active()
	if c.Mode != config.ModeManaged || !netstate.CanManage() {
		return errors.New("this router does not manage the network")
	}
	r, _, _, err := e.resolve(c)
	if err != nil {
		return err
	}
	return e.updateSets(context.Background(), r)
}

// RefreshShield loads the address lists again.
func (e *Engine) RefreshShield() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c := e.active(); c.Mode == config.ModeManaged && e.rules != "" {
		if err := e.loadShield(context.Background(), c); err != nil {
			e.log.Add("error", "service", err.Error())
		} else if r, _, _, err := e.resolve(c); err == nil {
			_ = e.saveEarly(r)
		}
	}
}

func (e *Engine) loadShield(ctx context.Context, c config.Config) error {
	if _, err := os.Stat(e.Shield); err != nil || !c.Shield.On() {
		return nil // nothing was downloaded yet
	}
	if out, err := run(ctx, "", "nft", "-f", e.Shield); err != nil {
		return fmt.Errorf("the address lists cannot be used: %s", out)
	}
	return nil
}

// RefreshNames makes the DNS server read the blocked names again.
func (e *Engine) RefreshNames() {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.active()
	if c.Mode != config.ModeManaged || c.DNS.Mode != config.ServiceBuiltin || !e.dns.alive() {
		return // a repair or an apply reads the new file anyway
	}
	r, _, _, err := e.resolve(c)
	if err != nil {
		return
	}
	user, group := dnsUser()
	conf := render.Dnsmasq(r, e.dns.dir, user, group)
	if err := e.dns.check(context.Background(), conf); err != nil {
		e.log.Add("error", "service", "The block lists cannot be used: "+err.Error())
		return
	}
	if err := e.dns.ensure(conf, served(r), render.ServesDHCP(r), true); err != nil {
		e.setErr(err)
	}
}

func describeDNS(a, b config.DNS, add func(string, ...any)) {
	turn := func(was, is bool, on, off string) {
		if is && !was {
			add("%s", on)
		} else if was && !is {
			add("%s", off)
		}
	}
	turn(a.Encrypt, b.Encrypt, "Encrypt DNS questions to the internet", "Send DNS questions to the internet unencrypted")
	diff(a.Filter.Free, b.Filter.Free, func(t string) (string, string) {
		return t, "exception from blocking for " + strings.TrimPrefix(strings.SplitN(t, ":", 2)[1], "ip:")
	}, add)
	turn(a.Force, b.Force, "Answer all DNS questions here, also those to other servers", "Let devices use other DNS servers")
	name := func(s string) (string, string) { return s, s }
	list := func(what string) func(string, ...any) {
		return func(f string, v ...any) { add("%s: %s", what, strings.ToLower(fmt.Sprintf(f, v...))) }
	}
	diff(a.Filter.Lists, b.Filter.Lists, name, list("Block lists"))
	diff(a.Filter.Block, b.Filter.Block, name, list("Blocked names"))
	diff(a.Filter.Allow, b.Filter.Allow, name, list("Allowed names"))
	a.Encrypt, a.Force, a.Filter = b.Encrypt, b.Force, b.Filter
	if !same(a, b) {
		add("Change DNS settings")
	}
}

// Describe lists the differences between two configurations in plain words.
func Describe(a, b config.Config) []string {
	out := []string{}
	add := func(f string, v ...any) { out = append(out, fmt.Sprintf(f, v...)) }
	if a.Mode != b.Mode {
		if b.Mode == config.ModeManaged {
			add("Take over routing, firewall and the services set to built-in")
		} else {
			add("Return to observe mode and remove everything this router added")
		}
	}
	if a.Domain != b.Domain {
		add("Change the local domain to %s", b.Domain)
	}
	describeDNS(a.DNS, b.DNS, add)
	for mac, r := range b.Interfaces {
		if a.Interfaces[mac] != r {
			add("Give card %s the %s role", mac, map[string]string{"wan": "Internet", "lan": "LAN", "ignore": "unused"}[r])
		}
	}
	for mac := range a.Interfaces {
		if _, ok := b.Interfaces[mac]; !ok {
			add("Clear the role of card %s", mac)
		}
	}
	diff(a.Networks, b.Networks, func(n config.Network) (string, string) { return n.ID, "network " + n.Name }, add)
	diff(a.Reservations, b.Reservations, func(r config.Reservation) (string, string) { return r.MAC, "reservation " + r.IP }, add)
	diff(a.Forwards, b.Forwards, func(f config.Forward) (string, string) {
		return f.Proto + strconv.Itoa(f.Port) + f.Source, "port forward " + f.Name
	}, add)
	if a.CloseContainers != b.CloseContainers {
		if b.CloseContainers {
			add("Close the ports of containers to the internet")
		} else {
			add("Let the internet reach every port that Docker publishes")
		}
	}
	diff(a.VPN.Peers, b.VPN.Peers, func(p config.Peer) (string, string) { return p.Key, "VPN device " + p.Name }, add)
	name := func(s string) (string, string) { return s, strings.ToUpper(s) }
	diff(a.Shield.Lists, b.Shield.Lists, func(s string) (string, string) { return s, "address list " + s }, add)
	diff(a.Shield.Block, b.Shield.Block, name, func(f string, v ...any) {
		add("Countries kept out: %s", strings.ToLower(f[:1])+fmt.Sprintf(f[1:], v...))
	})
	diff(a.Shield.Only, b.Shield.Only, name, func(f string, v ...any) {
		add("Only countries let in: %s", strings.ToLower(f[:1])+fmt.Sprintf(f[1:], v...))
	})
	diff(a.Tunnels, b.Tunnels, func(t config.Tunnel) (string, string) { return t.ID, "VPN provider " + t.Name }, add)
	if a.VPN.Port != b.VPN.Port && b.VPNNetwork() != nil {
		add("Use port %d for the VPN", b.VPN.Port)
	}
	if a.VPN.Host != b.VPN.Host {
		add("Change the public name of the VPN")
	}
	diff(a.ContainerPorts, b.ContainerPorts, func(o config.OpenPort) (string, string) {
		return o.Proto + strconv.Itoa(o.Port), fmt.Sprintf("open container port %s/%d", o.Proto, o.Port)
	}, add)
	if a.AskNew != b.AskNew {
		if b.AskNew {
			add("New devices wait for your approval before they get internet")
		} else {
			add("New devices get internet at once")
		}
	}
	diff(a.Rules, b.Rules, func(r config.Rule) (string, string) { return r.Name, "rule " + r.Name }, add)
	if n := func(l []config.Rule) (o []string) {
		for _, r := range l {
			o = append(o, r.Name)
		}
		return o
	}; len(a.Rules) == len(b.Rules) && !same(n(a.Rules), n(b.Rules)) {
		add("Change the order of the rules")
	}
	diff(a.OpenPorts, b.OpenPorts, func(o config.OpenPort) (string, string) {
		return o.Proto + strconv.Itoa(o.Port), fmt.Sprintf("open port %s/%d", o.Proto, o.Port)
	}, add)
	id := func(s string) (string, string) { return s, "block on " + strings.TrimPrefix(s, "ip:") }
	diff(a.Blocked, b.Blocked, id, add)
	diff(a.WANs, b.WANs, func(w config.WAN) (string, string) { return w.MAC, "settings of connection " + cmp.Or(w.Name, w.MAC) }, add)
	diff(a.Paths, b.Paths, func(p config.Path) (string, string) { return p.Target, "connection choice for " + label(b, p.Target) }, add)
	if a.Balance != b.Balance {
		if b.Balance {
			add("Spread devices over all internet connections")
		} else {
			add("Use one internet connection at a time")
		}
	}
	order := func(c config.Config) (l []string) {
		for _, w := range c.Links() {
			l = append(l, w.MAC)
		}
		return l
	}
	if x, y := order(a), order(b); len(x) == len(y) && !same(x, y) {
		add("Change the order of the internet connections")
	}
	names := map[string]string{}
	for _, n := range append(append([]config.Network{}, a.Networks...), b.Networks...) {
		names["network:"+n.ID] = n.Name
	}
	diff(a.Limits, b.Limits, func(l config.Limit) (string, string) {
		_, id := config.Target(l.Target)
		return l.Target, "speed limit for " + cmp.Or(names[l.Target], strings.TrimPrefix(id, "ip:"))
	}, add)
	diff(a.Schedules, b.Schedules, func(s config.Schedule) (string, string) { return s.Name, "schedule " + s.Name }, add)
	if a.Timezone != b.Timezone {
		add("Change the time zone to %s", cmp.Or(b.Timezone, "UTC"))
	}
	if a.FailbackMinutes != b.FailbackMinutes {
		add("Wait %d minutes before switching back to a better connection", b.FailbackMinutes)
	}
	sort.Strings(out)
	return out
}

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// label names a target for people: a network by its name, a device by its address.
func label(c config.Config, target string) string {
	kind, id := config.Target(target)
	if kind == "network" {
		for _, n := range c.Networks {
			if n.ID == id {
				return n.Name
			}
		}
	}
	return strings.TrimPrefix(id, "ip:")
}

func diff[T any](a, b []T, key func(T) (string, string), add func(string, ...any)) {
	old := map[string]T{}
	for _, v := range a {
		k, _ := key(v)
		old[k] = v
	}
	for _, v := range b {
		k, label := key(v)
		if o, ok := old[k]; !ok {
			add("Add %s", label)
		} else if !same(o, v) {
			add("Change %s", label)
		}
		delete(old, k)
	}
	for _, v := range old {
		_, label := key(v)
		add("Remove %s", label)
	}
}
