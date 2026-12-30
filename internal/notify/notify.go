// Package notify sends events to the owner's phone or another program. Its settings hold
// secrets, so they live in a file of their own and never in a backup.
package notify

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
)

type Settings struct {
	Kinds    []string `json:"kinds"`    // which events; empty is none
	Warnings bool     `json:"warnings"` // only warnings and errors of those
	Ntfy     string   `json:"ntfy"`     // topic address, such as https://ntfy.sh/my-topic
	NtfyKey  string   `json:"ntfyKey"`
	Telegram string   `json:"telegram"` // bot token
	Chat     string   `json:"chat"`
	Webhook  string   `json:"webhook"`
	SMTP     string   `json:"smtp"` // host:port
	User     string   `json:"user"`
	Password string   `json:"password"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	Syslog   string   `json:"syslog"` // address of a log server, which gets every event
}

// Hidden stands for a stored secret that the panel does not get to see.
const Hidden = "********"

type Sender struct {
	mu    sync.Mutex
	path  string
	s     Settings
	queue chan events.Event
	last  string // the last problem, for the panel
	http  *http.Client
	tg    string
}

func Open(dir string) *Sender {
	n := &Sender{path: filepath.Join(dir, "notify.json"), queue: make(chan events.Event, 100), tg: "https://api.telegram.org",
		http: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if b, err := os.ReadFile(n.path); err == nil {
		_ = json.Unmarshal(b, &n.s)
	}
	return n
}

func secrets(s *Settings) []*string { return []*string{&s.NtfyKey, &s.Telegram, &s.Password} }

// Get returns the settings without secrets, and the last problem.
func (n *Sender) Get() (Settings, string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	s := n.s
	s.Kinds = append([]string{}, s.Kinds...)
	for _, p := range secrets(&s) {
		if *p != "" {
			*p = Hidden
		}
	}
	return s, n.last
}

func (n *Sender) Set(s Settings) error {
	for _, u := range []string{s.Ntfy, s.Webhook} {
		if u == "" {
			continue
		}
		if p, err := url.Parse(u); err != nil || p.Scheme != "https" && p.Scheme != "http" || p.Host == "" {
			return fmt.Errorf("%q is not a web address", u)
		}
	}
	if s.SMTP != "" {
		if _, _, err := net.SplitHostPort(s.SMTP); err != nil {
			return errors.New("write the mail server with its port, such as mail.example.org:587")
		}
	}
	if s.Syslog != "" {
		if _, _, err := net.SplitHostPort(s.Syslog); err != nil {
			s.Syslog = net.JoinHostPort(s.Syslog, "514")
		}
		if a, err := netip.ParseAddrPort(s.Syslog); err != nil || a.Port() == 0 {
			return errors.New("write the log server as an address, such as 192.168.1.20 or 192.168.1.20:1514")
		}
	}
	if strings.ContainsAny(s.From+s.To, "\r\n") {
		return errors.New("the mail addresses are not valid")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, p := range secrets(&s) {
		if *p == Hidden {
			*p = *secrets(&n.s)[i]
		}
	}
	if err := events.WriteJSON(n.path, s); err != nil {
		return err
	}
	n.s = s
	return nil
}

// Add queues an event. It never waits, because routing must not depend on a mail server.
func (n *Sender) Add(e events.Event) {
	n.mu.Lock()
	want := slices.Contains(n.s.Kinds, e.Kind) && (!n.s.Warnings || e.Level != "info")
	server := n.s.Syslog
	n.mu.Unlock()
	if server != "" {
		sendSyslog(server, e)
	}
	if want {
		select {
		case n.queue <- e:
		default:
		}
	}
}

// sendSyslog sends one line (RFC 5424, UDP). The server is given by address, so this never waits.
func sendSyslog(server string, e events.Event) {
	c, err := net.Dial("udp", server)
	if err != nil {
		return
	}
	defer c.Close()
	host, _ := os.Hostname()
	severity := map[string]int{"error": 3, "warning": 4}[e.Level]
	if severity == 0 {
		severity = 6
	}
	_, _ = fmt.Fprintf(c, "<%d>1 %s %s spudrouter - %s - %s", 3*8+severity, time.Unix(e.At, 0).UTC().Format(time.RFC3339), cmp.Or(host, "-"), e.Kind, strings.ReplaceAll(e.Text, "\n", " "))
}

func (n *Sender) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-n.queue:
			// The internet itself may be what failed, so keep trying for a while.
			for _, wait := range []time.Duration{0, 15 * time.Second, time.Minute, 5 * time.Minute} {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				if n.Send(ctx, e) == nil {
					break
				}
			}
		}
	}
}

// Send delivers one event over every channel that is set up.
func (n *Sender) Send(ctx context.Context, e events.Event) error {
	n.mu.Lock()
	s := n.s
	n.mu.Unlock()
	var errs []error
	try := func(name string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	if s.Ntfy != "" {
		h := map[string]string{"Title": "spudrouter", "Priority": map[string]string{"error": "4", "warning": "3"}[e.Level]}
		if s.NtfyKey != "" {
			h["Authorization"] = "Bearer " + s.NtfyKey
		}
		try("ntfy", n.post(ctx, s.Ntfy, "text/plain", []byte(e.Text), h))
	}
	if s.Telegram != "" && s.Chat != "" {
		b, _ := json.Marshal(map[string]string{"chat_id": s.Chat, "text": "spudrouter: " + e.Text})
		try("Telegram", n.post(ctx, n.tg+"/bot"+s.Telegram+"/sendMessage", "application/json", b, nil))
	}
	if s.Webhook != "" {
		b, _ := json.Marshal(e)
		try("webhook", n.post(ctx, s.Webhook, "application/json", b, nil))
	}
	if s.SMTP != "" && s.To != "" {
		try("mail", mail(s, e))
	}
	err := errors.Join(errs...)
	n.mu.Lock()
	n.last = ""
	if err != nil {
		n.last = err.Error()
	}
	n.mu.Unlock()
	return err
}

func (n *Sender) post(ctx context.Context, addr, kind string, b []byte, head map[string]string) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, addr, bytes.NewReader(b))
	if err != nil {
		return errors.New("the address is not valid")
	}
	r.Header.Set("Content-Type", kind)
	for k, v := range head {
		if v != "" {
			r.Header.Set(k, v)
		}
	}
	resp, err := n.http.Do(r)
	if err != nil {
		var u *url.Error // its text holds the address, and with it the Telegram token
		if errors.As(err, &u) {
			err = u.Err
		}
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	return nil
}

func mail(s Settings, e events.Event) error {
	host, port, _ := net.SplitHostPort(s.SMTP)
	d := &net.Dialer{Timeout: 10 * time.Second}
	conf := &tls.Config{ServerName: host}
	var c net.Conn
	var err error
	if port == "465" {
		c, err = tls.DialWithDialer(d, "tcp", s.SMTP, conf)
	} else {
		c, err = d.Dial("tcp", s.SMTP)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	m, err := smtp.NewClient(c, host)
	if err != nil {
		return err
	}
	if ok, _ := m.Extension("STARTTLS"); ok && port != "465" {
		if err := m.StartTLS(conf); err != nil {
			return err
		}
	}
	if s.User != "" { // refuses to send the password unencrypted
		if err := m.Auth(smtp.PlainAuth("", s.User, s.Password, host)); err != nil {
			return err
		}
	}
	from := s.From
	if from == "" {
		from = s.User
	}
	if err := m.Mail(from); err != nil {
		return err
	}
	if err := m.Rcpt(s.To); err != nil {
		return err
	}
	w, err := m.Data()
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: spudrouter: %s\r\nDate: %s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		from, s.To, e.Level, time.Now().Format(time.RFC1123Z), e.Text)
	if err := w.Close(); err != nil {
		return err
	}
	return m.Quit()
}
