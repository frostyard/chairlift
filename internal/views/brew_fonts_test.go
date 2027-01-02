package views

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/chairlift/internal/views/bundleview"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

func TestSnapshotBundleRowsAndFonts(t *testing.T) {
	t.Setenv("FROSTUI_ICON_THEME", "Adwaita")
	frostui.SetIcons(frostui.NewIcons(nil))
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		t.Run(theme, func(t *testing.T) {
			h := startBrew(t, newFakeBrew(), "brew_bundles_group")
			b := h.b
			st := shellsetup.FontStatus{Families: []string{"FiraCode Nerd Font Mono", "0xProto Nerd Font Mono", "CaskaydiaMono Nerd Font Mono"}, Current: "FiraCode Nerd Font Mono 11", Family: "FiraCode Nerd Font Mono", Follows: true, Writable: true, Saved: true, On: true}
			b.be.fonts = func(shellsetup.Setup) shellsetup.FontStatus { return st }
			b.bundles.shell.states[0] = shellsetup.State{Available: true, HasLine: true}
			b.bundles.items = nil
			for _, row := range []struct {
				name, description string
				packages          []string
				installed         int
			}{
				{"git", "Git and code hosting", []string{"gh", "git-delta", "glab", "lazygit"}, 4},
				{"fonts", "Fonts for coding", []string{"font-fira-code-nerd-font", "font-0xproto-nerd-font", "font-caskaydia-mono-nerd-font"}, 3},
				{"chezmoi", "Manage dotfiles with chezmoi", []string{"chezmoi"}, 0},
				{"everyday-terminal", "Find files, search text and move around", []string{"bat", "eza", "fd", "ripgrep", "tealdeer", "zoxide"}, 5},
				{"shell-workflow", "Prompt, shortcuts and project environments", []string{"atuin", "direnv", "fzf", "starship"}, 4},
				{"data-files", "Work with data files", []string{"miller", "yq"}, 0},
				{"shell-scripting", "Check and format shell scripts", []string{"shellcheck", "shfmt"}, 0},
				{"system-checks", "See system load and disk usage", []string{"btop", "dust", "dysk"}, 0},
			} {
				bundle := homebrew.Bundle{Name: row.name, Description: row.description, Path: "/fixtures/" + row.name + ".Brewfile"}
				item := &brewBundle{Bundle: bundle, setup: setupForBundle(row.name), coverage: bundleview.Coverage{Installed: row.installed, Total: len(row.packages), Known: true}}
				for _, pkg := range row.packages {
					item.text += "brew \"" + pkg + "\"\n"
				}
				item.packages = pageview.BrewfileEntries(item.text)
				b.bundles.items = append(b.bundles.items, item)
			}
			tt := ui.NewTesterWith(brewPage(h.env, b.DrawBundles), 1280, 790, ui.TesterOptions{Dark: dark})
			tt.Frame()
			for _, text := range []string{"1 package missing", "Not installed", "Installed", "Set it up"} {
				if !tt.HasText(text) {
					t.Fatalf("missing %q", text)
				}
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "Set up Git"); ok {
				t.Fatal("Git must remain install-only")
			}
			snapshot(t, tt, "bundle-rows-"+theme)
			clickShellControl(t, tt, ui.RoleButton, "Set up Fonts")
			h.loop.until(t, "font status", func() bool { return b.bundles.fonts.ready })
			b.bundles.fonts.status.icons[0] = [2]shellsetup.ToolState{{Available: true}, {Available: true}}
			b.bundles.shell.states[0].Tools[0] = shellsetup.ToolState{Available: true, On: true}
			b.bundles.shell.tools[0] = true
			h.env.Changed()
			tt.Frame()
			if !tt.HasText("Set up Fonts") || !tt.HasText("eza is not installed.") {
				t.Fatalf("Font page: %q", tt.Texts())
			}
			if a, ok := tt.AccessByRole(ui.RoleSwitch, "Use this font in the terminal"); !ok || !a.Checked {
				t.Fatalf("font switch: %+v", a)
			}
			if a, ok := tt.AccessByRole(ui.RoleSwitch, "Show icons in ls"); !ok || !a.Disabled {
				t.Fatalf("ls switch: %+v", a)
			}
			snapshot(t, tt, "bundle-fonts-"+theme)
			const promptIcons = "Show icons in the prompt"
			b.bundles.fonts.status.icons[0][0].On = true
			b.bundles.shell.states[0].HasLine = false
			h.env.Changed()
			tt.Frame()
			if a, ok := tt.AccessByRole(ui.RoleSwitch, promptIcons); !ok || !a.Disabled || a.Checked {
				t.Fatalf("saved icon must be inactive without the line: %+v", a)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "Clear saved prompt icon choice"); !ok {
				t.Fatal("inactive icon choice needs a clear action")
			}
			b.bundles.shell.states[0].HasLine = true
			h.env.Changed()
			tt.Frame()
			if a, ok := tt.AccessByRole(ui.RoleSwitch, promptIcons); !ok || a.Disabled || !a.Checked {
				t.Fatalf("saved icon must be active with the line: %+v", a)
			}
			const weight = "FiraCode Nerd Font Mono Semi-Bold"
			b.bundles.fonts.status.font.Current = weight + " 11"
			b.bundles.fonts.status.font.On = false
			h.env.Changed()
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleButton, weight); ok {
				t.Fatal("an externally selected weight must not become a font choice")
			}
			if a, ok := tt.AccessByRole(ui.RoleSwitch, promptIcons); !ok || a.Disabled || !a.Checked {
				t.Fatalf("icon switch with an externally selected weight: %+v", a)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "Clear saved font choice"); !ok {
				t.Fatal("the superseded choice must still be clearable")
			}
			clickShellControl(t, tt, ui.RoleButton, "Back to bundles")
			if !tt.HasText("System checks") {
				t.Fatal("Back didn't restore the rows")
			}
		})
	}
}

