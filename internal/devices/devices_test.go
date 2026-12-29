package devices

import (
	"fmt"
	"github.com/spud/router/internal/monitor"
	"net/netip"
	"testing"
	"time"

	"github.com/spud/router/internal/events"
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
