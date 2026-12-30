// Package updateattempt keeps the last unanswered request of each supported
// kind. A receipt is not evidence that the service started or stopped work.
package updateattempt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxSize = 32 << 10

type Kind string

const (
	Image    Kind = "image"
	Features Kind = "features"
)

// Target records an offered component version, not an instruction to updex.
type Target struct {
	Feature   string `json:"feature"`
	Component string `json:"component"`
	Version   string `json:"version"`
}

type Receipt struct {
	Started   time.Time `json:"started"`
	Booted    string    `json:"booted,omitempty"`
	LastCheck string    `json:"last_check,omitempty"`
	Enable    string    `json:"enable,omitempty"`
	Targets   []Target  `json:"targets,omitempty"`
}

// Store belongs to the normal window and is safe to use from its workers.
// A nil store (notably in rehearsal) does no I/O.
type Store struct {
	dir    string
	mu     sync.Mutex
	active map[Kind]bool
}

// New resolves the local state directory without touching the filesystem.
func New(getenv func(string) string, dryRun bool) *Store {
	if dryRun {
		return nil
	}
	root := getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(root) {
		home := getenv("HOME")
		if !filepath.IsAbs(home) {
			return nil
		}
		root = filepath.Join(home, ".local", "state")
	}
	return &Store{dir: filepath.Join(root, "chairlift"), active: make(map[Kind]bool)}
}

// Begin writes before the invocation. Call finish when its answer arrives:
// keep for an unknown outcome; on success retire a previous request for the
// same action too. Otherwise restore any older unanswered attempt. I/O
// failure is logged, never a reason to withhold or repeat an update.
func (s *Store) Begin(kind Kind, r Receipt) (finish func(keep, success bool)) {
	if s == nil {
		return func(bool, bool) {}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.read(kind)
	r.Started = time.Now().UTC()
	s.active[kind] = true
	written := logged(s.write(kind, r))
	return func(keep, success bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.active, kind)
		if !written || keep {
			return
		}
		if !before.Started.IsZero() && (!success || before.Enable != r.Enable) {
			logged(s.write(kind, before))
		} else {
			logged(s.remove(kind))
		}
	}
}

// Read returns a receipt that can be reconciled with a subsequent observation.
func (s *Store) Read(kind Kind) Receipt {
	if s == nil {
		return Receipt{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[kind] {
		return Receipt{}
	}
	return s.read(kind)
}

// Clear removes only the receipt the observation was made for.
func (s *Store) Clear(kind Kind, r Receipt) {
	if s == nil || r.Started.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active[kind] && s.read(kind).Started.Equal(r.Started) {
		logged(s.remove(kind))
	}
}

func (s *Store) path(kind Kind) string {
	return filepath.Join(s.dir, "unanswered-"+string(kind)+".json")
}

func (s *Store) read(kind Kind) Receipt {
	f, err := os.Open(s.path(kind))
	if errors.Is(err, fs.ErrNotExist) || !logged(err) {
		return Receipt{}
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	var r Receipt
	if !logged(err) || len(data) > maxSize || json.Unmarshal(data, &r) != nil {
		return Receipt{}
	}
	return r
}

func (s *Store) write(kind Kind, r Receipt) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(data) > maxSize {
		return fmt.Errorf("%s receipt is too large", kind)
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	temp := s.path(kind) + ".tmp"
	// Only one temporary name per kind can be left by a crash. Never
	// open an existing path for writing (it may be a symlink).
	if err := os.Remove(temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), s.path(kind)); err != nil {
		return err
	}
	// Rename has replaced the receipt even if the directory sync fails.
	logged(s.syncDir())
	return nil
}

func (s *Store) remove(kind Kind) error {
	if err := os.Remove(s.path(kind)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return s.syncDir()
}

func (s *Store) syncDir() error {
	d, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func logged(err error) bool {
	if err != nil {
		log.Printf("update receipt: %v", err)
	}
	return err == nil
}
