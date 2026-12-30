package views

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/frostui"
)

func shellSetupFixture(t *testing.T, managed bool) (*appsFixture, shellsetup.Setup, string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("shell setup never edits root's startup files")
	}
	put := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	home, assets := t.TempDir(), t.TempDir()
	for _, sh := range shellsetup.Shells {
		put(filepath.Join(assets, sh.ID, "load."+sh.ID), "")
		for _, tool := range shellsetup.Tools {
			put(filepath.Join(assets, sh.ID, tool.ID+"."+sh.ID), "")
		}
	}
	const original = "# My terminal\nalias cat='bat --paging=never'\n"
	path := filepath.Join(home, ".bashrc")
	if managed {
		put(filepath.Join(home, "dot_bashrc"), original)
		if err := os.Symlink("dot_bashrc", path); err != nil {
			t.Fatal(err)
		}
	} else {
		put(path, original)
	}
	setup := shellsetup.At(home, "", "", "", assets)
	fx := appsWithSoftwareSources(t)
	p := fx.page
	fx.env.Config.ApplicationsPage[groupBrewBundles] = config.GroupConfig{Enabled: true, BundlesPaths: []string{writeBundles(t)}}
	be := newFakeBrew().backend()
	be.shellSetup = func() shellsetup.Setup { return setup }
	b := newBrew(fx.env, be)
	p.s.Brew = b
	p.tab, p.bundles, p.drawBundles = appsTabBundles, b.BundlesAvailable, b.DrawBundles
	b.loadBundles()
	fx.loop.RunUntil(t, func() bool { return b.bundles.loaded })
	return fx, setup, original
}

func clickShellControl(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) {
	t.Helper()
	a, ok := tt.AccessByRole(role, name)
	if !ok || a.Offscreen {
		t.Fatalf("can't find %q: %+v, %v; %v", name, a, ok, tt.Texts())
	}
	tt.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
	tt.Frame()
}

func verifyStartup(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("startup file = %q, %v; want %q", got, err, want)
	}
}

func waitForShellSetup(t *testing.T, fx *appsFixture, tt *ui.Tester) {
	t.Helper()
	fx.loop.RunUntil(t, func() bool { return !fx.page.s.Brew.bundles.shell.busy })
	tt.Frame()
}

func assertShellLineQuestion(t *testing.T, fx *appsFixture, tt *ui.Tester, st shellsetup.State, title string) {
	t.Helper()
	if !fx.env.Dialogs.Showing() || !tt.HasText(title) || !tt.HasText(st.Path) || !tt.HasText(st.Line) {
		t.Fatalf("confirmation doesn't show the exact file and line: %q", tt.Texts())
	}
}

func verifyNoShellChoices(t *testing.T, setup shellsetup.Setup, sh shellsetup.Shell) {
	t.Helper()
	if st := setup.Inspect(sh); st.HasChoices() || st.HasLine {
		t.Fatalf("unexpected saved shell setup: %+v", st)
	}
}

