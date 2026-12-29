package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rudrprasad05/spud-router/internal/events"
)

// Key lets another program use the API. Only its hash is stored.
type Key struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Write   bool   `json:"write"` // may change things, not only read
	Hash    string `json:"hash,omitempty"`
	Created int64  `json:"created"`
	Used    int64  `json:"used"`
}

const (
	keyPrefix = "spud_"
	maxKeys   = 50
)

func (a *Auth) keyFile() string { return filepath.Join(a.dir, "keys.json") }

func (a *Auth) loadKeys() {
	if b, err := os.ReadFile(a.keyFile()); err == nil {
		_ = json.Unmarshal(b, &a.keys)
	}
}

// Keys lists the keys without their hashes.
func (a *Auth) Keys() []Key {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := append([]Key{}, a.keys...)
	for i := range out {
		out[i].Hash = ""
	}
	return out
}

func keyHash(s string) string {
	h := sha256.Sum256([]byte(s)) // 256 random bits need no slow hash
	return hex.EncodeToString(h[:])
}

// NewKey returns the secret, which cannot be shown again.
func (a *Auth) NewKey(name string, write bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.keys) >= maxKeys {
		return "", errors.New("remove a key you no longer use first")
	}
	secret := keyPrefix + random()
	next := append(slices.Clone(a.keys), Key{ID: random()[:12], Name: name, Write: write, Hash: keyHash(secret), Created: time.Now().Unix()})
	if err := events.WriteJSON(a.keyFile(), next); err != nil {
		return "", err
	}
	a.keys = next
	return secret, nil
}

func (a *Auth) DeleteKey(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(a.keys), func(k Key) bool { return k.ID == id })
	if err := events.WriteJSON(a.keyFile(), next); err != nil {
		return err
	}
	a.keys = next
	return nil
}

// Key checks the Authorization header of a request.
func (a *Auth) Key(header string) (write, ok bool) {
	s, is := strings.CutPrefix(header, "Bearer ")
	if !is || !strings.HasPrefix(s, keyPrefix) {
		return false, false
	}
	h := keyHash(s)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.keys {
		if a.keys[i].Hash == h { // comparing hashes reveals nothing about the key
			if now := time.Now().Unix(); now-a.keys[i].Used > 3600 {
				a.keys[i].Used = now
				_ = events.WriteJSON(a.keyFile(), a.keys)
			}
			return a.keys[i].Write, true
		}
	}
	return false, false
}
