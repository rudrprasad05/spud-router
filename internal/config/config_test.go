package config

import (
	"strings"
	"testing"
	"time"
)

const mac = "02:00:5e:10:00:02"

func good() Config {
	c := Default()
	c.Mode = ModeManaged
	c.Interfaces = map[string]string{mac: RoleLAN}
	c.Networks = []Network{{ID: "home", Name: "Home", Parent: mac, Address: "192.168.70.1/24", Access: AccessFull,
		DHCP: DHCP{Mode: ServiceBuiltin, Start: "192.168.70.100", End: "192.168.70.200", LeaseMinutes: 720}}}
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
			n.ID, n.Name, n.VLAN, n.Address = "b", "B", 5, "192.168.70.129/25"
			n.DHCP.Mode = ServiceOff
			c.Networks = append(c.Networks, n)
		}, "overlapping"},
		"router in range":     {func(c *Config) { c.Networks[0].DHCP.Start = "192.168.70.1" }, "router's own"},
		"range outside":       {func(c *Config) { c.Networks[0].DHCP.End = "192.168.3.2" }, "must be inside"},
		"broadcast":           {func(c *Config) { c.Networks[0].DHCP.End = "192.168.70.255" }, "must be inside"},
		"public":              {func(c *Config) { c.Networks[0].Address = "8.8.8.1/24" }, "not a private"},
		"wan as lan":          {func(c *Config) { c.Interfaces[mac] = RoleWAN }, "LAN role"},
		"dnsmasq injection":   {func(c *Config) { c.Domain = "lan\ndhcp-script=/bin/sh" }, "not a valid name"},
		"host injection":      {func(c *Config) { c.Reservations = []Reservation{{mac, "192.168.70.5", "a\nb"}} }, "letters, digits"},
		"mac injection":       {func(c *Config) { c.Blocked = []string{"} drop"} }, "not a hardware"},
		"id injection":        {func(c *Config) { c.Networks[0].ID = "a,b" }, "invalid"},
		"reservation outside": {func(c *Config) { c.Reservations = []Reservation{{mac, "10.0.0.5", ""}} }, "not in any network"},
		"reservation twice":   {func(c *Config) { c.Reservations = []Reservation{{mac, "192.168.70.5", ""}, {mac, "192.168.70.6", ""}} }, "twice"},
		"forward twice": {func(c *Config) {
			f := Forward{Name: "x", Proto: "tcp", Port: 80, ToIP: "192.168.70.5", ToPort: 80}
			c.Forwards = []Forward{f, f}
		}, "same port"},
		"forward outside": {func(c *Config) {
			c.Forwards = []Forward{{Name: "x", Proto: "tcp", Port: 80, ToIP: "1.2.3.4", ToPort: 80}}
		}, "not in any network"},
		"limit injection":  {func(c *Config) { c.Limits = []Limit{{"device:} drop", 100, 0}} }, "not a device"},
		"limit no network": {func(c *Config) { c.Limits = []Limit{{"network:x", 100, 0}} }, "not a device"},
		"limit too slow":   {func(c *Config) { c.Limits = []Limit{{"network:home", 1, 0}} }, "between 0.064"},
		"limit empty":      {func(c *Config) { c.Limits = []Limit{{"network:home", 0, 0}} }, "no speed"},
		"minimum too high": {func(c *Config) { c.WANs = []WAN{{MAC: mac, Down: 1000, MinDown: 2000, ResetDay: 1, AtLimit: "stop"}} }, "above its own"},
		"reset day":        {func(c *Config) { c.WANs = []WAN{{MAC: mac, ResetDay: 31, AtLimit: "stop"}} }, "reset day"},
		"schedule time": {func(c *Config) {
			c.Schedules = []Schedule{{"Night", []string{"network:home"}, []int{1}, "9:00", "24:00"}}
		}, "two different times"},
		"time zone": {func(c *Config) { c.Timezone = "Mars/Base" }, "unknown time zone"},
	}
	for name, tc := range cases {
		c := good()
		tc.change(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

func TestSchedule(t *testing.T) {
	night := Schedule{Days: []int{5}, From: "21:00", To: "07:00"} // Friday night
	day := Schedule{Days: []int{5}, From: "08:00", To: "12:00"}
	at := func(s string) time.Time { v, _ := time.Parse("2006-01-02 15:04", s); return v }
	for when, want := range map[string][2]bool{ // 2027-01-01 is a Friday
		"2027-01-01 06:59": {false, false}, "2027-01-01 08:00": {false, true}, "2027-01-01 12:00": {false, false},
		"2027-01-01 21:00": {true, false}, "2027-01-02 06:59": {true, false}, "2027-01-02 07:00": {false, false},
		"2027-01-02 21:00": {false, false},
	} {
		if night.ActiveAt(at(when)) != want[0] || day.ActiveAt(at(when)) != want[1] {
			t.Errorf("%s: night %v, day %v", when, night.ActiveAt(at(when)), day.ActiveAt(at(when)))
		}
	}
}

func TestLinks(t *testing.T) {
	c := Default()
	c.Interfaces = map[string]string{"02:00:00:00:00:0a": RoleWAN, "02:00:00:00:00:0b": RoleWAN, "02:00:00:00:00:0c": RoleLAN}
	c.WANs = []WAN{{MAC: "02:00:00:00:00:0c"}, {MAC: "02:00:00:00:00:0b", Name: "Fibre"}}
	l := c.Links()
	if len(l) != 2 || l[0].Name != "Fibre" || l[1].MAC != "02:00:00:00:00:0a" {
		t.Errorf("%+v", l)
	}
}
