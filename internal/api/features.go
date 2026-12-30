package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rudrprasad05/spud-router/internal/auth"
	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/ddns"
	"github.com/rudrprasad05/spud-router/internal/engine"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/exposure"
	"github.com/rudrprasad05/spud-router/internal/flows"
	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/notify"
	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/rudrprasad05/spud-router/internal/tools"
)

const (
	captureLimit = 50 << 20
	captureTime  = 60
)

// ownerOnly names what no API key may touch: secrets, sign-in, and other people's traffic.
func ownerOnly(path string) bool {
	return slices.Contains([]string{"/api/keys", "/api/password", "/api/second", "/api/second/new", "/api/viewer", "/api/update", "/api/logout", "/api/notify", "/api/ddns", "/api/vpn/keys", "/api/vpn/import", "/api/tools/capture", "/api/connections"}, path) ||
		strings.HasPrefix(path, "/api/keys/") || strings.HasPrefix(path, "/api/notify/")
}

// When updates may be installed: "any", "manual", or the hour at which a window of two hours
// starts. The updater on the host reads this file and the one that asks for an update now.
var whenRE = regexp.MustCompile(`^(any|manual|[0-9]|1[0-9]|2[0-3])$`)

func (s *Server) when() string {
	b, _ := os.ReadFile(filepath.Join(s.Data, "update.when"))
	if w := strings.TrimSpace(string(b)); whenRE.MatchString(w) {
		return w
	}
	return "any"
}

func (s *Server) asked() bool {
	_, err := os.Stat(filepath.Join(s.Data, "update.now"))
	return err == nil
}

var countRE = regexp.MustCompile(`counter shield_(in|out) \{\s*packets (\d+)`)

// counted returns how many packets the address lists stopped since the rules were loaded.
func counted(ctx context.Context) (in, out int) {
	b, err := exec.CommandContext(ctx, "nft", "list", "counters", "table", "inet", render.Table).Output()
	if err != nil {
		return 0, 0
	}
	for _, m := range countRE.FindAllStringSubmatch(string(b), -1) {
		n, _ := strconv.Atoi(m[2])
		if m[1] == "in" {
			in = n
		} else {
			out = n
		}
	}
	return in, out
}

