package ddns

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rudrprasad05/spud-router/internal/events"
)

func TestRound(t *testing.T) {
	ip, answer := "198.51.100.9", "OK"
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/ip" && r.URL.Path != "/none" {
			got = append(got, r.Method+" "+r.URL.String()+" "+string(b))
		}
		switch {
		case r.URL.Path == "/ip":
			fmt.Fprintf(w, "h=x\nip=%s\nts=1", ip)
		case r.URL.Path == "/update":
			fmt.Fprint(w, answer)
		case r.URL.Path == "/zones" && r.URL.Query().Get("name") == "example.org":
			fmt.Fprint(w, `{"result":[{"id":"z1"}]}`)
		case strings.HasSuffix(r.URL.Path, "/dns_records") && r.Method == "GET":
			fmt.Fprint(w, `{"result":[{"id":"r1","content":"198.51.100.1"}]}`)
		default:
			fmt.Fprint(w, `{"result":[]}`)
		}
	}))
	defer srv.Close()
	log := events.Open(t.TempDir())
	dir := t.TempDir()
	u := Open(dir, log)
	u.Duck, u.Cloudflare, u.Own = srv.URL, srv.URL, []string{srv.URL + "/none", srv.URL + "/ip"}
	if err := u.Set([]Entry{{Name: "Home1.duckdns.org", Provider: "duckdns", Secret: "t1"}, {Name: "vpn.home.example.org", Provider: "cloudflare", Secret: "t2"}}); err != nil {
		t.Fatal(err)
	}
	u.Round(t.Context())
	all := strings.Join(got, "\n")
	for _, want := range []string{"/update?domains=home1&ip=198.51.100.9&token=t1", `PATCH /zones/z1/dns_records/r1 {"content":"198.51.100.9"}`} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %s in\n%s", want, all)
		}
	}
	got = nil
	if u.Round(t.Context()); len(got) != 0 {
		t.Errorf("asked again without a change: %q", got)
	}
	ip, answer = "198.51.100.10", "KO"
	u.Round(t.Context())
	if l := u.List(); l[0].Error == "" || l[0].Secret != Hidden || l[1].IP != ip {
		t.Errorf("%+v", l)
	}
	answer = "OK"
	u.Round(t.Context())
	if l := u.List(); l[0].Error != "" || l[0].IP != ip {
		t.Errorf("does not try again: %+v", l)
	}
	if err := u.Set(u.List()); err != nil || Open(dir, log).list[0].Secret != "t1" {
		t.Error("saving again lost the token")
	}
	for _, e := range []Entry{{Name: "x", Provider: "cloudflare", Secret: "t"}, {Name: "a.example.org", Provider: "duckdns", Secret: "t"},
		{Name: "a.example.org", Provider: "url", Secret: "http://x/{ip}"}, {Name: "a.example.org", Provider: "url", Secret: "https://x/"}, {Name: "b.example.org", Provider: "cloudflare"}} {
		if u.Set([]Entry{e}) == nil {
			t.Errorf("accepted %+v", e)
		}
	}
}
