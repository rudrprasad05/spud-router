package auth

import (
	"errors"
	"testing"
	"time"
)

func TestCodeMatchesTheStandard(t *testing.T) {
	// RFC 6238, appendix B, last six digits. The secret is "12345678901234567890".
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 20000000000: "353130"} {
		if got := codeAt(secret, at/period); got != want {
			t.Errorf("at %d: %s, wanted %s", at, got, want)
		}
	}
}

func TestAppAndViewer(t *testing.T) {
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const from, pw = "192.0.2.1", "long enough pw"
	if _, err := a.Setup(from, a.token, pw); err != nil {
		t.Fatal(err)
	}
	secret, _ := NewSecret("home")
	now := time.Now().Unix() / period
	if a.EnableApp(secret, "000000x") == nil {
		t.Error("enabled without proof")
	}
	if err := a.EnableApp(secret, codeAt(secret, now)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Login(from, pw, ""); !errors.Is(err, ErrCode) {
		t.Error("no code asked:", err)
	}
	if _, err := a.Login(from, pw, codeAt(secret, now)); !errors.Is(err, ErrBad) {
		t.Error("a used code worked again:", err)
	}
	if _, err := a.Login(from, "wrong password", codeAt(secret, now+1)); !errors.Is(err, ErrWrong) {
		t.Error("a code without the password:", err)
	}
	if s, err := a.Login(from, pw, codeAt(secret, now+1)); err != nil {
		t.Error(err)
	} else if view, ok := a.Valid(s.Token, s.Key); view || !ok {
		t.Error("the owner may only look")
	}
	if a.SetViewer(pw) == nil {
		t.Error("the owner's password became the viewer's")
	}
	if err := a.SetViewer("looking only"); err != nil {
		t.Fatal(err)
	}
	s, err := a.Login(from, "looking only", "")
	if err != nil {
		t.Fatal(err)
	}
	if view, ok := a.Valid(s.Token, s.Key); !view || !ok {
		t.Error("a viewer got more")
	}
	if _, err := a.Change(from, "looking only", "", "a new password"); err == nil {
		t.Error("a viewer changed the password")
	}
	if a.DisableApp(from, "looking only", "") == nil {
		t.Error("a viewer switched the app off")
	}
	if err := a.SetViewer(""); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Valid(s.Token, s.Key); ok {
		t.Error("a removed viewer is still signed in")
	}
	b, err := Open(a.dir)
	if err != nil || !b.Second().App || b.Second().Viewer {
		t.Error("not kept over a restart", err)
	}
}
