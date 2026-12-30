package auth

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func valid(a *Auth, s Session) bool { return half(a, s.Token, s.Key) }

func half(a *Auth, token, key string) bool { _, ok := a.Valid(token, key); return ok }

func TestAuth(t *testing.T) {
	d := t.TempDir()
	a, err := Open(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Setup("192.0.2.1", "nope", "long enough pw"); !errors.Is(err, ErrToken) {
		t.Fatal(err)
	}
	if _, err := a.Setup("192.0.2.1", a.SetupCode(), "short"); !errors.Is(err, ErrShort) {
		t.Fatal(err)
	}
	s1, err := a.Setup("192.0.2.1", a.SetupCode(), "long enough pw")
	if err != nil || !valid(a, s1) || half(a, "x", "y") || half(a, s1.Token, "") || half(a, s1.Token, s1.Token) {
		t.Fatal(err)
	}
	if _, err := a.Setup("192.0.2.1", "", "another long pw"); !errors.Is(err, ErrSetup) {
		t.Fatal("setup must work once only", err)
	}
	if a, err = Open(d); err != nil || a.SetupCode() != "" {
		t.Fatal("password must survive a restart", err)
	}
	s2, err := a.Login("192.0.2.1", "long enough pw", "")
	if err != nil {
		t.Fatal(err)
	}
	s3, err := a.Change("192.0.2.1", "long enough pw", "", "different long pw")
	if err != nil || valid(a, s2) || !valid(a, s3) {
		t.Fatal("changing the password must end old sessions", err)
	}
	for range maxFails {
		_, _ = a.Login("192.0.2.1", "bad", "")
	}
	if _, err := a.Login("192.0.2.1", "different long pw", ""); !errors.Is(err, ErrLocked) {
		t.Fatal("expected lockout", err)
	}
	if _, err := a.Login("192.0.2.2", "different long pw", ""); err != nil {
		t.Fatal("a guesser must not lock out others", err)
	}
}

func TestDamagedPasswordFile(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "auth.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Open(d)
	if err != nil || a.SetupCode() == "" {
		t.Fatal("must start and ask for a setup code", err)
	}
	if _, err := a.Login("192.0.2.1", "", ""); err == nil {
		t.Fatal("must not let anybody in")
	}
}