func TestFontsNamesTheBundleWithTheSetupLine(t *testing.T) {
	for _, tc := range []struct {
		name       string
		bundles    []string
		wantPrompt string
		wantLS     string
	}{
		{"split bundles", []string{"everyday-terminal", "shell-workflow"}, "Shell workflow", "Everyday terminal"},
		{"setup-only rows", nil, "Shell workflow", "Everyday terminal"},
		{"legacy bundle", []string{"cli"}, "cli", "cli"},
		{"one split bundle and legacy", []string{"cli", "shell-workflow"}, "Shell workflow", "cli"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startBrew(t, newFakeBrew(), "brew_bundles_group")
			b := h.b
			b.bundles.items = nil
			for _, name := range append([]string{"fonts"}, tc.bundles...) {
				bundle := homebrew.Bundle{Name: name, Path: "/fixtures/" + name + ".Brewfile"}
				b.bundles.items = append(b.bundles.items, &brewBundle{Bundle: bundle, setup: setupForBundle(name)})
			}
			const family = "FiraCode Nerd Font Mono"
			b.be.fonts = func(shellsetup.Setup) shellsetup.FontStatus {
				return shellsetup.FontStatus{Follows: true, Family: family, Families: []string{family}}
			}
			b.bundles.shell.states[shellsetup.Bash] = shellsetup.State{Available: true}
			for _, icon := range shellsetup.IconOptions {
				b.bundles.shell.states[shellsetup.Bash].Tools[icon.Tool] = shellsetup.ToolState{Available: true, On: true}
				b.bundles.shell.tools[icon.Tool] = true
			}
			tt := ui.NewTester(brewPage(h.env, b.DrawBundles), 1040, 900)
			t.Cleanup(tt.Close)
			clickShellControl(t, tt, ui.RoleButton, "Set up Fonts")
			h.loop.until(t, "font status", func() bool { return b.bundles.fonts.ready && !b.bundles.fonts.busy })
			b.bundles.fonts.status.icons[shellsetup.Bash] = [2]shellsetup.ToolState{{Available: true}, {Available: true}}
			h.env.Changed()
			tt.Frame()
			texts := tt.Texts()
			for i, title := range []string{tc.wantPrompt, tc.wantLS} {
				label := shellsetup.IconOptions[i].Name
				want := "In Bundles, choose Set it up on " + title + ", then add the line."
				at := slices.Index(texts, label)
				if at < 0 || at+1 >= len(texts) || texts[at+1] != want {
					t.Errorf("%q needs directions %q: %q", label, want, texts)
				}
			}
		})
	}
}

func TestSavedFontCanBeTurnedOffWithoutFontsBrewfile(t *testing.T) {
	h := startBrew(t, newFakeBrew(), "brew_bundles_group")
	b := h.b
	b.bundles.items = nil
	b.be.fonts = func(shellsetup.Setup) shellsetup.FontStatus {
		return shellsetup.FontStatus{Saved: true, On: true, Current: "FiraCode Nerd Font Mono 11"}
	}
	b.refreshFonts()
	h.loop.until(t, "font status", func() bool { return b.bundles.fonts.ready })
	tt := ui.NewTester(brewPage(h.env, b.DrawBundles), 1280, 790)
	tt.Frame()
	clickShellControl(t, tt, ui.RoleButton, "Set up Fonts")
	h.loop.until(t, "font refresh", func() bool { return !b.bundles.fonts.busy })
	tt.Frame()
	const name = "Use this font in the terminal"
	if sw, ok := tt.AccessByRole(ui.RoleSwitch, name); !ok || !sw.Checked || sw.Disabled {
		t.Fatalf("saved font switch: %+v", sw)
	}
	clickShellControl(t, tt, ui.RoleSwitch, name)
	if !slices.Contains(h.dialogTexts(), "Turn off the font choice?") {
		t.Fatalf("turn-off confirmation missing: %q", h.dialogTexts())
	}
}

