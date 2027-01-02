package sysupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testBootID = "02468ace-1357-9bdf-0246-8ace13579bdf"

func TestRollbackStoreStatePathAndPermissions(t *testing.T) {
	home := t.TempDir()
	getenv := func(key string) string {
		if key == "HOME" {
			return home
		}
		return "relative"
	}
	store := NewRollbackStore(getenv, func(path string) ([]byte, error) {
		if path != bootIDPath {
			t.Fatalf("reading boot ID from %q", path)
		}
		return []byte(testBootID + "\n"), nil
	})
	if err := store.Save(ConfirmedRollback{Discarded: &Status{}}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(home, ".local", "state", "chairlift", "confirmed-rollback.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("state file mode %o, want 600", got)
	}
	if store.Read() == nil {
		t.Fatal("a confirmed selection with no discarded stage still needs a hint")
	}
}

func TestRollbackStoreIgnoresUnusableHints(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
	}{
		{name: "not a file"},
		{name: "malformed JSON", data: `{"boot_id":"` + testBootID},
		{name: "no result", data: `{"boot_id":"` + testBootID + `"}`},
		{name: "oversized", data: `{"boot_id":"` + testBootID + `","discarded":{}}` + strings.Repeat(" ", maxRollbackSize)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			store := NewRollbackStore(func(string) string { return root }, func(string) ([]byte, error) {
				return []byte(testBootID), nil
			})
			if tc.data == "" {
				if err := os.MkdirAll(store.path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(store.path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(store.path, []byte(tc.data), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := store.Read(); got != nil {
				t.Fatalf("unexpected rollback hint: %+v", got)
			}
		})
	}
}
