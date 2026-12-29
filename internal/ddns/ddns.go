// Package ddns keeps public names pointing at the house while its address changes.
package ddns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
)

type Entry struct {
	Name     string `json:"name"`     // the full name, such as home.example.org
	Provider string `json:"provider"` // duckdns | cloudflare | url
	Secret   string `json:"secret"`   // token, or the address to call with {ip} in it
	IP       string `json:"ip"`       // last address that was accepted
	At       int64  `json:"at"`
	Error    string `json:"error"`
}

const Hidden = "********"

type Updater struct {
	mu   sync.Mutex
	path string
	list []Entry
	log  *events.Log
	kick chan struct{}
	http *http.Client
	// Where the services are; tests change them.
	Duck, Cloudflare string
	Own              []string // pages that answer with the caller's address
}

func Open(dir string, log *events.Log) *Updater {
	u := &Updater{path: filepath.Join(dir, "ddns.json"), log: log, kick: make(chan struct{}, 1), http: &http.Client{Timeout: 15 * time.Second},
		Duck: "https://www.duckdns.org", Cloudflare: "https://api.cloudflare.com/client/v4",
		Own: []string{"https://1.1.1.1/cdn-cgi/trace", "https://api.ipify.org"}}
	if b, err := os.ReadFile(u.path); err == nil {
		_ = json.Unmarshal(b, &u.list)
	}
	return u
}

func (u *Updater) List() []Entry {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := append([]Entry{}, u.list...)
	for i := range out {
		out[i].Secret = Hidden
	}
	return out
}

var nameRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$`)

func (u *Updater) Set(l []Entry) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	old := map[string]Entry{}
	for _, e := range u.list {
		old[e.Name] = e
	}
	seen := map[string]bool{}
	next := []Entry{}
	for _, e := range l {
		e.Name = strings.ToLower(strings.TrimSpace(e.Name))
		if !nameRE.MatchString(e.Name) || seen[e.Name] {
			return fmt.Errorf("%q is not a full name such as home.example.org, or is listed twice", e.Name)
		}
		seen[e.Name] = true
		if e.Secret == Hidden {
			e.Secret = old[e.Name].Secret
		}
		if e.Secret == "" {
			return fmt.Errorf("%s needs a token or address", e.Name)
		}
		switch e.Provider {
		case "duckdns":
			if !strings.HasSuffix(e.Name, ".duckdns.org") {
				return fmt.Errorf("%s does not end in .duckdns.org", e.Name)
			}
		case "cloudflare":
		case "url":
			if p, err := url.Parse(e.Secret); err != nil || p.Scheme != "https" || !strings.Contains(e.Secret, "{ip}") {
				return fmt.Errorf("the address for %s must start with https:// and contain {ip}", e.Name)
			}
		default:
			return fmt.Errorf("unknown provider %q", e.Provider)
		}
		e.IP, e.At, e.Error = "", 0, ""
		if o := old[e.Name]; o.Secret == e.Secret && o.Provider == e.Provider {
			e.IP, e.At, e.Error = o.IP, o.At, o.Error
		}
		next = append(next, e)
	}
	if err := events.WriteJSON(u.path, next); err != nil {
		return err
	}
	u.list = next
	u.Kick()
	return nil
}

// Kick checks again soon, for example after a switch to another connection.
func (u *Updater) Kick() {
	select {
	case u.kick <- struct{}{}:
	default:
	}
}

func (u *Updater) Run(ctx context.Context) {
	for {
		u.Round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-u.kick:
			time.Sleep(3 * time.Second)
		case <-time.After(5 * time.Minute):
		}
	}
}

func (u *Updater) Round(ctx context.Context) {
	u.mu.Lock()
	n := len(u.list)
	u.mu.Unlock()
	if n == 0 {
		return
	}
	ip, err := u.public(ctx)
	if err != nil {
		return // no internet now; the next round tries again
	}
	for _, e := range u.snapshot() {
		if e.IP == ip.String() && e.Error == "" {
			continue
		}
		err := u.update(ctx, e, ip.String())
		u.mu.Lock()
		for i := range u.list {
			if u.list[i].Name != e.Name {
				continue
			}
			if err != nil {
				if u.list[i].Error == "" {
					u.log.Add("warning", "internet", "Could not update "+e.Name+": "+err.Error())
				}
				u.list[i].Error = err.Error()
			} else {
				u.list[i].IP, u.list[i].At, u.list[i].Error = ip.String(), time.Now().Unix(), ""
				u.log.Add("info", "internet", e.Name+" now points to the new public address.")
			}
		}
		_ = events.WriteJSON(u.path, u.list)
		u.mu.Unlock()
	}
}

func (u *Updater) snapshot() []Entry {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]Entry{}, u.list...)
}

func (u *Updater) public(ctx context.Context) (netip.Addr, error) {
	for _, p := range u.Own {
		b, err := u.call(ctx, http.MethodGet, p, "", nil)
		if err != nil {
			continue
		}
		s := string(b)
		if _, rest, ok := strings.Cut(s, "\nip="); ok {
			s, _, _ = strings.Cut(rest, "\n")
		}
		if a, err := netip.ParseAddr(strings.TrimSpace(s)); err == nil && a.Is4() {
			return a, nil
		}
	}
	return netip.Addr{}, errors.New("the public address is not known")
}

func (u *Updater) call(ctx context.Context, method, addr, token string, body any) ([]byte, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, addr, r)
	if err != nil {
		return nil, errors.New("the address is not valid")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := u.http.Do(req)
	if err != nil {
		var e *url.Error // its text would hold the token
		if errors.As(err, &e) {
			err = e.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err == nil && resp.StatusCode >= 300 {
		err = fmt.Errorf("the service answered %s", resp.Status)
	}
	return b, err
}

func (u *Updater) update(ctx context.Context, e Entry, ip string) error {
	switch e.Provider {
	case "duckdns":
		q := url.Values{"domains": {strings.TrimSuffix(e.Name, ".duckdns.org")}, "token": {e.Secret}, "ip": {ip}}
		b, err := u.call(ctx, http.MethodGet, u.Duck+"/update?"+q.Encode(), "", nil)
		if err == nil && strings.TrimSpace(string(b)) != "OK" {
			err = errors.New("DuckDNS refused it; check the name and token")
		}
		return err
	case "url":
		_, err := u.call(ctx, http.MethodGet, strings.ReplaceAll(e.Secret, "{ip}", ip), "", nil)
		return err
	}
	type item struct {
		ID      string `json:"id"`
		Content string `json:"content"`
	}
	find := func(path string) ([]item, error) {
		b, err := u.call(ctx, http.MethodGet, u.Cloudflare+path, e.Secret, nil)
		if err != nil {
			return nil, err
		}
		var r struct{ Result []item }
		return r.Result, json.Unmarshal(b, &r)
	}
	// The zone is the name itself or one of the names above it.
	zone := ""
	for n := e.Name; strings.Contains(n, "."); _, n, _ = strings.Cut(n, ".") {
		l, err := find("/zones?name=" + n)
		if err != nil {
			return err
		}
		if len(l) > 0 {
			zone = l[0].ID
			break
		}
	}
	if zone == "" {
		return errors.New("this token does not reach the domain at Cloudflare")
	}
	l, err := find("/zones/" + zone + "/dns_records?type=A&name=" + e.Name)
	if err != nil {
		return err
	}
	if len(l) == 0 {
		_, err = u.call(ctx, http.MethodPost, u.Cloudflare+"/zones/"+zone+"/dns_records", e.Secret, map[string]any{"type": "A", "name": e.Name, "content": ip, "ttl": 60})
	} else if l[0].Content != ip { // only the address, so proxying and other settings stay
		_, err = u.call(ctx, http.MethodPatch, u.Cloudflare+"/zones/"+zone+"/dns_records/"+l[0].ID, e.Secret, map[string]string{"content": ip})
	}
	return err
}
