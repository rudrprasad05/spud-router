package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/wan"
)

const backupFormat = "spudrouter-backup"

type backup struct {
	Format  string            `json:"format"`
	Version string            `json:"version"`
	At      time.Time         `json:"at"`
	Config  config.Config     `json:"config"`
	Names   map[string]string `json:"names"`
}

func (s *Server) internet(mux *http.ServeMux) {
	done := func(w http.ResponseWriter, err error) {
		switch {
		case err == nil:
			reply(w, 200, s.WAN.Status())
		case errors.Is(err, wan.ErrUnknown):
			fail(w, 404, err.Error())
		default:
			fail(w, 409, err.Error())
		}
	}
	mux.HandleFunc("GET /api/wan", func(w http.ResponseWriter, _ *http.Request) { done(w, nil) })
	mux.HandleFunc("POST /api/wan/select", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			MAC   string
			Force bool
		}
		if body(w, r, &b) {
			// The switch can cut this very request off. It must still finish.
			done(w, s.WAN.Select(context.WithoutCancel(r.Context()), strings.ToLower(b.MAC), b.Force))
		}
	})
	mux.HandleFunc("POST /api/wan/test", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ MAC string }
		if body(w, r, &b) {
			// The test takes longer than the server's usual limit for a request.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
			done(w, s.WAN.Test(r.Context(), strings.ToLower(b.MAC)))
		}
	})
	mux.HandleFunc("POST /api/wan/used", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			MAC string
			GB  float64
		}
		if !body(w, r, &b) {
			return
		}
		if b.GB < 0 || b.GB > 1_000_000 {
			fail(w, 400, "Enter the used data in GB.")
			return
		}
		c := s.Engine.Active()
		for _, l := range c.Links() {
			if l.MAC == strings.ToLower(b.MAC) {
				// The number of the provider covers every connection on this plan.
				owner, used := wan.PlanOwner(c, l), int64(b.GB*1e9)
				for _, o := range c.WANs {
					if o.SharesWith == owner.MAC {
						n, _ := s.Usage.Used(o.MAC, owner.ResetDay, c.Location())
						used -= int64(n)
					}
				}
				if err := s.Usage.Correct(owner.MAC, owner.ResetDay, uint64(max(used, 0)), c.Location()); err != nil {
					fail(w, 500, err.Error())
					return
				}
				s.WAN.Kick()
				done(w, nil)
				return
			}
		}
		done(w, wan.ErrUnknown)
	})
	mux.HandleFunc("GET /api/usage", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil || n < 1 || n > 90 {
			n = 30
		}
		reply(w, 200, s.Usage.Report(n, s.Engine.Active().Location()))
	})
	mux.HandleFunc("GET /api/backup", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="spudrouter-%s.json"`, time.Now().Format("2006-01-02")))
		reply(w, 200, backup{backupFormat, s.Version, time.Now(), s.Engine.Active(), s.Devices.Names()})
	})
	// The panel puts a restored configuration in the draft, so it is reviewed like any change.
	mux.HandleFunc("POST /api/restore", func(w http.ResponseWriter, r *http.Request) {
		var b backup
		if !body(w, r, &b) {
			return
		}
		if b.Format != backupFormat {
			fail(w, 400, "This is not a spudrouter backup.")
			return
		}
		b.Config = config.Normalize(b.Config)
		if err := b.Config.Validate(); err != nil {
			fail(w, 400, "The backup is not valid: "+err.Error())
			return
		}
		for id, n := range b.Names {
			if config.ValidLabel(n) {
				_ = s.Devices.Update(id, n, nil) // devices that were never seen here are skipped
			}
		}
		reply(w, 200, b.Config)
	})
	mux.HandleFunc("POST /api/import/technitium", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Address, Token string
			Leases         bool
		}
		if !body(w, r, &b) {
			return
		}
		l, err := technitium(r.Context(), b.Address, b.Token, b.Leases)
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		reply(w, 200, l)
	})
}

// technitium reads reserved addresses from a Technitium DNS server. It only sends GET
// requests, and only to private addresses.
func technitium(ctx context.Context, address, token string, leases bool) ([]config.Reservation, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		host, port = strings.TrimSpace(address), "5380"
	}
	ip, err := config.IPv4(host)
	if err != nil || !(ip.IsPrivate() || ip.IsLoopback()) {
		return nil, errors.New("Enter the home address of Technitium, such as 192.168.1.1.")
	}
	c := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, q url.Values, out any) error {
		q.Set("token", token)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/api/dhcp/"+path+"?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token) // older versions only read the address
		resp, err := c.Do(req)
		if err != nil {
			return errors.New("Technitium does not answer at " + net.JoinHostPort(host, port) + ".") // the full error holds the token
		}
		defer resp.Body.Close()
		var doc struct {
			Status, ErrorMessage string
			Response             json.RawMessage
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&doc) != nil {
			return errors.New("That address answers, but not like Technitium.")
		}
		switch doc.Status {
		case "ok":
			return json.Unmarshal(doc.Response, out)
		case "invalid-token":
			return errors.New("Technitium does not accept this token.")
		}
		return fmt.Errorf("Technitium refused: %.200s", doc.ErrorMessage)
	}
	out, seen := []config.Reservation{}, map[string]bool{}
	add := func(mac, ip, name string) {
		mac = strings.ToLower(strings.ReplaceAll(mac, "-", ":"))
		name, _, _ = strings.Cut(name, ".")
		if _, err := config.IPv4(ip); err != nil || !config.ValidMAC(mac) || seen[mac] || seen[ip] {
			return
		}
		seen[mac], seen[ip] = true, true
		if !config.ValidHost(name) || seen["name "+strings.ToLower(name)] {
			name = ""
		}
		seen["name "+strings.ToLower(name)] = name != ""
		out = append(out, config.Reservation{MAC: mac, IP: ip, Name: name})
	}
	var scopes struct{ Scopes []struct{ Name string } }
	if err := get("scopes/list", url.Values{}, &scopes); err != nil {
		return nil, err
	}
	for _, v := range scopes.Scopes {
		var s struct {
			ReservedLeases []struct{ HostName, HardwareAddress, Address string }
		}
		if err := get("scopes/get", url.Values{"name": {v.Name}}, &s); err != nil {
			return nil, err
		}
		for _, l := range s.ReservedLeases {
			add(l.HardwareAddress, l.Address, l.HostName)
		}
	}
	if leases {
		var l struct {
			Leases []struct{ HardwareAddress, Address, HostName string }
		}
		if err := get("leases/list", url.Values{}, &l); err != nil {
			return nil, err
		}
		for _, v := range l.Leases {
			add(v.HardwareAddress, v.Address, v.HostName)
		}
	}
	return out, nil
}
