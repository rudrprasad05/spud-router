package wan

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/rudrprasad05/spud-router/internal/netstate"
)

func TestChecks(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/204", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/portal", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/buy", 302) })
	mux.HandleFunc("/down", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
		_, _ = w.Write(make([]byte, n))
	})
	mux.HandleFunc("/up", func(_ http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) })
	s := httptest.NewServer(mux)
	defer s.Close()
	ctx := context.Background()
	if err := web(ctx, "lo", []string{s.URL + "/204"}); err != nil {
		t.Error(err)
	}
	if err := web(ctx, "lo", []string{s.URL + "/portal"}); err != errPortal {
		t.Errorf("a provider's own page must not count as internet: %v", err)
	}
	if err := web(ctx, "lo", []string{"http://127.0.0.1:1/"}); err == nil || err == errPortal {
		t.Errorf("nothing answers there: %v", err)
	}
	if err := web(ctx, "lo", []string{s.URL + "/portal", s.URL + "/204"}); err != nil {
		t.Errorf("one blocked page is no outage: %v", err)
	}
	set := Settings{Down: s.URL + "/down?bytes=%d", Up: s.URL + "/up"}
	for _, up := range []bool{false, true} {
		v, err := set.measure(ctx, "lo", up, 3_000_000, 2*time.Second, func() uint64 { return netstate.Counter("lo", !up) })
		if err != nil || v < 1000 {
			t.Errorf("upload %v: %d kbit/s, %v", up, v, err)
		}
	}
}
