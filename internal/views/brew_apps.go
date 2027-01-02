package views

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// brewInventory is the installed formulae and casks (brew_group).
type brewInventory struct {
	formulae, casks []homebrew.Package
	lodgeSetup      bool
	// formulaeErr and casksErr are the last failed list's error, nil after
	// a list that worked. A failed list keeps the rows it had.
	formulaeErr, casksErr error
	// loaded is true once a load ended, even one that failed.
	loaded bool

	// refresh orders the reloads: only the newest one publishes.
	refresh actionstate.RefreshGate
	loading uint64 // the generation in flight, 0 when none

	// rows are the installed packages' controls by key ("formula:gh"):
	// one gate per row, shared by its pin, unpin, uninstall and update.
	rows map[string]*brewAction
}

func (inv *brewInventory) find(kind homebrew.PackageKind, name string) (homebrew.Package, bool) {
	list := inv.formulae
	if kind == homebrew.Cask {
		list = inv.casks
	}
	for _, p := range list {
		if p.Name == name {
			return p, true
		}
	}
	return homebrew.Package{}, false
}

// kinds maps each installed name to its kind, for the Updates page's
// detail line: brew outdated does not say.
func (inv *brewInventory) kinds() map[string]homebrew.PackageKind {
	m := make(map[string]homebrew.PackageKind, len(inv.formulae)+len(inv.casks))
	for _, p := range inv.casks {
		m[p.Name] = homebrew.Cask
	}
	for _, p := range inv.formulae {
		m[p.Name] = homebrew.Formula
	}
	return m
}

// installedKey reports whether a package of kind and name is installed, as
// the last inventory load found.
func (b *Brew) installedKey(kind homebrew.PackageKind, name string) bool {
	_, ok := b.inv.find(kind, name)
	return ok
}

// rowInUse reports whether an installed row named name has an action in
// flight or done: the upgrade of that name waits for it.
func (b *Brew) rowInUse(name string) bool {
	for _, kind := range []homebrew.PackageKind{homebrew.Formula, homebrew.Cask} {
		if a := b.inv.rows[brewKey(kind, name)]; a != nil && a.inUse() {
			return true
		}
	}
	return false
}

