package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/events"
)

func TestSplit(t *testing.T) {
	const table = "table inet spudrouter {\n\tset wan {\n\t\ttype ifname\n\t\telements = { \"a\" }\n\t}\n\tset paused_ip {\n\t\telements = { 192.0.2.1 }\n\t}\n" +
		"\tset up {\n\t\telements = { \"a\" . 192.0.2.9 expires 5s }\n\t}\n\tchain input {\n\t\tdrop\n\t}\n}\n"
	rules, sets, _ := strings.Cut(split(table, []string{"paused_ip"}), setsBelow)
	if !strings.Contains(rules, "set wan") || !strings.Contains(rules, "drop") || strings.Contains(rules, "192.0.2") {
		t.Errorf("rules: %s", rules)
	}
	if !strings.Contains(sets, "192.0.2.1") || strings.Contains(sets, "expires") {
		t.Errorf("sets: %s", sets)
	}
}

func TestDamagedConfig(t *testing.T) {
	d := t.TempDir()
	log := events.Open(d)
	e, err := Open(d, log)
	if err != nil {
		t.Fatal(err)
	}
	good := config.Default()
	good.Revision, good.Domain = 1, "good.lan"
	if err := e.commit(good); err != nil {
		t.Fatal(err)
	}
	bad := good
	bad.Revision, bad.Domain = 2, "not valid!"
	if err := e.commit(bad); err != nil { // as if written by a broken version
		t.Fatal(err)
	}
	for _, text := range []string{"{", "null{", ""} {
		if err := os.WriteFile(filepath.Join(d, "config.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if e, err = Open(d, log); err != nil || e.Active().Domain != "good.lan" {
			t.Fatalf("%q: %v %v", text, err, e.Active().Domain)
		}
	}
	if err := os.WriteFile(filepath.Join(d, "owned.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if e, err = Open(d, log); err != nil || !e.owned.Routes {
		t.Fatal("must assume that our routes may exist", err)
	}
}

func TestDescribeFailback(t *testing.T) {
	a, b := config.Default(), config.Default()
	b.FailbackMinutes = 5
	if len(Describe(a, b)) != 1 {
		t.Fatal("a change must be shown before it goes live")
	}
}
