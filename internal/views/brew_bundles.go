package views

import (
	"fmt"
	"log"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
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
	homebrew  bool
	shell     shellPanel
	fonts     fontPanel
	open      string
	inventory actionstate.RefreshGate
	lodge     lodgeOffer
}

// brewBundle is one row in the bundle list.
type brewBundle struct {
	homebrew.Bundle
	// packages are what its Brewfile installs, nil when it could not be
	// read.
	packages []pageview.BrewfileEntry
	gate     bundleview.InstallGate
	running  bool
	text     string
	coverage bundleview.Coverage
	setup    bundleSetup
}

type bundleSetup uint8

const (
	noBundleSetup bundleSetup = iota
	fontBundleSetup
	everydaySetup
	workflowSetup
	legacySetup
)

func setupForBundle(name string) bundleSetup {
	switch name {
	case "fonts":
		return fontBundleSetup
	case "everyday-terminal":
		return everydaySetup
	case "shell-workflow":
		return workflowSetup
	case "cli":
		return legacySetup
	default:
		return noBundleSetup
	}
}

func (item *brewBundle) installed() bool {
	return item.coverage.Known && item.coverage.Installed == item.coverage.Total
}

func readBundleInventory() bundleview.Inventory {
	f, fe := homebrew.ListInstalledFormulae()
	c, ce := homebrew.ListInstalledCasks()
	if fe != nil || ce != nil {
		log.Printf("Bundle inventory: formulae: %v; casks: %v", fe, ce)
	}
	return bundleview.Inventory{Formulae: f, Casks: c, FormulaeKnown: fe == nil, CasksKnown: ce == nil}
}

// Read once for all rows, independently of the Apps group. Generation
// checks prevent a slower pre-install inventory superseding a newer one.
func (b *Brew) refreshBundleInventory() {
	bd := &b.bundles
	if !bd.homebrew || b.env.DryRun || b.dryRun() {
		return
	}
	b.refreshLodgeStatus()
	if read := b.be.bundleInventory; read != nil {
		gen := bd.inventory.Begin()
		Go(b.env, read, func(inventory bundleview.Inventory) {
			if bd.inventory.IsCurrent(gen) {
				bd.applyInventory(inventory)
			}
		})
	}
}

