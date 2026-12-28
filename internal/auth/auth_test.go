package auth

import (
	"errors"
	"testing"
)

func TestAuth(t *testing.T) {
	d := t.TempDir()
	a, err := Open(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Setup("nope", "long enough pw"); !errors.Is(err, ErrToken) {
		t.Fatal(err)
	}
	if _, err := a.Setup(a.SetupCode(), "short"); !errors.Is(err, ErrShort) {
		t.Fatal(err)
	}
	s1, err := a.Setup(a.SetupCode(), "long enough pw")
	if err != nil || !a.Valid(s1) || a.Valid("x") {
		t.Fatal(err)
	}
	if _, err := a.Setup("", "another long pw"); !errors.Is(err, ErrSetup) {
		t.Fatal("setup must work once only", err)
	}
	if a, err = Open(d); err != nil || a.SetupCode() != "" {
		t.Fatal("password must survive a restart", err)
	}
	s2, err := a.Login("long enough pw")
	if err != nil {
		t.Fatal(err)
	}
	s3, err := a.Change("long enough pw", "different long pw")
	if err != nil || a.Valid(s2) || !a.Valid(s3) {
		t.Fatal("changing the password must end old sessions", err)
	}
	for range maxFails {
		_, _ = a.Login("bad")
	}
	if _, err := a.Login("different long pw"); !errors.Is(err, ErrLocked) {
		t.Fatal("expected lockout", err)
	}
}
