package flatpak

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

const (
	appInstall       = "org.freedesktop.Flatpak.app-install"
	appUninstall     = "org.freedesktop.Flatpak.app-uninstall"
	runtimeUninstall = "org.freedesktop.Flatpak.runtime-uninstall"
)

// ErrAdministratorRequired means a system change was not authorized without
// interaction. The caller can explain this without showing Flatpak's error.
var ErrAdministratorRequired = errors.New("an administrator has to make this system Flatpak change")

// SystemInstallAllowed checks before Flatpak pulls any app data. This is a
// routing hint, not a grant: Flatpak still authorizes each system deploy.
func SystemInstallAllowed() (bool, error) {
	if dryRun || os.Getuid() == 0 {
		return true, nil // Flatpak bypasses its helper for root.
	}
	return checkPermission(appInstall)
}

func requireRemovalPermission(action string) error {
	if dryRun || os.Getuid() == 0 {
		return nil
	}
	allowed, err := checkPermission(action)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrAdministratorRequired
	}
	return nil
}

func checkPermission(action string) (bool, error) {
	// Use the unprivileged GUI's PID, start time and real UID, not a bare
	// PID which pkcheck's manual warns can be reused.
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return false, fmt.Errorf("read process identity for Flatpak permission check: %w", err)
	}
	// The second field is a parenthesized comm and can itself contain ')'.
	line := string(stat)
	commEnd := strings.LastIndexByte(line, ')')
	fields := strings.Fields(line[commEnd+1:])
	const startTime = 19 // field 22, counting after pid and comm
	if commEnd < 0 || len(fields) <= startTime {
		return false, errors.New("could not read process identity for Flatpak permission check")
	}
	subject := fmt.Sprintf("%d,%s,%d", os.Getpid(), fields[startTime], os.Getuid())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const exe = "pkcheck"
	args := []string{"--action-id", action, "--process", subject}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.WaitDelay = waitDelay
	trace := cmdlog.Start(exe, args...)
	cmd.Stdout, cmd.Stderr = trace.Stdout(nil), trace.Stderr(nil)
	err = cmd.Run()
	trace.End(err)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 1 || exit.ExitCode() == 2) {
		// 1 is denied; 2 needs interaction, deliberately not enabled here.
		return false, nil
	}
	return false, fmt.Errorf("could not check Flatpak permissions: %w", err)
}

func removalError(err error) error {
	// Flatpak's system helper returns this untranslated D-Bus error if,
	// for example, authorization changed after our check.
	if err != nil && strings.Contains(err.Error(), "Flatpak system operation Uninstall not allowed for user") {
		return ErrAdministratorRequired
	}
	return err
}
