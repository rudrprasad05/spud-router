package config

import (
	"strings"
	"testing"
)

const mac = "00:e0:4c:68:0d:a6"

func good() Config {
	c := Default()
	c.Mode = ModeManaged
	c.Interfaces = map[string]string{mac: RoleLAN}
	c.Networks = []Network{{ID: "home", Name: "Home", Parent: mac, Address: "192.168.2.1/24", Access: AccessFull,
		DHCP: DHCP{Mode: ServiceBuiltin, Start: "192.168.2.100", End: "192.168.2.200", LeaseMinutes: 720}}}
	return c
}

func TestValidate(t *testing.T) {
	if err := good().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		change func(*Config)
		want   string
	}{
		"overlap": {func(c *Config) {
			n := c.Networks[0]
			n.ID, n.Name, n.VLAN, n.Address = "b", "B", 5, "192.168.2.129/25"
			n.DHCP.Mode = ServiceOff
			c.Networks = append(c.Networks, n)
		}, "overlapping"},
		"router in range":     {func(c *Config) { c.Networks[0].DHCP.Start = "192.168.2.1" }, "router's own"},
		"range outside":       {func(c *Config) { c.Networks[0].DHCP.End = "192.168.3.2" }, "must be inside"},
		"broadcast":           {func(c *Config) { c.Networks[0].DHCP.End = "192.168.2.255" }, "must be inside"},
		"public":              {func(c *Config) { c.Networks[0].Address = "8.8.8.1/24" }, "not a private"},
		"wan as lan":          {func(c *Config) { c.Interfaces[mac] = RoleWAN }, "LAN role"},
		"dnsmasq injection":   {func(c *Config) { c.Domain = "lan\ndhcp-script=/bin/sh" }, "not a valid name"},
		"host injection":      {func(c *Config) { c.Reservations = []Reservation{{mac, "192.168.2.5", "a\nb"}} }, "letters, digits"},
		"mac injection":       {func(c *Config) { c.Blocked = []string{"} drop"} }, "not a hardware"},
		"id injection":        {func(c *Config) { c.Networks[0].ID = "a,b" }, "invalid"},
		"reservation outside": {func(c *Config) { c.Reservations = []Reservation{{mac, "10.0.0.5", ""}} }, "not in any network"},
		"reservation twice":   {func(c *Config) { c.Reservations = []Reservation{{mac, "192.168.2.5", ""}, {mac, "192.168.2.6", ""}} }, "twice"},
		"forward twice":       {func(c *Config) { f := Forward{"x", "tcp", 80, "192.168.2.5", 80}; c.Forwards = []Forward{f, f} }, "forwarded twice"},
		"forward outside":     {func(c *Config) { c.Forwards = []Forward{{"x", "tcp", 80, "1.2.3.4", 80}} }, "not in any network"},
	}
	for name, tc := range cases {
		c := good()
		tc.change(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}
