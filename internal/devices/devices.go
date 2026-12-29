// Package devices keeps the list of everything seen on the home side: found through the
// kernel's neighbour table and DHCP leases, without any agent on the device.
package devices

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/monitor"
	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/oui"
	"github.com/vishvananda/netlink"
)

const (
	onlineFor = 3 * time.Minute
	probeIdle = 60 * time.Second
	// A card holding this many addresses is a Wi-Fi repeater hiding the devices behind it.
	repeaterAt = 3
	maxDevices = 4096
	// After this long with fewer addresses it was no repeater, only a device that changed them.
	repeaterFor = 24 * time.Hour
	forgetAfter = 90 * 24 * time.Hour // devices without a name
)

type Device struct {
	ID         string   `json:"id"` // MAC, or "ip:<address>" behind a repeater
	MAC        string   `json:"mac"`
	IPs        []string `json:"ips"`
	Name       string   `json:"name"` // set by the owner
	Host       string   `json:"host"` // reported by the device
	Vendor     string   `json:"vendor"`
	Interface  string   `json:"interface"`
	Randomized bool     `json:"randomized"`
	Repeater   bool     `json:"repeater"`
	RepeaterAt int64    `json:"repeaterAt"` // when it last held several addresses
	Single     bool     `json:"single"`     // the owner says: one device with many addresses
	Via        string   `json:"via"`        // MAC of the repeater in front of it
	FirstSeen  int64    `json:"firstSeen"`
	LastSeen   int64    `json:"lastSeen"`
	Known      bool     `json:"known"` // acknowledged by the owner
	Online     bool     `json:"online"`
	Up         uint64   `json:"up"` // bytes since first counted
	Down       uint64   `json:"down"`
	UpRate     float64  `json:"upRate"`
	DownRate   float64  `json:"downRate"`
}

type Registry struct {
	mu     sync.Mutex
	path   string
	leases string
	log    *events.Log
	m      map[string]*Device
	probed map[string]time.Time
	names  map[string]lookup
	last   map[string]uint64 // previous counter values by direction+ip
	lastAt time.Time
	quiet  bool // the first inventory is not news
}

type lookup struct {
	name string
	at   time.Time
}

func Open(dir string, log *events.Log) (*Registry, error) {
	r := &Registry{path: filepath.Join(dir, "devices.json"), leases: filepath.Join(dir, "dnsmasq", "leases"), log: log,
		m: map[string]*Device{}, probed: map[string]time.Time{}, names: map[string]lookup{}, last: map[string]uint64{}}
	b, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		r.quiet = true
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	var l []*Device
	if err := json.Unmarshal(b, &l); err != nil {
		// Losing names is bad, but no reason to leave the house without internet.
		events.SetAside(r.path)
		log.Add("error", "device", "The device list was damaged and starts empty. The old file is kept beside it.")
		return r, nil
	}
	for _, d := range l {
		r.m[d.ID] = d
	}
	return r, nil
}

func (r *Registry) Save() error {
	r.mu.Lock()
	l := r.list()
	r.mu.Unlock()
	return events.WriteJSON(r.path, l)
}

type neighbor struct {
	mac, iface string
	ip         netip.Addr
	confirmed  bool // the kernel has proof the device answered
	stale      bool
}

// watched returns home-side interfaces: everything a person's device can be behind.
func watched(ifs []netstate.Interface, c config.Config) map[int]netstate.Interface {
	out := map[int]netstate.Interface{}
	role := map[string]string{}
	for _, i := range ifs {
		if i.Physical() {
			role[i.MAC] = i.Role
		}
	}
	for _, i := range ifs {
		switch i.Kind {
		case "ethernet", "wifi", "bond", "bridge":
			if i.Role == config.RoleLAN {
				out[i.Index] = i
			}
		case "vlan":
			// Shares its parent's hardware address, so it shares the role.
			if r := role[i.MAC]; r != config.RoleWAN && r != config.RoleIgnore && len(i.Addresses) > 0 {
				out[i.Index] = i
			}
		}
	}
	return out
}

