package flows

import (
	"net"
	"testing"

	"github.com/vishvananda/netlink"
)

func TestSum(t *testing.T) {
	ip := net.ParseIP
	out := func(port uint16) *netlink.ConntrackFlow {
		return &netlink.ConntrackFlow{Forward: netlink.IPTuple{SrcIP: ip("192.168.50.42"), DstIP: ip("198.51.100.7"), SrcPort: port, DstPort: 443, Protocol: 6, Bytes: 10},
			Reverse: netlink.IPTuple{SrcIP: ip("198.51.100.7"), DstIP: ip("203.0.113.2"), SrcPort: 443, DstPort: port, Protocol: 6, Bytes: 100}}
	}
	in := &netlink.ConntrackFlow{Forward: netlink.IPTuple{SrcIP: ip("198.51.100.9"), DstIP: ip("203.0.113.2"), SrcPort: 5000, DstPort: 8080, Protocol: 6, Bytes: 7},
		Reverse: netlink.IPTuple{SrcIP: ip("192.168.50.42"), DstIP: ip("198.51.100.9"), SrcPort: 80, DstPort: 5000, Protocol: 6, Bytes: 9}}
	other := out(3)
	other.Forward.SrcIP = ip("192.168.50.43")
	l := sum([]*netlink.ConntrackFlow{out(1), out(2), in, other}, []string{"192.168.50.42"})
	if len(l) != 2 || l[0].Count != 2 || l[0].Down != 200 || l[0].Up != 20 || l[0].Port != 443 {
		t.Fatalf("%+v", l)
	}
	if f := l[1]; !f.In || f.Port != 80 || f.To != "198.51.100.9" || f.Down != 7 || f.Up != 9 {
		t.Errorf("%+v", f)
	}
}
