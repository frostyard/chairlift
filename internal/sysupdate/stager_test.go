package sysupdate

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestObserveStagerLockWithoutAcquiringIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-stage.lock")
	check := func(want bool) {
		t.Helper()
		got, err := stagerRunning(path, "/proc/locks")
		if err != nil || got != want {
			t.Fatalf("stagerRunning = %v, %v; want %v, nil", got, err, want)
		}
	}
	check(false) // no run yet
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o000)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	check(false) // a leftover lock file is not evidence of a run
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	check(true) // the observer needn't be able to open the lock file
	if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	check(false) // still exists, but no longer held
}

func TestStagerLockIgnoresWaitersAndUnrelatedLocks(t *testing.T) {
	dir := t.TempDir()
	path, locksPath := filepath.Join(dir, "update-stage.lock"), filepath.Join(dir, "locks")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := stagerRunning(path, locksPath); err == nil || got {
		t.Fatalf("missing lock table reported %v, %v; want unknown with an error", got, err)
	}
	var info unix.Stat_t
	if err := unix.Stat(path, &info); err != nil {
		t.Fatal(err)
	}
	dev := fmt.Sprintf("%02x:%02x", unix.Major(uint64(info.Dev)), unix.Minor(uint64(info.Dev)))
	locks := fmt.Sprintf("1: FLOCK  ADVISORY  WRITE 20 %s:%d 0 EOF\n"+
		"2: -> FLOCK ADVISORY WRITE 21 %s:%d 0 EOF\n"+
		"3: POSIX ADVISORY WRITE 22 %s:%d 0 EOF\n", dev, info.Ino+1, dev, info.Ino, dev, info.Ino)
	if err := os.WriteFile(locksPath, []byte(locks), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := stagerRunning(path, locksPath); err != nil || got {
		t.Fatalf("unrelated locks reported %v, %v; want false, nil", got, err)
	}
}