func neighbors(w map[int]netstate.Interface) ([]neighbor, error) {
	list, err := netlink.NeighList(0, netlink.FAMILY_V4)
	if err != nil {
		return nil, err
	}
	var out []neighbor
	for _, n := range list {
		i, ok := w[n.LinkIndex]
		ip, valid := netip.AddrFromSlice(n.IP.To4())
		if !ok || !valid || len(n.HardwareAddr) != 6 || n.HardwareAddr[0]&1 != 0 {
			continue
		}
		if n.State&(netlink.NUD_FAILED|netlink.NUD_INCOMPLETE|netlink.NUD_NOARP) != 0 {
			continue
		}
		out = append(out, neighbor{n.HardwareAddr.String(), i.Name, ip,
			n.State&netlink.NUD_REACHABLE != 0, n.State&netlink.NUD_STALE != 0})
	}
	return out, nil
}

func (r *Registry) leaseNames() map[string]string {
	out := map[string]string{}
	b, _ := os.ReadFile(r.leases)
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 4 && f[3] != "*" {
			out[f[2]] = f[3]
		}
	}
	return out
}

// Refresh merges the current neighbour table into the registry.
func (r *Registry) Refresh(ifs []netstate.Interface, c config.Config) error {
	ns, err := neighbors(watched(ifs, c))
	if err != nil {
		return err
	}
	leases := r.leaseNames()
	for _, v := range c.Reservations {
		if v.Name != "" {
			leases[v.IP] = v.Name
		}
	}
	r.mu.Lock()
	r.merge(ns, leases, time.Now())
	var probe []netip.Addr
	for _, n := range ns {
		if n.stale && time.Since(r.probed[n.ip.String()]) > probeIdle {
			r.probed[n.ip.String()] = time.Now()
			probe = append(probe, n.ip)
		}
	}
	r.mu.Unlock()
	for _, ip := range probe {
		Touch(ip)
	}
	return nil
}

func (r *Registry) merge(ns []neighbor, leases map[string]string, now time.Time) {
	count := map[string]int{}
	for _, n := range ns {
		count[n.mac]++
	}
	current := map[string][]string{}
	for _, n := range ns {
		id, via := n.mac, ""
		rep := count[n.mac] >= repeaterAt
		if d := r.m[n.mac]; d != nil {
			// Stays one for a day while its clients come and go.
			if rep {
				d.RepeaterAt = now.Unix()
			}
			if d.Repeater && d.RepeaterAt == 0 {
				d.RepeaterAt = now.Unix()
			}
			rep = !d.Single && (rep || d.Repeater && now.Sub(time.Unix(d.RepeaterAt, 0)) < repeaterFor)
			if d.Repeater && !rep {
				r.single(d)
			}
		}
		if rep {
			// Which of the addresses is the repeater itself cannot be known, so each is a device.
			if d := r.device(n.mac, n, now); d != nil {
				d.Repeater = true
				if count[n.mac] >= repeaterAt {
					d.RepeaterAt = now.Unix()
				}
				if n.confirmed {
					d.LastSeen = now.Unix()
				}
			}
			id, via = "ip:"+n.ip.String(), n.mac
		}
		d := r.device(id, n, now)
		if d == nil {
			continue
		}
		d.Via, d.Interface = via, n.iface
		if n.confirmed {
			d.LastSeen = now.Unix()
		}
		current[id] = append(current[id], n.ip.String())
		if h := leases[n.ip.String()]; h != "" {
			d.Host = h
		} else if h := r.names[n.ip.String()]; h.name != "" {
			d.Host = h.name
		}
	}
	for id, ips := range current {
		sort.Strings(ips)
		r.m[id].IPs = ips
	}
	for _, d := range r.m {
		if d.Repeater {
			d.IPs = []string{}
		}
	}
	if len(ns) > 0 {
		r.quiet = false
	}
	for id, d := range r.m {
		if d.Name == "" && now.Sub(time.Unix(max(d.LastSeen, d.FirstSeen), 0)) > forgetAfter {
			delete(r.m, id)
		}
	}
	for ip, t := range r.probed {
		if now.Sub(t) > time.Hour {
			delete(r.probed, ip)
		}
	}
	for ip, l := range r.names {
		if now.Sub(l.at) > 24*time.Hour {
			delete(r.names, ip)
		}
	}
}

