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
	ErrCode   = errors.New("enter the code from your authenticator app")
	ErrBad    = errors.New("this code is not right")
)

type record struct {
	Salt string `json:"salt"`
	Hash string `json:"hash"`
	Iter int    `json:"iterations"`
	// Secret of the authenticator app, and the last code used, which cannot be used again.
	Secret string `json:"secret,omitempty"`
	Step   int64  `json:"step,omitempty"`
	// Viewer is a second password that shows everything and changes nothing.
	Viewer *record `json:"viewer,omitempty"`
}

func (r record) fits(pw string) bool {
	salt, _ := hex.DecodeString(r.Salt)
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(derive(pw, salt, r.Iter))), []byte(r.Hash)) == 1
}

func newRecord(pw string) (record, error) {
	if len(pw) < MinLength {
		return record{}, ErrShort
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return record{Salt: hex.EncodeToString(salt), Hash: hex.EncodeToString(derive(pw, salt, iterations)), Iter: iterations}, nil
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
	view bool
}

func (a *Auth) open(view bool) Session {
	s := Session{random(), random()}
	a.sessions[sha256.Sum256([]byte(s.Token))] = session{sha256.Sum256([]byte(s.Key)), time.Now().Add(sessionTTL), view}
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
	return a.open(false), nil
}

func (a *Auth) set(pw string) error {
	r, err := newRecord(pw)
	if err != nil {
		return err
	}
	if a.rec != nil {
		r.Secret, r.Step, r.Viewer = a.rec.Secret, a.rec.Step, a.rec.Viewer
	}
	return a.store(r)
}

func (a *Auth) store(r record) error {
	if err := events.WriteJSON(filepath.Join(a.dir, "auth.json"), r); err != nil {
		return err
	}
	a.rec = &r
	return nil
}

// check hashes outside the main lock: a guesser must not slow down people who are signed in.
func (a *Auth) check(from, pw, code string) (view bool, err error) {
	a.hashing.Lock()
	defer a.hashing.Unlock()
	a.mu.Lock()
	rec, locked := a.rec, a.locked(from)
	a.mu.Unlock()
	if locked {
		return false, ErrLocked
	}
	if rec == nil {
		return false, ErrWrong
	}
	ok := rec.fits(pw)
	if !ok && rec.Viewer != nil {
		view = rec.Viewer.fits(pw)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !ok && !view {
		a.fail(from)
		return false, ErrWrong
	}
	if ok && a.rec.Secret != "" {
		if code == "" {
			return false, ErrCode
		}
		step, fits := codeFits(a.rec.Secret, code, time.Now(), a.rec.Step)
		if !fits {
			a.fail(from)
			return false, ErrBad
		}
		r := *a.rec
		r.Step = step
		if err := a.store(r); err != nil {
			return false, err
		}
	}
	delete(a.tries, from)
	return view, nil
}

func (a *Auth) Login(from, pw, code string) (Session, error) {
	view, err := a.check(from, pw, code)
	if err != nil {
		return Session{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open(view), nil
}

// Change replaces the password and signs out every session, then opens a new one.
func (a *Auth) Change(from, old, code, pw string) (Session, error) {
	if view, err := a.check(from, old, code); err != nil {
		return Session{}, err
	} else if view {
		return Session{}, ErrWrong
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.set(pw); err != nil {
		return Session{}, err
	}
	a.sessions = map[[32]byte]session{}
	return a.open(false), nil
}

// Valid needs both halves of a session. view tells that it may only look.
func (a *Auth) Valid(token, key string) (view, ok bool) {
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
	return s.view, ok && subtle.ConstantTimeCompare(s.key[:], k[:]) == 1
}

func (a *Auth) Logout(t string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, sha256.Sum256([]byte(t)))
}
