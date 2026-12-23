package flatpak

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A PATH directory the user cannot traverse leaves the lookup indeterminate:
// the probe fails (retryable) instead of caching absence.
func TestProbeUntraversablePathDirIsNotAbsence(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "bin")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(sub, "flatpak")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho Flatpak 1.16\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", sub)
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

	p := newProber("flatpak", 5*time.Second)
	if st, err := p.probe(); st != ProbeFailed || err == nil {
		t.Fatalf("probe = %v, %v; want failed", st, err)
	}
	if err := os.Chmod(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if st, err := p.probe(); st != ProbePresent || err != nil {
		t.Fatalf("after restoring access probe = %v, %v; want present", st, err)
	}
}
