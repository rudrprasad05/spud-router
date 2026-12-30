// Package api serves the panel: JSON under /api, the dashboard everywhere else.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rudrprasad05/spud-router/internal/auth"
	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/ddns"
	"github.com/rudrprasad05/spud-router/internal/devices"
	"github.com/rudrprasad05/spud-router/internal/engine"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/flows"
	"github.com/rudrprasad05/spud-router/internal/listener"
	"github.com/rudrprasad05/spud-router/internal/monitor"
	"github.com/rudrprasad05/spud-router/internal/names"
	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/notify"
	"github.com/rudrprasad05/spud-router/internal/portmap"
	"github.com/rudrprasad05/spud-router/internal/shield"
	"github.com/rudrprasad05/spud-router/internal/usage"
	"github.com/rudrprasad05/spud-router/internal/wan"
	"github.com/rudrprasad05/spud-router/internal/webui"
)

const cookie = "spudrouter_session"

type Server struct {
	Version string
	Started time.Time
	Engine  *engine.Engine
	Devices *devices.Registry
	Monitor *monitor.Monitor
	Auth    *auth.Auth
	Log     *events.Log
	Hosts   []string // extra names the panel may be opened under
	WAN     *wan.Manager
	Usage   *usage.Store
	Notify  *notify.Sender
	DDNS    *ddns.Updater
	Filter  *names.Filter
	Shield  *shield.Store
	Ports   *portmap.Manager
	names   flows.Names
	Data    string // state directory
	OnlyTLS bool   // send browsers from HTTP to HTTPS
	scan    atomic.Bool
	failed  failures
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}

func body(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "The request is not valid: "+err.Error())
		return false
	}
	return true
}

