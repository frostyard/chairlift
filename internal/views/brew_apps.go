package views

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/frostui"
)

// brewInventory is the installed formulae and casks (brew_group).
type brewInventory struct {
	formulae, casks []homebrew.Package
	// formulaeErr and casksErr are the last failed list's error, nil after
	// a list that worked. A failed list keeps the rows it had.
	formulaeErr, casksErr error
	// loaded is true once a load ended, even one that failed.
	loaded bool

	// refresh orders the reloads: only the newest one publishes.
	refresh actionstate.RefreshGate
	loading uint64 // the generation in flight, 0 when none

	// rows are the installed packages' controls by kind and qualified name:
	// one gate per row, shared by its pin, unpin, uninstall and update.
	rows map[string]*brewAction
}

func (inv *brewInventory) packages(kind homebrew.PackageKind) []homebrew.Package {
	if kind == homebrew.Cask {
		return inv.casks
	}
	return inv.formulae
}

// installedKey is for search results. A qualified result must match its tap.
func (b *Brew) installedKey(kind homebrew.PackageKind, name string) bool {
	for _, p := range b.inv.packages(kind) {
		if p.QualifiedName() == name || p.Name == name {
			return true
		}
	}
	return false
}

// rowInUse reports whether the exact installed package has a closed control.
func (b *Brew) rowInUse(p homebrew.Package) bool {
	a := b.inv.rows[brewPackageKey(p)]
	return a != nil && a.inUse()
}

// upgradeInUse reports whether the exact package's upgrade runs or ended.
func (b *Brew) upgradeInUse(key string) bool {
	a := b.updates.upgrades[key]
	return (a != nil && a.inUse()) || b.pending(key)
}

// appsBrewErrorMessage keeps Homebrew's diagnostic out of the Apps page.
// The full error remains in AppsStatus.Err and the log for a report.
const appsBrewErrorMessage = "Snow Manager could not load the Homebrew packages."

// AppsStatus is the state of the installed-packages load.
func (b *Brew) AppsStatus() AppsStatus {
	if !b.enabled(brewAppsPage, groupBrew) {
		return AppsStatus{}
	}
	if b.unusable() {
		return AppsStatus{Notice: b.notice()}
	}
	st := AppsStatus{Available: true, Loading: !b.inv.loaded || b.inv.loading != 0}
	var errs, messages []string
	plain := false
	add := func(kind string, err error) {
		if err == nil {
			return
		}
		detail := fmt.Sprintf("Could not list %s: %v", kind, err)
		errs = append(errs, detail)
		var trustErr *homebrew.UntrustedTapError
		if errors.As(err, &trustErr) {
			// Trust refusals already have their own explanation and actions.
			messages = append(messages, "Homebrew: "+detail)
			return
		}
		plain = true
		st.Retry = true
	}
	add("formulae", b.inv.formulaeErr)
	add("casks", b.inv.casksErr)
	st.Err = strings.Join(errs, "; ")
	if plain {
		messages = append([]string{appsBrewErrorMessage}, messages...)
		st.ErrorMessage = strings.Join(messages, " ")
	} else if st.Err != "" {
		// With only trust refusals, keep the row byte-for-byte as it was.
		st.ErrorMessage = "Homebrew: " + st.Err
	}
	return st
}

// Apps are the installed formulae and casks, for the Apps table.
func (b *Brew) Apps() []AppEntry {
	if !b.enabled(brewAppsPage, groupBrew) || b.unusable() {
		return nil
	}
	taps := b.updates.untrustedPackages()
	outdated := map[string]string{} // complete update key → the version an upgrade brings
	if b.enabled(brewUpdatesPage, groupBrewUpdates) {
		for _, p := range b.updates.outdated {
			if p.Tap == "" {
				continue
			}
			latest := p.Latest
			if latest == "" {
				latest = "newer" // brew did not name it
			}
			outdated[brewUpgradeKey(p)] = latest
		}
	}
	out := make([]AppEntry, 0, len(b.inv.formulae)+len(b.inv.casks))
	add := func(p homebrew.Package) {
		key := brewPackageKey(p)
		e := AppEntry{Key: key, Kind: AppFormula, Name: p.Name, ID: brewDisplayName(p), Version: p.Version,
			Origin: p.Tap, Pinned: p.Pinned}
		if p.Kind == homebrew.Cask {
			e.Kind = AppCask
		}
		row := b.inv.rows[key]
		upgrading := b.upgradeInUse(brewUpgradeKey(p))
		e.Busy = b.pending(key) || upgrading || (row != nil && row.inUse())
		if p.Tap != "" {
			e.Update = outdated[brewUpgradeKey(p)]
		}
		if row != nil && row.completed != "" {
			out = append(out, e)
			return
		}
		if e.Update != "" && !p.Pinned && taps[key] == "" && !upgrading {
			e.Actions = append(e.Actions, ActUpdate)
		}
		if p.Kind == homebrew.Formula {
			if p.Pinned {
				e.Actions = append(e.Actions, ActUnpin)
			} else {
				e.Actions = append(e.Actions, ActPin)
			}
		}
		e.Actions = append(e.Actions, ActUninstall)
		out = append(out, e)
	}
	for _, p := range b.inv.formulae {
		add(p)
	}
	for _, p := range b.inv.casks {
		add(p)
	}
	return out
}

