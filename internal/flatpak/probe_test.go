package flatpak

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// probeScript is a fake flatpak whose behaviour is chosen by the files in
// its directory: "mode" holds the shell body to run, and every run appends a
// line to "runs".
func probeScript(t *testing.T, body string) (exe, dir string) {
	t.Helper()
	dir = t.TempDir()
	exe = filepath.Join(dir, "flatpak")
	script := "#!/bin/sh\necho x >> \"" + dir + "/runs\"\n. \"" + dir + "/mode\"\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	setMode(t, dir, body)
	return exe, dir
}

func setMode(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "mode"), []byte(body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func probeRuns(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(data) / 2
}

func TestProbePresentIsCached(t *testing.T) {
	exe, dir := probeScript(t, "echo Flatpak 1.16; exit 0")
	p := newProber(exe, 10*time.Second)
	for range 3 {
		if st, err := p.probe(); st != ProbePresent || err != nil {
			t.Fatalf("probe = %v, %v; want present", st, err)
		}
	}
	if n := probeRuns(t, dir); n != 1 {
		t.Fatalf("flatpak ran %d times, want 1", n)
	}
}

func TestProbeNotFoundIsCached(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-flatpak")
	p := newProber(missing, 10*time.Second)
	for range 2 {
		if st, err := p.probe(); st != ProbeMissing || err != nil {
			t.Fatalf("probe = %v, %v; want missing", st, err)
		}
	}
	// The result is cached: creating the executable later changes nothing.
	if err := os.WriteFile(missing, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if st, _ := p.probe(); st != ProbeMissing {
		t.Fatalf("a true not-found must stay cached, got %v", st)
	}
}

func TestProbeBarePathNameMissingIsNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	p := newProber("flatpak", time.Second)
	if st, err := p.probe(); st != ProbeMissing || err != nil {
		t.Fatalf("probe = %v, %v; want missing", st, err)
	}
}

func TestProbeNonzeroIsTransientThenRecovers(t *testing.T) {
	exe, dir := probeScript(t, "echo boom >&2; exit 3")
	p := newProber(exe, 10*time.Second)
	st, err := p.probe()
	var pe *ProbeError
	if st != ProbeFailed || !errors.As(err, &pe) {
		t.Fatalf("probe = %v, %v; want failed *ProbeError", st, err)
	}
	// Not cached, and no automatic retry: only the explicit call probes again.
	if n := probeRuns(t, dir); n != 1 {
		t.Fatalf("flatpak ran %d times, want 1", n)
	}
	setMode(t, dir, "exit 0")
	if st, err := p.probe(); st != ProbePresent || err != nil {
		t.Fatalf("retry = %v, %v; want present", st, err)
	}
	if n := probeRuns(t, dir); n != 2 {
		t.Fatalf("flatpak ran %d times, want 2", n)
	}
	setMode(t, dir, "exit 9")
	if st, _ := p.probe(); st != ProbePresent {
		t.Fatal("a definitive present must stay cached")
	}
}

func TestProbeTimeoutIsTransient(t *testing.T) {
	exe, dir := probeScript(t, "sleep 30")
	p := newProber(exe, 100*time.Millisecond)
	start := time.Now()
	st, err := p.probe()
	if st != ProbeFailed || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("probe = %v, %v; want failed with DeadlineExceeded", st, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("timeout did not stop the probe")
	}
	setMode(t, dir, "exit 0")
	if st, err := p.probe(); st != ProbePresent || err != nil {
		t.Fatalf("retry = %v, %v; want present", st, err)
	}
}

func TestProbeNotExecutableIsAFailureNotAbsence(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "flatpak")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newProber(exe, time.Second)
	if st, err := p.probe(); st != ProbeFailed || err == nil {
		t.Fatalf("probe = %v, %v; want failed", st, err)
	}
}

func TestProbeConcurrentCallersShareOneProbe(t *testing.T) {
	exe, dir := probeScript(t, "sleep 0.3; exit 3")
	p := newProber(exe, 10*time.Second)
	var wg sync.WaitGroup
	var failed atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st, err := p.probe(); st == ProbeFailed && err != nil {
				failed.Add(1)
			}
		}()
	}
	wg.Wait()
	if failed.Load() != 8 {
		t.Fatalf("%d callers saw the failure, want 8", failed.Load())
	}
	if n := probeRuns(t, dir); n != 1 {
		t.Fatalf("flatpak ran %d times for concurrent callers, want 1", n)
	}
	// The failure is finished: a new call probes afresh.
	setMode(t, dir, "exit 0")
	if st, _ := p.probe(); st != ProbePresent {
		t.Fatalf("after the shared failure, probe = %v, want present", st)
	}
}

func TestProbeConcurrentSuccessRace(t *testing.T) {
	exe, dir := probeScript(t, "sleep 0.2; exit 0")
	p := newProber(exe, 10*time.Second)
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st, err := p.probe(); st != ProbePresent || err != nil {
				t.Errorf("probe = %v, %v", st, err)
			}
		}()
	}
	wg.Wait()
	if n := probeRuns(t, dir); n != 1 {
		t.Fatalf("flatpak ran %d times, want 1", n)
	}
}

// A bare "flatpak" on PATH that exists but is not executable is a failed
// probe, not absence; repairing it lets the next probe succeed.
func TestProbeBareNameNonExecutableThenRepaired(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	exe := filepath.Join(dir, "flatpak")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho Flatpak 1.16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := newProber("flatpak", 5*time.Second)
	if st, err := p.probe(); st != ProbeFailed || err == nil {
		t.Fatalf("probe = %v, %v; want failed", st, err)
	}
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	if st, err := p.probe(); st != ProbePresent || err != nil {
		t.Fatalf("after repair probe = %v, %v; want present", st, err)
	}
}

// An executable whose interpreter is missing fails with ENOENT although the
// flatpak file exists: that is a failure, and repair recovers.
func TestProbeMissingInterpreterThenRepaired(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	exe := filepath.Join(dir, "flatpak")
	if err := os.WriteFile(exe, []byte("#!/nonexistent/interp\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := newProber("flatpak", 5*time.Second)
	if st, err := p.probe(); st != ProbeFailed || err == nil {
		t.Fatalf("probe = %v, %v; want failed", st, err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho Flatpak 1.16\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if st, err := p.probe(); st != ProbePresent || err != nil {
		t.Fatalf("after repair probe = %v, %v; want present", st, err)
	}
}

// Callers that joined one probe share its order number, and a later probe
// has a higher one, so a delayed waiter cannot look newer than a retry.
func TestProbeOrderedSharedAndMonotonic(t *testing.T) {
	exe, _ := probeScript(t, "sleep 0.2\nexit 3\n")
	p := newProber(exe, 5*time.Second)
	var wg sync.WaitGroup
	seqs := make([]uint64, 2)
	for i := range seqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, seqs[i], _ = p.probeOrdered()
		}()
	}
	wg.Wait()
	if seqs[0] == 0 || seqs[0] != seqs[1] {
		t.Fatalf("shared probe numbers differ: %v", seqs)
	}
	_, later, _ := p.probeOrdered()
	if later <= seqs[0] {
		t.Fatalf("later probe %d not above %d", later, seqs[0])
	}
}
