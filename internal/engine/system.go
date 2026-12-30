package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// owned records what this program added to the host, so it removes exactly that and never
// something the host or its owner configured.
type owned struct {
	Links []string    `json:"links"`
	Addrs []ownedAddr `json:"addrs"`
	// Queues and Ingress list the cards on which we replaced the host's traffic queue.
	Queues  []string `json:"queues"`
	Ingress []string `json:"ingress"`
	Routes  bool     `json:"routes"` // our routing rules and tables are in place
}

type ownedAddr struct {
	Link string `json:"link"`
	CIDR string `json:"cidr"`
}

func (o owned) hasAddr(link, cidr string) bool {
	for _, a := range o.Addrs {
		if a.Link == link && a.CIDR == cidr {
			return true
		}
	}
	return false
}

func (o owned) hasLink(n string) bool {
	for _, l := range o.Links {
		if l == n {
			return true
		}
	}
	return false
}

func run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil && s == "" {
		s = err.Error()
	}
	return s, err
}

func enableForwarding() error {
	return os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0o644)
}

// execute brings the host to c. It is idempotent: running it twice changes nothing.
func (e *Engine) execute(c config.Config) error {
	ctx := context.Background()
	if c.Mode != config.ModeManaged {
		return e.teardown(ctx)
	}
	if !netstate.CanManage() {
		return errors.New("the container has no NET_ADMIN permission")
	}
	if !netstate.Forwarding() {
		if err := enableForwarding(); err != nil {
			return errors.New("the host does not forward traffic; run on the host: sudo sysctl -w net.ipv4.ip_forward=1")
		}
	}
	r, _, _, err := e.resolve(c)
	if err != nil {
		return err
	}
	// Filter first: a new network must never be up before its rules are.
	if out, err := run(ctx, render.NFT(r), "nft", "-f", "-"); err != nil {
		return fmt.Errorf("firewall: %s", out)
	}
	if err := e.loadShield(ctx, c); err != nil {
		e.log.Add("error", "service", err.Error())
	}
	e.rules = render.Rules(r)
	if e.loaded, err = listing(ctx, r); err != nil {
		return err
	}
	if err := e.saveEarly(r); err != nil {
		return err
	}
	if err := dockerUser(ctx, r); err != nil {
		return err
	}
	want := owned{Queues: e.owned.Queues, Ingress: e.owned.Ingress, Routes: e.owned.Routes}
	for _, q := range render.Shape(r).IFB {
		want.Links = append(want.Links, q)
	}
	for _, n := range r.Nets {
		if n.VPN() {
			if err := e.ensureVPN(ctx, c, &want); err != nil {
				return fmt.Errorf("%s: %w", n.Name, err)
			}
		}
		if err := e.ensureNet(n, &want); err != nil {
			return fmt.Errorf("%s: %w", n.Name, err)
		}
		if n.VPN() {
			if err := ensureSites(c); err != nil {
				return fmt.Errorf("%s: %w", n.Name, err)
			}
		}
	}
	for _, t := range c.Tunnels {
		if err := e.ensureTunnel(ctx, t, &want); err != nil {
			return fmt.Errorf("%s: %w", t.Name, err)
		}
	}
	if err := e.route(r); err != nil {
		return err
	}
	if err := e.shape(ctx, r); err != nil {
		return err
	}
	if e.keepAddrs {
		for _, a := range e.owned.Addrs {
			if !want.hasAddr(a.Link, a.CIDR) {
				want.Addrs = append(want.Addrs, a)
			}
		}
		for _, l := range e.owned.Links {
			if !want.hasLink(l) {
				want.Links = append(want.Links, l)
			}
		}
	}
	want.Queues, want.Ingress, want.Routes = e.owned.Queues, e.owned.Ingress, e.owned.Routes
	if err := e.prune(want); err != nil {
		return err
	}
	if err := e.mirror.Set(discover(r)); err != nil {
		return fmt.Errorf("sharing device announcements: %w", err)
	}
	if err := e.secure.Set(encrypted(r)); err != nil {
		return fmt.Errorf("encrypted DNS: %w", err)
	}
	if !render.NeedsDnsmasq(r) {
		e.dns.stop()
		e.open.stop()
		return nil
	}
	user, group := dnsUser()
	if err := e.dns.ensure(render.Dnsmasq(r, e.dns.dir, user, group), served(r), render.ServesDHCP(r), c.DNS.Mode == config.ServiceBuiltin); err != nil {
		return err
	}
	if !r.Unfiltered() {
		e.open.stop()
		return nil
	}
	return e.open.ensure(render.DnsmasqOpen(r, e.open.dir, user, group), nil, false, true)
}