// single turns a supposed repeater back into one device.
func (r *Registry) single(d *Device) {
	d.Repeater = false
	for id, o := range r.m {
		if o.Via == d.MAC && o.Name == "" {
			delete(r.m, id)
		}
	}
}

// evict makes room by dropping the device that was away longest, never one with a name.
func (r *Registry) evict(now time.Time) bool {
	var old *Device
	for _, d := range r.m {
		if d.Name == "" && (old == nil || d.LastSeen < old.LastSeen) {
			old = d
		}
	}
	if old == nil || now.Sub(time.Unix(old.LastSeen, 0)) < onlineFor {
		return false
	}
	delete(r.m, old.ID)
	return true
}

func (r *Registry) device(id string, n neighbor, now time.Time) *Device {
	d := r.m[id]
	if d == nil {
		if len(r.m) >= maxDevices && !r.evict(now) {
			return nil
		}
		d = &Device{ID: id, MAC: n.mac, IPs: []string{}, FirstSeen: now.Unix(), Interface: n.iface, Known: r.quiet,
			Vendor: oui.Vendor(n.mac), Randomized: oui.Randomized(n.mac)}
		r.m[id] = d
		if !r.quiet {
			r.log.Add("info", "device", "New device: "+strings.TrimSpace(d.Vendor+" "+n.ip.String())+" ("+n.mac+")")
		}
	}
	return d
}

// Touch sends one empty datagram to the discard port. The kernel must resolve the address
// first, which refreshes the neighbour table and needs no privileges.
func Touch(ip netip.Addr) {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip.AsSlice(), Port: 9})
	if err != nil {
		return
	}
	_, _ = c.Write([]byte{0})
	c.Close()
}

// Scan touches every address of the home networks, up to /22 each.
func Scan(ctx context.Context, ifs []netstate.Interface, c config.Config) int {
	n := 0
	for _, i := range watched(ifs, c) {
		for _, p := range i.Prefixes() {
			if p.Bits() < 22 {
				continue
			}
			for a := p.Masked().Addr().Next(); config.Host(p, a); a = a.Next() {
				if ctx.Err() != nil {
					return n
				}
				Touch(a)
				if n++; n%32 == 0 {
					time.Sleep(20 * time.Millisecond) // small ARP queues drop bursts
				}
			}
		}
	}
	return n
}

// ResolveNames asks DNS for the names of devices without one. Call it outside hot paths.
func (r *Registry) ResolveNames(ctx context.Context) {
	r.mu.Lock()
	var ask []string
	for _, d := range r.m {
		for _, ip := range d.IPs {
			if time.Since(r.names[ip].at) > 10*time.Minute {
				ask = append(ask, ip)
			}
		}
	}
	r.mu.Unlock()
	for _, ip := range ask {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		ns, _ := net.DefaultResolver.LookupAddr(c, ip)
		cancel()
		l := lookup{at: time.Now()}
		if len(ns) > 0 {
			l.name, _, _ = strings.Cut(ns[0], ".")
		}
		r.mu.Lock()
		r.names[ip] = l
		r.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
	}
}

// Moved is what a device sent and received through one internet card since the last count.
type Moved struct {
	Device, Card string
	Up, Down     uint64
}

