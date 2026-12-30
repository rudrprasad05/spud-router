package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/listener"
	"github.com/rudrprasad05/spud-router/internal/netstate"
)

func (s *Server) fromInternet(r *http.Request) bool {
	ifs, err := netstate.List(s.Engine.Active())
	return err != nil || !allowed(listener.Index(r.Context()), remote(r), ifs, s.Engine.Active())
}

// allowed decides by the interface a connection arrived through. Addresses alone prove little:
// a neighbour on the internet side can send to the router's home address.
func allowed(index int, from netip.Addr, ifs []netstate.Interface, c config.Config) bool {
	byName, home := map[string]netstate.Interface{}, false
	for _, i := range ifs {
		byName[i.Name] = i
		home = home || i.Physical() && i.Role == config.RoleLAN
	}
	if index == 1 { // the loopback interface always has this number
		return true
	}
	// The kernel names the outer card for WireGuard traffic. Our firewall drops these source
	// addresses unless they came through the tunnel, so here the address is proof.
	if n := c.VPNNetwork(); n != nil && c.Mode == config.ModeManaged && from.Is4() &&
		(n.Prefix().Contains(from) || slices.ContainsFunc(c.Sites(), func(s netip.Prefix) bool { return s.Contains(from) })) {
		return true
	}
	for _, i := range ifs {
		if i.Index != index {
			continue
		}
		for i.Master != "" || i.Kind == "vlan" || i.Kind == "macvlan" {
			up := i.Master
			if up == "" {
				up = i.Parent
			}
			next, ok := byName[up]
			if !ok || next.Name == i.Name {
				break
			}
			i = next
		}
		switch {
		case i.Kind == "container":
			return true
		case i.Kind == "tunnel":
			return !i.HasDefault
		case !i.Physical():
			return false
		case c.Interfaces[i.MAC] == config.RoleLAN:
			return true
		case c.Interfaces[i.MAC] != "":
			return false
		case c.Mode == config.ModeManaged:
			return false // unknown cards are treated like the internet
		case i.Role == config.RoleLAN:
			return true
		}
		// Nothing is set up yet, and this card leads to the internet. On a machine with one card
		// the owner sits behind it too, so let in the same private network, and nobody else.
		if home {
			return false
		}
		if from.Is6() {
			return from.IsLinkLocalUnicast() || from.IsPrivate()
		}
		for _, p := range i.Prefixes() {
			if p.Contains(from) && from.IsPrivate() {
				return true
			}
		}
		return false
	}
	return false
}

// failures writes failed sign-ins to the log without letting a guesser fill it: the first one
// of an address at once, the rest as a number every ten minutes.
type failures struct {
	mu sync.Mutex
	m  map[string]*burst
}

type burst struct {
	n    int
	last time.Time
}

func (f *failures) note(log *events.Log, from string) {
	const every = 10 * time.Minute
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string]*burst{}
	}
	if len(f.m) >= 256 {
		for k, b := range f.m {
			if time.Since(b.last) > every {
				delete(f.m, k)
			}
		}
		if len(f.m) >= 256 {
			from = "many addresses"
		}
	}
	b := f.m[from]
	if b == nil {
		b = &burst{}
		f.m[from] = b
	}
	if b.n++; time.Since(b.last) < every {
		return
	}
	text := "Failed sign-in from " + from
	if b.n > 1 {
		text = fmt.Sprintf("%d failed sign-ins from %s", b.n, from)
	}
	log.Add("warning", "security", text)
	b.n, b.last = 0, time.Now()
}

type updateState struct {
	State   string `json:"state"`   // current | updated | failed | held | stale | error
	Version string `json:"version"` // the version it is about
	Text    string `json:"text"`
	At      int64  `json:"at"`
}

// update reads what the updater on the host left for the panel.
func (s *Server) update() *updateState {
	b, err := os.ReadFile(filepath.Join(s.Data, "update.json"))
	var u updateState
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &u) != nil {
		return nil
	}
	return &u
}
