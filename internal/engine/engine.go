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
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spud/router/internal/config"
	"github.com/spud/router/internal/events"
	"github.com/spud/router/internal/netstate"
	"github.com/spud/router/internal/render"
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
	lastErr string
	live    render.Runtime
	queued  map[string]string // tc commands in force by card
	// Addresses looks up a device's current addresses.
	Addresses func(id string) []string
	// Confirm window; tests shorten it.
	Window time.Duration
}

func Open(dir string, log *events.Log) (*Engine, error) {
	for _, d := range []string{"revisions", "dnsmasq"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	e := &Engine{dir: dir, log: log, current: config.Default(), Window: 60 * time.Second,
		dns: &dnsmasq{dir: filepath.Join(dir, "dnsmasq")}}
	if b, err := os.ReadFile(e.path("config.json")); err == nil {
		if err := json.Unmarshal(b, &e.current); err != nil {
			return nil, fmt.Errorf("config.json is damaged (%w); restore one from %s", err, e.path("revisions"))
		}
		e.current = config.Normalize(e.current)
		if err := e.current.Validate(); err != nil {
			return nil, fmt.Errorf("config.json is not valid: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if b, err := os.ReadFile(e.path("owned.json")); err == nil {
		if err := json.Unmarshal(b, &e.owned); err != nil {
			return nil, fmt.Errorf("owned.json is damaged: %w", err)
		}
	}
	// Losing this file only means that schedules and the connection choice are worked out again.
	if b, err := os.ReadFile(e.path("runtime.json")); err == nil {
		_ = json.Unmarshal(b, &e.live)
	}
	return e, nil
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
	if out, err := run(ctx, render.Sets(r), "nft", "-f", "-"); err != nil {
		// The table is missing: the repair that follows puts everything in place.
		return fmt.Errorf("firewall sets: %s", out)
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
	for _, l := range c.Limits { // a new limit must work, and be checked, right away
		if kind, id := config.Target(l.Target); kind == "device" && r.Live.Devices[id] == nil && e.Addresses != nil {
			r.Live.Devices[id] = e.Addresses(id)
		}
	}
	byMAC, cards := map[string]string{}, map[string]netstate.Interface{}
	for _, i := range ifs {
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
	for _, w := range c.Links() {
		if i, ok := cards[w.MAC]; ok {
			l := render.Link{WAN: w, Interface: i.Name, Gateway: i.Gateway}
			if p := i.Prefixes(); len(p) > 0 {
				l.Subnet, l.Address = p[0].Masked().String(), p[0].Addr().String()
			}
			r.Links = append(r.Links, l)
		}
	}
	var missing []string
	for _, n := range c.Networks {
		p, ok := byMAC[n.Parent]
		if !ok {
			missing = append(missing, n.Name)
			continue
		}
		r.Nets = append(r.Nets, render.Net{Network: n, Parent: p, Link: render.LinkName(p, n.VLAN)})
	}
	return r, ifs, missing, nil
}

// Plan checks a configuration against the live system without changing anything.
func (e *Engine) Plan(ctx context.Context, c config.Config) Plan {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.plan(ctx, config.Normalize(c))
}

func (e *Engine) plan(ctx context.Context, c config.Config) Plan {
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
	p.NFT = render.NFT(r)
	if render.NeedsDnsmasq(r) {
		p.Dnsmasq = render.Dnsmasq(r, e.dns.dir)
	}
	if !netstate.CanManage() {
		fail("The container was started without NET_ADMIN, so the kernel will refuse changes. Start it with the managed compose file.")
		return p
	}
	if !netstate.Forwarding() && enableForwarding() != nil {
		fail("The host does not forward traffic. Run on the host: sudo sysctl -w net.ipv4.ip_forward=1")
	}
	for _, m := range missing {
		warn("%s: its network card is not plugged in. The network starts when the card returns.", m)
	}
	if len(r.WAN) == 0 {
		warn("No connected card has the Internet role, so nothing gets internet through this router.")
	} else if old.Mode == config.ModeObserve {
		warn("The internet side loses access to every service on this router, except the ports you open under Firewall. Ports published by Docker stay reachable.")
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
	if strict := netstate.StrictPaths(r.WAN); len(r.WAN) > 1 && len(strict) > 0 {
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
		var wg sync.WaitGroup
		found := make([][]string, len(r.Nets))
		for i, n := range r.Nets {
			if n.DHCP.Mode == config.ServiceBuiltin && hasLink(ifs, n.Link) {
				wg.Go(func() { found[i], _ = ProbeDHCP(ctx, n.Link, probeWait) })
			}
		}
		wg.Wait()
		for i, f := range found {
			if len(f) > 0 {
				fail("%s already has a DHCP server at %s. Two servers hand out conflicting addresses.", r.Nets[i].Name, strings.Join(f, ", "))
			}
		}
	}
	if c.DNS.Mode == config.ServiceBuiltin && len(r.Nets) > 0 && !(e.dns.alive() && e.dns.dns) && netstate.PortInUse(53) {
		fail("Another program on this router already serves DNS (port 53). Set DNS to “Another server”, or stop that program first.")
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
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending != nil {
		return Plan{}, ErrPending
	}
	if c.Revision != e.current.Revision {
		return Plan{}, ErrConflict
	}
	c = config.Normalize(c)
	p := e.plan(ctx, c)
	if len(p.Errors) > 0 {
		return p, errors.New("the change was not applied")
	}
	c.Revision++
	// Observe to observe touches nothing on the host, so there is nothing to confirm.
	if c.Mode == config.ModeObserve && e.current.Mode == config.ModeObserve {
		return p, e.commit(c)
	}
	pend := &Pending{Deadline: time.Now().Add(e.Window).Unix(), Config: c}
	if err := events.WriteJSON(e.path("pending.json"), pend); err != nil {
		return p, err
	}
	if err := e.execute(c); err != nil {
		back := e.execute(e.current)
		_ = os.Remove(e.path("pending.json"))
		e.setErr(back)
		e.log.Add("error", "config", "A change failed and was undone: "+err.Error())
		return p, fmt.Errorf("the change failed and was undone: %w", err)
	}
	e.lastErr = ""
	e.pending = pend
	e.timer = time.AfterFunc(e.Window, func() {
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
func (e *Engine) Reconcile() {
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
	if why == "" {
		if e.lastErr != "" {
			e.setErr(nil)
		}
		return
	}
	if e.lastErr == "" {
		e.log.Add("warning", "service", "Repairing: "+why)
	}
	e.setErr(e.execute(c))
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
	if !same(a.DNS, b.DNS) {
		add("Change DNS settings")
	}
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
		return f.Proto + strconv.Itoa(f.Port), "port forward " + f.Name
	}, add)
	diff(a.OpenPorts, b.OpenPorts, func(o config.OpenPort) (string, string) {
		return o.Proto + strconv.Itoa(o.Port), fmt.Sprintf("open port %s/%d", o.Proto, o.Port)
	}, add)
	id := func(s string) (string, string) { return s, "block on " + strings.TrimPrefix(s, "ip:") }
	diff(a.Blocked, b.Blocked, id, add)
	diff(a.WANs, b.WANs, func(w config.WAN) (string, string) { return w.MAC, "settings of connection " + cmp.Or(w.Name, w.MAC) }, add)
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
	sort.Strings(out)
	return out
}

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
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
