package sysupdate

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

const stageLockPath = "/run/snosi/update-stage.lock"

// StagerRunning reports whether Snow's shared staging lock is held. The
// socket listens even when idle, and its per-connection unit can be waiting
// for authorization. The lock file itself persists after a run. Inspect the
// kernel's lock table without opening the file or acquiring a lock ourselves.
func StagerRunning() (bool, error) {
	return stagerRunning(stageLockPath, "/proc/locks")
}

func stagerRunning(path, locksPath string) (bool, error) {
	var info unix.Stat_t
	if err := unix.Stat(path, &info); errors.Is(err, unix.ENOENT) {
		return false, nil // the stager hasn't created the lock this boot
	} else if err != nil {
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	locks, err := os.Open(locksPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = locks.Close() }()
	deviceInode := fmt.Sprintf("%02x:%02x:%d", unix.Major(uint64(info.Dev)), unix.Minor(uint64(info.Dev)), info.Ino)
	scanner := bufio.NewScanner(locks)
	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		// Waiting entries have an extra "->" before the lock type.
		if len(f) >= 8 && f[1] == "FLOCK" && f[2] == "ADVISORY" && f[3] == "WRITE" && f[5] == deviceInode {
			return true, nil
		}
	}
	return false, scanner.Err()
}
