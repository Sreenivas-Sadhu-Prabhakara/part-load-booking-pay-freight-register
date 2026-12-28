package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/part-load-booking-pay-freight-register/internal/register"
)

// Store keeps the book in memory and on disk in one plain JSON file. Writes
// go to a temporary file in the same folder and are renamed over the old one,
// so a crash leaves the previous good file rather than half of a new one.
// Memory changes only after the file is saved.
type Store struct {
	mu   sync.RWMutex
	path string
	log  *register.Log
}

// OpenStore loads the data file, or starts an empty book if there is none. An
// empty, cut-off or unreadable file is refused, never opened as a new book.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, log: &register.Log{}}
	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("the data file %s is empty: put your backup copy in its place, or move the file away to start a new book", absolute)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, fmt.Errorf("the data file %s is damaged or cut off (%v): put your backup copy in its place", absolute, err)
	}
	if _, ok := probe["entries"]; !ok {
		return nil, fmt.Errorf("the data file %s holds no entries list, so it is not this tool's book: check the -data path", absolute)
	}
	loaded := &register.Log{}
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is damaged (%v): put your backup copy in its place", absolute, err)
	}
	s.log = loaded
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Read runs fn against the book under a read lock. fn must not keep it.
func (s *Store) Read(fn func(l *register.Log)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.log)
}

// Append adds one entry, saves the file, and only then makes it part of the
// book in memory.
func (s *Store) Append(in register.Entry, now time.Time) (register.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := &register.Log{Entries: append(make([]register.Entry, 0, len(s.log.Entries)+1), s.log.Entries...)}
	e, err := next.Append(in, now)
	if err != nil {
		return register.Entry{}, err
	}
	if err := s.save(next); err != nil {
		return register.Entry{}, err
	}
	s.log = next
	return e, nil
}

func (s *Store) save(l *register.Log) error {
	raw, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the book: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// The book holds parties' names and money. It is readable by its owner only.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}
