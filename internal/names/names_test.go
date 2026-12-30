package names

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
)

func TestParse(t *testing.T) {
	list := `# a hosts file
0.0.0.0 ads.example.com # comment
127.0.0.1 localhost
::1 ip6-loopback
! an ad blocker's list
||track.example.net^
||shop.example.net^$third-party
@@||good.example.net^
plain.example.org
*.wild.example.org
UPPER.Example.org
10.0.0.1
not a name
evil.example/
server=/x/#
`
	var got []string
	if err := parse([]byte(list), func(s string) { got = append(got, s) }); err != nil {
		t.Fatal(err)
	}
	want := []string{"ads.example.com", "track.example.net", "plain.example.org", "wild.example.org", "upper.example.org"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestFilterKeepsListWhenDownloadFails(t *testing.T) {
	broken := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if broken {
			http.Error(w, "gone", 500)
			return
		}
		_, _ = w.Write([]byte("ads.example.com\nx.ads.example.com\nok.example.com\n"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "dnsmasq"), 0o700)
	f := NewFilter(dir)
	c := config.Filter{Lists: []string{srv.URL}, Allow: []string{"ok.example.com"}}
	if ch, err := f.Update(context.Background(), c); !ch || err != nil {
		t.Fatal(ch, err)
	}
	p, tag := f.Current()
	b, _ := os.ReadFile(p)
	if s := string(b); !strings.Contains(s, "server=/ads.example.com/\n") || strings.Contains(s, "x.ads") || !strings.Contains(s, "server=/ok.example.com/#") || strings.Contains(s, "server=/ok.example.com/\n") {
		t.Errorf("file: %s", s)
	}
	broken = true
	f.tried = nil
	f = NewFilter(dir) // a restart keeps the last lists
	if _, again := f.Current(); again != tag {
		t.Error("the lists are not in force after a restart")
	}
	old := f.cache(srv.URL)
	past := time.Now().Add(-3 * refresh)
	_ = os.Chtimes(old, past, past)
	if ch, err := f.Update(context.Background(), c); ch || err != nil {
		t.Errorf("a failed download changed the file: %v %v", ch, err)
	}
	if _, l := f.State(c); l[0].Error == "" || l[0].Names != 3 {
		t.Errorf("state: %+v", l)
	}
	if ch, _ := f.Update(context.Background(), config.Filter{}); !ch {
		t.Error("switching it off must reach dnsmasq")
	}
}

// server answers over TLS and closes every connection after two questions.
func server(t *testing.T) (*Encryptor, *int) {
	h := httptest.NewUnstartedServer(nil)
	h.StartTLS()
	t.Cleanup(h.Close)
	l, err := tls.Listen("tcp", "127.0.0.1:0", h.TLS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	conns := new(int)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			*conns++
			go func() {
				defer c.Close()
				for range 2 {
					q, err := read(c)
					if err != nil || write(c, append(q, "answer"...)) != nil {
						return
					}
				}
			}()
		}
	}()
	e := NewEncryptor()
	_, e.port, _ = net.SplitHostPort(l.Addr().String())
	e.config = h.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	e.config.ServerName = "example.com"
	e.config.NextProtos = nil
	return e, conns
}

func TestEncryptorReusesAndRepairsConnections(t *testing.T) {
	e, conns := server(t)
	e.up = []string{"127.0.0.1"}
	q := []byte{7, 7, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1}
	for i := range 5 {
		if a, err := e.Ask(q); err != nil || !strings.HasSuffix(string(a), "answer") {
			t.Fatalf("question %d: %v", i, err)
		}
	}
	if *conns != 3 {
		t.Errorf("%d connections for five questions, wanted 3", *conns)
	}
}

func TestEncryptorChecksTheCertificate(t *testing.T) {
	e, _ := server(t)
	e.up, e.config = []string{"127.0.0.1"}, nil
	if _, err := e.Ask(make([]byte, 17)); err == nil {
		t.Error("an unknown certificate was accepted")
	}
}
