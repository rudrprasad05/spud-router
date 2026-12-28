// Package auth protects the panel with one owner password.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spud/router/internal/events"
)

const (
	iterations = 600_000
	sessionTTL = 7 * 24 * time.Hour
	maxFails   = 5
	lockFor    = time.Minute
	MinLength  = 10
)

var (
	ErrWrong  = errors.New("wrong password")
	ErrLocked = errors.New("too many attempts; wait a minute")
	ErrToken  = errors.New("wrong setup code")
	ErrShort  = errors.New("use at least 10 characters")
	ErrSetup  = errors.New("setup is already done")
)

type record struct {
	Salt string `json:"salt"`
	Hash string `json:"hash"`
	Iter int    `json:"iterations"`
}

type Auth struct {
	mu       sync.Mutex
	dir      string
	rec      *record
	token    string
	sessions map[[32]byte]time.Time
	fails    int
	until    time.Time
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func Open(dir string) (*Auth, error) {
	a := &Auth{dir: dir, sessions: map[[32]byte]time.Time{}}
	b, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err == nil {
		a.rec = &record{}
		return a, json.Unmarshal(b, a.rec)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	tf := filepath.Join(dir, "setup-code")
	if b, err := os.ReadFile(tf); err == nil && len(strings.TrimSpace(string(b))) >= 12 {
		a.token = strings.TrimSpace(string(b))
		return a, nil
	}
	a.token = random()[:12]
	return a, os.WriteFile(tf, []byte(a.token+"\n"), 0o600)
}

// SetupCode is empty once a password exists.
func (a *Auth) SetupCode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.rec != nil {
		return ""
	}
	return a.token
}

func derive(pw string, salt []byte, iter int) []byte {
	k, _ := pbkdf2.Key(sha256.New, pw, salt, iter, 32)
	return k
}

func (a *Auth) locked() bool { return time.Now().Before(a.until) }

func (a *Auth) fail() {
	if a.fails++; a.fails >= maxFails {
		a.fails, a.until = 0, time.Now().Add(lockFor)
	}
}

func (a *Auth) session() string {
	t := random()
	a.sessions[sha256.Sum256([]byte(t))] = time.Now().Add(sessionTTL)
	return t
}

func (a *Auth) Setup(token, pw string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.rec != nil {
		return "", ErrSetup
	}
	if a.locked() {
		return "", ErrLocked
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.token)) != 1 {
		a.fail()
		return "", ErrToken
	}
	if err := a.set(pw); err != nil {
		return "", err
	}
	_ = os.Remove(filepath.Join(a.dir, "setup-code"))
	return a.session(), nil
}

func (a *Auth) set(pw string) error {
	if len(pw) < MinLength {
		return ErrShort
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	r := &record{hex.EncodeToString(salt), hex.EncodeToString(derive(pw, salt, iterations)), iterations}
	if err := events.WriteJSON(filepath.Join(a.dir, "auth.json"), r); err != nil {
		return err
	}
	a.rec = r
	return nil
}

func (a *Auth) check(pw string) error {
	if a.locked() {
		return ErrLocked
	}
	if a.rec == nil {
		return ErrWrong
	}
	salt, _ := hex.DecodeString(a.rec.Salt)
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(derive(pw, salt, a.rec.Iter))), []byte(a.rec.Hash)) != 1 {
		a.fail()
		return ErrWrong
	}
	a.fails = 0
	return nil
}

func (a *Auth) Login(pw string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.check(pw); err != nil {
		return "", err
	}
	return a.session(), nil
}

// Change replaces the password and signs out every session, then opens a new one.
func (a *Auth) Change(old, pw string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.check(old); err != nil {
		return "", err
	}
	if err := a.set(pw); err != nil {
		return "", err
	}
	a.sessions = map[[32]byte]time.Time{}
	return a.session(), nil
}

func (a *Auth) Valid(t string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, exp := range a.sessions {
		if now.After(exp) {
			delete(a.sessions, k)
		}
	}
	_, ok := a.sessions[sha256.Sum256([]byte(t))]
	return ok
}

func (a *Auth) Logout(t string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, sha256.Sum256([]byte(t)))
}
