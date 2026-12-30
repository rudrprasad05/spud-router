// Package events is the activity log: a bounded list persisted as JSON.
package events

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Event struct {
	At    int64  `json:"at"`
	Level string `json:"level"` // info | warning | error
	Kind  string `json:"kind"`  // device | card | config | service | security
	Text  string `json:"text"`
}

const keep = 500

type Log struct {
	mu   sync.Mutex
	path string
	list []Event
	// Tell hears of every new event. It must not wait or write to the log.
	Tell func(Event)
}

func Open(dir string) *Log {
	l := &Log{path: filepath.Join(dir, "events.json"), list: []Event{}}
	if b, err := os.ReadFile(l.path); err == nil {
		_ = json.Unmarshal(b, &l.list)
	}
	return l
}

func (l *Log) Add(level, kind, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := Event{time.Now().Unix(), level, kind, text}
	l.list = append(l.list, e)
	if l.Tell != nil {
		l.Tell(e)
	}
	if n := len(l.list) - keep; n > 0 {
		l.list = append([]Event{}, l.list[n:]...)
	}
	_ = WriteJSON(l.path, l.list)
}

// List returns newest first.
func (l *Log) List() []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Event, len(l.list))
	for i, e := range l.list {
		out[len(l.list)-1-i] = e
	}
	return out
}

// ReadJSON reports whether the file exists, and fails if it cannot be read.
func ReadJSON(path string, v any) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(b, v)
}

// SetAside renames a damaged file, so a fresh one can be written and the old one examined.
func SetAside(path string) { _ = os.Rename(path, path+".damaged") }

// WriteJSON replaces path atomically, so a power cut never leaves half a file.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
