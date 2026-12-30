package engine

import (
	"errors"
	"fmt"
	"net"
	"syscall"

	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// The connection in use is chosen with our own routing tables. The host's main table, which
// NetworkManager and others maintain, is never written, so removing our rules restores it.
const (
	tableActive = 8480 // default route of the connection in use
	tableLink   = 8481 // plus position: answers to connections that came in through that card
	maxLinks    = 8

	prioLink      = 5190 // plus position
	prioTailscale = 5200 // Tailscale sends its own packets to the main table at 5210
	prioActive    = 20000
)

func rule(prio, table int, mark, mask uint32) *netlink.Rule {
	r := netlink.NewRule()
	r.Family, r.Priority, r.Table = netlink.FAMILY_V4, prio, table
	if mask != 0 {
		r.Mark, r.Mask = mark, &mask
	}
	return r
}

// localOnly makes a rule use the main table for everything except its default route.
func localOnly(r *netlink.Rule) *netlink.Rule { r.SuppressPrefixlen = 0; return r }

func wantedRules(links int) []*netlink.Rule {
	const ts, tsMask = 0x80000, 0xff0000
	out := []*netlink.Rule{
		localOnly(rule(prioTailscale, unix.RT_TABLE_MAIN, ts, tsMask)), rule(prioTailscale+1, tableActive, ts, tsMask),
		localOnly(rule(prioActive, unix.RT_TABLE_MAIN, 0, 0)), rule(prioActive+1, tableActive, 0, 0),
	}
	if links > 1 {
		for i := range min(links, maxLinks) {
			out = append(out, rule(prioLink+i, tableLink+i, render.Mark(i), render.MarkMask))
		}
	}
	return out
}

func ours(r netlink.Rule) bool {
	return r.Table >= tableActive && r.Table < tableLink+maxLinks ||
		r.Table == unix.RT_TABLE_MAIN && (r.Priority == prioTailscale || r.Priority == prioActive)
}

func currentRules() (map[int]netlink.Rule, error) {
	l, err := netlink.RuleList(netlink.FAMILY_V4)
	if err != nil {
		return nil, fmt.Errorf("list routing rules: %w", err)
	}
	out := map[int]netlink.Rule{}
	for _, r := range l {
		if ours(r) {
			out[r.Priority] = r
		}
	}
	return out, nil
}

// wantedRoutes returns the routes for each of our tables.
func wantedRoutes(r render.Resolved) (map[int][]netlink.Route, error) {
	out := map[int][]netlink.Route{}
	for i, l := range r.Links {
		if i >= maxLinks {
			break
		}
		if l.Tunnel != nil { // a tunnel has no gateway: everything goes to its other end
			if link, err := netlink.LinkByName(l.Interface); err == nil && link.Attrs().Flags&net.FlagUp != 0 {
				t := tableLink + i
				out[t] = []netlink.Route{{LinkIndex: link.Attrs().Index, Dst: everything, Scope: netlink.SCOPE_LINK, Table: t, Protocol: unix.RTPROT_STATIC}}
			}
			continue
		}
		if l.Subnet == "" || l.Gateway == "" {
			continue
		}
		link, err := netlink.LinkByName(l.Interface)
		if err != nil {
			continue // unplugged a moment ago
		}
		if link.Attrs().RawFlags&unix.IFF_LOWER_UP == 0 {
			continue
		}
		_, own, err := net.ParseCIDR(l.Subnet)
		if err != nil {
			return nil, err
		}
		idx := link.Attrs().Index
		def := netlink.Route{LinkIndex: idx, Gw: net.ParseIP(l.Gateway), Flags: int(netlink.FLAG_ONLINK), Protocol: unix.RTPROT_STATIC}
		if len(r.Links) > 1 {
			t := tableLink + i
			d := def
			d.Table = t
			out[t] = []netlink.Route{{LinkIndex: idx, Dst: own, Scope: netlink.SCOPE_LINK, Table: t, Protocol: unix.RTPROT_STATIC}, d}
		}
		if l.Interface == r.Live.Active {
			def.Table = tableActive
			out[tableActive] = []netlink.Route{def}
		}
	}
	return out, nil
}

var everything = &net.IPNet{IP: net.IPv4zero.To4(), Mask: net.CIDRMask(0, 32)}

func dst(r netlink.Route) string {
	if r.Dst == nil {
		return "0.0.0.0/0"
	}
	return r.Dst.String()
}

func hasRoute(l []netlink.Route, w netlink.Route) bool {
	for _, r := range l {
		if r.LinkIndex == w.LinkIndex && dst(r) == dst(w) && (w.Gw == nil && r.Gw == nil || r.Gw.Equal(w.Gw)) {
			return true
		}
	}
	return false
}

func tableRoutes(t int) ([]netlink.Route, error) {
	l, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Table: t}, netlink.RT_FILTER_TABLE)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	return l, err
}

