package views

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/views/bundleview"
	"github.com/frostyard/frostui"
)

// brewPage draws what draw draws as a page's content, on the window's
// background with the shell's padding.
func brewPage(env *Env, draw func()) func() {
	return func() {
		frostui.Adapt()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(frostui.SpaceXL, 28),
			s.Gap(18), s.Align(s.Stretch)).Children(func() {
			ui.Dynamic(func() {
				env.Version()
				draw()
			})
		})
	}
}

// TestSnapshotBrew fills the Search Homebrew and Bundles tabs and the Homebrew
// card's extra on the Updates page with realistic data and checks what
// they say; with CHAIRLIFT_SNAPSHOT_DIR set it saves them, light and dark.
func TestSnapshotBrew(t *testing.T) {
	t.Setenv("FROSTUI_ICON_THEME", "Adwaita")
	frostui.SetIcons(frostui.NewIcons(nil))
	f := newFakeBrew()
	f.formulae = append(f.formulae, homebrew.Package{Name: "git", Version: "2.51.2"})
	f.search["git"] = []homebrew.SearchResult{
		{Name: "git", Kind: homebrew.Formula},
		{Name: "git-delta", Kind: homebrew.Formula},
		{Name: "git-lfs", Kind: homebrew.Formula},
		{Name: "gitui", Kind: homebrew.Formula},
		{Name: "lazygit", Kind: homebrew.Formula},
		{Name: "github", Kind: homebrew.Cask},
		{Name: "gitkraken", Kind: homebrew.Cask},
	}
	h := startBrew(t, f, allBrewGroups...)
	b := h.b
	b.Search("git")
	h.idle()
	// lazygit installs, the cli bundle was installed.
	a := brewActionFor(b.search.rows, "formula:lazygit")
	a.take()
	a.running = "Installing…"
	b.bundles.items[0].coverage = bundleview.Coverage{Installed: 21, Total: 21, Known: true}

	views := []struct {
		name  string
		w, h  float32
		draw  func()
		texts []string
	}{
		{"brew-search", 1150, 720, func() { b.DrawSearch(nil) }, []string{"7 results for “git”", "brew install --cask github", "Installing…", "Installed"}},
		{"brew-bundles", 1150, 560, b.DrawBundles, []string{"Install a set of tools, then choose how you want to use them.", "cli", "Recommended CLI Tools", "Installed", "Install status unknown", "+13 more", "Export to ~/Brewfile"}},
		{"brew-extra", 1150, 300, func() {
			src := b.Source()
			frostui.Card().Children(func() {
				ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
					frostui.IconTile(src.Icon(), frostui.Accent, 32)
					ui.Column().Style(s.Grow(1)).Children(func() {
						frostui.CardHeader(src.Title(), src.Blurb()+" "+src.Status().Note, nil)
					})
				})
				src.Extra()
			})
		}, []string{"Homebrew skips bbrew because valkyrie00/bbrew is not trusted.", "Trust bbrew", "Update metadata"}},
	}
	for _, v := range views {
		for _, dark := range []bool{false, true} {
			tt := ui.NewTesterWith(brewPage(h.env, v.draw), v.w, v.h, ui.TesterOptions{Dark: dark})
			tt.Frame()
			for _, want := range v.texts {
				if !tt.HasText(want) {
					t.Errorf("%s: missing %q in %q", v.name, want, tt.Texts())
				}
			}
			name := v.name
			if dark {
				name += "-dark"
			}
			snapshot(t, tt, name)
		}
	}
}
