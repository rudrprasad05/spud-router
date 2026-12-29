package devices

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/monitor"
)

func open(t *testing.T) *Registry {
	d := t.TempDir()
	r, err := Open(d, events.Open(d))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func nb(mac, ip string) neighbor {
	return neighbor{mac: mac, iface: "eth0", ip: netip.MustParseAddr(ip), confirmed: true}
}

func TestMerge(t *testing.T) {
	r := open(t)
	now := time.Now()
	r.merge([]neighbor{nb("00:00:5e:00:53:01", "192.168.70.3")}, map[string]string{"192.168.70.3": "nas"}, now)
	r.merge([]neighbor{nb("00:00:5e:00:53:01", "192.168.70.3"), nb("02:00:5e:30:00:02", "192.168.70.9")}, nil, now)
	a, b := r.m["00:00:5e:00:53:01"], r.m["02:00:5e:30:00:02"]
	if !a.Known || a.Host != "nas" || a.Vendor == "" {
		t.Errorf("first inventory: %+v", a)
	}
	if b.Known || !b.Randomized {
		t.Errorf("a later device must be new and randomized: %+v", b)
	}
	if len(r.log.List()) != 1 {
		t.Errorf("only the later device is news: %+v", r.log.List())
	}
}

// One card with many addresses is a repeater: its clients must stay apart.
func TestRepeater(t *testing.T) {
	r := open(t)
	const mac = "02:00:5e:10:00:01"
	var ns []neighbor
	for i := range 4 {
		ns = append(ns, nb(mac, fmt.Sprintf("192.168.70.%d", 117+i)))
	}
	r.merge(ns, nil, time.Now())
	if d := r.m[mac]; !d.Repeater || len(d.IPs) != 0 {
		t.Errorf("%+v", d)
	}
	if d := r.m["ip:192.168.70.118"]; d == nil || d.Via != mac {
		t.Errorf("%+v", d)
	}
	r.merge(ns[:1], nil, time.Now())
	if len(r.m) != 5 || !r.m[mac].Repeater {
		t.Error("a repeater stays one when its clients leave")
	}
}

func TestCount(t *testing.T) {
	r := open(t)
	now := time.Now()
	r.merge([]neighbor{nb("00:00:5e:00:53:01", "192.168.70.3")}, nil, now)
	d := r.m["00:00:5e:00:53:01"]
	at := func(s int, v uint64) {
		r.Count(map[monitor.Flow]uint64{{Card: "wan0", IP: "192.168.70.3"}: v}, nil, now.Add(time.Duration(s)*time.Second))
	}
	at(0, 1000) // baseline: may include traffic counted before a restart
	at(10, 1500)
	if d.Up != 500 || d.UpRate != 50 {
		t.Errorf("up %d rate %f", d.Up, d.UpRate)
	}
	at(20, 200) // the table was replaced
	if d.Up != 700 {
		t.Errorf("after reset: %d", d.Up)
	}
}

// Three addresses for a while do not make a repeater for good.
func TestRepeaterEnds(t *testing.T) {
	r := open(t)
	const mac = "02:00:5e:10:00:02"
	now := time.Now()
	ns := []neighbor{nb(mac, "192.168.70.10"), nb(mac, "192.168.70.11"), nb(mac, "192.168.70.12")}
	r.merge(ns, nil, now)
	if got := r.Addresses(mac); len(got) != 3 {
		t.Errorf("a limit on the hardware address must cover all of them: %v", got)
	}
	r.merge(ns[:1], nil, now.Add(repeaterFor+time.Hour))
	if d := r.m[mac]; d.Repeater || len(d.IPs) != 1 || len(r.m) != 1 {
		t.Errorf("%+v, %d entries", d, len(r.m))
	}
	r.merge(ns, nil, now)
	one := true
	if err := r.Update(mac, "server", &one); err != nil {
		t.Fatal(err)
	}
	r.merge(ns, nil, now)
	if d := r.m[mac]; d.Repeater || len(d.IPs) != 3 {
		t.Errorf("the owner said it is one device: %+v", d)
	}
}

func TestListIsBounded(t *testing.T) {
	r := open(t)
	now := time.Now()
	r.merge([]neighbor{nb("02:00:5e:00:00:01", "192.168.70.2")}, nil, now)
	r.m["02:00:5e:00:00:01"].Name = "kept"
	for i := range maxDevices + 500 {
		r.merge([]neighbor{nb(fmt.Sprintf("02:00:5e:01:%02x:%02x", i>>8, i&255), "192.168.71.9")}, nil, now.Add(time.Duration(i)*time.Second))
	}
	if len(r.m) > maxDevices || r.m["02:00:5e:00:00:01"] == nil {
		t.Errorf("%d entries", len(r.m))
	}
	r.merge([]neighbor{nb("02:00:5e:00:00:03", "192.168.70.3")}, nil, now.Add(2*forgetAfter))
	if len(r.m) != 2 {
		t.Errorf("%d entries, want the named and the new one", len(r.m))
	}
}

func TestDamagedList(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "devices.json"), []byte("["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(d, events.Open(d)); err != nil {
		t.Fatal("a damaged list must not stop the router", err)
	}
}