// StateLabel says what happens to the entry or update item with key now:
// "Uninstalling…", "Pinned", "Upgrading…"; "" when nothing does.
func (b *Brew) StateLabel(key string) string {
	if a := b.inv.rows[key]; a != nil && a.inUse() {
		if a.running != "" {
			return a.running
		}
		return a.completed
	}
	key = brewUpgradePrefix + strings.TrimPrefix(key, brewUpgradePrefix)
	if a := b.updates.upgrades[key]; a != nil && a.inUse() {
		if a.running != "" {
			return a.running
		}
		return a.completed
	}
	return ""
}

// RefreshApps reloads the installed formulae and then the casks, under one
// generation: a reload that a newer one overtook publishes nothing. A list
// that fails keeps the rows it had, and their completed controls
// (brewKeepRows), and reports its error.
func (b *Brew) RefreshApps() {
	if !b.enabled(brewAppsPage, groupBrew) {
		return
	}
	generation := b.inv.refresh.Begin()
	b.inv.loading = generation
	be := b.be
	type result struct {
		missing                bool
		formulae, casks        []homebrew.Package
		formulaeErr, casksErrs error
	}
	Go(b.env, func() result {
		if !be.installed() {
			return result{missing: true}
		}
		var r result
		r.formulae, r.formulaeErr = be.formulae()
		r.casks, r.casksErrs = be.casks()
		return r
	}, func(r result) {
		if !b.inv.refresh.IsCurrent(generation) {
			return
		}
		b.inv.loading = 0
		if r.missing {
			b.have = brewMissing
			return
		}
		b.have = brewInstalled
		if r.formulaeErr != nil {
			log.Printf("Could not list Homebrew formulae: %v", r.formulaeErr)
			b.inv.formulaeErr = r.formulaeErr
		} else {
			b.inv.formulae, b.inv.formulaeErr = r.formulae, nil
		}
		if r.casksErrs != nil {
			log.Printf("Could not list Homebrew casks: %v", r.casksErrs)
			b.inv.casksErr = r.casksErrs
		} else {
			b.inv.casks, b.inv.casksErr = r.casks, nil
		}
		b.inv.loaded = true
		b.inv.rows = brewKeepRows(b.inv.rows, r.formulaeErr == nil, r.casksErrs == nil)
	})
}

// brewKeepRows carries the installed rows' controls over an inventory
// reload. One asked or in flight always stays (brewKeepRunning). One that
// completed stays while the list of its kind failed: that list kept its
// last known rows, and the row of a package uninstalled or pinned since
// must not offer the same action again. Only a list that loaded resets the
// completed controls of its kind.
func brewKeepRows(old map[string]*brewAction, formulaeLoaded, casksLoaded bool) map[string]*brewAction {
	next := brewKeepRunning(old)
	for key, a := range old {
		if a.completed == "" {
			continue
		}
		kind, _, ok := parseBrewKey(key)
		loaded := ok && ((kind == homebrew.Formula && formulaeLoaded) || (kind == homebrew.Cask && casksLoaded))
		if !loaded {
			next[key] = a
		}
	}
	return next
}

// Act does action to the installed package with key, asking first as the
// old Applications page did: pin, unpin and uninstall confirm; an update
// runs the upgrade the Updates page runs.
func (b *Brew) Act(key string, act AppAction) {
	if !b.enabled(brewAppsPage, groupBrew) || b.have != brewInstalled {
		return
	}
	kind, _, ok := parseBrewKey(key)
	if !ok {
		return
	}
	for _, p := range b.inv.packages(kind) {
		if brewPackageKey(p) != key {
			continue
		}
		switch act {
		case ActUpdate:
			if p.Tap != "" && !p.Pinned {
				b.src.Update(brewUpgradeKey(p))
			}
		case ActPin, ActUnpin:
			if p.Kind == homebrew.Formula && p.Pinned != (act == ActPin) {
				b.askPin(p, act)
			}
		case ActUninstall:
			b.askUninstall(p)
		}
		return
	}
}

