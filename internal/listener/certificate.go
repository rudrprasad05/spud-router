package listener

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Certificates returns the panel's TLS settings. A certificate in tls/cert.pem and tls/key.pem
// is used as it is. Otherwise the router signs its own with an authority that is only valid for
// private addresses and local names, so trusting it on a phone gives it no power elsewhere.
func Certificates(dir string, hosts []string) (*tls.Config, error) {
	dir = filepath.Join(dir, "tls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	conf := &tls.Config{MinVersion: tls.VersionTLS12}
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := os.Stat(cert); err == nil {
		if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
			return nil, fmt.Errorf("the certificate in %s cannot be used: %w", dir, err)
		}
		// Read again on use, so a renewed certificate works without a restart.
		conf.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			c, err := tls.LoadX509KeyPair(cert, key)
			return &c, err
		}
		return conf, nil
	}
	a, err := authority(dir)
	if err != nil {
		return nil, err
	}
	a.hosts = append([]string{"localhost"}, hosts...)
	conf.GetCertificate = a.get
	return conf, nil
}

// Own reports whether the router signs its own certificate, and returns the authority to trust.
func Own(dir string) ([]byte, bool) {
	if _, err := os.Stat(filepath.Join(dir, "tls", "cert.pem")); err == nil {
		return nil, false
	}
	b, err := os.ReadFile(filepath.Join(dir, "tls", "ca.pem"))
	return b, err == nil
}

type signer struct {
	cert  *x509.Certificate
	key   *ecdsa.PrivateKey
	hosts []string
	mu    sync.Mutex
	made  map[string]*tls.Certificate
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}

func network(s string) *net.IPNet { _, n, _ := net.ParseCIDR(s); return n }

func authority(dir string) (*signer, error) {
	a := &signer{made: map[string]*tls.Certificate{}}
	cf, kf := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "ca.key")
	if p, err := tls.LoadX509KeyPair(cf, kf); err == nil {
		c, err := x509.ParseCertificate(p.Certificate[0])
		k, ok := p.PrivateKey.(*ecdsa.PrivateKey)
		if err == nil && ok && time.Until(c.NotAfter) > 400*24*time.Hour {
			a.cert, a.key = c, k
			return a, nil
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "spudrouter"},
		NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"lan", "local", "home.arpa", "internal", "localhost"},
		PermittedIPRanges: []*net.IPNet{network("10.0.0.0/8"), network("172.16.0.0/12"), network("192.168.0.0/16"),
			network("100.64.0.0/10"), network("127.0.0.0/8"), network("fc00::/7"), network("fe80::/10"), network("::1/128")}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return nil, err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(kf, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(cf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	a.key = k
	a.cert, err = x509.ParseCertificate(der)
	return a, err
}

// get signs for the address the browser opened, or for a name that belongs to this router.
func (a *signer) get(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := strings.ToLower(h.ServerName)
	if name != "" && !slices.Contains(a.hosts, name) {
		return nil, errors.New("unknown name")
	}
	if name == "" {
		ap, err := netip.ParseAddrPort(h.Conn.LocalAddr().String())
		if err != nil {
			return nil, err
		}
		name = ap.Addr().Unmap().WithZone("").String()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.made[name]; c != nil && time.Until(c.Leaf.NotAfter) > 30*24*time.Hour {
		return c, nil
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	// Phones refuse certificates that are valid for longer than 398 days.
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "spudrouter panel"}, NotBefore: time.Now().Add(-24 * time.Hour),
		NotAfter: time.Now().AddDate(0, 0, 390), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip := net.ParseIP(name); ip != nil {
		t.IPAddresses = []net.IP{ip}
	} else {
		t.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, a.cert, &k.PublicKey, a.key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	if len(a.made) > 64 {
		clear(a.made)
	}
	c := &tls.Certificate{Certificate: [][]byte{der, a.cert.Raw}, PrivateKey: k, Leaf: leaf}
	a.made[name] = c
	return c, nil
}
