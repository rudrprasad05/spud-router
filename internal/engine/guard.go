package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

const setsBelow = "\n=== sets\n"

// listing reads back our whole table: every rule, and every set that only this program writes.
// Counters and the sets the kernel fills itself are left out, so any difference is damage.
func listing(ctx context.Context, r render.Resolved) (string, error) {
	out, err := run(ctx, "", "nft", "-s", "list", "table", "inet", render.Table)
	if err != nil {
		return "", errors.New(out)
	}
	return split(out, render.LiveNames(r)), nil
}

// split moves the sets that change while running below a line of their own.
func split(table string, live []string) string {
	var rules, sets strings.Builder
	to := &rules
	for l := range strings.Lines(table) {
		if f := strings.Fields(l); strings.HasPrefix(l, "\t") && !strings.HasPrefix(l, "\t\t") && len(f) == 3 && (f[0] == "set" || f[0] == "map") {
			switch {
			case slices.Contains(render.Dynamic, f[1]):
				to = nil
			case slices.Contains(live, f[1]):
				to = &sets
			}
		}
		if to != nil {
			to.WriteString(l)
		}
		if strings.HasPrefix(l, "\t}") {
			to = &rules
		}
	}
	return rules.String() + setsBelow + sets.String()
}

// saveEarly writes the ruleset for the small service that loads it while the host starts,
// before Docker runs. Without it a rebooting router would forward unfiltered for a moment.
func (e *Engine) saveEarly(r render.Resolved) error {
	f, rules := e.path("early.nft"), []byte(render.NFT(r))
	if b, err := os.ReadFile(e.Shield); err == nil && r.Config.Shield.On() {
		rules = append(rules, b...)
	}
	if err := os.WriteFile(f+".new", rules, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".new", f)
}

// foreignPolicy names a routing rule of another program that decides over internet traffic,
// such as a VPN that takes everything. bypassed is set when our own rules come before it.
func foreignPolicy() (why string, bypassed bool) {
	rules, err := netlink.RuleList(netlink.FAMILY_V4)
	if err != nil {
		return "", false
	}
	for _, r := range rules {
		if ours(r) || r.Priority == 0 || r.Table == unix.RT_TABLE_MAIN || r.Table == unix.RT_TABLE_DEFAULT || r.Table == unix.RT_TABLE_LOCAL || r.Table <= 0 {
			continue
		}
		if r.Src != nil || r.IifName != "" && r.IifName != "lo" || r.Mark != 0 && !r.Invert {
			continue // only for some traffic, chosen on purpose
		}
		l, err := tableRoutes(r.Table)
		if err != nil {
			continue
		}
		for _, t := range l {
			if dst(t) != "0.0.0.0/0" {
				continue
			}
			name := "an unknown interface"
			if link, err := netlink.LinkByIndex(t.LinkIndex); err == nil {
				name = link.Attrs().Name
			}
			return fmt.Sprintf("Another program on this host sends all internet traffic through %s (routing table %d), like a VPN does.", name, r.Table), r.Priority > prioActive
		}
	}
	return "", false
}

// findOwned rebuilds what this program added from names and numbers only it uses.
func findOwned() owned {
	o := owned{Routes: true}
	links, _ := netlink.LinkList()
	for _, l := range links {
		if l.Type() == "ifb" && strings.HasPrefix(l.Attrs().Name, "spudq") {
			o.Links = append(o.Links, l.Attrs().Name)
		}
	}
	if s, err := queues(context.Background()); err == nil {
		for d, q := range s.root {
			if q == ourQueue {
				o.Queues = append(o.Queues, d)
				if s.ingress[d] != "" {
					o.Ingress = append(o.Ingress, d)
				}
			}
		}
	}
	return o
}

// probeLink creates a VLAN link for a moment, to look for DHCP servers inside the VLAN.
func probeLink(parent string, vlan, n int) (string, func(), error) {
	p, err := netlink.LinkByName(parent)
	if err != nil {
		return "", nil, err
	}
	a := netlink.NewLinkAttrs()
	a.Name, a.ParentIndex = fmt.Sprintf("spudprobe%d", n), p.Attrs().Index
	l := &netlink.Vlan{LinkAttrs: a, VlanId: vlan}
	if old, err := netlink.LinkByName(a.Name); err == nil { // left by a crash
		_ = netlink.LinkDel(old)
	}
	if err := netlink.LinkAdd(l); err != nil {
		return "", nil, err
	}
	done := func() { _ = netlink.LinkDel(l) }
	if err := netlink.LinkSetUp(l); err != nil {
		done()
		return "", nil, err
	}
	return a.Name, done, nil
}