// route sends internet traffic through the connection in use. It changes only differences.
func (e *Engine) route(r render.Resolved) error {
	if !e.owned.Routes {
		e.owned.Routes = true
		if err := e.saveOwned(); err != nil {
			return err
		}
	}
	routes, err := wantedRoutes(r)
	if err != nil {
		return err
	}
	for t := tableActive; t < tableLink+maxLinks; t++ {
		have, err := tableRoutes(t)
		if err != nil {
			return fmt.Errorf("read routing table %d: %w", t, err)
		}
		for _, w := range routes[t] {
			if !hasRoute(have, w) {
				if err := netlink.RouteReplace(&w); err != nil {
					return fmt.Errorf("set the internet route: %w", err)
				}
			}
		}
		for _, h := range have {
			if !hasRoute(routes[t], h) {
				if err := netlink.RouteDel(&h); err != nil && !errors.Is(err, syscall.ESRCH) {
					return fmt.Errorf("remove an old internet route: %w", err)
				}
			}
		}
	}
	// Tables first, rules second: a rule must never point to a half-filled table.
	have, err := currentRules()
	if err != nil {
		return err
	}
	for _, w := range wantedRules(len(r.Links)) {
		if _, ok := have[w.Priority]; !ok {
			if err := netlink.RuleAdd(w); err != nil && !errors.Is(err, syscall.EEXIST) {
				return fmt.Errorf("add a routing rule: %w", err)
			}
		}
		delete(have, w.Priority)
	}
	return delRules(have)
}

func delRules(l map[int]netlink.Rule) error {
	for _, r := range l {
		if err := netlink.RuleDel(&r); err != nil && !errors.Is(err, syscall.ENOENT) {
			return fmt.Errorf("remove a routing rule: %w", err)
		}
	}
	return nil
}

func (e *Engine) unroute() error {
	if !e.owned.Routes {
		return nil
	}
	have, err := currentRules()
	if err != nil {
		return err
	}
	if err := delRules(have); err != nil {
		return err
	}
	for t := tableActive; t < tableLink+maxLinks; t++ {
		l, err := tableRoutes(t)
		if err != nil {
			return err
		}
		for _, r := range l {
			if err := netlink.RouteDel(&r); err != nil && !errors.Is(err, syscall.ESRCH) {
				return err
			}
		}
	}
	e.owned.Routes = false
	return nil
}

func (e *Engine) routeDrift(r render.Resolved) string {
	have, err := currentRules()
	if err != nil {
		return ""
	}
	want := wantedRules(len(r.Links))
	for _, w := range want {
		if _, ok := have[w.Priority]; !ok {
			return "a routing rule was removed by another program"
		}
	}
	routes, err := wantedRoutes(r)
	if err != nil {
		return ""
	}
	for t, l := range routes {
		cur, err := tableRoutes(t)
		if err != nil {
			return ""
		}
		for _, w := range l {
			if !hasRoute(cur, w) {
				return "the internet route changed"
			}
		}
	}
	return ""
}

// ActiveInterface returns the internet card in use: ours when managing, else the host's.
func ActiveInterface(rt render.Runtime, managed bool, ifs []netstate.Interface) string {
	best := ""
	metric := 0
	for _, i := range ifs {
		if i.Role != "wan" || !i.HasDefault || !i.Up {
			continue
		}
		if managed && i.Name == rt.Active {
			return i.Name
		}
		if best == "" || i.Metric < metric {
			best, metric = i.Name, i.Metric
		}
	}
	return best
}

// Live returns the current runtime state.
func (e *Engine) Live() render.Runtime {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.live
}