func (s *Server) features(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pauses", func(w http.ResponseWriter, _ *http.Request) { s.pauses(w) })
	mux.HandleFunc("POST /api/pause", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Target  string
			Minutes int // 0 is until resumed
			Resume  bool
		}
		if !body(w, r, &b) {
			return
		}
		c := s.Engine.Active()
		if !c.ValidTarget(b.Target) || b.Minutes < 0 || b.Minutes > 7*24*60 {
			fail(w, 400, "Choose a device or network, and at most a week.")
			return
		}
		if c.Mode != config.ModeManaged {
			fail(w, 409, "Take over routing first. While it only watches, spudrouter cannot pause anything.")
			return
		}
		until := int64(0)
		if b.Minutes > 0 {
			until = time.Now().Add(time.Duration(b.Minutes) * time.Minute).Unix()
		}
		if err := s.WAN.Pause(b.Target, until, !b.Resume); err != nil {
			fail(w, 500, err.Error())
			return
		}
		s.pauses(w)
	})
	mux.HandleFunc("POST /api/devices/accept", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			IDs   []string
			All   bool
			Known bool
		}
		if !body(w, r, &b) {
			return
		}
		if b.All == (len(b.IDs) > 0) {
			fail(w, 400, "Name the devices, or choose all of them.")
			return
		}
		err := s.Devices.Accept(b.IDs, b.Known)
		s.WAN.Refresh()
		s.device(w, err)
	})
	mux.HandleFunc("GET /api/exposure", func(w http.ResponseWriter, r *http.Request) {
		c := s.Engine.Active()
		nat, _ := exec.CommandContext(r.Context(), "nft", "list", "table", "ip", "nat").Output()
		ports := exposure.Report(c, exposure.Containers(string(nat)), exposure.Listening())
		for _, g := range s.Ports.List() {
			ports = append(ports, exposure.Port{Proto: g.Proto, Port: g.Port, Last: g.Port, Kind: "device", To: fmt.Sprintf("%s:%d", g.IP, g.ToPort), Name: g.Name, Open: true})
		}
		out := map[string]any{"ports": ports, "readable": netstate.CanManage(), "shared": ""}
		if ifs, err := netstate.List(c); err == nil {
			for _, st := range s.WAN.Status() {
				for _, i := range ifs {
					if !st.Active || i.Name != st.Interface {
						continue
					}
					for _, p := range i.Prefixes() {
						if a := p.Addr(); a.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a) {
							out["shared"] = st.Name // another router stands in front, so nothing gets in by itself
						}
					}
				}
			}
		}
		reply(w, 200, out)
	})

	mux.HandleFunc("POST /api/ports/close", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Proto string
			Port  int
		}
		if body(w, r, &b) {
			reply(w, 200, map[string]bool{"closed": s.Ports.Close(b.Proto, b.Port)})
		}
	})
	mux.HandleFunc("GET /api/shield", func(w http.ResponseWriter, r *http.Request) {
		in, out := counted(r.Context())
		reply(w, 200, map[string]any{"lists": s.Shield.State(s.Engine.Active().Shield), "in": in, "out": out})
	})
	mux.HandleFunc("GET /api/connections", func(w http.ResponseWriter, r *http.Request) {
		ips := s.Devices.Addresses(r.URL.Query().Get("device"))
		if len(ips) == 0 {
			reply(w, 200, []flows.Flow{})
			return
		}
		l, err := flows.List(ips)
		if err != nil {
			fail(w, 409, "The connections can only be read while this router manages the network.")
			return
		}
		s.names.Fill(r.Context(), l, 1200*time.Millisecond)
		reply(w, 200, l)
	})
	mux.HandleFunc("GET /api/filter", func(w http.ResponseWriter, _ *http.Request) {
		n, l := s.Filter.State(s.Engine.Active().DNS.Filter)
		reply(w, 200, map[string]any{"names": n, "lists": l})
	})
	mux.HandleFunc("GET /api/vpn", func(w http.ResponseWriter, r *http.Request) {
		key, err := s.Engine.VPNPublicKey()
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		reply(w, 200, map[string]any{"key": key, "devices": s.Engine.Remotes(r.Context()), "tunnels": s.Engine.Tunnels(r.Context())})
	})
	mux.HandleFunc("POST /api/vpn/import", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ File string }
		if !body(w, r, &b) {
			return
		}
		t, err := s.Engine.ImportTunnel(b.File)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, 200, t)
	})
	// The private half goes to the panel once, for the device's settings, and is not kept.
	mux.HandleFunc("POST /api/vpn/keys", func(w http.ResponseWriter, _ *http.Request) {
		private, public, err := engine.NewKeys()
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		reply(w, 200, map[string]string{"private": private, "public": public})
	})
	mux.HandleFunc("GET /api/second", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, s.Auth.Second()) })
	mux.HandleFunc("POST /api/second/new", func(w http.ResponseWriter, r *http.Request) {
		secret, link := auth.NewSecret(r.Host)
		reply(w, 200, map[string]string{"secret": secret, "link": link})
	})
	second := func(w http.ResponseWriter, err error, text string) {
		if err != nil {
			m := err.Error()
			fail(w, 400, strings.ToUpper(m[:1])+m[1:]+".")
			return
		}
		s.Log.Add("info", "security", text)
		reply(w, 200, s.Auth.Second())
	}
	mux.HandleFunc("POST /api/second", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Off                    bool
			Secret, Code, Password string
		}
		if !body(w, r, &b) {
			return
		}
		if b.Off {
			second(w, s.Auth.DisableApp(remote(r).String(), b.Password, b.Code), "Signing in needs only the password again.")
			return
		}
		second(w, s.Auth.EnableApp(b.Secret, b.Code), "Signing in needs a code from an authenticator app now.")
	})
	mux.HandleFunc("POST /api/viewer", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Password string }
		if body(w, r, &b) {
			second(w, s.Auth.SetViewer(b.Password), map[bool]string{true: "The password for looking was removed.", false: "A password for looking was set."}[b.Password == ""])
		}
	})
	mux.HandleFunc("GET /api/update", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"when": s.when(), "asked": s.asked()})
	})
	mux.HandleFunc("POST /api/update", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			When string
			Now  bool
		}
		if !body(w, r, &b) {
			return
		}
		var err error
		if b.Now {
			err = os.WriteFile(filepath.Join(s.Data, "update.now"), nil, 0o600)
		} else if !whenRE.MatchString(b.When) {
			fail(w, 400, "Choose any time, an hour, or by hand.")
			return
		} else {
			err = os.WriteFile(filepath.Join(s.Data, "update.when"), []byte(b.When+"\n"), 0o600)
		}
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		reply(w, 200, map[string]any{"when": s.when(), "asked": s.asked()})
	})
	mux.HandleFunc("GET /api/keys", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, s.Auth.Keys()) })
	mux.HandleFunc("POST /api/keys", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name  string
			Write bool
		}
		if !body(w, r, &b) {
			return
		}
		if b.Name = strings.TrimSpace(b.Name); !config.ValidLabel(b.Name) {
			fail(w, 400, "Give the key a name with letters, digits and spaces.")
			return
		}
		k, err := s.Auth.NewKey(b.Name, b.Write)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		s.Log.Add("info", "security", "New API key: "+b.Name)
		reply(w, 200, map[string]string{"key": k})
	})
	mux.HandleFunc("DELETE /api/keys/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Auth.DeleteKey(r.PathValue("id")); err != nil {
			fail(w, 500, err.Error())
			return
		}
		reply(w, 200, s.Auth.Keys())
	})

	told := func(w http.ResponseWriter) {
		set, last := s.Notify.Get()
		reply(w, 200, map[string]any{"settings": set, "problem": last})
	}
	mux.HandleFunc("GET /api/notify", func(w http.ResponseWriter, _ *http.Request) { told(w) })
	mux.HandleFunc("PUT /api/notify", func(w http.ResponseWriter, r *http.Request) {
		var b notify.Settings
		if !body(w, r, &b) {
			return
		}
		if err := s.Notify.Set(b); err != nil {
			fail(w, 400, err.Error())
			return
		}
		told(w)
	})
	mux.HandleFunc("POST /api/notify/test", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
		if err := s.Notify.Send(ctx, events.Event{At: time.Now().Unix(), Level: "info", Kind: "test", Text: "This is a test. Notifications work."}); err != nil {
			fail(w, 502, err.Error())
			return
		}
		told(w)
	})
	mux.HandleFunc("GET /api/ddns", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, s.DDNS.List()) })
	mux.HandleFunc("PUT /api/ddns", func(w http.ResponseWriter, r *http.Request) {
		var b []ddns.Entry
		if !body(w, r, &b) {
			return
		}
		if err := s.DDNS.Set(b); err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, 200, s.DDNS.List())
	})

	mux.HandleFunc("POST /api/tools/wake", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ID string }
		if !body(w, r, &b) {
			return
		}
		for _, d := range s.Devices.List() {
			if d.ID != b.ID {
				continue
			}
			if d.Via != "" {
				fail(w, 400, "The hardware address of a device behind a repeater is not known.")
			} else if err := tools.Wake(d.Interface, d.MAC); err != nil {
				fail(w, 502, "Could not send the wake signal: "+err.Error())
			} else {
				reply(w, 200, struct{}{})
			}
			return
		}
		fail(w, 404, "no such device")
	})
	mux.HandleFunc("POST /api/tools/trace", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Target string
			Ping   bool
		}
		if !body(w, r, &b) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		defer cancel()
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
		ip, err := netip.ParseAddr(strings.TrimSpace(b.Target))
		if err != nil {
			l, e := net.DefaultResolver.LookupNetIP(ctx, "ip4", strings.TrimSpace(b.Target))
			if e != nil || len(l) == 0 {
				fail(w, 400, "This name is not known.")
				return
			}
			ip = l[0]
		}
		if ip = ip.Unmap(); !ip.Is4() {
			fail(w, 400, "Enter an IPv4 address or a name.")
			return
		}
		out := []tools.Hop{}
		if !b.Ping {
			out, err = tools.Trace(ctx, ip, 1, 30, time.Second)
		} else {
			for i := 0; i < 4 && err == nil && ctx.Err() == nil; i++ {
				var h []tools.Hop
				h, err = tools.Trace(ctx, ip, 64, 64, time.Second)
				out = append(out, h...)
			}
		}
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		reply(w, 200, map[string]any{"address": ip.String(), "hops": out})
	})
	mux.HandleFunc("POST /api/tools/capture", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Interface, Address string
			Seconds            int
		}
		if !body(w, r, &b) {
			return
		}
		ifs, err := netstate.List(s.Engine.Active())
		if err != nil || !slices.ContainsFunc(ifs, func(i netstate.Interface) bool { return i.Name == b.Interface }) {
			fail(w, 400, "Choose a card.")
			return
		}
		var host netip.Addr
		if b.Address != "" {
			if host, err = config.IPv4(b.Address); err != nil {
				fail(w, 400, err.Error())
				return
			}
		}
		if b.Seconds < 1 || b.Seconds > captureTime {
			fail(w, 400, fmt.Sprintf("Record for 1 to %d seconds.", captureTime))
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
		s.Log.Add("info", "security", "Traffic on "+b.Interface+" was recorded for the owner.")
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(b.Seconds)*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
		w.Header().Set("Cache-Control", "no-store")
		_ = tools.Capture(ctx, w, b.Interface, host, captureLimit)
	})
}

