package views

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/chairlift/internal/views/bundleview"
	"github.com/frostyard/frostui/frostuitest"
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
	bd.applyInventory(bundleview.Inventory{
		Formulae: []homebrew.Package{{Name: "lodge"}}, FormulaeKnown: true, CasksKnown: true,
	})
	if bd.lodge.installed {
		t.Fatal("a formula called lodge satisfied the Lodge cask")
	}
	bd.applyInventory(bundleview.Inventory{
		Casks: []homebrew.Package{{Name: "lodge"}}, CasksKnown: true,
	})
	if !bd.lodge.installed {
		t.Fatal("installed cask with token lodge not recognized")
	}
	bd.applyInventory(bundleview.Inventory{})
	if !bd.lodge.installed {
		t.Fatal("unknown inventory cleared the installed state")
	}
	bd.applyInventory(bundleview.Inventory{CasksKnown: true})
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

func TestBrewInstalledLodgeOpensItsDesktopEntry(t *testing.T) {
	loop := frostuitest.NewLoop()
	env := NewEnv(brewConfig(t.TempDir(), groupBrewBundles), false, loop.Post)
	b := newBrew(env, newFakeBrew().backend())
	b.bundles.loaded, b.bundles.homebrew = true, true
	b.bundles.lodge.installed = true
	b.bundles.lodge.status.mise = true
	view := ui.NewTester(brewPage(env, b.DrawBundles), 960, 600)
	if _, ok := view.Find("Open Lodge"); ok || !slices.Contains(view.Texts(), "To set up Lodge, run lodge setup in Terminal.") {
		t.Fatalf("without a desktop app the card should offer only the Terminal hint: %q", view.Texts())
	}

	launches := make(chan string, 1)
	env.LaunchDesktopApp = func(id string) error {
		launches <- id
		return errors.New("desktop entry disappeared")
	}
	b.bundles.lodge.status.app = true
	env.Changed()
	view.Frame()
	if err := view.Click("Open Lodge"); err != nil {
		t.Fatal(err)
	}
	var toasts []ui.Toast
	loop.RunUntil(t, func() bool {
		toasts = env.TakeToasts()
		return len(toasts) > 0
	})
	if len(toasts) != 1 || toasts[0].Title != "Failed to launch Lodge" || toasts[0].Type != "error" {
		t.Fatalf("launch failure toasts = %+v", toasts)
	}
	select {
	case id := <-launches:
		if id != "org.frostyard.Lodge.desktop" {
			t.Errorf("launched %q, want Lodge's desktop entry", id)
		}
	default:
		t.Fatal("launch backend was not called")
	}
}

func TestBrewLodgeRefreshDoesNotWaitForInventory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the Lodge marker probe only recognizes an unprivileged account")
	}
	loop := frostuitest.NewLoop()
	env := NewEnv(brewConfig(t.TempDir(), groupBrewBundles), false, loop.Post)
	home := t.TempDir()
	setup := shellsetup.At(home, "", "", "", t.TempDir())
	inventoryRelease := make(chan struct{})
	t.Cleanup(func() { close(inventoryRelease) })
	be := newFakeBrew().backend()
	be.bundleInventory = func() bundleview.Inventory {
		<-inventoryRelease
		return bundleview.Inventory{}
	}
	be.lookupApp = func(id string) (bool, error) { return id == "org.frostyard.Lodge.desktop", nil }
	b := newBrew(env, be)
	b.bundles.loaded, b.bundles.homebrew = true, true
	b.bundles.shell.backend = setup
	b.bundles.lodge.installed = true
	p := &appsPage{tab: appsTabBundles}
	store := &Store{Env: env, Brew: b, pages: map[string]Page{navigation.Apps: p}}
	p.s = store

	store.RefreshAppShellChoices()
	loop.RunUntil(t, func() bool { return b.bundles.lodge.status.app })
	if b.bundles.lodge.status.setup {
		t.Fatal("Lodge reported setup without a marker")
	}
	marker := filepath.Join(home, ".local/share/chezmoi/.lodge.toml")
	if err := os.MkdirAll(filepath.Dir(marker), 0o775); err != nil {
		t.Fatal(err)
	}
	const contents = "# written by Lodge, not Snow Manager\n"
	if err := os.WriteFile(marker, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	// This is the read Main.WindowFocused requests when Apps is visible.
	store.RefreshAppShellChoices()
	loop.RunUntil(t, func() bool { return b.bundles.lodge.status.setup })
	view := ui.NewTester(brewPage(env, b.DrawBundles), 960, 600)
	if _, ok := view.Find("Open Lodge"); !ok || !slices.Contains(view.Texts(), "Lodge is set up.") {
		t.Fatalf("on return, the installed card should show setup and keep Open Lodge: %q", view.Texts())
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != contents {
		t.Fatalf("marker changed: %q, %v", got, err)
	}
}