func (bd *brewBundles) applyInventory(inventory bundleview.Inventory) {
	for _, item := range bd.items {
		item.coverage = inventory.Check(item.text)
	}
	if inventory.CasksKnown {
		// Homebrew's installed cask list reports the token, not the tap-qualified argument.
		bd.lodge.installed = slices.ContainsFunc(inventory.Casks, func(pkg homebrew.Package) bool {
			return pkg.Name == "lodge"
		})
	}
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
	usable, dry := !b.unusable(), b.env.DryRun || b.dryRun()
	type result struct {
		bundles     []homebrew.Bundle
		texts       []string
		packages    [][]pageview.BrewfileEntry
		warning     string
		available   bool
		shellSetup  shellsetup.Setup
		shellStates shellsetup.States
		shellTools  [len(shellsetup.Tools)]bool
		inventory   bundleview.Inventory
		lodge       lodgeStatus
	}
	Go(b.env, func() result {
		bundles, err := be.bundles(paths)
		r := result{bundles: bundles, available: be.installed()}
		if be.shellSetup != nil {
			r.shellSetup = be.shellSetup()
			r.shellStates = r.shellSetup.InspectAll()
			r.shellTools = availableShellTools(be.shellTools, r.shellSetup)
		}
		if err != nil {
			log.Printf("Error discovering Brew bundles: %v", err)
			r.warning = err.Error()
		}
		for _, bundle := range bundles {
			text, err := be.readBrewfile(bundle.Path)
			if err != nil {
				log.Printf("Could not read Brewfile %q: %v", bundle.Path, err)
				text = ""
			}
			r.texts = append(r.texts, text)
			r.packages = append(r.packages, pageview.BrewfileEntries(text))
		}
		if usable && r.available && !dry {
			if be.bundleInventory != nil {
				r.inventory = be.bundleInventory()
			}
			r.lodge = be.readLodgeStatus(r.shellSetup)
		}
		return r
	}, func(r result) {
		bd := &b.bundles
		bd.loading, bd.loaded = false, true
		bd.homebrew = r.available && !b.unusable()
		if !bd.shell.busy {
			bd.shell.backend, bd.shell.states, bd.shell.tools = r.shellSetup, r.shellStates, r.shellTools
		}
		bd.dirs = paths
		bd.presentation = bundleview.Present(len(r.bundles), r.warning, r.available)
		bd.plain = bundleview.Present(len(r.bundles), "", true).Description
		bd.items = nil
		for i, bundle := range r.bundles {
			bd.items = append(bd.items, &brewBundle{Bundle: bundle, packages: r.packages[i],
				text: r.texts[i], setup: setupForBundle(bundle.Name)})
		}
		bd.applyInventory(r.inventory)
		bd.lodge.status = r.lodge
		b.refreshFonts()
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
	if bd == nil || !b.bundles.homebrew || bd.installed() || !bd.gate.TryStart() {
		return
	}
	details := []frostui.KeyValue{{Key: "Brewfile", Value: bd.Path, Mono: true}}
	if len(bd.packages) > 0 {
		details = append(details, frostui.KeyValue{Key: "Lists", Value: pageview.BrewCount(len(bd.packages), "package", "packages")})
	}
	b.env.askAppAction(target, frostui.Confirm{
		Title:     fmt.Sprintf("Install the %s bundle?", bd.Name),
		Body:      "Homebrew runs brew bundle for this Brewfile in your account.",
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
		bd.gate.Reset()
		if !b.dryRun() {
			b.refreshBundleInventory()
			b.refreshShellStatus()
			b.refreshFonts()
		}
		if brewCanceled(err) {
			return
		}
		if err != nil {
			b.env.ToastError(fmt.Sprintf("Could not install Brew bundle %s: %v", name, err))
			return
		}
		dryRun := b.dryRun()
		decision := actionmsg.BundleInstall(dryRun, name)
		if decision.Complete {
			b.env.ToastSuccess(decision.Toast)
			b.env.Record(brewJobSource, decision.Toast, bd.Description)
			// Nothing when brew_group is off: bundles never assume it.
			b.RefreshApps()
			return
		}
		b.env.Toast(decision.Toast)
	})
}

// DrawBundles draws the bundle list or the selected bundle setup page.
func (b *Brew) DrawBundles() {
	if !b.BundlesAvailable() {
		return
	}
	bd := &b.bundles
	ui.Column().Style(s.Gap(frostui.SpaceL), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS)).Children(func() {
				frostui.Muted("Install a set of tools, then choose how you want to use them.").Style(s.Wrap(true))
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
				// Unlike the bundle rows, export has no bundle path.
				target := appActionTarget{tab: appsTabBundles}
				BusyButton(btn, b.export.inUse, func() {
					b.askExportBrewfile(target)
					b.env.Changed()
				})
				b.env.restoreAppActionFocus(btn, target)
			}
		})
		if item := b.setupRow(); item != nil {
			ui.Row().Children(func() {
				back := frostui.LabeledButton("go-previous", "Back to bundles", false).OnClick(func() {
					b.bundles.open = ""
					b.env.appActionReturn = bundleSetupTarget(item.Path)
					b.env.Changed()
				})
				b.env.restoreAppActionFocus(back, bundlePageTarget(item.Path))
			})
			b.drawBundle(item)
			switch item.setup {
			case fontBundleSetup:
				b.drawFontSetup()
			case everydaySetup, workflowSetup, legacySetup:
				b.drawShellSetup(item.setup)
			}
			return
		}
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
		}
		rows := b.bundleRows()
		lodgeAt := slices.IndexFunc(rows, func(item *brewBundle) bool { return item.Name == "chezmoi" })
		for i := 0; i <= len(rows); i++ {
			if i == max(0, lodgeAt) && b.lodgeOffered() {
				b.drawLodge()
			}
			if i < len(rows) {
				b.drawBundle(rows[i])
			}
		}
	})
}

const brewBundleChips = 8

func (b *Brew) bundleRows() []*brewBundle {
	const savedFonts = "setup:fonts"
	bd := &b.bundles
	rows := bd.items
	if !bd.loaded {
		return rows
	}
	var everyday, workflow, fonts bool
	for _, row := range rows {
		everyday = everyday || row.setup == everydaySetup || row.setup == legacySetup
		workflow = workflow || row.setup == workflowSetup || row.setup == legacySetup
		fonts = fonts || row.setup == fontBundleSetup
	}
	// Keep an open setup page in place after clearing the saved font.
	rows = append([]*brewBundle(nil), rows...)
	if !fonts && (bd.fonts.status.hasSavedChoice() || bd.open == savedFonts) {
		rows = append(rows, &brewBundle{Bundle: homebrew.Bundle{Name: "fonts", Path: savedFonts}, setup: fontBundleSetup})
	}
	if bd.shell.available() && !everyday {
		rows = append(rows, &brewBundle{Bundle: homebrew.Bundle{Name: "everyday-terminal", Path: "setup:everyday-terminal"}, setup: everydaySetup})
	}
	if bd.shell.available() && !workflow {
		rows = append(rows, &brewBundle{Bundle: homebrew.Bundle{Name: "shell-workflow", Path: "setup:shell-workflow"}, setup: workflowSetup})
	}
	return rows
}

