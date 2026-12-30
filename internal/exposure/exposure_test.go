package exposure

import (
	"testing"

	"github.com/rudrprasad05/spud-router/internal/config"
)

const nat = `table ip nat {
	chain DOCKER {
		iifname != "br-1" tcp dport 8096 counter packets 0 bytes 0 xt target "DNAT"
		iifname != "docker0" udp dport 53 counter packets 0 bytes 0 dnat to 172.17.0.2:5353
		ip daddr 127.0.0.1 iifname != "docker0" tcp dport 5432 counter packets 0 bytes 0 xt target "DNAT"
		ip saddr 172.26.0.0/16 counter packets 1 bytes 48 xt target "MASQUERADE"
	}
}`

func TestReport(t *testing.T) {
	c := config.Default()
	c.Mode, c.CloseContainers = config.ModeManaged, true
	c.ContainerPorts = []config.OpenPort{{Name: "Films", Proto: "tcp", Port: 8096}}
	c.OpenPorts = []config.OpenPort{{Name: "VPN", Proto: "udp", Port: 51820}}
	c.Forwards = []config.Forward{{Name: "Game", Proto: "both", Port: 1000, PortEnd: 1010, ToIP: "192.168.50.9", ToPort: 1000}, {Name: "Old", Proto: "tcp", Port: 9, ToIP: "192.168.50.9", ToPort: 9, Off: true}}
	l := Report(c, Containers(nat), []Port{{Proto: "tcp", Port: 8096}, {Proto: "tcp", Port: 22}, {Proto: "udp", Port: 51820}})
	open := map[int]bool{}
	for _, p := range l {
		open[p.Port] = open[p.Port] || p.Open
	}
	want := map[int]bool{8096: true, 53: false, 51820: true, 22: false, 1000: true, 9: false}
	for p, o := range want {
		if v, ok := open[p]; !ok || v != o {
			t.Errorf("port %d: open %v, listed %v", p, v, ok)
		}
	}
	if len(open) != len(want) || len(l) != 7 {
		t.Errorf("%d entries: %+v", len(l), l)
	}
	idle := Report(c, nil, nil)
	if n := len(idle); n != 4 || !idle[3].Open && !idle[2].Open {
		t.Errorf("an open port without a program is missing: %+v", idle)
	}
	c.CloseContainers = false
	if !Allowed(c, "udp", 53) {
		t.Error("Docker decides unless the owner closes it")
	}
}

func TestLoopback(t *testing.T) {
	for h, want := range map[string]bool{"0100007F": true, "00000000": false, "0232A8C0": false, "00000000000000000000000001000000": true, "x": false} {
		if loopback(h) != want {
			t.Errorf("%s", h)
		}
	}
}