// Count adds kernel byte counters. A counter that went down was reset, not reversed.
func (r *Registry) Count(up, down map[monitor.Flow]uint64, now time.Time) []Moved {
	r.mu.Lock()
	defer r.mu.Unlock()
	dt := now.Sub(r.lastAt).Seconds()
	first := r.lastAt.IsZero()
	r.lastAt = now
	owner := map[string]*Device{}
	for _, d := range r.m {
		d.UpRate, d.DownRate = 0, 0
		for _, ip := range d.IPs {
			// An address may still be listed for a device that left. The newest one has it.
			if o := owner[ip]; o == nil || o.LastSeen < d.LastSeen {
				owner[ip] = d
			}
		}
	}
	last := make(map[string]uint64, len(up)+len(down))
	defer func() { r.last = last }() // addresses that went quiet are forgotten here as well
	delta := func(dir string, f monitor.Flow, v uint64) uint64 {
		k := dir + f.Card + " " + f.IP
		old, ok := r.last[k]
		last[k] = v
		if first {
			return 0
		}
		if !ok || v < old {
			return v
		}
		return v - old
	}
	sum := map[[2]string]*Moved{}
	add := func(f monitor.Flow, u, dn uint64) {
		d := owner[f.IP]
		if u+dn == 0 || d == nil {
			return
		}
		d.Up += u
		d.Down += dn
		if dt > 0 {
			d.UpRate += float64(u) / dt
			d.DownRate += float64(dn) / dt
		}
		k := [2]string{d.ID, f.Card}
		if sum[k] == nil {
			sum[k] = &Moved{Device: d.ID, Card: f.Card}
		}
		sum[k].Up += u
		sum[k].Down += dn
	}
	for f, v := range up {
		add(f, delta("u", f, v), 0)
	}
	for f, v := range down {
		add(f, 0, delta("d", f, v))
	}
	out := make([]Moved, 0, len(sum))
	for _, m := range sum {
		out = append(out, *m)
	}
	return out
}

// Addresses returns the current addresses of one device. For a repeater these are the
// addresses of everything behind it, so a limit set earlier keeps working.
func (r *Registry) Addresses(id string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.m[id]
	if d == nil {
		return nil
	}
	out := append([]string{}, d.IPs...)
	if d.Repeater {
		for _, o := range r.m {
			if o.Via == d.MAC {
				out = append(out, o.IPs...)
			}
		}
		sort.Strings(out)
	}
	return out
}

// Known returns the hardware addresses the owner has accepted.
func (r *Registry) Known() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []string{}
	for _, d := range r.m {
		if d.Known && d.Via == "" && d.MAC != "" {
			out = append(out, d.MAC)
		}
	}
	sort.Strings(out)
	return out
}

// Accept marks devices as known, or all of them without ids.
func (r *Registry) Accept(ids []string, known bool) error {
	r.mu.Lock()
	for _, d := range r.m {
		if len(ids) == 0 || slices.Contains(ids, d.ID) {
			d.Known = known
		}
	}
	r.mu.Unlock()
	return r.Save()
}

// Names returns the names the owner gave.
func (r *Registry) Names() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]string{}
	for id, d := range r.m {
		if d.Name != "" {
			out[id] = d.Name
		}
	}
	return out
}

func (r *Registry) list() []Device {
	out := make([]Device, 0, len(r.m))
	cut := time.Now().Add(-onlineFor).Unix()
	for _, d := range r.m {
		c := *d
		c.IPs = append([]string{}, d.IPs...)
		c.Online = d.LastSeen >= cut
		out = append(out, c)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

func (r *Registry) List() []Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.list()
}

var ErrUnknown = errors.New("no such device")

// Update sets the owner's name for a device and marks it as known.
func (r *Registry) Update(id, name string, single *bool) error {
	r.mu.Lock()
	d := r.m[id]
	if d == nil {
		r.mu.Unlock()
		return ErrUnknown
	}
	d.Name, d.Known = name, true
	if single != nil {
		if d.Single = *single; d.Single && d.Repeater {
			r.single(d)
		}
	}
	r.mu.Unlock()
	return r.Save()
}

func (r *Registry) Forget(id string) error {
	r.mu.Lock()
	if r.m[id] == nil {
		r.mu.Unlock()
		return ErrUnknown
	}
	delete(r.m, id)
	r.mu.Unlock()
	return r.Save()
}