func (b *Brew) setupRow() *brewBundle {
	if b.bundles.open != "" {
		for _, row := range b.bundleRows() {
			if row.Path == b.bundles.open {
				return row
			}
		}
	}
	return nil
}

func bundleTitle(item *brewBundle) string {
	switch item.Name {
	case "git":
		return "Git"
	case "fonts":
		return "Fonts"
	case "everyday-terminal":
		return "Everyday terminal"
	case "shell-workflow":
		return "Shell workflow"
	case "data-files":
		return "Data files"
	case "shell-scripting":
		return "Shell scripting"
	case "system-checks":
		return "System checks"
	default:
		return item.Name
	}
}

func bundleSetupTarget(path string) appActionTarget {
	return appActionTarget{tab: appsTabBundles, key: "setup:" + path}
}
func bundlePageTarget(path string) appActionTarget {
	return appActionTarget{tab: appsTabBundles, key: "setup-page:" + path}
}

func (b *Brew) drawBundle(item *brewBundle) {
	title := bundleTitle(item)
	presentation := pageview.BrewBundle(title, item.Description, item.Path)
	setupOnly := strings.HasPrefix(item.Path, "setup:")
	frostui.Card().Key(item.Path).Style(s.Padding(frostui.SpaceS, frostui.SpaceM)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center), s.Wrap(true)).Tooltip(presentation.Subtitle).Children(func() {
			frostui.IconTile("system-software-install", frostui.Accent, 32)
			ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS)).Children(func() {
				frostui.Strong(title)
				if item.Description != "" {
					frostui.Caption(item.Description).Style(s.Wrap(true))
				}
				for _, other := range b.bundles.items {
					if other != item && other.Name == item.Name {
						frostui.Caption(item.Path).Style(s.Wrap(true))
						break
					}
				}
			})
			if n := len(item.packages); n > 0 {
				ui.Row().Style(s.Gap(frostui.SpaceXS), s.Wrap(true)).Children(func() {
					for i, p := range item.packages[:min(n, brewBundleChips)] {
						brewChip(p.Name).Key(i)
					}
					if n > brewBundleChips {
						brewChip(fmt.Sprintf("+%d more", n-brewBundleChips)).Key("more")
					}
				})
			}
			if !setupOnly {
				b.drawBundleInstall(item)
			}
			canSetUp := item.setup == fontBundleSetup || item.setup != noBundleSetup && b.bundles.shell.available()
			if canSetUp && b.bundles.open != item.Path {
				btn := ui.Button("Set it up").Label("Set up " + title).OnClick(func() {
					b.bundles.open = item.Path
					b.env.appActionReturn = bundlePageTarget(item.Path)
					if item.setup == fontBundleSetup {
						b.refreshFonts()
					} else {
						b.refreshShellStatus()
					}
					b.env.Changed()
				})
				b.env.restoreAppActionFocus(btn, bundleSetupTarget(item.Path))
			}
		})
	})
}

func (b *Brew) drawBundleInstall(item *brewBundle) {
	switch {
	case !b.bundles.homebrew:
		frostui.Pill("Homebrew unavailable", frostui.Neutral)
	case item.installed():
		frostui.IconPill("object-select", "Installed", frostui.Success)
		return
	case !item.coverage.Known:
		frostui.Pill("Install status unknown", frostui.Neutral)
	case item.coverage.Installed > 0:
		n := item.coverage.Total - item.coverage.Installed
		frostui.Pill(pageview.BrewCount(n, "package", "packages")+" missing", frostui.Warning)
	case item.coverage.Known:
		frostui.Pill("Not installed", frostui.Neutral)
	}
	busy := item.running || b.pending("bundle:"+item.Path)
	var btn ui.Element
	if busy {
		btn = ui.Button("Installing…")
	} else {
		btn = frostui.PrimaryButton("Install")
	}
	btn.Label("Install the " + item.Name + " bundle").Disabled(!b.bundles.homebrew)
	target := appActionTarget{tab: appsTabBundles, key: item.Path}
	BusyButton(btn, func() bool { return busy }, func() { b.askBundle(item.Path, target); b.env.Changed() })
	b.env.restoreAppActionFocus(btn, target)
}

// brewChip is a package name on a bundle row: the brand's quiet tag, the
// tag text inside a neutral hairline. Unlike a kit pill it keeps the name
// as written, since package names are lowercase.
func brewChip(text string) ui.Element {
	t := ui.Current().Theme()
	return ui.Row().Style(s.Padding(2, 7), s.Radius(frostui.RadiusChip), s.BorderWidth(1),
		s.BorderColor(frostui.ToneLine(t, frostui.Neutral))).Children(func() {
		frostui.Caption(text).Style(s.TextColor(frostui.ColorsOf(t).TagText), s.SingleLine(true))
	})
}
