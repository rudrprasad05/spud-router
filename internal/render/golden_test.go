package render

import (
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/rudrprasad05/spud-router/internal/config"
)

var update = flag.Bool("update", false, "rewrite the expected files")

// example uses every kind of rule once.
func example() Resolved {
	net := func(id, link, addr, access string, vlan int, dns ...string) Net {
		return Net{Network: config.Network{ID: id, Name: id, VLAN: vlan, Address: addr, Access: access,
			DHCP: config.DHCP{Mode: config.ServiceBuiltin, Start: strings.Replace(addr, ".1/24", ".100", 1), End: strings.Replace(addr, ".1/24", ".200", 1), LeaseMinutes: 60, DNS: dns}},
			Parent: "lan0", Link: link}
	}
	c := config.Default()
	c.Mode = config.ModeManaged
	c.Blocked = []string{"02:00:00:00:00:0b", "ip:192.168.50.66"}
	c.Forwards = []config.Forward{{Name: "web", Proto: "tcp", Port: 8080, ToIP: "192.168.50.42", ToPort: 80}}
	c.OpenPorts = []config.OpenPort{{Name: "vpn", Proto: "udp", Port: 51820}}
	c.Limits = []config.Limit{{Target: "device:02:00:00:00:00:0a", Down: 4000, Up: 1000}, {Target: "network:guest", Down: 9000}}
	c.Reservations = []config.Reservation{{MAC: "02:00:00:00:00:0a", IP: "192.168.50.42", Name: "laptop"}}
	return Resolved{Config: c, WAN: []string{"wan0", "wan1"}, Trusted: []string{"docker0", "tun9"}, Tunnels: []string{"tun9"},
		Links: []Link{{Interface: "wan0", Address: "203.0.113.2"}, {Interface: "wan1", Address: "192.0.2.2"}},
		Nets: []Net{net("home", "lan0", "192.168.50.1/24", config.AccessFull, 0), net("guest", "lan0.20", "192.168.60.1/24", config.AccessInternet, 20, "192.168.50.42"),
			net("iot", "lan0.30", "192.168.70.1/24", config.AccessIsolated, 30)},
		Live: Runtime{Active: "wan0", Paused: []string{"network:iot"}, Devices: map[string][]string{"02:00:00:00:00:0a": {"192.168.50.42"}}}}
}

// The whole ruleset, so that any change to it is seen in review.
func TestGolden(t *testing.T) {
	r := example()
	for name, got := range map[string]string{"ruleset.nft": NFT(r), "dnsmasq.conf": Dnsmasq(r, "/data/dnsmasq", "dnsmasq", "dnsmasq")} {
		f := "testdata/" + name
		if *update {
			_ = os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(f, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s changed. If that is intended, run: go test ./internal/render -update", name)
		}
	}
}

func TestLinkNamesDiffer(t *testing.T) {
	a, b := LinkName("enx0200000000a1", 20), LinkName("enx0200000000b2", 20)
	if a == b || len(a) > 15 || len(b) > 15 {
		t.Fatal(a, b)
	}
}

func TestRulesIgnoreWhatRuns(t *testing.T) {
	a, b := example(), example()
	b.Live = Runtime{}
	b.Links[0].Address = "203.0.113.99"
	if Rules(a) != Rules(b) {
		t.Fatal("a new address or a pause must not reload the ruleset")
	}
	if b.Links[0].Address == "" {
		t.Fatal("the original was changed")
	}
}

// A limited device that is not seen anywhere yet has its class ready on every network.
func TestLimitBeforeDeviceAppears(t *testing.T) {
	r := example()
	r.Live.Devices = nil
	s := Shape(r)
	for _, n := range []string{"lan0", "lan0.20", "lan0.30"} {
		if !strings.Contains(s.Root[n], "classid 5d0:1000 ") {
			t.Errorf("no class on %s:\n%s", n, s.Root[n])
		}
	}
}
