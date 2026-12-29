package views

import (
	"fmt"
	"log"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/bundleview"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// brewBundles is the Bundles tab (brew_bundles_group): the Brewfiles of the
// configured bundles_paths. It needs nothing of brew_group.
type brewBundles struct {
	loading bool
	loaded  bool
	items   []*brewBundle
	// presentation is bundleview's text for what discovery found; plain
	// is its text without a warning, which the tab does not repeat.
	presentation bundleview.Presentation
	plain        string
	// dirs are the configured bundles_paths.
	dirs []string
	// homebrew is whether this account has a Homebrew to install them with:
	// without it the bundles show, with their installs off.
	homebrew bool
	shell    shellPanel
}

// brewBundle is one bundle card.
type brewBundle struct {
	homebrew.Bundle
	// packages are what its Brewfile installs, nil when it could not be
	// read.
	packages []pageview.BrewfileEntry
	gate     bundleview.InstallGate
	running  bool
	// installed is set by a live install; nothing tells it before.
	installed bool
}

// BundlesAvailable reports whether the Apps page shows the Bundles tab
// (brew_bundles_group).
func (b *Brew) BundlesAvailable() bool {
	return b.enabled(brewAppsPage, groupBrewBundles)
}

// loadBundles discovers the configured Brewfiles and reads their packages
// on a worker.
func (b *Brew) loadBundles() {
	if !b.BundlesAvailable() || b.bundles.loading {
		return
	}
	var paths []string
	if g := b.env.Group(brewAppsPage, groupBrewBundles); g != nil {
		paths = append(paths, g.BundlesPaths...)
	}
	b.bundles.loading = true
	be := b.be
	type result struct {
		bundles     []homebrew.Bundle
		packages    [][]pageview.BrewfileEntry
		warning     string
		available   bool
		shellSetup  shellsetup.Setup
		shellStates shellsetup.States
	}
	Go(b.env, func() result {
		bundles, err := be.bundles(paths)
		r := result{bundles: bundles, available: be.installed()}
		if be.shellSetup != nil {
			r.shellSetup = be.shellSetup()
			r.shellStates = r.shellSetup.InspectAll()
		}
		if err != nil {
			log.Printf("Error discovering Brew bundles: %v", err)
			r.warning = err.Error()
		}
		for _, bundle := range bundles {
			var entries []pageview.BrewfileEntry
			if text, err := be.readBrewfile(bundle.Path); err == nil {
				entries = pageview.BrewfileEntries(text)
			}
			r.packages = append(r.packages, entries)
		}
		return r
	}, func(r result) {
		bd := &b.bundles
		bd.loading, bd.loaded = false, true
		bd.homebrew = r.available && !b.unusable()
		if !bd.shell.busy {
			bd.shell.backend, bd.shell.states = r.shellSetup, r.shellStates
		}
		bd.dirs = paths
		bd.presentation = bundleview.Present(len(r.bundles), r.warning, r.available)
		bd.plain = bundleview.Present(len(r.bundles), "", true).Description
		bd.items = nil
		for i, bundle := range r.bundles {
			bd.items = append(bd.items, &brewBundle{Bundle: bundle, packages: r.packages[i]})
		}
	})
}

func (b *Brew) findBundle(path string) *brewBundle {
	for _, bd := range b.bundles.items {
		if bd.Path == path {
			return bd
		}
	}
	return nil
}

// AskBundle asks before it installs the bundle at path with `brew bundle`.
func (b *Brew) AskBundle(path string) {
	b.askBundle(path, appActionTarget{})
}

func (b *Brew) askBundle(path string, target appActionTarget) {
	bd := b.findBundle(path)
	if bd == nil || !b.bundles.homebrew || !bd.gate.TryStart() {
		return
	}
	details := []frostui.KeyValue{{Key: "Brewfile", Value: bd.Path, Mono: true}}
	if len(bd.packages) > 0 {
		details = append(details, frostui.KeyValue{Key: "Installs", Value: pageview.BrewCount(len(bd.packages), "package", "packages")})
	}
	b.env.askAppAction(target, frostui.Confirm{
		Title:     fmt.Sprintf("Install the %s bundle?", bd.Name),
		Body:      "Homebrew installs every package of this Brewfile for your user with brew bundle. Nothing needs administrator rights.",
		Details:   details,
		Action:    "Install",
		OnCancel:  bd.gate.Reset,
		OnConfirm: func() { b.runBundle(bd) },
	})
}

func (b *Brew) runBundle(bd *brewBundle) {
	bd.running = true
	install := b.be.bundleInstall
	name, path := bd.Name, bd.Path
	b.enqueue("bundle:"+path, "Installing the "+name+" bundle", true, func() error { return install(path) }, func(err error) {
		bd.running = false
		if brewCanceled(err) {
			bd.gate.Reset()
			return
		}
		if err != nil {
			bd.gate.Reset()
			b.env.ToastError(fmt.Sprintf("Could not install Brew bundle %s: %v", name, err))
			return
		}
		dryRun := b.dryRun()
		decision := actionmsg.BundleInstall(dryRun, name)
		if decision.Complete {
			bd.gate.Complete()
			bd.installed = true
			b.env.ToastSuccess(decision.Toast)
			b.env.Record(brewJobSource, "Installed the "+name+" bundle", bd.Description)
			// Nothing when brew_group is off: bundles never assume it.
			b.RefreshApps()
			return
		}
		bd.gate.Reset()
		b.env.Toast(decision.Toast)
	})
}

// brewBundleMinWidth is the narrowest a bundle card gets before the grid
// drops a column.
const brewBundleMinWidth = 320

// DrawBundles draws the Bundles tab of the Apps page: a card per configured
// Brewfile, with what it installs and its Install button.
func (b *Brew) DrawBundles() {
	if !b.BundlesAvailable() {
		return
	}
	bd := &b.bundles
	ui.Column().Style(s.Gap(frostui.SpaceL), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS)).Children(func() {
				frostui.Muted("Install sets of command-line tools and fonts together for your account.").Style(s.Wrap(true))
				if bd.loaded && bd.presentation.Description != bd.plain && len(bd.items) > 0 {
					// Discovery warnings, and that Homebrew is missing.
					frostui.Toned(bd.presentation.Description, frostui.Warning).Style(s.Wrap(true))
				}
				if notice := b.notice(); notice != "" {
					brewNotice(notice)
				}
			})
			if b.ExportAvailable() {
				const title = "Export to ~/Brewfile"
				label := title
				if b.export.running != "" {
					label = b.export.running
				}
				btn := frostui.LabeledButton("document-save", label, false).Label(title).
					Tooltip("Write every installed formula, cask and tap to ~/Brewfile")
				// Unlike the bundle cards, export has no bundle path.
				target := appActionTarget{tab: appsTabBundles}
				BusyButton(btn, b.export.inUse, func() {
					b.askExportBrewfile(target)
					b.env.Changed()
				})
				b.env.restoreAppActionFocus(btn, target)
			}
		})
		b.drawShellSetup()
		switch {
		case !bd.loaded:
			frostui.Loading("Looking for Brew bundles…")
		case len(bd.items) == 0:
			frostui.Card().Children(func() {
				frostui.Empty("system-software-install", bd.presentation.PlaceholderTitle, bd.presentation.PlaceholderSubtitle)
				if bd.presentation.Description != bd.plain {
					frostui.Muted(bd.presentation.Description).Style(s.Wrap(true), s.TextAlign(s.Center))
				}
			})
		default:
			b.drawBundleGrid()
		}
	})
}

