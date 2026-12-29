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

	"github.com/rudrprasad05/spud-router/internal/events"
)

const (
	iterations   = 600_000
	sessionTTL   = 7 * 24 * time.Hour
	maxFails     = 5
	maxAddresses = 1024
	lockFor      = time.Minute
	MinLength    = 10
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
	sessions map[[32]byte]session
	tries    map[string]*tries // by address
	keys     []Key
	hashing  sync.Mutex // one password check at a time
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func Open(dir string) (*Auth, error) {
	a := &Auth{dir: dir, sessions: map[[32]byte]session{}, tries: map[string]*tries{}}
	a.loadKeys()
	b, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err == nil {
		r := &record{}
		if json.Unmarshal(b, r) == nil && r.Iter > 0 && r.Hash != "" {
			a.rec = r
			return a, nil
		}
		// Ask for a new password with a setup code, which only the owner of the host can read.
		events.SetAside(filepath.Join(dir, "auth.json"))
		err = os.ErrNotExist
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

// tries counts failures of one address, so somebody guessing locks out only themselves.
type tries struct {
	n     int
	until time.Time
}

func (a *Auth) locked(from string) bool {
	t := a.tries[from]
	return t != nil && time.Now().Before(t.until)
}

func (a *Auth) fail(from string) {
	if len(a.tries) >= maxAddresses {
		now := time.Now()
		for k, t := range a.tries {
			if now.After(t.until) {
				delete(a.tries, k)
			}
		}
	}
	t := a.tries[from]
	if t == nil {
		if len(a.tries) >= maxAddresses {
			return // slowed down by the hash alone
		}
		t = &tries{}
		a.tries[from] = t
	}
	t.n++
	if t.n >= maxFails {
		t.n, t.until = 0, time.Now().Add(lockFor)
	}
}

// Session is what a browser needs to stay signed in. The token travels in a cookie, which
// browsers also send to other programs on the same address. The key is kept by the panel's own
// pages, so a program that only sees the cookie cannot use it.
type Session struct{ Token, Key string }

type session struct {
	key  [32]byte
	ends time.Time
}

func (a *Auth) open() Session {
	s := Session{random(), random()}
	a.sessions[sha256.Sum256([]byte(s.Token))] = session{sha256.Sum256([]byte(s.Key)), time.Now().Add(sessionTTL)}
	return s
}

func (a *Auth) Setup(from, token, pw string) (Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.rec != nil {
		return Session{}, ErrSetup
	}
	if a.locked(from) {
		return Session{}, ErrLocked
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(a.token)) != 1 {
		a.fail(from)
		return Session{}, ErrToken
	}
	if err := a.set(pw); err != nil {
		return Session{}, err
	}
	_ = os.Remove(filepath.Join(a.dir, "setup-code"))
	return a.open(), nil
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

// check hashes outside the main lock: a guesser must not slow down people who are signed in.
func (a *Auth) check(from, pw string) error {
	a.hashing.Lock()
	defer a.hashing.Unlock()
	a.mu.Lock()
	rec, locked := a.rec, a.locked(from)
	a.mu.Unlock()
	if locked {
		return ErrLocked
	}
	if rec == nil {
		return ErrWrong
	}
	salt, _ := hex.DecodeString(rec.Salt)
	ok := subtle.ConstantTimeCompare([]byte(hex.EncodeToString(derive(pw, salt, rec.Iter))), []byte(rec.Hash)) == 1
	a.mu.Lock()
	defer a.mu.Unlock()
	if !ok {
		a.fail(from)
		return ErrWrong
	}
	delete(a.tries, from)
	return nil
}

func (a *Auth) Login(from, pw string) (Session, error) {
	if err := a.check(from, pw); err != nil {
		return Session{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open(), nil
}

// Change replaces the password and signs out every session, then opens a new one.
func (a *Auth) Change(from, old, pw string) (Session, error) {
	if err := a.check(from, old); err != nil {
		return Session{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.set(pw); err != nil {
		return Session{}, err
	}
	a.sessions = map[[32]byte]session{}
	return a.open(), nil
}

// Valid needs both halves of a session.
func (a *Auth) Valid(token, key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, s := range a.sessions {
		if now.After(s.ends) {
			delete(a.sessions, k)
		}
	}
	s, ok := a.sessions[sha256.Sum256([]byte(token))]
	k := sha256.Sum256([]byte(key))
	return ok && subtle.ConstantTimeCompare(s.key[:], k[:]) == 1
}

func (a *Auth) Logout(t string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, sha256.Sum256([]byte(t)))
}