func (s *Server) pauses(w http.ResponseWriter) {
	byHand, now := s.WAN.Pauses()
	reply(w, 200, map[string]any{"byHand": byHand, "now": now})
}

// metrics writes the text format that Prometheus reads.
func (s *Server) metrics(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	p := func(name, labels string, v any) {
		if labels != "" {
			labels = "{" + labels + "}"
		}
		fmt.Fprintf(w, "spudrouter_%s%s %v\n", name, labels, v)
	}
	head := func(name, kind, help string) {
		fmt.Fprintf(w, "# HELP spudrouter_%s %s\n# TYPE spudrouter_%s %s\n", name, help, name, kind)
	}
	bit := map[bool]int{true: 1}
	c := s.Engine.Active()
	head("info", "gauge", "Version and mode.")
	p("info", fmt.Sprintf("version=%q,mode=%q", s.Version, c.Mode), 1)
	head("healthy", "gauge", "1 while the router does what the configuration says.")
	p("healthy", "", bit[s.Engine.Health() == ""])
	head("uptime_seconds", "counter", "Time since spudrouter started.")
	p("uptime_seconds", "", int(time.Since(s.Started).Seconds()))
	if used, limit, ok := netstate.Connections(); ok {
		head("connections", "gauge", "Connections the kernel tracks.")
		p("connections", "", used)
		head("connections_limit", "gauge", "Connections the kernel can track.")
		p("connections_limit", "", limit)
	}
	wans := s.WAN.Status()
	for _, m := range []struct {
		name, kind, help string
		v                func(i int) any
	}{
		{"wan_active", "gauge", "1 for the internet connection in use.", func(i int) any { return bit[wans[i].Active] }},
		{"wan_up", "gauge", "1 while the connection reaches the internet.", func(i int) any { return bit[wans[i].Internet] }},
		{"wan_used_bytes", "gauge", "Data used in the current period.", func(i int) any { return wans[i].Used }},
		{"wan_plan_bytes", "gauge", "Data plan, 0 without one.", func(i int) any { return wans[i].Plan }},
	} {
		head(m.name, m.kind, m.help)
		for i, x := range wans {
			p(m.name, fmt.Sprintf("name=%q,interface=%q", x.Name, x.Interface), m.v(i))
		}
	}
	head("latency_milliseconds", "gauge", "Round trip to the internet.")
	for _, l := range s.Monitor.Latencies() {
		p("latency_milliseconds", fmt.Sprintf("interface=%q,target=%q", l.Interface, l.Target), l.Millis)
	}
	if ifs, err := netstate.List(c); err == nil {
		head("interface_receive_bytes_total", "counter", "Bytes received by a card.")
		for _, i := range ifs {
			p("interface_receive_bytes_total", fmt.Sprintf("interface=%q", i.Name), i.RxBytes)
		}
		head("interface_transmit_bytes_total", "counter", "Bytes sent by a card.")
		for _, i := range ifs {
			p("interface_transmit_bytes_total", fmt.Sprintf("interface=%q", i.Name), i.TxBytes)
		}
	}
	l := s.Devices.List()
	labels := func(i int) string {
		name := l[i].Name
		if name == "" {
			name = l[i].Host
		}
		return fmt.Sprintf("id=%q,name=%q", l[i].ID, strings.ToValidUTF8(name, ""))
	}
	head("device_online", "gauge", "1 while a device answers.")
	for i := range l {
		p("device_online", labels(i), bit[l[i].Online])
	}
	head("device_receive_bytes_total", "counter", "Bytes a device received from the internet.")
	for i := range l {
		p("device_receive_bytes_total", labels(i), l[i].Down)
	}
	head("device_transmit_bytes_total", "counter", "Bytes a device sent to the internet.")
	for i := range l {
		p("device_transmit_bytes_total", labels(i), l[i].Up)
	}
}
