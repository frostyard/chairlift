package homebrew

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOtherAccount(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}
	me := os.Geteuid()
	other := me + 1 // the files are mine, so to this uid they are another account's
	tests := []struct {
		name string
		// dirs exist under the prefix; closed gets mode.
		dirs   string
		closed string
		mode   os.FileMode
		uid    int
		want   bool
	}{
		{name: "another account's locks", dirs: "var/homebrew/locks", closed: "var/homebrew/locks", mode: 0o555, uid: other, want: true},
		{name: "no locks yet in another account's prefix", closed: ".", mode: 0o555, uid: other, want: true},
		{name: "another account's private directory", dirs: "var/homebrew/locks", closed: "var/homebrew", mode: 0, uid: other, want: true},
		{name: "another account's, but shared", dirs: "var/homebrew/locks", closed: "var/homebrew/locks", mode: 0o775, uid: other},
		{name: "mine", dirs: "var/homebrew/locks", closed: "var/homebrew/locks", mode: 0o755, uid: me},
		{name: "mine, made read-only", dirs: "var/homebrew/locks", closed: "var/homebrew/locks", mode: 0o555, uid: me},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prefix := t.TempDir()
			if err := os.MkdirAll(filepath.Join(prefix, tc.dirs), 0o755); err != nil {
				t.Fatal(err)
			}
			closed := filepath.Join(prefix, tc.closed)
			if err := os.Chmod(closed, tc.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(closed, 0o755) }) //nolint:gosec // the test's own directory, for its removal
			if got := otherAccount(prefix, tc.uid); got != tc.want {
				t.Errorf("otherAccount = %v, want %v", got, tc.want)
			}
		})
	}
	if otherAccount("", other) || otherAccount(filepath.Join(t.TempDir(), "gone"), other) {
		t.Error("a prefix that does not exist belongs to another account")
	}
}
