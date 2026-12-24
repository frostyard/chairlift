package flatpak

import (
	"os"
	"path/filepath"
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

func TestFlatpakSystemInstallPermission(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root bypasses the Flatpak system helper")
	}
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
			allowed, err := SystemInstallAllowed()
			if allowed != tc.allowed || (err != nil) != tc.failed {
				t.Errorf("checkPermission = %v, %v", allowed, err)
			}
		})
	}
}