func TestFontsWithdrawsBashIconsWhenLodgeAppears(t *testing.T) {
	// Isolate GSettings even if the backend guard under test regresses.
	t.Setenv("GSETTINGS_BACKEND", "memory")
	t.Setenv("STARSHIP_CONFIG", "/usr/share/snow/shell/starship.toml")
	t.Setenv("__SNOW_STARSHIP_FALLBACK", "1")
	assets := t.TempDir()
	fx, setup, original := shellSetupFixtureAt(t, false, assets)
	b := fx.page.s.Brew
	const family = "FiraCode Nerd Font Mono"
	b.be.fonts = func(shellsetup.Setup) shellsetup.FontStatus {
		return shellsetup.FontStatus{Families: []string{family}, Current: family + " 11", Family: family, Follows: true, Writable: true}
	}
	for _, sh := range []shellsetup.Shell{shellsetup.Bash, shellsetup.Zsh, shellsetup.Fish} {
		for _, icon := range shellsetup.IconOptions {
			if err := setup.SetTool(sh, icon.Tool, true); err != nil {
				t.Fatal(err)
			}
		}
		if err := setup.ChangeLoader(setup.Inspect(sh), true); err != nil {
			t.Fatal(err)
		}
	}
	for _, sh := range shellsetup.Shells {
		for _, icon := range shellsetup.IconOptions {
			name := icon.ID + "." + sh.ID
			if err := os.WriteFile(filepath.Join(assets, sh.ID, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	st := setup.Inspect(shellsetup.Bash)
	home := filepath.Dir(st.Path)
	saveBashIcons := func(index int) string {
		snippet := shellsetup.IconOptions[index].ID + ".bash"
		link := filepath.Join(home, ".config", "snow", "shell", "bash.d", snippet)
		if err := os.Symlink(filepath.Join(assets, "bash", snippet), link); err != nil {
			t.Fatal(err)
		}
		return link
	}
	lsLink := saveBashIcons(1)
	b.refreshShellStatus()
	fx.loop.RunUntil(t, func() bool { return !b.bundles.shell.busy })
	tt := appsTester(fx.page, false)
	clickShellControl(t, tt, ui.RoleButton, "Set up Fonts")
	wait := func() {
		fx.loop.RunUntil(t, func() bool { return !b.bundles.fonts.busy && !fx.env.Jobs.Busy() })
		tt.Frame()
	}
	wait()
	const prompt, ls = "Show icons in the prompt", "Show icons in ls"
	if a, ok := tt.AccessByRole(ui.RoleSwitch, prompt); !ok || a.Disabled || a.Checked {
		t.Fatalf("expected the Bash prompt switch off and available before Lodge: %+v", a)
	}
	if a, ok := tt.AccessByRole(ui.RoleSwitch, ls); !ok || a.Disabled || !a.Checked {
		t.Fatalf("expected saved Bash ls choice active before Lodge: %+v", a)
	}

	promptLink := saveBashIcons(0)
	addLodgeSetup(t, setup)
	clickShellControl(t, tt, ui.RoleSwitch, prompt)
	clickShellControl(t, tt, ui.RoleButton, "Turn on")
	wait()
	toasts := fx.env.TakeToasts()
	if len(toasts) != 1 || toasts[0].Type != "error" || toasts[0].Title != "Lodge sets up Bash on this account." {
		t.Fatalf("stale enable did not report the Lodge refusal: %+v", toasts)
	}
	for _, name := range []string{prompt, ls} {
		if a, ok := tt.AccessByRole(ui.RoleSwitch, name); ok {
			t.Fatalf("Lodge Bash still offers %q: %+v", name, a)
		}
	}
	if a, ok := tt.AccessByRole(ui.RoleSwitch, "Use this font in the terminal"); !ok || a.Disabled {
		t.Fatalf("Lodge should not block the font choice: %+v", a)
	}
	choices := []struct{ label, link string }{
		{label: "Clear saved prompt icon choice", link: promptLink},
		{label: "Clear saved ls icon choice", link: lsLink},
	}
	if tt.HasExactText("Clear saved icon choice") {
		t.Fatalf("ambiguous clear button text: %q", tt.Texts())
	}
	for _, choice := range choices {
		if !tt.HasExactText(choice.label) {
			t.Errorf("missing %q with both choices saved: %q", choice.label, tt.Texts())
		}
	}
	for _, choice := range choices {
		clickShellControl(t, tt, ui.RoleButton, choice.label)
		clickShellControl(t, tt, ui.RoleButton, "Turn off")
		wait()
		if _, err := os.Lstat(choice.link); !os.IsNotExist(err) {
			t.Fatalf("%q did not remove its saved icon link: %v", choice.label, err)
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, choice.label); ok {
			t.Fatalf("%q is still offered after clearing its choice", choice.label)
		}
	}
	verifyStartup(t, st.Path, original+st.Line+"\n")
	for _, sh := range []shellsetup.Shell{shellsetup.Zsh, shellsetup.Fish} {
		clickShellControl(t, tt, ui.RoleTab, shellsetup.Shells[sh].Name)
		for _, name := range []string{prompt, ls} {
			if a, ok := tt.AccessByRole(ui.RoleSwitch, name); !ok || a.Disabled || a.Checked {
				t.Fatalf("Lodge changed %s's %q switch: %+v", shellsetup.Shells[sh].Name, name, a)
			}
		}
	}
}