func (e *Engine) saveOwned() error { return events.WriteJSON(e.path("owned.json"), e.owned) }

func (e *Engine) ensureNet(n render.Net, want *owned) error {
	parent, err := netlink.LinkByName(n.Parent)
	if err != nil {
		return err
	}
	if parent.Attrs().Flags&1 == 0 { // net.FlagUp
		if err := netlink.LinkSetUp(parent); err != nil {
			return err
		}
	}
	link := parent
	if n.VLAN != 0 {
		l, err := netlink.LinkByName(n.Link)
		if err == nil {
			v, ok := l.(*netlink.Vlan)
			if !ok || v.VlanId != n.VLAN || v.ParentIndex != parent.Attrs().Index {
				return fmt.Errorf("%s exists already and is something else", n.Link)
			}
		} else {
			// Recorded before creating it, so a crash in between cannot leave an orphan.
			if !e.owned.hasLink(n.Link) {
				e.owned.Links = append(e.owned.Links, n.Link)
				if err := e.saveOwned(); err != nil {
					return err
				}
			}
			a := netlink.NewLinkAttrs()
			a.Name, a.ParentIndex = n.Link, parent.Attrs().Index
			if err := netlink.LinkAdd(&netlink.Vlan{LinkAttrs: a, VlanId: n.VLAN}); err != nil {
				return fmt.Errorf("create VLAN %d: %w", n.VLAN, err)
			}
			if l, err = netlink.LinkByName(n.Link); err != nil {
				return err
			}
		}
		if e.owned.hasLink(n.Link) {
			want.Links = append(want.Links, n.Link)
		}
		if err := netlink.LinkSetUp(l); err != nil {
			return err
		}
		link = l
	}
	addrs, err := netlink.AddrList(link, netlink.FAMILY_V4)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if a.IPNet.String() == n.Address {
			if e.owned.hasAddr(n.Link, n.Address) {
				want.Addrs = append(want.Addrs, ownedAddr{n.Link, n.Address})
			}
			return nil // the host already set it: use it, do not own it
		}
	}
	if !e.owned.hasAddr(n.Link, n.Address) {
		e.owned.Addrs = append(e.owned.Addrs, ownedAddr{n.Link, n.Address})
		if err := e.saveOwned(); err != nil {
			return err
		}
	}
	want.Addrs = append(want.Addrs, ownedAddr{n.Link, n.Address})
	a, err := netlink.ParseAddr(n.Address)
	if err != nil {
		return err
	}
	return netlink.AddrReplace(link, a)
}

// prune removes owned addresses and links that want no longer lists.
func (e *Engine) prune(want owned) error {
	for _, a := range e.owned.Addrs {
		if want.hasAddr(a.Link, a.CIDR) {
			continue
		}
		if l, err := netlink.LinkByName(a.Link); err == nil {
			if ad, err := netlink.ParseAddr(a.CIDR); err == nil {
				if err := netlink.AddrDel(l, ad); err != nil && !errors.Is(err, syscall.EADDRNOTAVAIL) {
					return fmt.Errorf("remove %s from %s: %w", a.CIDR, a.Link, err)
				}
			}
		}
	}
	for _, n := range e.owned.Links {
		if want.hasLink(n) {
			continue
		}
		if l, err := netlink.LinkByName(n); err == nil {
			if err := netlink.LinkDel(l); err != nil {
				return fmt.Errorf("remove %s: %w", n, err)
			}
		}
	}
	e.owned = want
	return e.saveOwned()
}

