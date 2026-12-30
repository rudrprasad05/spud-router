package shield

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/rudrprasad05/spud-router/internal/config"
)

func TestParseLeavesHomeNetworksAlone(t *testing.T) {
	var got []string
	for _, p := range parse([]byte("; a comment\n# another\n1.10.16.0/20 ; SBL1\n5.6.7.8\n5.6.7.8\n192.168.0.0/16\n10.1.2.3\n0.0.0.0/0\n2.0.0.0/3\n<html>\n2001:db8::/32\n")) {
		got = append(got, p.String())
	}
	if s := strings.Join(got, " "); s != "1.10.16.0/20 5.6.7.8/32" {
		t.Error(s)
	}
}

func TestUpdate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			_, _ = w.Write([]byte("sorry"))
			return
		}
		_, _ = w.Write([]byte("5.6.7.0/24\n"))
	}))
	defer srv.Close()
	Zones = srv.URL + "/%s"
	s := Open(t.TempDir())
	c := config.Shield{Lists: []string{srv.URL + "/bad"}, Block: []string{"xx"}}
	if ch, err := s.Update(context.Background(), c); !ch || err != nil {
		t.Fatal(ch, err)
	}
	b, _ := os.ReadFile(s.File())
	if x := string(b); !strings.Contains(x, "bad_in { 5.6.7.0/24 }") || strings.Contains(x, "bad_ip {") {
		t.Error(x)
	}
	if l := s.State(c); l[0].Error == "" || l[1].Count != 1 {
		t.Errorf("%+v", l)
	}
	if ch, _ := s.Update(context.Background(), c); ch {
		t.Error("nothing changed")
	}
}