func TestSnapshotSnowShellSetup(t *testing.T) {
	t.Setenv("FROSTUI_ICON_THEME", "Adwaita")
	frostui.SetIcons(frostui.NewIcons(nil))
	for _, dark := range []bool{false, true} {
		name := "snow-shell-real-light"
		if dark {
			name = "snow-shell-real-dark"
		}
		t.Run(name, func(t *testing.T) {
			fx, setup, original := shellSetupFixture(t, false)
			rc := setup.Inspect(shellsetup.Bash)
			tt := appsTester(fx.page, dark)
			clickShellControl(t, tt, ui.RoleDisclosure, "A nicer terminal")
			waitForShellSetup(t, fx, tt)
			verifyStartup(t, rc.Path, original)
			if a, ok := tt.AccessByRole(ui.RoleTab, "Bash"); !ok || !a.Selected {
				t.Fatalf("Bash is not selected: %+v", a)
			}
			clickShellControl(t, tt, ui.RoleTab, "Zsh")
			if a, ok := tt.AccessByRole(ui.RoleTab, "Zsh"); !ok || !a.Selected {
				t.Fatalf("Zsh is not selected: %+v", a)
			}
			clickShellControl(t, tt, ui.RoleTab, "Bash")
			clickShellControl(t, tt, ui.RoleButton, "Use recommended shell setup")
			waitForShellSetup(t, fx, tt)
			assertShellLineQuestion(t, fx, tt, rc, "Add one line to your shell file?")
			verifyNoShellChoices(t, setup, shellsetup.Bash)
			snapshot(t, tt, name+"-confirm")
			tt.Key(0, ui.KeyEscape)
			if !tt.Focused("Use recommended shell setup") || fx.env.Jobs.Busy() {
				t.Fatal("cancel didn't return focus without a job")
			}
			verifyStartup(t, rc.Path, original)
			verifyNoShellChoices(t, setup, shellsetup.Bash)

			clickShellControl(t, tt, ui.RoleButton, "Use recommended shell setup")
			waitForShellSetup(t, fx, tt)
			clickShellControl(t, tt, ui.RoleButton, "Add line and turn on")
			waitForShellSetup(t, fx, tt)
			verifyStartup(t, rc.Path, original+rc.Line+"\n")
			for _, tool := range shellsetup.Tools {
				if a, ok := tt.AccessByRole(ui.RoleSwitch, tool.Name); !ok || a.Checked != tool.Recommended {
					t.Fatalf("switch %s: %+v", tool.ID, a)
				}
			}
			verifyNoShellChoices(t, setup, shellsetup.Zsh)
			snapshot(t, tt, name)
			clickShellControl(t, tt, ui.RoleSwitch, "Use eza for ls")
			waitForShellSetup(t, fx, tt)
			if fx.env.Dialogs.Showing() || !setup.Inspect(shellsetup.Bash).Tools[2].On || setup.Inspect(shellsetup.Zsh).Tools[2].On {
				t.Fatal("eza should turn on for Bash only, without asking again")
			}
			clickShellControl(t, tt, ui.RoleSwitch, "Use eza for ls")
			waitForShellSetup(t, fx, tt)
			if setup.Inspect(shellsetup.Bash).Tools[2].On {
				t.Fatal("the individual switch didn't turn the link back off")
			}

			// A person removes just the line in their own editor, then returns.
			if err := os.WriteFile(rc.Path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			// Opening a fresh Bundles view also rereads the file. No test here
			// covers the GTK window focus path.
			clickShellControl(t, tt, ui.RoleTab, "Installed")
			clickShellControl(t, tt, ui.RoleTab, "Bundles")
			waitForShellSetup(t, fx, tt)
			if !tt.HasText("Not added to your shell file yet") || !tt.HasText("Your choices have no effect without this line.") ||
				!setup.Inspect(shellsetup.Bash).HasChoices() {
				t.Fatalf("saved but inactive choices need a plain warning: %q", tt.Texts())
			}
			snapshot(t, tt, name+"-line-missing")
			if err := tt.Focus("Add the line"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			assertShellLineQuestion(t, fx, tt, rc, "Add one line to your shell file?")
			tt.Key(0, ui.KeyEscape)
			if !tt.Focused("Add the line") || fx.env.Jobs.Busy() {
				t.Fatal("cancel didn't return focus without a job")
			}
			verifyStartup(t, rc.Path, original)
			clickShellControl(t, tt, ui.RoleButton, "Add the line")
			clickShellControl(t, tt, ui.RoleButton, "Add line")
			waitForShellSetup(t, fx, tt)
			verifyStartup(t, rc.Path, original+rc.Line+"\n")
			clickShellControl(t, tt, ui.RoleButton, "Remove the line")
			assertShellLineQuestion(t, fx, tt, rc, "Remove this line from your shell file?")
			clickShellControl(t, tt, ui.RoleButton, "Remove line")
			waitForShellSetup(t, fx, tt)
			verifyStartup(t, rc.Path, original)
			if !setup.Inspect(shellsetup.Bash).HasChoices() {
				t.Fatal("removing the line also removed the choices")
			}

			fx.env.DryRun = true
			clickShellControl(t, tt, ui.RoleButton, "Use recommended shell setup")
			waitForShellSetup(t, fx, tt)
			clickShellControl(t, tt, ui.RoleButton, "Add line and turn on")
			verifyStartup(t, rc.Path, original)
			if fx.env.Jobs.Busy() {
				t.Fatal("dry-run started a persistence job")
			}
		})
	}
}

func TestShellSetupFirstSwitchNeedsConsent(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, false)
	rc := setup.Inspect(shellsetup.Bash)
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleDisclosure, "A nicer terminal")
	waitForShellSetup(t, fx, tt)
	const tool = "Use eza for ls"
	ask := func() {
		t.Helper()
		clickShellControl(t, tt, ui.RoleSwitch, tool)
		waitForShellSetup(t, fx, tt)
		assertShellLineQuestion(t, fx, tt, rc, "Add one line to your shell file?")
	}
	ask()
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(tool) || fx.env.Jobs.Busy() {
		t.Fatal("cancel didn't return focus without a job")
	}
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	verifyStartup(t, rc.Path, original)

	fx.env.DryRun = true
	ask()
	clickShellControl(t, tt, ui.RoleButton, "Add line and turn on")
	if fx.env.Jobs.Busy() {
		t.Fatal("a dry run queued a shell settings change")
	}
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	verifyStartup(t, rc.Path, original)
	fx.env.DryRun = false

	ask()
	const moved = "# Edited during confirmation\n"
	if err := os.WriteFile(rc.Path, []byte(moved), 0600); err != nil {
		t.Fatal(err)
	}
	clickShellControl(t, tt, ui.RoleButton, "Add line and turn on")
	waitForShellSetup(t, fx, tt)
	verifyStartup(t, rc.Path, moved)
	verifyNoShellChoices(t, setup, shellsetup.Bash)

	ask()
	clickShellControl(t, tt, ui.RoleButton, "Add line and turn on")
	waitForShellSetup(t, fx, tt)
	verifyStartup(t, rc.Path, moved+rc.Line+"\n")
	for i, tool := range setup.Inspect(shellsetup.Bash).Tools {
		if tool.On != (i == 2) {
			t.Fatalf("only the selected switch should be on: %+v", tool)
		}
	}
}