func (s *Server) Handler() http.Handler {
	pub, prv := http.NewServeMux(), http.NewServeMux()
	pub.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if why := s.Engine.Health(); why != "" {
			if !remote(r).IsLoopback() {
				why = "not routing correctly; sign in to see why"
			}
			http.Error(w, why, http.StatusServiceUnavailable)
			return
		}
		reply(w, 200, map[string]string{"status": "ok", "version": s.Version})
	})
	// The public half of the router's own certificate authority, to trust on phones and laptops.
	pub.HandleFunc("GET /api/ca.crt", func(w http.ResponseWriter, _ *http.Request) {
		b, ok := listener.Own(s.Data)
		if !ok {
			fail(w, 404, "This router uses a certificate of its owner.")
			return
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="spudrouter-ca.crt"`)
		_, _ = w.Write(b)
	})
	pub.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		view, ok := s.signedIn(r)
		reply(w, 200, map[string]bool{"setup": s.Auth.SetupCode() != "", "signedIn": ok, "viewer": view})
	})
	pub.HandleFunc("POST /api/setup", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Code, Password string }
		if body(w, r, &b) {
			t, err := s.Auth.Setup(remote(r).String(), strings.TrimSpace(b.Code), b.Password)
			s.open(w, r, t, err)
		}
	})
	pub.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Password, Code string }
		if body(w, r, &b) {
			t, err := s.Auth.Login(remote(r).String(), b.Password, b.Code)
			if errors.Is(err, auth.ErrCode) { // the password was right
				reply(w, 200, map[string]bool{"code": true})
				return
			}
			if err != nil {
				s.failed.note(s.Log, remote(r).String())
			}
			s.open(w, r, t, err)
		}
	})

	prv.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(cookie); err == nil {
			s.Auth.Logout(c.Value)
		}
		http.SetCookie(w, &http.Cookie{Name: cookie, Path: "/", MaxAge: -1})
		reply(w, 200, struct{}{})
	})
	prv.HandleFunc("POST /api/password", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Current, Password, Code string }
		if body(w, r, &b) {
			t, err := s.Auth.Change(remote(r).String(), b.Current, b.Code, b.Password)
			s.open(w, r, t, err)
		}
	})
	prv.HandleFunc("GET /api/status", s.status)
	prv.HandleFunc("GET /api/interfaces", func(w http.ResponseWriter, _ *http.Request) {
		ifs, err := netstate.List(s.Engine.Active())
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		reply(w, 200, ifs)
	})
	prv.HandleFunc("GET /api/traffic", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, s.Monitor.Series(r.URL.Query().Get("range") == "24h"))
	})
	prv.HandleFunc("GET /api/events", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, s.Log.List()) })
	prv.HandleFunc("GET /api/devices", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, s.Devices.List()) })
	prv.HandleFunc("PATCH /api/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name   string
			Single *bool
		}
		if !body(w, r, &b) {
			return
		}
		b.Name = strings.TrimSpace(b.Name)
		if b.Name != "" && !config.ValidLabel(b.Name) {
			fail(w, 400, "Use letters, digits, spaces and . _ ( ) ' - only, up to 40 characters.")
			return
		}
		s.device(w, s.Devices.Update(r.PathValue("id"), b.Name, b.Single))
	})
	prv.HandleFunc("DELETE /api/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.device(w, s.Devices.Forget(r.PathValue("id")))
	})
	prv.HandleFunc("POST /api/scan", func(w http.ResponseWriter, _ *http.Request) {
		c := s.Engine.Active()
		ifs, err := netstate.List(c)
		if err != nil {
			fail(w, 500, err.Error())
			return
		}
		if s.scan.CompareAndSwap(false, true) {
			go func() {
				defer s.scan.Store(false)
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				devices.Scan(ctx, ifs, c)
			}()
		}
		reply(w, 202, struct{}{})
	})
	s.internet(prv)
	s.features(prv)
	prv.HandleFunc("POST /api/dhcp-probe", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Interface string }
		if !body(w, r, &b) {
			return
		}
		found, err := engine.ProbeDHCP(r.Context(), b.Interface, 4*time.Second)
		if err != nil {
			fail(w, 400, "Could not look for DHCP servers: "+err.Error())
			return
		}
		reply(w, 200, map[string]any{"servers": found, "local": netstate.PortInUse(67)})
	})
	prv.HandleFunc("GET /api/config", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, s.Engine.Active()) })
	prv.HandleFunc("GET /api/revisions", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, s.Engine.Revisions()) })
	prv.HandleFunc("POST /api/plan", func(w http.ResponseWriter, r *http.Request) {
		var c config.Config
		if body(w, r, &c) {
			reply(w, 200, s.Engine.Plan(r.Context(), c))
		}
	})
	prv.HandleFunc("POST /api/apply", func(w http.ResponseWriter, r *http.Request) {
		var c config.Config
		if !body(w, r, &c) {
			return
		}
		// A change can cut the browser off mid-request. It must still finish.
		p, err := s.Engine.Apply(context.WithoutCancel(r.Context()), c)
		if err != nil {
			code := 422
			if errors.Is(err, engine.ErrConflict) || errors.Is(err, engine.ErrPending) {
				code = 409
			}
			msg := err.Error()
			if len(p.Errors) > 0 {
				msg = strings.Join(p.Errors, " ")
			}
			fail(w, code, msg)
			return
		}
		reply(w, 200, s.Engine.State())
	})
	act := func(f func() error) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			if err := f(); err != nil {
				fail(w, 409, err.Error())
				return
			}
			reply(w, 200, s.Engine.State())
		}
	}
	prv.HandleFunc("POST /api/confirm", act(s.Engine.Confirm))
	prv.HandleFunc("POST /api/rollback", act(s.Engine.Rollback))

	pub.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if view, ok := s.signedIn(r); ok {
			if view && r.URL.Path != "/api/logout" && (r.Method != http.MethodGet || ownerOnly(r.URL.Path)) {
				if r.Method == http.MethodGet {
					fail(w, 403, "Only the owner can see this.")
				} else {
					fail(w, 403, "You may look, but only the owner can change something.")
				}
				return
			}
			prv.ServeHTTP(w, r)
			return
		}
		switch write, ok := s.Auth.Key(r.Header.Get("Authorization")); {
		case !ok:
			fail(w, 401, "Sign in first.")
		case ownerOnly(r.URL.Path):
			fail(w, 403, "Only the owner can do this, in the panel.")
		case !write && r.Method != http.MethodGet:
			fail(w, 403, "This key may only read.")
		default:
			prv.ServeHTTP(w, r)
		}
	}))
	pub.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		_, in := s.signedIn(r)
		if _, ok := s.Auth.Key(r.Header.Get("Authorization")); !ok && !in {
			fail(w, 401, "Metrics need an API key as bearer token.")
			return
		}
		s.metrics(w)
	})
	pub.Handle("/", webui.Handler())
	return s.guard(pub)
}

func (s *Server) device(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, devices.ErrUnknown):
		fail(w, 404, err.Error())
	case err != nil:
		fail(w, 500, err.Error())
	default:
		reply(w, 200, struct{}{})
	}
}

func (s *Server) open(w http.ResponseWriter, r *http.Request, t auth.Session, err error) {
	if err != nil {
		code := 401
		if errors.Is(err, auth.ErrLocked) {
			code = 429
		} else if errors.Is(err, auth.ErrShort) || errors.Is(err, auth.ErrCode) || errors.Is(err, auth.ErrBad) || errors.Is(err, auth.ErrSetup) {
			code = 400
		}
		m := err.Error()
		fail(w, code, strings.ToUpper(m[:1])+m[1:]+".")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: t.Token, Path: "/", HttpOnly: true, Secure: r.TLS != nil,
		SameSite: http.SameSiteStrictMode, MaxAge: 7 * 86400})
	reply(w, 200, map[string]string{"key": t.Key})
}

func (s *Server) signedIn(r *http.Request) (view, ok bool) {
	c, err := r.Cookie(cookie)
	if err != nil {
		return false, false
	}
	return s.Auth.Valid(c.Value, r.Header.Get("X-Spudrouter-Key"))
}

func remote(r *http.Request) netip.Addr {
	ap, _ := netip.ParseAddrPort(r.RemoteAddr)
	return ap.Addr().Unmap()
}

// guard refuses the internet side, foreign host names (DNS rebinding) and cross-site writes.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if s.fromInternet(r) {
			http.Error(w, "The panel is not available from the internet side.", http.StatusForbidden)
			return
		}
		if !s.hostOK(r.Host) {
			http.Error(w, "Open the panel by its IP address, or add this name to SPUDROUTER_HOSTS.", http.StatusMisdirectedRequest)
			return
		}
		if s.OnlyTLS && r.TLS == nil && !remote(r).IsLoopback() {
			http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			u, err := url.Parse(r.Header.Get("Origin"))
			// A browser cannot send an API key across sites, so programs need no special header.
			_, key := s.Auth.Key(r.Header.Get("Authorization"))
			if !key && r.Header.Get("X-Spudrouter") != "1" || err != nil || (r.Header.Get("Origin") != "" && u.Host != r.Host) {
				fail(w, http.StatusForbidden, "Cross-site request refused.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostOK(host string) bool {
	h := host
	if x, _, err := net.SplitHostPort(host); err == nil {
		h = x
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	if _, err := netip.ParseAddr(h); err == nil || h == "localhost" {
		return true
	}
	for _, a := range s.Hosts {
		if h == a {
			return true
		}
	}
	return false
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	used, limit, ok := netstate.Connections()
	c := s.Engine.Active()
	out := map[string]any{
		"version": s.Version, "uptime": int(time.Since(s.Started).Seconds()), "mode": c.Mode,
		"canManage": netstate.CanManage(), "forwarding": netstate.Forwarding(),
		"engine": s.Engine.State(), "latency": s.Monitor.Latencies(), "now": time.Now().Unix(),
		"connections": nil, "secure": r.TLS != nil, "update": s.update(),
	}
	if ok {
		out["connections"] = map[string]int{"used": used, "limit": limit}
	}
	reply(w, 200, out)
}
