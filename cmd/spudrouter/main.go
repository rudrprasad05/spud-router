// Command spudrouter turns a Linux host into a router, from inside a container.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spud/router/internal/api"
	"github.com/spud/router/internal/auth"
	"github.com/spud/router/internal/config"
	"github.com/spud/router/internal/devices"
	"github.com/spud/router/internal/engine"
	"github.com/spud/router/internal/events"
	"github.com/spud/router/internal/monitor"
	"github.com/spud/router/internal/netstate"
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
	case "reset-password":
		if err = os.Remove(filepath.Join(*data, "auth.json")); err == nil {
			fmt.Println("Password removed. Restart the container, then read the new setup code from its log.")
		}
	default:
		err = fmt.Errorf("unknown command %q (serve, version, health, reset-password)", flag.Arg(0))
	}
	if err != nil {
		log.Fatal(err)
	}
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
		return fmt.Errorf("health: %s", r.Status)
	}
	return nil
}

func serve(listen, data string) error {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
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
	mon := monitor.New(tick)
	eng.Start()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go watch(ctx, eng, reg, mon, ev)
	go probe(ctx, eng, mon)
	go every(ctx, time.Minute, func() { reg.ResolveNames(ctx) })

	hosts := []string{}
	for _, h := range strings.Split(os.Getenv("SPUDROUTER_HOSTS"), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			hosts = append(hosts, h)
		}
	}
	s := &api.Server{Version: version, Started: time.Now(), Engine: eng, Devices: reg, Monitor: mon, Auth: a, Log: ev, Hosts: hosts}
	srv := &http.Server{Addr: listen, Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	if c := a.SetupCode(); c != "" {
		log.Printf("Setup code: %s", c)
	}
	log.Printf("spudrouter %s, panel on %s, mode %s", version, listen, eng.Active().Mode)
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err = <-errc:
	case <-ctx.Done():
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}
	eng.Stop()
	if e := reg.Save(); e != nil {
		log.Printf("save devices: %v", e)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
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
func watch(ctx context.Context, eng *engine.Engine, reg *devices.Registry, mon *monitor.Monitor, ev *events.Log) {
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
					reg.Count(up, down, now)
				}
			}
		}
		if changed || n%8 == 0 {
			eng.Reconcile()
		}
		if n%150 == 0 {
			if err := reg.Save(); err != nil {
				log.Printf("save devices: %v", err)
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

func probe(ctx context.Context, eng *engine.Engine, mon *monitor.Monitor) {
	target := env("SPUDROUTER_PING", "1.1.1.1")
	if target == "off" {
		return
	}
	every(ctx, 10*time.Second, func() {
		ifs, err := netstate.List(eng.Active())
		if err != nil {
			return
		}
		for _, i := range ifs {
			if i.Role == config.RoleWAN && i.Up && len(i.Addresses) > 0 {
				mon.Probe(i.Name, target)
			}
		}
	})
}
