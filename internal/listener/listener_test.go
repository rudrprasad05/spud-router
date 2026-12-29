package listener

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestBothProtocolsAndArrival(t *testing.T) {
	d := t.TempDir()
	conf, err := Certificates(d, []string{"router.lan"})
	if err != nil {
		t.Fatal(err)
	}
	l, err := Listen("127.0.0.1:0", conf)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{ConnContext: Context, ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, Index(r.Context()), r.TLS != nil)
	})}
	go func() { _ = s.Serve(l) }()
	defer s.Close()
	ca, ok := Own(d)
	pool := x509.NewCertPool()
	if !ok || !pool.AppendCertsFromPEM(ca) {
		t.Fatal("no authority")
	}
	c := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	for url, want := range map[string]string{"http://": "1 false", "https://": "1 true"} {
		r, err := c.Get(url + l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if string(b) != want {
			t.Errorf("%s: %q", url, b)
		}
	}
	named := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "router.lan"}}}
	if r, err := named.Get("https://" + l.Addr().String()); err != nil {
		t.Error(err)
	} else {
		r.Body.Close()
	}
	bank := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "bank.example"}}}
	if r, err := bank.Get("https://" + l.Addr().String()); err == nil {
		r.Body.Close()
		t.Error("signed for a name that is not its own")
	}
}

// The authority must be useless for real sites even if its key leaks.
func TestAuthorityIsLimited(t *testing.T) {
	a, err := authority(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.hosts = []string{"bank.example"}
	c, err := a.get(&tls.ClientHelloInfo{ServerName: "bank.example"})
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(a.cert)
	if _, err := c.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "bank.example"}); err == nil {
		t.Fatal("valid for a public name")
	}
}
