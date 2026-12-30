package updateattempt

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReceiptLifecycle(t *testing.T) {
	root := t.TempDir()
	getenv := func(name string) string {
		if name == "XDG_STATE_HOME" {
			return root
		}
		return ""
	}
	s := New(getenv, false)
	finish := s.Begin(Features, Receipt{Enable: "vscode"})
	if !s.Read(Features).Started.IsZero() {
		t.Fatal("an active request is not a prior unanswered request")
	}
	reopened := New(getenv, false)
	before := reopened.Read(Features)
	if before.Enable != "vscode" || before.Started.IsZero() {
		t.Fatalf("a fresh process reads %+v", before)
	}
	if info, err := os.Stat(filepath.Join(root, "chairlift", "unanswered-features.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("receipt mode: %v, %v", info, err)
	}
	finish(true, false) // lost reply
	s.Begin(Image, Receipt{Booted: "20261230173843"})(true, false)
	s.Begin(Features, Receipt{Enable: "vscode"})(false, false) // refused retry
	if r := s.Read(Features); !r.Started.Equal(before.Started) {
		t.Fatalf("refusal did not restore %+v: got %+v", before, r)
	}
	s.Begin(Features, Receipt{Enable: "other"})(true, false)
	s.Clear(Features, before)
	if r := s.Read(Features); r.Enable != "other" {
		t.Fatalf("a stale read cleared the newer receipt: got %+v", r)
	}
	s.Begin(Features, Receipt{Enable: "other"})(false, true)
	if r := s.Read(Features); !r.Started.IsZero() {
		t.Fatalf("confirmed retry left a receipt: %+v", r)
	}
	if r := s.Read(Image); r.Started.IsZero() {
		t.Fatal("a feature retry cleared the image receipt")
	}
}

func TestDryRunDoesNotTouchAnExistingReceipt(t *testing.T) {
	root := t.TempDir()
	getenv := func(string) string { return root }
	live := New(getenv, false)
	live.Begin(Image, Receipt{Booted: "20261230173843"})(true, false)
	before := live.Read(Image)
	rehearsal := New(getenv, true)
	rehearsal.Begin(Image, Receipt{})(false, true)
	rehearsal.Clear(Image, before)
	if r := live.Read(Image); !r.Started.Equal(before.Started) {
		t.Fatalf("dry run changed the existing receipt: %+v", r)
	}
}
