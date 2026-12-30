// Package exposure answers one question: what can the internet reach here?
package exposure

import (
	"bufio"
	"encoding/hex"
	"net/netip"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/config"
)

type Port struct {
	Proto  string `json:"proto"`
	Port   int    `json:"port"`
	Last   int    `json:"last"`   // end of a range
	Kind   string `json:"kind"`   // container | forward | router
	To     string `json:"to"`     // where it leads
	Name   string `json:"name"`   // name of the forward or open port
	Open   bool   `json:"open"`   // the internet reaches it
	Source string `json:"source"` // only from here
	Idle   bool   `json:"idle"`   // open, but no program answers now
}

// nft shows Docker's rules either translated or, as in our image, without the destination.
var dnat = regexp.MustCompile(`(?:ip daddr ([\d.]+) )?.*?\b(tcp|udp) dport (\d+)\b.*(?:\bdnat to ([\d.]+(?::\d+)?)|xt target "DNAT")`)

// Containers reads the ports that Docker publishes from its address translation rules.
func Containers(natTable string) []Port {
	out, seen := []Port{}, map[string]bool{}
	for l := range strings.Lines(natTable) {
		m := dnat.FindStringSubmatch(l)
		if m == nil || strings.Contains(l, "ip daddr 127.") || seen[m[2]+m[3]] {
			continue
		}
		seen[m[2]+m[3]] = true
		n, _ := strconv.Atoi(m[3])
		out = append(out, Port{Proto: m[2], Port: n, Last: n, Kind: "container", To: m[4]})
	}
	return out
}

// Allowed reports whether the settings let the internet reach a published container port.
func Allowed(c config.Config, proto string, port int) bool {
	if !c.CloseContainers {
		return true
	}
	for _, o := range c.ContainerPorts {
		if o.Proto == proto && o.Port == port {
			return true
		}
	}
	return false
}

// Listening returns the ports programs on the host listen on, other than for the host itself.
func Listening() []Port {
	out, seen := []Port{}, map[string]bool{}
	for _, f := range []struct{ file, proto, state string }{
		{"/proc/net/tcp", "tcp", "0A"}, {"/proc/net/tcp6", "tcp", "0A"}, {"/proc/net/udp", "udp", "07"}, {"/proc/net/udp6", "udp", "07"}} {
		fh, err := os.Open(f.file)
		if err != nil {
			continue
		}
		for s := bufio.NewScanner(fh); s.Scan(); {
			c := strings.Fields(s.Text())
			if len(c) < 4 || c[3] != f.state {
				continue
			}
			a, p, _ := strings.Cut(c[1], ":")
			n, err := strconv.ParseUint(p, 16, 16)
			if err != nil || n == 0 || loopback(a) || f.proto == "udp" && n >= 32768 { // client sockets
				continue
			}
			if k := f.proto + p; !seen[k] {
				seen[k] = true
				out = append(out, Port{Proto: f.proto, Port: int(n), Last: int(n), Kind: "router"})
			}
		}
		fh.Close()
	}
	return out
}

func loopback(h string) bool {
	b, err := hex.DecodeString(h)
	if err != nil {
		return false
	}
	for i := 0; i+3 < len(b); i += 4 { // each word is in the byte order of the machine
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	a, ok := netip.AddrFromSlice(b)
	return ok && a.Unmap().IsLoopback()
}

// Report combines what is published, forwarded and listening with what the firewall lets in.
func Report(c config.Config, containers, listening []Port) []Port {
	out := []Port{}
	managed := c.Mode == config.ModeManaged
	for _, f := range c.Forwards {
		for _, proto := range config.Protos(f.Proto) {
			out = append(out, Port{Proto: proto, Port: f.Port, Last: max(f.Port, f.PortEnd), Kind: "forward", Name: f.Name,
				To: f.ToIP + ":" + strconv.Itoa(f.ToPort), Open: managed && !f.Off, Source: f.Source})
		}
	}
	published := map[string]bool{}
	for _, p := range containers {
		published[p.Proto+strconv.Itoa(p.Port)] = true
		p.Open = !managed || Allowed(c, p.Proto, p.Port)
		out = append(out, p)
	}
	heard := map[string]bool{}
	for _, p := range listening {
		heard[p.Proto+strconv.Itoa(p.Port)] = true
		if published[p.Proto+strconv.Itoa(p.Port)] {
			continue // Docker's own helper for the same port
		}
		p.Open = !managed
		for _, o := range c.OpenPorts {
			if o.Proto == p.Proto && o.Port == p.Port {
				p.Open, p.Name = true, o.Name
			}
		}
		out = append(out, p)
	}
	for _, o := range c.OpenPorts { // open in the firewall, so whatever starts there is reachable
		if k := o.Proto + strconv.Itoa(o.Port); managed && !heard[k] && !published[k] {
			out = append(out, Port{Proto: o.Proto, Port: o.Port, Last: o.Port, Kind: "router", Name: o.Name, Open: true, Idle: true})
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Open != out[b].Open {
			return out[a].Open
		}
		return out[a].Port < out[b].Port
	})
	return out
}