// brewBundleColumns is how many bundle cards fit a grid w wide, one to
// three.
func brewBundleColumns(w float32) int {
	return max(1, min(3, int((w+frostui.SpaceL)/(brewBundleMinWidth+frostui.SpaceL))))
}

func (b *Brew) drawBundleGrid() {
	// The grid follows its own width: a bundle card is never narrower than
	// brewBundleMinWidth, and there are at most three columns.
	grid := ui.Box()
	grid.Style(s.Gap(frostui.SpaceL), s.Columns(func() s.TrackList {
		return s.Repeat(brewBundleColumns(grid.Size().Get().Width), s.Fr(1))
	})).Children(func() {
		for _, item := range b.bundles.items {
			b.drawBundle(item)
		}
	})
}

// brewBundleChips is how many package names a card shows.
const brewBundleChips = 8

// sameName reports whether another bundle has item's name, from another
// directory: its card then shows its path.
func (bd *brewBundles) sameName(item *brewBundle) bool {
	for _, other := range bd.items {
		if other != item && other.Name == item.Name {
			return true
		}
	}
	return false
}

func (b *Brew) drawBundle(item *brewBundle) {
	presentation := pageview.BrewBundle(item.Name, item.Description, item.Path)
	frostui.Card().Key(item.Path).Children(func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Tooltip(presentation.Subtitle).Children(func() {
			frostui.IconTile("system-software-install", frostui.Accent, 36)
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				frostui.Strong(presentation.Title).Style(s.SingleLine(true))
				what := item.Description
				if what == "" {
					what = "Brewfile"
				}
				frostui.Muted(what).Style(s.MaxLines(2))
			})
		})
		if n := len(item.packages); n > 0 {
			ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
				for i, p := range item.packages[:min(n, brewBundleChips)] {
					brewChip(p.Name).Key(i)
				}
				if n > brewBundleChips {
					brewChip(fmt.Sprintf("+%d more", n-brewBundleChips)).Key("more")
				}
			})
		}
		if b.bundles.sameName(item) {
			frostui.Caption(item.Path).Style(s.Font("monospace"), s.SingleLine(true))
		}
		// The footer sits at the bottom, level with its neighbours'.
		ui.Spacer()
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			count := "Brewfile"
			if n := len(item.packages); n > 0 {
				count = pageview.BrewCount(n, "package", "packages")
			}
			frostui.Muted(count).Style(s.Grow(1))
			switch {
			case item.installed:
				frostui.IconPill("object-select", "Installed", frostui.Success)
			default:
				busy := item.running || b.pending("bundle:"+item.Path)
				var btn ui.Element
				if busy {
					btn = ui.Button("Installing…")
				} else {
					btn = frostui.PrimaryButton("Install")
				}
				btn.Label("Install the " + item.Name + " bundle").Disabled(!b.bundles.homebrew)
				if !b.bundles.homebrew {
					why := b.notice()
					if why == "" {
						why = "Homebrew is not installed"
					}
					btn.Tooltip(why)
				}
				target := appActionTarget{tab: appsTabBundles, key: item.Path}
				BusyButton(btn, func() bool { return busy }, func() {
					b.askBundle(item.Path, target)
					b.env.Changed()
				})
				b.env.restoreAppActionFocus(btn, target)
			}
		})
	})
}

// brewChip is a package name on a bundle card: the brand's quiet tag, the
// tag text inside a neutral hairline. Unlike a kit pill it keeps the name
// as written, since package names are lowercase.
func brewChip(text string) ui.Element {
	t := ui.Current().Theme()
	return ui.Row().Style(s.Padding(2, 7), s.Radius(frostui.RadiusChip), s.BorderWidth(1),
		s.BorderColor(frostui.ToneLine(t, frostui.Neutral))).Children(func() {
		frostui.Caption(text).Style(s.TextColor(frostui.ColorsOf(t).TagText), s.SingleLine(true))
	})
}
