package flatpak

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakePkcheck(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pkcheck"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestFlatpakPermissionExitCodes(t *testing.T) {
	for _, tc := range []struct {
		status          string
		allowed, failed bool
	}{
		{"0", true, false}, {"1", false, false}, {"2", false, false}, {"127", false, true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			fakePkcheck(t, `
[ "$#" = 4 ] && [ "$1" = --action-id ] && [ "$2" = org.freedesktop.Flatpak.app-install ] && [ "$3" = --process ] || exit 126
case "$4" in *,*,*) exit `+tc.status+`;; *) exit 126;; esac`)
			allowed, err := checkPermission(appInstall)
			if allowed != tc.allowed || (err != nil) != tc.failed {
				t.Errorf("checkPermission = %v, %v", allowed, err)
			}
		})
	}
}

func TestFlatpakDeniedRemovalsDoNotMutate(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root bypasses the Flatpak system helper")
	}
	capture := installCapturingFlatpak(t, "exit 0")
	fakePkcheck(t, `case "$2" in *.app-uninstall|*.runtime-uninstall) exit 2;; *) exit 126;; esac`)
	if err := Uninstall("org.example.App", false); !errors.Is(err, ErrAdministratorRequired) {
		t.Errorf("system uninstall = %v", err)
	}
	if _, err := UninstallUnused(); !errors.Is(err, ErrAdministratorRequired) {
		t.Errorf("global cleanup = %v", err)
	}
	if _, err := os.Stat(capture); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("denied operation invoked flatpak, stat: %v", err)
	}
	if err := Uninstall("org.example.App", true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(capturedFlatpakArgs(t, capture), " "); got != "uninstall -y --user org.example.App" {
		t.Errorf("user uninstall: %s", got)
	}
}
