package views

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/views/bundleview"
)

func TestBrewLodgeInstallCanRetry(t *testing.T) {
	const args = "install --cask frostyard/tap/lodge"
	f := newFakeBrew()
	f.errs[args] = errors.New("install refused")
	h := startBrew(t, f, groupBrewBundles)
	b := h.b
	b.askLodge(appActionTarget{})
	if got := h.dialogTexts(); !slices.Contains(got, "Install Lodge?") || h.env.Jobs.Busy() {
		t.Fatalf("ask must show a confirmation without work, got %q", got)
	}
	h.confirm("Cancel")
	if n := f.count(args); n != 0 {
		t.Fatalf("cancel issued %d installs", n)
	}
	b.askLodge(appActionTarget{})
	h.confirm("Install")
	h.jobsDone()
	if b.bundles.lodge.installed || !slices.Contains(h.toasts(), "error: Install failed: install refused") {
		t.Fatal("failure must report the error without marking Lodge installed")
	}
	f.set(func(f *fakeBrew) { delete(f.errs, args) })
	b.askLodge(appActionTarget{})
	h.confirm("Install")
	h.jobsDone()
	if n := f.count(args); n != 2 || !b.bundles.lodge.installed {
		t.Fatalf("successful retry: installs=%d, installed=%t", n, b.bundles.lodge.installed)
	}
	b.askLodge(appActionTarget{})
	if h.env.Dialogs.Showing() {
		t.Fatal("an installed Lodge offered installation again")
	}
	h.loop.settle()
	if f.count("formulae") != 0 {
		t.Fatal("Lodge install invoked the disabled Apps inventory")
	}
}

func TestBrewLodgeInventoryUsesCasks(t *testing.T) {
	bd := &brewBundles{}
	bd.applyStatus(bundleStatus{inventory: bundleview.Inventory{
		Formulae: []homebrew.Package{{Name: "lodge"}}, FormulaeKnown: true, CasksKnown: true,
	}})
	if bd.lodge.installed {
		t.Fatal("a formula called lodge satisfied the Lodge cask")
	}
	bd.applyStatus(bundleStatus{inventory: bundleview.Inventory{
		Casks: []homebrew.Package{{Name: "lodge"}}, CasksKnown: true,
	}})
	if !bd.lodge.installed {
		t.Fatal("installed cask with token lodge not recognized")
	}
	bd.applyStatus(bundleStatus{})
	if !bd.lodge.installed {
		t.Fatal("unknown inventory cleared the installed state")
	}
	bd.applyStatus(bundleStatus{inventory: bundleview.Inventory{CasksKnown: true}})
	if bd.lodge.installed {
		t.Fatal("successful empty cask inventory did not clear the installed state")
	}
}

func TestMiseAvailableWithAndWithoutPathEntry(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	if miseAvailable(home) {
		t.Fatal("mise found with neither installation present")
	}
	local := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(dir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "mise"), []byte("#!/bin/sh\nexit 99\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(local)
	if !miseAvailable(home) {
		t.Fatal("mise not found at the install script's destination off PATH")
	}
	write(bin)
	if !miseAvailable("") {
		t.Fatal("mise not found on PATH with no home installation")
	}
}
