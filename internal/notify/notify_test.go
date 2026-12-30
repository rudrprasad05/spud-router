package notify

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
)

func TestSend(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(b))
		if strings.Contains(r.URL.Path, "bad") {
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	n := Open(dir)
	n.tg = srv.URL
	s := Settings{Kinds: []string{"internet"}, Warnings: true, Ntfy: srv.URL + "/topic", NtfyKey: "k1", Telegram: "tok", Chat: "7", Webhook: srv.URL + "/hook"}
	if err := n.Set(s); err != nil {
		t.Fatal(err)
	}
	e := events.Event{Level: "warning", Kind: "internet", Text: "Line down"}
	if err := n.Send(t.Context(), e); err != nil || len(got) != 3 || !strings.HasPrefix(got[0], "/topic Bearer k1 Line down") || !strings.HasPrefix(got[1], "/bottok/sendMessage") {
		t.Fatalf("%v %q", err, got)
	}
	for _, x := range []struct {
		e    events.Event
		want int
	}{{e, 1}, {events.Event{Level: "info", Kind: "internet"}, 1}, {events.Event{Level: "error", Kind: "device"}, 1}} {
		if n.Add(x.e); len(n.queue) != x.want {
			t.Errorf("%+v: queue %d", x.e, len(n.queue))
		}
	}
	hidden, _ := n.Get()
	if hidden.NtfyKey != Hidden || hidden.Telegram != Hidden || hidden.Password != "" {
		t.Errorf("secrets reach the panel: %+v", hidden)
	}
	hidden.Webhook = srv.URL + "/bad"
	if err := n.Set(hidden); err != nil {
		t.Fatal(err)
	}
	if n = Open(dir); n.s.NtfyKey != "k1" || n.s.Telegram != "tok" {
		t.Error("saving again lost a secret")
	}
	n.tg = "http://127.0.0.1:1"
	err := n.Send(t.Context(), e)
	if err == nil || strings.Contains(err.Error(), "tok/") || !strings.Contains(err.Error(), "500") {
		t.Errorf("problem: %v", err)
	}
	for _, bad := range []Settings{{Ntfy: "ftp://x"}, {Webhook: "x"}, {SMTP: "mail.example.org"}, {To: "a@b\r\nBcc: c"}} {
		if n.Set(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestSyslog(t *testing.T) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	n := Open(t.TempDir())
	if n.Set(Settings{Syslog: "log.example.org"}) == nil {
		t.Error("a name was accepted, and looking it up could block")
	}
	if err := n.Set(Settings{Syslog: c.LocalAddr().String()}); err != nil {
		t.Fatal(err)
	}
	n.Add(events.Event{At: 1_800_000_000, Level: "warning", Kind: "card", Text: "two\nlines"})
	b := make([]byte, 500)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	k, _, err := c.ReadFrom(b)
	if s := string(b[:k]); err != nil || !strings.HasPrefix(s, "<28>1 2027-01-15T08:00:00Z ") || !strings.HasSuffix(s, " spudrouter - card - two lines") {
		t.Errorf("%q %v", s, err)
	}
}