// upgradeInUse reports whether the upgrade of name runs or ended.
func (b *Brew) upgradeInUse(name string) bool {
	a := b.updates.upgrades[name]
	return (a != nil && a.inUse()) || b.pending(brewUpgradeKeyPrefix+name)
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

// brewBadgeKey joins the installed and outdated listings for Apps only.
// Job keys and Updates row removal use brew's reported names.
type brewBadgeKey struct {
	kind homebrew.PackageKind
	tap  string
	name string
}

func brewBadge(p homebrew.Package) brewBadgeKey {
	if p.Kind == homebrew.Formula && p.Tap != "" {
		return brewBadgeKey{p.Kind, p.Tap, pageview.BrewShortName(p.Name)}
	}
	// Casks match by the exact reported name. Formulae with no known
	// tap are not in appUpdates.
	return brewBadgeKey{kind: p.Kind, name: p.Name}
}

func (b *Brew) appUpdates() map[brewBadgeKey]homebrew.Package {
	if !b.enabled(brewUpdatesPage, groupBrewUpdates) {
		return nil
	}
	out := make(map[brewBadgeKey]homebrew.Package, len(b.updates.outdated))
	for _, p := range b.updates.outdated {
		if p.Kind == homebrew.Cask || (p.Kind == homebrew.Formula && p.Tap != "") {
			out[brewBadge(p)] = p
		}
	}
	return out
}

// Apps are the installed formulae and casks, for the Apps table.
func (b *Brew) Apps() []AppEntry {
	if !b.enabled(brewAppsPage, groupBrew) || b.unusable() {
		return nil
	}
	taps := b.updates.untrustedPackages()
	outdated := b.appUpdates()
	out := make([]AppEntry, 0, len(b.inv.formulae)+len(b.inv.casks))
	add := func(kind homebrew.PackageKind, p homebrew.Package) {
		key := brewKey(kind, p.Name)
		e := AppEntry{Key: key, Kind: AppFormula, Name: p.Name, ID: p.Name, Version: p.Version,
			Origin: taps[p.Name], Pinned: p.Pinned}
		if kind == homebrew.Cask {
			e.Kind = AppCask
		}
		row := b.inv.rows[key]
		update, matched := outdated[brewBadge(p)]
		upgrading := b.upgradeInUse(p.Name) || (matched && b.upgradeInUse(update.Name))
		e.Confirming = row != nil && row.taken && row.running == ""
		e.Busy = b.pending(key) || upgrading || (row != nil && (row.running != "" || row.completed != ""))
		if matched {
			e.Update = update.Latest
			if e.Update == "" {
				e.Update = "newer" // brew did not name it
			}
		}
		if row != nil && row.completed != "" {
			out = append(out, e)
			return
		}
		if matched && !p.Pinned && !update.Pinned && taps[p.Name] == "" && taps[update.Name] == "" && !upgrading {
			e.Actions = append(e.Actions, ActUpdate)
		}
		if kind == homebrew.Formula {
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
		add(homebrew.Formula, p)
	}
	for _, p := range b.inv.casks {
		add(homebrew.Cask, p)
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
	name := key
	if _, n, ok := parseBrewKey(key); ok {
		name = n
	}
	if a := b.updates.upgrades[name]; a != nil && a.inUse() {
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
		missing, lodgeSetup    bool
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
		if be.shellSetup != nil {
			r.lodgeSetup = be.shellSetup().HasLodgeSetup()
		}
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
		b.inv.lodgeSetup = r.lodgeSetup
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
	kind, name, ok := parseBrewKey(key)
	if !ok {
		return
	}
	p, found := b.inv.find(kind, name)
	if !found {
		return
	}
	switch act {
	case ActUpdate:
		update, matched := b.appUpdates()[brewBadge(p)]
		taps := b.updates.untrustedPackages()
		if !matched || p.Pinned || update.Pinned || taps[name] != "" || taps[update.Name] != "" ||
			b.rowInUse(name) || b.upgradeInUse(name) || b.upgradeInUse(update.Name) {
			return
		}
		if j := b.upgradeJob(update.Name, update.Version); j != nil {
			b.env.enqueueSoftwareChange(j)
		}
	case ActPin, ActUnpin:
		pin := act == ActPin
		if kind != homebrew.Formula || p.Pinned == pin {
			return
		}
		b.askPin(name, act)
	case ActUninstall:
		b.askUninstall(kind, name)
	}
}

func (b *Brew) askPin(name string, act AppAction) {
	pin := act == ActPin
	key := brewKey(homebrew.Formula, name)
	row := brewActionFor(b.inv.rows, key)
	if b.upgradeInUse(name) || !row.take() {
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
		OnConfirm: func() { b.runPin(name, pin, row) },
	})
}

func (b *Brew) runPin(name string, pin bool, row *brewAction) {
	verb, completed, errorPrefix := "Unpin", "Unpinned", "Unpin failed"
	run := b.be.unpin
	if pin {
		verb, completed, errorPrefix = "Pin", "Pinned", "Pin failed"
		run = b.be.pin
	}
	row.running = verb + "ning…"
	b.enqueue(brewKey(homebrew.Formula, name), fmt.Sprintf("%sning %s", verb, name), false, func() error { return run(name) }, func(err error) {
		dryRun := b.dryRun()
		decision := actionstate.PackagePin(err == nil, dryRun)
		if b.finishMutation(row, decision, err, errorPrefix, actionmsg.Pin(dryRun, name, pin), completed, dryRun) {
			b.env.Record(brewJobSource, completed+" "+name, "")
		}
	})
}

func (b *Brew) askUninstall(kind homebrew.PackageKind, name string) {
	key := brewKey(kind, name)
	row := brewActionFor(b.inv.rows, key)
	if b.upgradeInUse(name) || !row.take() {
		return
	}
	body := fmt.Sprintf("Homebrew will remove the %s %s and its package-managed files.", strings.ToLower(kind.DisplayName()), name)
	if kind == homebrew.Formula && b.inv.lodgeSetup {
		body += "\n\nIf this tool is in your Lodge setup, it stays there and Lodge can reinstall it. Use lodge remove to take it out of your setup."
	}
	b.env.askAppAction(installedAppAction(key, ActUninstall), frostui.Confirm{
		Title:       fmt.Sprintf("Uninstall %s?", name),
		Body:        body,
		Action:      "Uninstall",
		Destructive: true,
		OnCancel:    row.restore,
		OnConfirm:   func() { b.runUninstall(kind, name, row) },
	})
}

func (b *Brew) runUninstall(kind homebrew.PackageKind, name string, row *brewAction) {
	row.running = "Uninstalling…"
	uninstall := b.be.uninstall
	cask := kind == homebrew.Cask
	b.enqueue(brewKey(kind, name), "Uninstalling "+name, false, func() error { return uninstall(name, cask) }, func(err error) {
		dryRun := b.dryRun()
		decision := actionstate.PackageUninstall(err == nil, dryRun)
		if b.finishMutation(row, decision, err, "Uninstall failed", actionmsg.Uninstall(dryRun, name), "Uninstalled", dryRun) {
			b.env.Record(brewJobSource, "Uninstalled "+name, strings.ToLower(kind.DisplayName()))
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
