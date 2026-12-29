package config

import (
	"strings"
	"testing"
)

func TestParsePorts(t *testing.T) {
	for in, want := range map[string]string{"": "", "80": "80", " 443, 80 ": "80 443", "8000-8010,22": "22 8000-8010", "5-5": "5",
		"0": "!", "70000": "!", "9-8": "!", "80,80": "!", "1-10,5": "!", "http": "!", "80;drop": "!", "-5": "!"} {
		l, err := ParsePorts(in)
		got := strings.Join(l, " ")
		if err != nil {
			got = "!"
		}
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestRulesAndForwards(t *testing.T) {
	base := func() Config {
		c := Default()
		const mac = "02:00:00:00:00:01"
		c.Interfaces[mac] = RoleLAN
		off := DHCP{Mode: ServiceOff}
		c.Networks = []Network{{ID: "home", Name: "Home", Parent: mac, Address: "192.168.50.1/24", Access: AccessFull, DHCP: off},
			{ID: "iot", Name: "IoT", Parent: mac, VLAN: 5, Address: "192.168.70.1/24", Access: AccessIsolated, DHCP: off}}
		return c
	}
	fwd := func(f Forward) func(*Config) {
		return func(c *Config) { f.Name, f.ToIP = "x", "192.168.50.9"; c.Forwards = append(c.Forwards, f) }
	}
	rule := func(r Rule) func(*Config) {
		return func(c *Config) { r.Name, r.Action = "r", RuleAllow; c.Rules = append(c.Rules, r) }
	}
	for name, tc := range map[string]struct {
		change []func(*Config)
		bad    string
	}{
		"range":              {[]func(*Config){fwd(Forward{Proto: "both", Port: 5000, PortEnd: 5010, ToPort: 5000})}, ""},
		"range moves":        {[]func(*Config){fwd(Forward{Proto: "tcp", Port: 5000, PortEnd: 5010, ToPort: 80})}, "keeps its port numbers"},
		"range backwards":    {[]func(*Config){fwd(Forward{Proto: "tcp", Port: 5000, PortEnd: 4000, ToPort: 5000})}, "ends before"},
		"overlap":            {[]func(*Config){fwd(Forward{Proto: "both", Port: 5000, PortEnd: 5010, ToPort: 5000}), fwd(Forward{Proto: "udp", Port: 5005, ToPort: 1})}, "same port"},
		"overlap, one off":   {[]func(*Config){fwd(Forward{Proto: "tcp", Port: 50, ToPort: 5}), fwd(Forward{Proto: "tcp", Port: 50, ToPort: 1, Off: true})}, ""},
		"other sender":       {[]func(*Config){fwd(Forward{Proto: "tcp", Port: 50, ToPort: 5}), fwd(Forward{Proto: "tcp", Port: 50, ToPort: 1, Source: "198.51.100.0/24"})}, ""},
		"bad sender":         {[]func(*Config){fwd(Forward{Proto: "tcp", Port: 50, ToPort: 5, Source: "198.51.100.1/24"})}, "not an address"},
		"rule":               {[]func(*Config){rule(Rule{From: "iot", To: "home", ToIP: "192.168.50.9", Proto: "tcp", Ports: "8123"})}, ""},
		"rule to itself":     {[]func(*Config){rule(Rule{From: "iot", To: "iot", Proto: "any"})}, "directly"},
		"rule elsewhere":     {[]func(*Config){rule(Rule{From: "iot", To: "home", ToIP: "192.168.70.9", Proto: "any"})}, "not in Home"},
		"rule wider":         {[]func(*Config){rule(Rule{From: "iot", FromIP: "192.168.0.0/16", To: "home", Proto: "any"})}, "not in IoT"},
		"rule no network":    {[]func(*Config){rule(Rule{From: "gone", To: "home", Proto: "any"})}, "not a network"},
		"ports without tcp":  {[]func(*Config){rule(Rule{From: "iot", To: "home", Proto: "icmp", Ports: "80"})}, "need TCP"},
		"same rule name":     {[]func(*Config){rule(Rule{From: "iot", To: "home", Proto: "any"}), rule(Rule{From: "home", To: "iot", Proto: "any"})}, "two rules"},
		"wildcard name":      {[]func(*Config){func(c *Config) { c.DNS.Records = []Record{{"*.apps.lan", "192.168.50.9"}} }}, ""},
		"name with new line": {[]func(*Config){func(c *Config) { c.DNS.Records = []Record{{"a.lan\nserver=1.1.1.1", "192.168.50.9"}} }}, "not valid"},
		"zone":               {[]func(*Config){func(c *Config) { c.DNS.Zones = []Zone{{"corp.example", "10.0.0.53"}} }}, ""},
		"zone twice":         {[]func(*Config){func(c *Config) { c.DNS.Zones = []Zone{{"a.example", "10.0.0.53"}, {"a.example", "10.0.0.54"}} }}, "twice"},
	} {
		c := base()
		for _, f := range tc.change {
			f(&c)
		}
		err := Normalize(c).Validate()
		if (err == nil) != (tc.bad == "") || err != nil && !strings.Contains(err.Error(), tc.bad) {
			t.Errorf("%s: %v, want %q", name, err, tc.bad)
		}
	}
}
