package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeys(t *testing.T) {
	dir := t.TempDir()
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	read, _ := a.NewKey("Grafana", false)
	write, _ := a.NewKey("Script", true)
	a, _ = Open(dir) // they survive a restart
	for h, want := range map[string][2]bool{"Bearer " + read: {false, true}, "Bearer " + write: {true, true}, read: {}, "": {},
		"Bearer ": {}, "Bearer spud_": {}, "Bearer " + read + "0": {}, "bearer " + read: {}} {
		if w, ok := a.Key(h); w != want[0] || ok != want[1] {
			t.Errorf("%.12s…: %v %v, want %v", h, w, ok, want)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keys.json")); strings.Contains(string(b), read) {
		t.Error("the key itself is on disk")
	}
	l := a.Keys()
	if len(l) != 2 || l[0].Hash != "" || l[0].Used == 0 {
		t.Errorf("list: %+v", l)
	}
	if a.DeleteKey(l[0].ID) != nil {
		t.Fatal("delete")
	}
	if _, ok := a.Key("Bearer " + read); ok {
		t.Error("a deleted key still works")
	}
}