func (b *Brew) askPin(p homebrew.Package, act AppAction) {
	pin := act == ActPin
	key, name := brewPackageKey(p), brewDisplayName(p)
	row := brewActionFor(b.inv.rows, key)
	if b.upgradeInUse(brewUpgradeKey(p)) || !row.take() {
		return
	}
	verb := "Unpin"
	description := "Unpinned formulae resume receiving upgrades."
	if pin {
		verb = "Pin"
		description = "Pinned formulae are skipped by Homebrew upgrades until they are unpinned."
	}
	b.env.askAppAction(installedAppAction(key, act), frostui.Confirm{
		Title:     fmt.Sprintf("%s %s?", verb, name),
		Body:      description,
		Action:    verb,
		OnCancel:  row.restore,
		OnConfirm: func() { b.runPin(p, pin, row) },
	})
}

func (b *Brew) runPin(p homebrew.Package, pin bool, row *brewAction) {
	name := brewDisplayName(p)
	verb, completed, errorPrefix := "Unpin", "Unpinned", "Unpin failed"
	run := b.be.unpin
	if pin {
		verb, completed, errorPrefix = "Pin", "Pinned", "Pin failed"
		run = b.be.pin
	}
	row.running = verb + "ning…"
	b.enqueue(brewPackageKey(p), fmt.Sprintf("%sning %s", verb, name), false, func() error { return run(p.QualifiedName()) }, func(err error) {
		dryRun := b.dryRun()
		decision := actionstate.PackagePin(err == nil, dryRun)
		if b.finishMutation(row, decision, err, errorPrefix, actionmsg.Pin(dryRun, name, pin), completed, dryRun) {
			b.env.Record(brewJobSource, completed+" "+name, "")
		}
	})
}

func (b *Brew) askUninstall(p homebrew.Package) {
	key, name := brewPackageKey(p), brewDisplayName(p)
	row := brewActionFor(b.inv.rows, key)
	if b.upgradeInUse(brewUpgradeKey(p)) || !row.take() {
		return
	}
	b.env.askAppAction(installedAppAction(key, ActUninstall), frostui.Confirm{
		Title:       fmt.Sprintf("Uninstall %s?", name),
		Body:        fmt.Sprintf("Homebrew will remove the %s %s and its package-managed files.", strings.ToLower(p.Kind.DisplayName()), name),
		Action:      "Uninstall",
		Destructive: true,
		OnCancel:    row.restore,
		OnConfirm:   func() { b.runUninstall(p, row) },
	})
}

func (b *Brew) runUninstall(p homebrew.Package, row *brewAction) {
	name := brewDisplayName(p)
	row.running = "Uninstalling…"
	uninstall := b.be.uninstall
	cask := p.Kind == homebrew.Cask
	b.enqueue(brewPackageKey(p), "Uninstalling "+name, false, func() error { return uninstall(p.QualifiedName(), cask) }, func(err error) {
		dryRun := b.dryRun()
		decision := actionstate.PackageUninstall(err == nil, dryRun)
		if b.finishMutation(row, decision, err, "Uninstall failed", actionmsg.Uninstall(dryRun, name), "Uninstalled", dryRun) {
			b.env.Record(brewJobSource, "Uninstalled "+name, strings.ToLower(p.Kind.DisplayName()))
		}
	})
}

// finishMutation applies an installed row's action result, as the old
// finishHomebrewPackageMutation did: a failure or a preview reopens the
// row's controls, a live success closes them and reloads the inventory (and
// the outdated list, which a pin or an uninstall changes). It reports a
// live success.
func (b *Brew) finishMutation(row *brewAction, decision actionstate.Decision, err error, errorPrefix, toast, completed string, dryRun bool) bool {
	if brewCanceled(err) {
		row.restore()
		return false
	}
	if decision.RestoreControl {
		row.restore()
	}
	if err != nil {
		b.env.ToastError(fmt.Sprintf("%s: %v", errorPrefix, err))
		return false
	}
	if decision.CompleteControl {
		row.complete(completed)
	}
	b.notify(dryRun, toast)
	if decision.Refresh {
		b.RefreshApps()
		b.loadOutdated(nil)
	}
	return decision.CompleteControl
}
