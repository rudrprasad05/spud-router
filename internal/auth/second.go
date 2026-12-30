package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // the standard for authenticator apps
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const period = 30

// codeAt computes the code of an authenticator app (RFC 6238).
func codeAt(secret string, step int64) string {
	k, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	h := hmac.New(sha1.New, k)
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(step)))
	s := h.Sum(nil)
	o := s[len(s)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(s[o:])&0x7fffffff)%1_000_000)
}

// codeFits accepts the codes of a minute and a half, but none at or before the one used last.
func codeFits(secret, code string, now time.Time, last int64) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	for d := int64(-1); d <= 1; d++ {
		if s := now.Unix()/period + d; s > last && subtle.ConstantTimeCompare([]byte(codeAt(secret, s)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

// Second describes the extra protection in use.
type Second struct {
	App    bool `json:"app"`    // codes of an authenticator app are needed
	Viewer bool `json:"viewer"` // a password that only looks exists
}

func (a *Auth) Second() Second {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Second{a.rec != nil && a.rec.Secret != "", a.rec != nil && a.rec.Viewer != nil}
}

// NewSecret makes a secret for an authenticator app. Nothing changes until EnableApp proves
// that the app has it.
func NewSecret(name string) (secret, link string) {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	secret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	return secret, "otpauth://totp/spudrouter:" + url.PathEscape(name) + "?secret=" + secret + "&issuer=spudrouter"
}

func (a *Auth) EnableApp(secret, code string) error {
	if k, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret); err != nil || len(k) < 16 {
		return ErrBad
	}
	step, ok := codeFits(secret, code, time.Now(), 0)
	if !ok {
		return ErrBad
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r := *a.rec
	r.Secret, r.Step = secret, step
	return a.store(r)
}

// DisableApp needs the password and a code, so an open browser is not enough.
func (a *Auth) DisableApp(from, pw, code string) error {
	if view, err := a.check(from, pw, code); err != nil {
		return err
	} else if view {
		return ErrWrong
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r := *a.rec
	r.Secret, r.Step = "", 0
	return a.store(r)
}

// SetViewer sets the password that only looks, or removes it if empty. Viewers are signed out.
func (a *Auth) SetViewer(pw string) error {
	var v *record
	if pw != "" {
		n, err := newRecord(pw)
		if err != nil {
			return err
		}
		v = &n
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if v != nil && a.rec.fits(pw) {
		return fmt.Errorf("choose another password than your own")
	}
	r := *a.rec
	r.Viewer = v
	for k, s := range a.sessions {
		if s.view {
			delete(a.sessions, k)
		}
	}
	return a.store(r)
}
