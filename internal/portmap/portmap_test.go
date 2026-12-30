package portmap

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
)

func manager(t *testing.T) *Manager {
	d := t.TempDir()
	m := Open(d, events.Open(d))
	m.served[Network{"lan0", netip.MustParsePrefix("192.168.50.1/24")}] = func() {}
	m.Taken = func(proto string, port int) bool { return port == 51820 }
	m.Apply = func() error { return nil }
	m.External = func() netip.Addr { return netip.MustParseAddr("203.0.113.2") }
	return m
}

var tv, pc = netip.MustParseAddr("192.168.50.10"), netip.MustParseAddr("192.168.50.11")

func TestAdd(t *testing.T) {
	m := manager(t)
	for _, c := range []struct {
		from netip.Addr
		port int
		want error
	}{{tv, 3074, nil}, {tv, 3074, nil}, {pc, 3074, errTaken}, {tv, 443, errRefused}, {tv, 51820, errTaken},
		{netip.MustParseAddr("192.168.60.5"), 4000, errRefused}, {netip.MustParseAddr("192.168.50.1"), 4000, errRefused}} {
		if err := m.add(c.from, "udp", c.port, c.port, "", time.Hour); err != c.want {
			t.Errorf("%s asks for %d: %v", c.from, c.port, err)
		}
	}
	if m.remove(pc, "udp", 3074) {
		t.Error("a device closed the port of another one")
	}
	for i := range maxDevice + 5 {
		_ = m.add(tv, "tcp", 20000+i, 1000, "", time.Hour)
	}
	if n := len(m.Ports()); n != maxDevice {
		t.Errorf("%d ports for one device", n)
	}
	m.grants[0].Until = 1
	if n := len(m.Ports()); n != maxDevice-1 {
		t.Error("a port outlives its time")
	}
	m.served = map[Network]func(){}
	if len(m.Ports()) != 0 {
		t.Error("ports stay open after the owner took the permission away")
	}
}

func TestNATPMP(t *testing.T) {
	m := manager(t)
	if a := m.pmp([]byte{0, 0}, tv); len(a) != 12 || netip.AddrFrom4([4]byte(a[8:])) != netip.MustParseAddr("203.0.113.2") {
		t.Errorf("address: %v", a)
	}
	if a := m.pmp([]byte{2, 1, 0, 0}, tv); binary.BigEndian.Uint16(a[2:]) != 1 {
		t.Errorf("a PCP question must be told the version: %v", a)
	}
	ask := func(from netip.Addr, port, lease uint32) (code, got uint16) {
		q := []byte{0, 1, 0, 0}
		q = binary.BigEndian.AppendUint16(q, uint16(port))
		q = binary.BigEndian.AppendUint16(q, uint16(port))
		a := m.pmp(binary.BigEndian.AppendUint32(q, lease), from)
		return binary.BigEndian.Uint16(a[2:]), binary.BigEndian.Uint16(a[10:])
	}
	if c, p := ask(tv, 51820, 3600); c != 0 || p != 51821 {
		t.Errorf("a taken port: code %d port %d", c, p)
	}
	if c, _ := ask(tv, 51820, 0); c != 0 || len(m.Ports()) != 0 {
		t.Error("closing")
	}
	if m.pmp([]byte{0, 200, 0, 0}, tv) != nil || m.pmp(nil, tv) != nil {
		t.Error("answers to answers")
	}
}

func TestUPnP(t *testing.T) {
	m := manager(t)
	at := "192.168.50.1:8482"
	h := m.handler(at)
	call := func(from netip.Addr, action, args string, head bool) string {
		r := httptest.NewRequest("POST", "http://"+at+"/control", strings.NewReader(`<?xml version="1.0"?><s:Envelope xmlns:s="x"><s:Body><u:`+action+` xmlns:u="y">`+args+`</u:`+action+`></s:Body></s:Envelope>`))
		r.RemoteAddr = netip.AddrPortFrom(from, 999).String()
		if head {
			r.Header.Set("SOAPAction", `"`+service+"#"+action+`"`)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Body.String()
	}
	add := func(client string) string {
		return "<NewRemoteHost></NewRemoteHost><NewExternalPort>3074</NewExternalPort><NewProtocol>UDP</NewProtocol><NewInternalPort>3074</NewInternalPort><NewInternalClient>" + client +
			"</NewInternalClient><NewEnabled>1</NewEnabled><NewPortMappingDescription>Game &lt;b&gt;</NewPortMappingDescription><NewLeaseDuration>0</NewLeaseDuration>"
	}
	if s := call(tv, "AddPortMapping", add(pc.String()), true); !strings.Contains(s, "606") {
		t.Error("a device opened a port to another one:", s)
	}
	if s := call(tv, "AddPortMapping", add(tv.String()), false); !strings.Contains(s, "401") {
		t.Error("a web page could open ports:", s)
	}
	if s := call(tv, "AddPortMapping", add(tv.String()), true); strings.Contains(s, "Fault") || len(m.Ports()) != 1 || m.List()[0].Name != "Game b" {
		t.Error(s, m.List())
	}
	if s := call(pc, "GetGenericPortMappingEntry", "<NewPortMappingIndex>0</NewPortMappingIndex>", true); !strings.Contains(s, "713") {
		t.Error("another device sees the port:", s)
	}
	if s := call(tv, "GetGenericPortMappingEntry", "<NewPortMappingIndex>0</NewPortMappingIndex>", true); !strings.Contains(s, "<NewInternalClient>192.168.50.10<") {
		t.Error(s)
	}
	r := httptest.NewRequest("GET", "http://evil.example/igd.xml", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusMisdirectedRequest {
		t.Error("answers under another name")
	}
	q := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: " + igd + "\r\n\r\n"
	if l := m.found([]byte(q), at); len(l) != 1 || !strings.Contains(string(l[0]), "LOCATION: http://"+at+"/igd.xml") {
		t.Errorf("%q", l)
	}
}
