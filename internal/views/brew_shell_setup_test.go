package views

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/frostui"
)

func shellSetupFixture(t *testing.T, managed bool) (*appsFixture, shellsetup.Setup, string) {
	t.Helper()
	return shellSetupFixtureAt(t, managed, t.TempDir())
}

func shellSetupFixtureAt(t *testing.T, managed bool, assets string) (*appsFixture, shellsetup.Setup, string) {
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
	home := t.TempDir()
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

func lodgeMarkerPath(setup shellsetup.Setup) string {
	home := filepath.Dir(setup.Inspect(shellsetup.Bash).Path)
	return filepath.Join(home, ".local", "share", "chezmoi", ".lodge.toml")
}

func addLodgeSetup(t *testing.T, setup shellsetup.Setup) {
	t.Helper()
	path := lodgeMarkerPath(setup)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func refreshShellPage(t *testing.T, fx *appsFixture, tt *ui.Tester) {
	t.Helper()
	clickShellControl(t, tt, ui.RoleTab, "Installed")
	clickShellControl(t, tt, ui.RoleTab, "Bundles")
	waitForShellSetup(t, fx, tt)
}

func assertLodgeBashPanel(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for _, text := range []string{
		"Lodge sets up Bash on this account.",
		"Change the prompt and shortcuts in Lodge.",
	} {
		if !tt.HasText(text) {
			t.Errorf("Lodge Bash panel is missing %q: %q", text, tt.Texts())
		}
	}
	for _, tool := range shellsetup.Tools {
		if a, ok := tt.AccessByRole(ui.RoleSwitch, tool.Name); ok {
			t.Errorf("Lodge Bash panel still has the %s switch: %+v", tool.ID, a)
		}
	}
	for _, name := range []string{"Use recommended shell setup", "Copy line", "Add the line", "Remove the line"} {
		if a, ok := tt.AccessByRole(ui.RoleButton, name); ok {
			t.Errorf("Lodge Bash panel still offers %s: %+v", name, a)
		}
	}
	if a, ok := tt.AccessByRole(ui.RoleDisclosure, "How this works"); ok {
		t.Errorf("Lodge Bash panel still shows Snow's switch help: %+v", a)
	}
	if tt.HasText("Copy the line into its source template") {
		t.Errorf("Lodge Bash panel still shows Snow's copy help: %q", tt.Texts())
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
			clickShellControl(t, tt, ui.RoleButton, "Set up cli")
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
			const choices = "Choices this line can load: Show a more useful prompt, Jump to folders with z, Pick files with Ctrl+T, Load project environments, Search history with Ctrl+R."
			if !tt.HasText(choices) {
				t.Fatalf("confirmation didn't name all recommended choices: %q", tt.Texts())
			}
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
			clickShellControl(t, tt, ui.RoleSwitch, "Use eza for ls")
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
	clickShellControl(t, tt, ui.RoleButton, "Set up cli")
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

func TestShellSetupLodgeBashStates(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		line, choices, indent bool
	}{
		{name: "no line or choices"},
		{name: "saved choices without line", choices: true},
		{name: "line without choices", line: true},
		{name: "saved choices with line", line: true, choices: true},
		{name: "indented line", line: true, indent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, setup, original := shellSetupFixture(t, false)
			if tc.choices {
				if err := setup.SetTool(shellsetup.Bash, 2, true); err != nil {
					t.Fatal(err)
				}
			}
			st := setup.Inspect(shellsetup.Bash)
			if tc.indent {
				verifyStartup(t, st.Path, original)
				if err := os.WriteFile(st.Path, []byte(original+"  "+st.Line+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if tc.line {
				if err := setup.ChangeLoader(st, true); err != nil {
					t.Fatal(err)
				}
			}
			st = setup.Inspect(shellsetup.Bash)
			before, err := os.ReadFile(st.Path)
			if err != nil {
				t.Fatal(err)
			}
			addLodgeSetup(t, setup)
			b := fx.page.s.Brew
			// Show both curated setup rows instead of the legacy combined row.
			b.bundles.items = nil
			tt := appsTester(fx.page, false)
			clickShellControl(t, tt, ui.RoleButton, "Set up Everyday terminal")
			waitForShellSetup(t, fx, tt)
			assertLodgeBashPanel(t, tt)
			clickShellControl(t, tt, ui.RoleButton, "Back to bundles")
			clickShellControl(t, tt, ui.RoleButton, "Set up Shell workflow")
			waitForShellSetup(t, fx, tt)
			assertLodgeBashPanel(t, tt)

			switch {
			case tc.line:
				for _, text := range []string{
					"The Snow shell setup line in ~/.bashrc can still load any Snow tools you switched on.",
					"To leave Bash to Lodge, delete the active line marked # Snow shell setup from ~/.bashrc, then run lodge save. Snow Manager doesn't edit the file.",
				} {
					if !tt.HasText(text) {
						t.Errorf("Lodge Bash panel is missing %q: %q", text, tt.Texts())
					}
				}
			case tc.choices:
				if !tt.HasText("Your saved Snow Manager choices have no effect without the Snow shell setup line in ~/.bashrc.") {
					t.Errorf("saved choices without the line need an inactive warning: %q", tt.Texts())
				}
			default:
				if tt.HasText("can still load any Snow tools you switched on") || tt.HasText("Your saved Snow Manager choices") {
					t.Errorf("empty Bash setup invented Snow line status: %q", tt.Texts())
				}
			}
			snapshot(t, tt, "snow-shell-lodge-"+strings.ReplaceAll(tc.name, " ", "-"))
			verifyStartup(t, st.Path, string(before))
			if got := setup.Inspect(shellsetup.Bash); !got.HasLodgeSetup || got.HasLine != (tc.line && !tc.indent) || got.HasMarkerLine != tc.line || got.HasChoices() != tc.choices {
				t.Fatalf("unexpected saved state with Lodge: %+v", got)
			}
			if len(before) == 0 || string(before) != original && !tc.line && !tc.indent {
				t.Fatalf("test fixture changed unexpectedly: %q", before)
			}

			for _, sh := range []shellsetup.Shell{shellsetup.Zsh, shellsetup.Fish} {
				clickShellControl(t, tt, ui.RoleTab, shellsetup.Shells[sh].Name)
				if tt.HasText("Lodge sets up Bash on this account.") {
					t.Fatalf("Lodge's Bash text leaked into %s: %q", shellsetup.Shells[sh].Name, tt.Texts())
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, "Use recommended shell setup"); !ok {
					t.Errorf("%s lost Use recommended: %q", shellsetup.Shells[sh].Name, tt.Texts())
				}
				if _, ok := tt.AccessByRole(ui.RoleSwitch, shellsetup.Tools[0].Name); !ok {
					t.Errorf("%s lost its switches: %q", shellsetup.Shells[sh].Name, tt.Texts())
				}
				if sh == shellsetup.Zsh && !tc.line && !tc.choices {
					snapshot(t, tt, "snow-shell-lodge-unchanged-zsh")
				}
			}
		})
	}
}

func TestShellSetupLodgeAppearanceBlocksStaleRecommendation(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, false)
	st := setup.Inspect(shellsetup.Bash)
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleButton, "Set up cli")
	waitForShellSetup(t, fx, tt)
	if _, ok := tt.AccessByRole(ui.RoleButton, "Use recommended shell setup"); !ok {
		t.Fatal("fixture did not start with the ordinary Bash controls")
	}

	// The setup appears after the page was drawn but before the click. The
	// click's fresh inspection must withdraw the action before any dialog/job.
	addLodgeSetup(t, setup)
	clickShellControl(t, tt, ui.RoleButton, "Use recommended shell setup")
	waitForShellSetup(t, fx, tt)
	assertLodgeBashPanel(t, tt)
	if fx.env.Dialogs.Showing() || fx.env.Jobs.Busy() {
		t.Fatal("a stale recommendation opened a dialog or job after Lodge appeared")
	}
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	verifyStartup(t, st.Path, original)

	// Removing only the marker returns to the existing chezmoi copy-only
	// behaviour, with Snow's controls and without Lodge's Bash message.
	if err := os.Remove(lodgeMarkerPath(setup)); err != nil {
		t.Fatal(err)
	}
	refreshShellPage(t, fx, tt)
	if tt.HasText("Lodge sets up Bash on this account.") {
		t.Fatalf("Lodge text remained after its marker went away: %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Use recommended shell setup"); !ok {
		t.Fatalf("Snow's recommendation did not return: %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Copy line"); !ok {
		t.Fatalf("ordinary chezmoi copy-only behaviour did not return: %q", tt.Texts())
	}
	verifyStartup(t, st.Path, original)
}

func TestShellSetupLodgeRefusalUsesProperToast(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, false)
	st := setup.Inspect(shellsetup.Bash)
	addLodgeSetup(t, setup)
	fx.page.s.Brew.changeShellSetup("Apply shell choices", func(backend shellsetup.Setup) error {
		return backend.RecommendInstalled(shellsetup.Bash, [len(shellsetup.Tools)]bool{true})
	})
	fx.loop.RunUntil(t, func() bool { return !fx.page.s.Brew.bundles.shell.busy })
	toasts := fx.env.TakeToasts()
	if len(toasts) != 1 || toasts[0].Type != "error" || toasts[0].Title != "Lodge sets up Bash on this account." {
		t.Fatalf("Lodge refusal toasts = %+v", toasts)
	}
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	verifyStartup(t, st.Path, original)
}

func TestShellSetupNamesSavedChoicesWhenAddingLine(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, false)
	rc := setup.Inspect(shellsetup.Bash)
	if err := setup.SetTool(shellsetup.Bash, 3, true); err != nil {
		t.Fatal(err)
	}
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleButton, "Set up cli")
	waitForShellSetup(t, fx, tt)
	clickShellControl(t, tt, ui.RoleButton, "Add the line")
	if !tt.HasText("Choices this line can load: Jump to folders with z.") {
		t.Fatalf("adding the line alone didn't name the saved choice: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	clickShellControl(t, tt, ui.RoleSwitch, "Use eza for ls")
	waitForShellSetup(t, fx, tt)
	assertShellLineQuestion(t, fx, tt, rc, "Add one line to your shell file?")
	const choices = "Choices this line can load: Use eza for ls, Jump to folders with z."
	if !tt.HasText(choices) {
		t.Fatalf("confirmation didn't name both choices: %q", tt.Texts())
	}
	verifyStartup(t, rc.Path, original)
	clickShellControl(t, tt, ui.RoleButton, "Add line and turn on")
	waitForShellSetup(t, fx, tt)
	verifyStartup(t, rc.Path, original+rc.Line+"\n")
	for i, tool := range setup.Inspect(shellsetup.Bash).Tools {
		if tool.On != (i == 2 || i == 3) {
			t.Fatalf("only the named switches should be on: %+v", tool)
		}
	}
}

func TestShellSetupStaysHiddenWithoutImageLoaders(t *testing.T) {
	fx, _, _ := shellSetupFixture(t, false)
	p := &fx.page.s.Brew.bundles.shell
	p.states = shellsetup.At(t.TempDir(), "", "", "", t.TempDir()).InspectAll()
	tt := appsTester(fx.page, false)
	if _, ok := tt.AccessByRole(ui.RoleButton, "Set up cli"); ok || !tt.HasText("cli") {
		t.Fatalf("older images should only show bundles: %q", tt.Texts())
	}
}

func TestShellSetupCopyOnlyShowsNoWriteButton(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, true)
	st := setup.Inspect(shellsetup.Bash)
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleButton, "Set up cli")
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
	if a, ok := tt.AccessByRole(ui.RoleSwitch, "Show a more useful prompt"); !ok || a.Checked {
		t.Fatalf("inactive saved choice looks enabled: %+v", a)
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

func TestShellSetupWithNoInstalledToolsDoesNotOfferChanges(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, false)
	b := fx.page.s.Brew
	b.be.shellTools = func(shellsetup.Setup) [len(shellsetup.Tools)]bool { return [len(shellsetup.Tools)]bool{} }
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleButton, "Set up cli")
	waitForShellSetup(t, fx, tt)
	for _, button := range []string{"Use recommended shell setup", "Add the line"} {
		if a, ok := tt.AccessByRole(ui.RoleButton, button); !ok || !a.Disabled {
			t.Fatalf("%s must be disabled: %+v", button, a)
		}
		clickShellControl(t, tt, ui.RoleButton, button)
	}
	if fx.env.Dialogs.Showing() || fx.env.Jobs.Busy() {
		t.Fatal("empty setup was treated as a change")
	}
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	verifyStartup(t, setup.Inspect(shellsetup.Bash).Path, original)
}

func TestShellSetupToolRemovedAfterLineConfirmation(t *testing.T) {
	fx, setup, original := shellSetupFixture(t, false)
	var installed atomic.Bool
	installed.Store(true)
	fx.page.s.Brew.be.shellTools = func(shellsetup.Setup) (tools [len(shellsetup.Tools)]bool) {
		tools[0] = installed.Load()
		return tools
	}
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleButton, "Set up cli")
	waitForShellSetup(t, fx, tt)
	clickShellControl(t, tt, ui.RoleButton, "Use recommended shell setup")
	waitForShellSetup(t, fx, tt)
	rc := setup.Inspect(shellsetup.Bash)
	assertShellLineQuestion(t, fx, tt, rc, "Add one line to your shell file?")
	if !tt.HasText("Choices this line can load: Show a more useful prompt.") {
		t.Fatalf("confirmation names more than the installed tool: %q", tt.Texts())
	}
	installed.Store(false)
	clickShellControl(t, tt, ui.RoleButton, "Add line and turn on")
	waitForShellSetup(t, fx, tt)
	verifyNoShellChoices(t, setup, shellsetup.Bash)
	verifyStartup(t, rc.Path, original)
}