// discover lists the interfaces that share device announcements.
func discover(r render.Resolved) (l []string) {
	for _, n := range r.Nets {
		if n.Discover {
			l = append(l, n.Link)
		}
	}
	return l
}

func encrypted(r render.Resolved) []string {
	if d := r.Config.DNS; d.Encrypt && d.Mode == config.ServiceBuiltin && render.NeedsDnsmasq(r) {
		return d.Upstreams
	}
	return nil
}

func (e *Engine) teardown(ctx context.Context) error {
	e.dns.stop()
	e.open.stop()
	_ = e.mirror.Set(nil)
	_ = e.secure.Set(nil)
	e.rules, e.loaded = "", ""
	_ = os.Remove(e.path("early.nft"))
	if !netstate.CanManage() {
		if len(e.owned.Links)+len(e.owned.Addrs)+len(e.owned.Queues)+len(e.owned.Ingress) > 0 || e.owned.Routes {
			return errors.New("cannot remove earlier changes without NET_ADMIN; start the managed container once")
		}
		return nil
	}
	if out, err := run(ctx, fmt.Sprintf("table inet %[1]s {}\ndelete table inet %[1]s\n", render.Table), "nft", "-f", "-"); err != nil {
		return fmt.Errorf("remove firewall table: %s", out)
	}
	if err := dockerUser(ctx, render.Resolved{}); err != nil {
		return err
	}
	if err := e.unroute(); err != nil {
		return err
	}
	if err := e.shape(ctx, render.Resolved{}); err != nil {
		return err
	}
	return e.prune(owned{})
}

var handleRE = regexp.MustCompile(`comment "` + render.Table + `" # handle (\d+)`)

// dockerUser opens Docker's forward chain for our networks. Docker sets that chain to drop
// by default, and an accept in our own table cannot override a drop in another one.
// Rules carry a comment, so only our own are ever replaced.
func dockerUser(ctx context.Context, r render.Resolved) error {
	out, err := run(ctx, "", "nft", "-a", "list", "chain", "ip", "filter", "DOCKER-USER")
	if err != nil {
		return nil // no Docker firewall on this host
	}
	var b strings.Builder
	for _, m := range handleRE.FindAllStringSubmatch(out, -1) {
		fmt.Fprintf(&b, "delete rule ip filter DOCKER-USER handle %s\n", m[1])
	}
	fwd, _ := run(ctx, "", "nft", "list", "chain", "ip", "filter", "FORWARD")
	if strings.Contains(fwd, "policy drop") {
		// Only between networks, the internet and tunnels. Docker keeps deciding what reaches its
		// containers, so a port that was not published stays closed. Our own table has already
		// dropped what must not pass.
		pair := func(in, out string) {
			fmt.Fprintf(&b, "insert rule ip filter DOCKER-USER iifname %q oifname %q accept comment %q\n", in, out, render.Table)
		}
		for _, n := range r.Nets {
			for _, o := range slices.Concat(r.WAN, r.Tunnels) {
				pair(n.Link, o)
				pair(o, n.Link)
			}
			for _, o := range r.Nets {
				pair(n.Link, o.Link)
			}
		}
	}
	if b.Len() == 0 {
		return nil
	}
	if out, err := run(ctx, b.String(), "nft", "-f", "-"); err != nil {
		return fmt.Errorf("docker firewall chain: %s", out)
	}
	return nil
}