func TestShellSetupStaysHiddenWithoutImageLoaders(t *testing.T) {
	fx, _, _ := shellSetupFixture(t, false)
	p := &fx.page.s.Brew.bundles.shell
	p.states = shellsetup.At(t.TempDir(), "", "", "", t.TempDir()).InspectAll()
	tt := appsTester(fx.page, false)
	if tt.HasText("A nicer terminal") || !tt.HasText("cli") {
		t.Fatalf("older images should only show bundles: %q", tt.Texts())
	}
}

func TestShellSetupCopyOnlyShowsNoWriteButton(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, true)
	st := setup.Inspect(shellsetup.Bash)
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleDisclosure, "A nicer terminal")
	waitForShellSetup(t, fx, tt)
	if tt.HasText("Add the line") || tt.HasText("Remove the line") || !tt.HasText(st.Path) {
		t.Fatalf("must only offer copy with the path: %q", tt.Texts())
	}
	const recommended = "Use recommended shell setup"
	clickShellControl(t, tt, ui.RoleButton, recommended)
	waitForShellSetup(t, fx, tt)
	assertShellLineQuestion(t, fx, tt, st, "Copy one line for your shell file?")
	tt.Key(0, ui.KeyEscape)
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	if tt.Clipboard() != "" {
		t.Fatal("cancel unexpectedly copied the line")
	}
	clickShellControl(t, tt, ui.RoleButton, recommended)
	waitForShellSetup(t, fx, tt)
	clickShellControl(t, tt, ui.RoleButton, "Save choices and copy line")
	waitForShellSetup(t, fx, tt)
	if !tt.HasText("Your choices have no effect without this line.") || !setup.Inspect(shellsetup.Bash).HasChoices() {
		t.Fatalf("copy-only setup didn't show saved but inactive choices: %q", tt.Texts())
	}
	if tt.Clipboard() != st.Line {
		t.Fatal("confirm didn't copy the line")
	}
	clickShellControl(t, tt, ui.RoleButton, "Copy line")
	if got := tt.Clipboard(); got != st.Line {
		t.Fatalf("copied %q, expected %q", got, st.Line)
	}
	if got, err := os.Readlink(st.Path); err != nil || got != "dot_bashrc" {
		t.Fatalf("startup file link changed: %q, %v", got, err)
	}
	verifyStartup(t, st.Path, original)

	// Paste into the symlink target, as a dotfile manager or editor would.
	pasted := original + st.Line + "\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(st.Path), "dot_bashrc"), []byte(pasted), 0600); err != nil {
		t.Fatal(err)
	}
	clickShellControl(t, tt, ui.RoleTab, "Installed")
	clickShellControl(t, tt, ui.RoleTab, "Bundles")
	waitForShellSetup(t, fx, tt)
	prompt, ok := tt.AccessByRole(ui.RoleSwitch, "Show a more useful prompt")
	if !tt.HasText("Added to your shell file") || tt.HasText("Your choices have no effect without this line.") ||
		tt.HasText("Remove the line") || !ok || !prompt.Checked {
		t.Fatalf("pasted line should show effective choices, but no edit action: %q, %+v", tt.Texts(), prompt)
	}
	alias, ok := tt.AccessByRole(ui.RoleSwitch, "Use bat for cat")
	if !ok || !alias.Disabled {
		t.Fatalf("existing alias in the linked startup file wasn't detected: %+v", alias)
	}
	snapshot(t, tt, "snow-shell-copy-only-pasted")
	clickShellControl(t, tt, ui.RoleSwitch, "Use eza for ls")
	waitForShellSetup(t, fx, tt)
	if fx.env.Dialogs.Showing() || !setup.Inspect(shellsetup.Bash).Tools[2].On {
		t.Fatal("a pasted line should let the user turn on more choices without copying again")
	}
	if got, err := os.Readlink(st.Path); err != nil || got != "dot_bashrc" {
		t.Fatalf("startup file link changed after pasting: %q, %v", got, err)
	}
	verifyStartup(t, st.Path, pasted)
}
