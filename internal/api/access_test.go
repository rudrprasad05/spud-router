package api

import (
	"net/netip"
	"testing"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/netstate"
)

func TestAllowed(t *testing.T) {
	const lanMAC, wanMAC, newMAC = "02:00:00:00:00:01", "02:00:00:00:00:02", "02:00:00:00:00:03"
	ifs := []netstate.Interface{
		{Index: 2, Name: "lan0", Kind: "ethernet", MAC: lanMAC, Role: config.RoleLAN, Addresses: []string{"192.168.50.1/24"}},
		{Index: 3, Name: "wan0", Kind: "ethernet", MAC: wanMAC, Role: config.RoleWAN, HasDefault: true, Addresses: []string{"10.0.0.2/24"}},
		{Index: 4, Name: "new0", Kind: "ethernet", MAC: newMAC, Role: config.RoleLAN, Addresses: []string{"192.168.90.1/24"}},
		{Index: 5, Name: "lan0.20", Kind: "vlan", Parent: "lan0", MAC: lanMAC},
		{Index: 6, Name: "wan0.7", Kind: "vlan", Parent: "wan0", MAC: wanMAC},
		{Index: 7, Name: "docker0", Kind: "container"},
		{Index: 8, Name: "tailscale0", Kind: "tunnel"},
		{Index: 9, Name: "wg0", Kind: "tunnel", HasDefault: true},
		{Index: 10, Name: "odd0", Kind: "other"},
	}
	managed := config.Default()
	managed.Mode = config.ModeManaged
	managed.Interfaces = map[string]string{lanMAC: config.RoleLAN, wanMAC: config.RoleWAN}
	fresh := config.Default()
	one := []netstate.Interface{ifs[1]}
	for _, c := range []struct {
		name  string
		index int
		from  string
		ifs   []netstate.Interface
		conf  config.Config
		want  bool
	}{
		{"loopback", 1, "127.0.0.1", ifs, managed, true},
		{"home", 2, "192.168.50.9", ifs, managed, true},
		{"home VLAN", 5, "192.168.60.9", ifs, managed, true},
		{"internet", 3, "198.51.100.1", ifs, managed, false},
		{"internet neighbour with a home address", 3, "192.168.50.9", ifs, managed, false},
		{"internet neighbour over IPv6", 3, "fe80::1", ifs, managed, false},
		{"VLAN on the internet card", 6, "10.0.0.9", ifs, managed, false},
		{"unknown card", 4, "192.168.90.2", ifs, managed, false},
		{"container", 7, "172.17.0.2", ifs, managed, true},
		{"VPN into the house", 8, "100.64.0.9", ifs, managed, true},
		{"VPN used as internet", 9, "10.2.0.1", ifs, managed, false},
		{"other interface", 10, "192.168.50.9", ifs, managed, false},
		{"unknown arrival", 0, "192.168.50.9", ifs, managed, false},
		{"before setup, inside", 2, "192.168.50.9", ifs, fresh, true},
		{"before setup, internet side", 3, "10.0.0.9", ifs, fresh, false},
		{"one card, same network", 3, "10.0.0.9", one, fresh, true},
		{"one card, link-local", 3, "fe80::9", one, fresh, true},
		{"one card, from outside", 3, "198.51.100.1", one, fresh, false},
		{"one card, IPv6 from outside", 3, "2001:db8::1", one, fresh, false},
	} {
		if got := allowed(c.index, netip.MustParseAddr(c.from), c.ifs, c.conf); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestFailuresDoNotFillTheLog(t *testing.T) {
	log := events.Open(t.TempDir())
	var f failures
	for i := range 5000 {
		f.note(log, netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}).String())
		f.note(log, "192.0.2.1")
	}
	if n := len(log.List()); n > 260 {
		t.Fatalf("%d entries", n)
	}
}