func (e *Engine) drift(r render.Resolved, ifs []netstate.Interface) string {
	ctx := context.Background()
	l, err := listing(ctx, r)
	if err != nil {
		return "the firewall table was removed by another program"
	}
	if l != e.loaded {
		return "the firewall rules were changed by another program"
	}
	if render.Rules(r) != e.rules {
		return "a network card or tunnel came or went"
	}
	for _, n := range r.Nets {
		ok := false
		for _, i := range ifs {
			if i.Name == n.Link {
				for _, a := range i.Addresses {
					ok = ok || a == n.Address
				}
			}
		}
		if !ok {
			return n.Name + " lost its address"
		}
	}
	if why := e.vpnDrift(ctx, r.Config); why != "" {
		return why
	}
	if why := e.tunnelDrift(ctx, r.Config); why != "" {
		return why
	}
	if why := e.routeDrift(r); why != "" {
		return why
	}
	if why := e.shapeDrift(ctx, r); why != "" {
		return why
	}
	if render.NeedsDnsmasq(r) && !e.dns.alive() || r.Unfiltered() && !e.open.alive() {
		return "the DHCP and DNS server stopped"
	}
	if du, err := run(ctx, "", "nft", "list", "chain", "ip", "filter", "DOCKER-USER"); err == nil && len(r.Nets) > 0 && !strings.Contains(du, render.Table) {
		if f, _ := run(ctx, "", "nft", "list", "chain", "ip", "filter", "FORWARD"); strings.Contains(f, "policy drop") {
			return "Docker reset its firewall"
		}
	}
	return ""
}

// dnsmasq supervises the bundled DHCP and DNS server.
type dnsmasq struct {
	dir       string
	cmd       *exec.Cmd
	done      chan struct{}
	conf      string
	dhcp, dns bool
	serves    []string // links that get addresses from it
	out       *bytes.Buffer
}

func (d *dnsmasq) alive() bool {
	if d.cmd == nil {
		return false
	}
	select {
	case <-d.done:
		return false
	default:
		return true
	}
}

func (d *dnsmasq) check(ctx context.Context, conf string) error {
	f := filepath.Join(d.dir, "check.conf")
	if err := os.WriteFile(f, []byte(conf), 0o600); err != nil {
		return err
	}
	defer os.Remove(f)
	if out, err := run(ctx, "", "dnsmasq", "--test", "-C", f); err != nil {
		return errors.New(out)
	}
	return nil
}

// dnsUser is the account the server runs under after it opened its ports. Changing to it needs
// a permission that installations from before v0.2.1 do not grant.
func dnsUser() (name, group string) {
	u, err := user.Lookup("dnsmasq")
	if err == nil && netstate.Holds(unix.CAP_SETUID) && netstate.Holds(unix.CAP_SETGID) {
		if g, err := user.LookupGroupId(u.Gid); err == nil { // Debian has no group of that name
			return u.Username, g.Name
		}
	}
	return "root", "root"
}

func served(r render.Resolved) []string {
	var out []string
	for _, n := range r.Nets {
		if n.DHCP.Mode == config.ServiceBuiltin {
			out = append(out, n.Link)
		}
	}
	return out
}

func (d *dnsmasq) ensure(conf string, serves []string, dhcp, dns bool) error {
	if d.alive() && d.conf == conf {
		return nil
	}
	d.stop()
	f := filepath.Join(d.dir, "dnsmasq.conf")
	if err := os.WriteFile(f, []byte(conf), 0o600); err != nil {
		return err
	}
	c := exec.Command("dnsmasq", "-C", f)
	buf := &bytes.Buffer{}
	c.Stderr = &capped{buf}
	if err := c.Start(); err != nil {
		return fmt.Errorf("start DHCP and DNS: %w", err)
	}
	done := make(chan struct{})
	go func() { _ = c.Wait(); close(done) }()
	d.serves = serves
	d.cmd, d.done, d.conf, d.dhcp, d.dns, d.out = c, done, conf, dhcp, dns, buf
	// Configuration and port errors end the process within moments.
	select {
	case <-done:
		return fmt.Errorf("DHCP and DNS did not start: %s", strings.TrimSpace(buf.String()))
	case <-time.After(700 * time.Millisecond):
		return nil
	}
}

func (d *dnsmasq) stop() {
	if d.alive() {
		_ = d.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-d.done:
		case <-time.After(3 * time.Second):
			_ = d.cmd.Process.Kill()
			<-d.done
		}
	}
	d.cmd = nil
}

// capped keeps the first 4 KiB, enough for a startup error, and discards the rest.
type capped struct{ b *bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := 4096 - c.b.Len(); room > 0 {
		c.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
