package sysupdate

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	bootIDPath      = "/proc/sys/kernel/random/boot_id"
	maxRollbackSize = 16 << 10
)

var bootIDPattern = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

// RollbackStore remembers an already confirmed return for the current boot.
// This user-local hint is only for display; it does not authorize requests.
// A nil store does no I/O, including in rehearsal.
type RollbackStore struct {
	path      string
	readFile  func(string) ([]byte, error)
	confirmed atomic.Pointer[ConfirmedRollback]
}

// ConfirmedRollback is display evidence from a successful service reply.
type ConfirmedRollback struct {
	Discarded *Status   `json:"discarded"`
	Version   string    `json:"target_version,omitempty"`
	At        time.Time `json:"confirmed_at,omitzero"`
}

type rollbackState struct {
	BootID string `json:"boot_id"`
	ConfirmedRollback
}

// NewRollbackStore resolves the user state path without filesystem I/O.
func NewRollbackStore(getenv func(string) string, readFile func(string) ([]byte, error)) *RollbackStore {
	root := getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(root) {
		home := getenv("HOME")
		if !filepath.IsAbs(home) {
			return &RollbackStore{} // A missing state path only prevents persistence.
		}
		root = filepath.Join(home, ".local", "state")
	}
	return &RollbackStore{path: filepath.Join(root, "chairlift", "confirmed-rollback.json"), readFile: readFile}
}

func (s *RollbackStore) bootID() string {
	data, err := s.readFile(bootIDPath)
	id := strings.TrimSpace(string(data))
	if err != nil || !bootIDPattern.MatchString(id) {
		return ""
	}
	return id
}

// Read returns the immutable confirmation for this boot, if any. Older
// hints have neither a target version nor a confirmation time.
func (s *RollbackStore) Read() *ConfirmedRollback {
	if s == nil {
		return nil
	}
	if known := s.confirmed.Load(); known != nil {
		return known
	}
	if s.path == "" {
		return nil
	}
	id := s.bootID()
	if id == "" {
		return nil
	}
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRollbackSize+1))
	var r rollbackState
	if err != nil || len(data) > maxRollbackSize || json.Unmarshal(data, &r) != nil || r.BootID != id || r.Discarded == nil {
		return nil
	}
	return &r.ConfirmedRollback
}

// Save replaces the hint atomically, so a reopened app sees a whole record.
// A write failure must not affect the confirmed result shown in this window.
func (s *RollbackStore) Save(confirmed ConfirmedRollback) error {
	if s == nil {
		return nil
	}
	// Publish to other workers even if persistence fails, including jobs
	// queued while the rollback request was still waiting for its answer.
	s.confirmed.Store(&confirmed)
	if s.path == "" {
		return nil
	}
	id := s.bootID()
	if id == "" {
		return errors.New("kernel boot ID unavailable")
	}
	data, err := json.Marshal(rollbackState{BootID: id, ConfirmedRollback: confirmed})
	if err != nil {
		return err
	}
	if len(data) > maxRollbackSize {
		return errors.New("confirmed rollback record too large")
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".confirmed-rollback-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path)
}
