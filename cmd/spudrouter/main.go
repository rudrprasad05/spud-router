// Command spudrouter turns a Linux host into a router, from inside a container.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rudrprasad05/spud-router/internal/api"
	"github.com/rudrprasad05/spud-router/internal/auth"
	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/ddns"
	"github.com/rudrprasad05/spud-router/internal/devices"
	"github.com/rudrprasad05/spud-router/internal/engine"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/exposure"
	"github.com/rudrprasad05/spud-router/internal/listener"
	"github.com/rudrprasad05/spud-router/internal/monitor"
	"github.com/rudrprasad05/spud-router/internal/names"
	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/notify"
	"github.com/rudrprasad05/spud-router/internal/portmap"
	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/rudrprasad05/spud-router/internal/shield"
	"github.com/rudrprasad05/spud-router/internal/usage"
	"github.com/rudrprasad05/spud-router/internal/wan"
	"golang.org/x/sys/unix"
)

var version = "dev"

const tick = 2 * time.Second

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	listen := flag.String("listen", env("SPUDROUTER_LISTEN", ":8480"), "panel address")
	data := flag.String("data", env("SPUDROUTER_DATA", "/data"), "state directory")
	flag.Parse()
	var err error
	switch flag.Arg(0) {
	case "", "serve":
		err = serve(*listen, *data)
	case "version":
		fmt.Println(version)
	case "health":
		err = health(*listen)
	case "release":
		if err = release(*data); err == nil {
			fmt.Println("Back in observe mode. Nothing of spudrouter is left in the host's network.")
		}
	case "reset-password":
		if err = os.Remove(filepath.Join(*data, "auth.json")); err == nil {
			fmt.Println("Password removed. Restart the container, then read the new setup code from its log.")
		}
	default:
		err = fmt.Errorf("unknown command %q (serve, version, health, release, reset-password)", flag.Arg(0))
	}
	if err != nil {
		log.Fatal(err)
	}
}

// lock makes sure that only one process at a time changes the host for this state directory.
func lock(data string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(data, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func release(data string) error {
	unlock, err := lock(data)
	if err != nil {
		return errors.New("spudrouter is running; stop its container first, or switch to observe mode in the panel")
	}
	defer unlock()
	eng, err := engine.Open(data, events.Open(data))
	if err != nil {
		return err
	}
	return eng.Release()
}

func health(listen string) error {
	c := http.Client{Timeout: 3 * time.Second}
	host := listen
	if strings.HasPrefix(host, ":") {
		host = "127.0.0.1" + host
	}
	r, err := c.Get("http://" + host + "/healthz")
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		why, _ := io.ReadAll(io.LimitReader(r.Body, 500))
		return errors.New(strings.TrimSpace(string(why)))
	}
	return nil
}

func serve(listen, data string) error {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	unlock, err := lock(data)
	if err != nil {
		return fmt.Errorf("another spudrouter already uses %s: %w", data, err)
	}
	defer unlock()
	ev := events.Open(data)
	a, err := auth.Open(data)
	if err != nil {
		return err
	}
	eng, err := engine.Open(data, ev)
	if err != nil {
		return err
	}
	if w, err := time.ParseDuration(os.Getenv("SPUDROUTER_WINDOW")); err == nil && w >= 5*time.Second {
		eng.Window = w
	}
	reg, err := devices.Open(data, ev)
	if err != nil {
		return err
	}
	use, err := usage.Open(data)
	if err != nil {
		return err
	}
	mon := monitor.Open(data, tick)
	links := wan.New(data)
	links.Settings, links.Engine, links.Monitor, links.Usage, links.Log, links.Devices = checks(), eng, mon, use, ev, reg.Addresses
	links.Known = reg.Known
	eng.Addresses, eng.Known = reg.Addresses, reg.Known
	eng.Waiting = func() (n int) {
		for _, d := range reg.List() {
			if !d.Known && d.Via == "" && d.Online {
				n++
			}
		}
		return n
	}
	tell, public, filter := notify.Open(data), ddns.Open(data, ev), names.NewFilter(data)
	ev.Tell, links.Switched = tell.Add, public.Kick
	eng.Filter = filter.Current
	shield.Zones = env("SPUDROUTER_ZONES", shield.Zones)
	lists, ports := shield.Open(data), portmap.Open(data, ev)
	eng.Shield, eng.Ports = lists.File(), ports.Ports
	ports.Apply, ports.External = eng.RefreshPorts, func() netip.Addr { return address(eng) }
	ports.Taken = func(proto string, port int) bool { return taken(eng.Active(), proto, port) }
	eng.Start()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go watch(ctx, eng, reg, mon, use, links, ev)
	go links.Run(ctx)
	go tell.Run(ctx)
	go public.Run(ctx)
	go filter.Run(ctx, func() config.Filter {
		if c := eng.Active(); c.Mode == config.ModeManaged && c.DNS.Mode == config.ServiceBuiltin {
			return c.DNS.Filter
		}
		return config.Filter{}
	}, eng.RefreshNames)
	go every(ctx, time.Minute, func() { reg.ResolveNames(ctx) })
	go every(ctx, time.Minute, func() { eng.RefreshTunnels(ctx) })
	go every(ctx, 3*time.Second, func() { ports.Set(asking(eng)) })
	go lists.Run(ctx, func() config.Shield {
		if c := eng.Active(); c.Mode == config.ModeManaged {
			return c.Shield
		}
		return config.Shield{}
	}, eng.RefreshShield)

	hosts := []string{}
	for _, h := range strings.Split(os.Getenv("SPUDROUTER_HOSTS"), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			hosts = append(hosts, h)
		}
	}
	s := &api.Server{Version: version, Started: time.Now(), Engine: eng, Devices: reg, Monitor: mon, Auth: a, Log: ev, Hosts: hosts, WAN: links, Usage: use, Notify: tell, DDNS: public, Filter: filter, Shield: lists, Ports: ports, Data: data, OnlyTLS: env("SPUDROUTER_HTTPS", "") == "require"}
	srv := &http.Server{Addr: listen, Handler: s.Handler(), ConnContext: listener.Context, ErrorLog: log.New(io.Discard, "", 0), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	if c := a.SetupCode(); c != "" {
		log.Printf("Setup code: %s", c)
	}
	log.Printf("spudrouter %s, panel on %s, mode %s", version, listen, eng.Active().Mode)
	errc := make(chan error, 1)
	tlsConf, err := listener.Certificates(data, hosts)
	if err != nil {
		return err
	}
	ln, err := listener.Listen(listen, tlsConf)
	if err != nil {
		return err
	}
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err = <-errc:
	case <-ctx.Done():
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}
	eng.Stop()
	if e := errors.Join(reg.Save(), use.Save()); e != nil {
		log.Printf("save: %v", e)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// asking lists the networks whose devices may open ports for themselves.
func asking(eng *engine.Engine) (out []portmap.Network) {
	c := eng.Active()
	if c.Mode != config.ModeManaged {
		return nil
	}
	for _, l := range eng.Links() {
		if l.AutoPorts {
			out = append(out, portmap.Network{Link: l.Link, Prefix: l.Prefix()})
		}
	}
	return out
}

// taken reports whether the owner, a container or a program on this router uses a port.
func taken(c config.Config, proto string, port int) bool {
	for _, f := range c.Forwards {
		if !f.Off && slices.Contains(config.Protos(f.Proto), proto) && port >= f.Port && port <= max(f.Port, f.PortEnd) {
			return true
		}
	}
	for _, o := range c.Open() {
		if o.Proto == proto && o.Port == port {
			return true
		}
	}
	nat, _ := exec.Command("nft", "list", "table", "ip", "nat").Output()
	return slices.ContainsFunc(append(exposure.Containers(string(nat)), exposure.Listening()...), func(p exposure.Port) bool { return p.Proto == proto && p.Port == port })
}

// address is this router's address on the connection in use.
func address(eng *engine.Engine) netip.Addr {
	ifs, err := netstate.List(eng.Active())
	if err != nil {
		return netip.Addr{}
	}
	for _, i := range ifs {
		if p := i.Prefixes(); i.Name == eng.Live().Active && len(p) > 0 {
			return p[0].Addr()
		}
	}
	return netip.Addr{}
}

func every(ctx context.Context, d time.Duration, f func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		f()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// watch follows cards, traffic and devices, and repairs drift.
func watch(ctx context.Context, eng *engine.Engine, reg *devices.Registry, mon *monitor.Monitor, use *usage.Store, links *wan.Manager, ev *events.Log) {
	var known map[string]netstate.Interface
	n, failing := 0, false
	every(ctx, tick, func() {
		n++
		c := eng.Active()
		ifs, err := netstate.List(c)
		if err != nil {
			if !failing {
				log.Printf("read network state: %v", err)
			}
			failing = true
			return
		}
		failing = false
		now := time.Now()
		mon.Sample(ifs, now)
		changed := cards(&known, ifs, c, ev)
		if n%3 == 1 {
			if err := reg.Refresh(ifs, c); err != nil {
				log.Printf("read devices: %v", err)
			}
			if c.Mode == config.ModeManaged {
				if up, down, ok := monitor.Counters(ctx); ok {
					macs, loc := map[string]string{}, c.Location()
					for _, i := range ifs {
						macs[i.Name] = i.MAC
					}
					for _, v := range reg.Count(up, down, now) {
						card := macs[v.Card]
						if strings.HasPrefix(v.Card, render.TunnelPrefix) { // it leaves through the connection in use
							card = macs[eng.Live().Active]
						}
						use.Device(card, v.Device, usage.Bytes{Down: v.Down, Up: v.Up}, loc)
					}
				}
			}
		}
		if changed {
			links.Kick()
		}
		if changed || n%8 == 0 {
			eng.Reconcile(changed)
		}
		if n%30 == 0 {
			if err := errors.Join(reg.Save(), use.Save()); err != nil {
				log.Printf("save: %v", err)
			}
		}
	})
}

// cards reports network cards that were plugged in, removed, or changed link.
func cards(known *map[string]netstate.Interface, ifs []netstate.Interface, c config.Config, ev *events.Log) bool {
	cur := map[string]netstate.Interface{}
	for _, i := range ifs {
		if i.Physical() {
			cur[i.MAC] = i
		}
	}
	old := *known
	*known = cur
	if old == nil {
		return false
	}
	changed := false
	for mac, i := range cur {
		o, ok := old[mac]
		switch {
		case !ok && c.Interfaces[mac] != "":
			ev.Add("info", "card", "Network card "+i.Name+" is back.")
		case !ok:
			ev.Add("warning", "card", "New network card: "+i.Name+" ("+mac+"). Give it a role under Interfaces.")
		case o.Up != i.Up && i.Up:
			ev.Add("info", "card", i.Name+" is connected.")
		case o.Up != i.Up:
			ev.Add("warning", "card", i.Name+" lost its connection.")
		}
		changed = changed || !ok || o.Up != i.Up || o.Name != i.Name
	}
	for mac, i := range old {
		if _, ok := cur[mac]; !ok {
			ev.Add("warning", "card", "Network card "+i.Name+" was removed.")
			changed = true
		}
	}
	return changed
}

// checks reads what the internet checks talk to. "off" disables one of them.
func checks() wan.Settings {
	s := wan.Defaults()
	list := func(key string, def []string) []string {
		switch v := os.Getenv(key); v {
		case "":
			return def
		case "off":
			return nil
		default:
			return strings.Split(v, ",")
		}
	}
	s.Ping, s.Check = list("SPUDROUTER_PING", s.Ping), list("SPUDROUTER_CHECK", s.Check)
	s.Down, s.Up = env("SPUDROUTER_SPEED_DOWN", s.Down), env("SPUDROUTER_SPEED_UP", s.Up)
	return s
}
