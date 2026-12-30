package views

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/chairlift/internal/views/trustmsg"
	"github.com/frostyard/frostui"
)

// brewUpdates is the Homebrew update source's state: the outdated packages
// (brew_updates_group) and the untrusted taps (brew_trust_group).
type brewUpdates struct {
	outdated []homebrew.Package
	// known is true once an outdated check worked.
	known bool
	// err is the last outdated check's failure; that check kept the rows
	// and count it had.
	err     string
	checked time.Time
	refresh actionstate.RefreshGate
	loading uint64 // the generation in flight, 0 when none
	// upgrades are the outdated packages' upgrade controls, by name.
	upgrades map[string]*brewAction

	// meta is the "brew update" control.
	meta brewAction

	taps        []homebrew.UntrustedTap
	tapsKnown   bool // the last tap check worked; false also when none ran
	tapsRefresh actionstate.RefreshGate
	tapsLoading uint64
	// trusts are the taps' trust controls, by tap name.
	trusts map[string]*brewAction
	// dismissed are the taps whose banner the user closed, until the next
	// check.
	dismissed map[string]bool
	// revealTaps is a one-shot section jump to the trust banners.
	revealTaps bool
}

// untrustedPackages maps the short name of every installed package of an
// untrusted tap to that tap.
func (u *brewUpdates) untrustedPackages() map[string]string {
	m := map[string]string{}
	for _, t := range u.taps {
		for _, list := range [][]string{t.Formulae, t.Casks} {
			for _, q := range list {
				m[pageview.BrewShortName(q)] = t.Name
				m[q] = t.Name
			}
		}
	}
	return m
}

func (u *brewUpdates) findTap(name string) (homebrew.UntrustedTap, bool) {
	for _, t := range u.taps {
		if t.Name == name {
			return t, true
		}
	}
	return homebrew.UntrustedTap{}, false
}

func (u *brewUpdates) removeTap(name string) {
	out := u.taps[:0]
	for _, t := range u.taps {
		if t.Name != name {
			out = append(out, t)
		}
	}
	u.taps = out
}

// removeOutdated drops only the update whose row and badge should retire.
func (u *brewUpdates) removeOutdated(applied homebrew.Package) {
	for i, p := range u.outdated {
		if brewBadge(p) == brewBadge(applied) && (applied.Tap != "" || p.Name == applied.Name) {
			u.outdated = append(u.outdated[:i:i], u.outdated[i+1:]...)
			return
		}
	}
}

// sourceEnabled reports whether the Updates page has a Homebrew card: its
// outdated packages or its untrusted taps.
func (b *Brew) sourceEnabled() bool {
	return b.enabled(brewUpdatesPage, groupBrewUpdates) || b.enabled(brewUpdatesPage, groupBrewTrust)
}

// Source is the Homebrew update source, nil when neither of its groups is
// enabled. Its Status says whether this account has a Homebrew to use.
func (b *Brew) Source() UpdateSource {
	if !b.sourceEnabled() {
		return nil
	}
	return b.src
}

// UpdatesNotice says, while a Homebrew update group is on, why this account
// gets no Homebrew updates; "" when it can use Homebrew or none is installed.
func (b *Brew) UpdatesNotice() string {
	if !b.sourceEnabled() {
		return ""
	}
	return b.notice()
}

// loadOutdated starts a versioned reload of the outdated packages. Only the
// newest reload publishes; done, when not nil, runs for every reload, the
// superseded ones too, so an action waiting on it never stays closed. It is
// reachable from a tap's trust (brew_trust_group) and from the Apps page's
// actions (brew_group), so it checks its own group first.
func (b *Brew) loadOutdated(done func(bool)) {
	finish := func(ok bool) {
		if done != nil {
			done(ok)
		}
	}
	if !b.enabled(brewUpdatesPage, groupBrewUpdates) {
		finish(false)
		return
	}
	generation := b.updates.refresh.Begin()
	b.updates.loading = generation
	be := b.be
	type result struct {
		missing  bool
		packages []homebrew.Package
		err      error
	}
	Go(b.env, func() result {
		if !be.installed() {
			return result{missing: true}
		}
		packages, err := be.outdated()
		return result{packages: packages, err: err}
	}, func(r result) {
		if !b.updates.refresh.IsCurrent(generation) {
			finish(false)
			return
		}
		u := &b.updates
		u.loading = 0
		u.checked = b.env.Now()
		if r.missing {
			b.have = brewMissing
			u.outdated, u.known = nil, false
			finish(false)
			return
		}
		b.have = brewInstalled
		refresh := actionstate.OutdatedRefresh(r.err == nil, len(u.outdated), len(r.packages))
		if r.err != nil {
			// The rows and the count stay as the last check found them.
			u.err = fmt.Sprintf("Error refreshing updates: %v", r.err)
			finish(false)
			return
		}
		u.err = ""
		if refresh.ReplaceRows {
			u.outdated, u.known = r.packages, true
			u.upgrades = brewKeepRunning(u.upgrades)
		}
		finish(true)
	})
}

// loadTaps reloads the untrusted taps that have installed packages. A
// failed check withdraws the tap warnings and actions: some packages may
// already be trusted, but the check could not tell.
func (b *Brew) loadTaps() {
	if !b.enabled(brewUpdatesPage, groupBrewTrust) {
		return
	}
	generation := b.updates.tapsRefresh.Begin()
	b.updates.tapsLoading = generation
	be := b.be
	type result struct {
		missing bool
		taps    []homebrew.UntrustedTap
		err     error
	}
	Go(b.env, func() result {
		if !be.installed() {
			return result{missing: true}
		}
		taps, err := be.untrusted()
		return result{taps: taps, err: err}
	}, func(r result) {
		if !b.updates.tapsRefresh.IsCurrent(generation) {
			return
		}
		u := &b.updates
		u.tapsLoading = 0
		u.checked = b.env.Now()
		if r.missing {
			b.have = brewMissing
			return
		}
		b.have = brewInstalled
		u.tapsKnown = r.err == nil
		if r.err != nil {
			u.taps = nil
			u.revealTaps = false
			log.Printf("untrusted tap check failed: %v", r.err)
			return
		}
		u.taps = r.taps
		u.trusts = brewKeepRunning(u.trusts)
	})
}

// UpgradeAll queues an upgrade of every outdated package that is not held.
func (b *Brew) UpgradeAll() {
	jobs := b.src.Jobs()
	if len(jobs) == 0 {
		b.env.Toast("Nothing to upgrade")
		return
	}
	b.env.enqueueSoftwareChange(jobs...)
}

// upgradeJob returns the job that upgrades p, or nil when an action of its
// name is already in use. Pass brew outdated's name through unchanged.
func (b *Brew) upgradeJob(p homebrew.Package) *frostui.Job {
	name := p.Name
	a := brewActionFor(b.updates.upgrades, name)
	if b.rowInUse(name) || !a.take() {
		return nil
	}
	a.running = "Upgrading…"
	upgrade := b.be.upgrade
	// brew runs from the backend's own context: the job is Unstoppable
	// (see enqueue).
	return &frostui.Job{
		Source:      brewJobSource,
		Key:         name,
		Title:       "Upgrading " + name,
		Unstoppable: true,
		Run:         func(context.Context, *frostui.Progress) error { return upgrade(name) },
		Done:        func(err error) { b.finishUpgrade(p, a, err) },
	}
}

// finishUpgrade applies an upgrade's result as the old outdated row did: a
// failure and a preview reopen the control and keep the row; a live success
// removes the row, which lowers the count, and reloads the outdated list.
func (b *Brew) finishUpgrade(p homebrew.Package, a *brewAction, err error) {
	name := p.Name
	if brewCanceled(err) {
		a.restore()
		return
	}
	dryRun := b.dryRun()
	decision := actionstate.PackageUpgrade(err == nil, dryRun)
	if err != nil {
		msg := fmt.Sprintf("Upgrade failed: %v", err)
		var trustErr *homebrew.UntrustedTapError
		if errors.As(err, &trustErr) {
			msg = trustmsg.UpgradeMessage(name, b.enabled(brewUpdatesPage, groupBrewTrust))
			// The tap's banner shows what to trust.
			b.loadTaps()
		}
		if decision.RestoreControl {
			a.restore()
		}
		b.env.ToastError(msg)
		return
	}
	b.notify(dryRun, actionmsg.Upgrade(dryRun, name))
	if decision.RemoveRow {
		a.complete("Upgraded")
		b.updates.removeOutdated(p)
		detail := ""
		if p.Version != "" {
			detail = "from " + p.Version
		}
		b.env.Record(brewJobSource, "Upgraded "+name, detail)
	}
	if decision.RestoreControl {
		a.restore()
	}
	if decision.Refresh {
		b.loadOutdated(nil)
		// The installed versions changed; reload them once no other
		// upgrade waits.
		if !b.upgrading() {
			b.RefreshApps()
		}
	}
}

// upgrading reports whether an upgrade runs or waits.
func (b *Brew) upgrading() bool {
	for _, a := range b.updates.upgrades {
		if a.taken {
			return true
		}
	}
	return false
}

// UpdateMetadata runs `brew update`, then reloads the outdated packages
// before it reopens its control, as the old Update Homebrew row did.
func (b *Brew) UpdateMetadata() {
	if !b.enabled(brewUpdatesPage, groupBrewUpdates) || b.have != brewInstalled {
		return
	}
	m := &b.updates.meta
	if !m.take() {
		return
	}
	m.running = "Updating…"
	b.enqueue("metadata", "Updating Homebrew metadata", true, b.be.update, func(err error) {
		if brewCanceled(err) {
			m.restore()
			return
		}
		dryRun := b.dryRun()
		decision := actionstate.MetadataUpdate(err == nil, dryRun)
		if err != nil {
			if decision.RestoreControl {
				m.restore()
			}
			b.env.ToastError(fmt.Sprintf("Update failed: %v", err))
			return
		}
		b.notify(dryRun, actionmsg.SelfUpdate(dryRun, "Homebrew"))
		if decision.RestoreControl {
			m.restore()
		}
		if !dryRun {
			b.env.Record(brewJobSource, "Updated Homebrew metadata", "brew update")
		}
		if decision.Refresh {
			b.loadOutdated(func(bool) { m.restore() })
		}
	})
}

// AskTrust asks before it trusts the packages listed for the tap named name.
// Trust is per user (`brew trust`); it never uses pkexec.
func (b *Brew) AskTrust(name string) {
	if !b.enabled(brewUpdatesPage, groupBrewTrust) {
		return
	}
	tap, ok := b.updates.findTap(name)
	if !ok {
		return
	}
	a := brewActionFor(b.updates.trusts, name)
	if !a.take() {
		return
	}
	row := pageview.UntrustedTap(tap.Name, tap.Formulae, tap.Casks)
	b.env.Dialogs.Ask(frostui.Confirm{
		Title:     fmt.Sprintf("Trust packages from %s?", tap.Name),
		Body:      "Trusting allows the listed package definitions to run code during installs and upgrades. Only trust packages from taps you recognize.",
		Details:   []frostui.KeyValue{{Key: "Packages", Value: row.Subtitle}},
		Action:    "Trust",
		OnCancel:  a.restore,
		OnConfirm: func() { b.runTrust(tap, row.Subtitle, a) },
	})
}

func (b *Brew) runTrust(tap homebrew.UntrustedTap, packages string, a *brewAction) {
	a.running = "Trusting…"
	tap.Formulae = append([]string(nil), tap.Formulae...)
	tap.Casks = append([]string(nil), tap.Casks...)
	trust := b.be.trust
	b.enqueue("tap:"+tap.Name, "Trusting "+tap.Name, false, func() error { return trust(tap) }, func(err error) {
		if brewCanceled(err) {
			a.restore()
			return
		}
		if err != nil {
			a.restore()
			b.env.ToastError(fmt.Sprintf("Failed to trust %s: %v", tap.Name, err))
			return
		}
		decision := actionmsg.TapTrust(b.dryRun(), tap.Name)
		if !decision.MutateUI {
			// A dry run trusted nothing: the tap and its banner stay.
			a.restore()
			b.env.Toast(decision.Toast)
			return
		}
		a.complete("Trusted")
		b.updates.removeTap(tap.Name)
		delete(b.updates.trusts, tap.Name)
		b.env.ToastSuccess(decision.Toast)
		b.env.Record(brewJobSource, "Trusted "+tap.Name, packages)
		// A check that started before trust succeeded could bring the old
		// warning back. Replace it if one is still in flight.
		if b.updates.tapsLoading != 0 {
			b.loadTaps()
		}
		// Newly trusted packages may now appear in Updates and Apps.
		b.loadOutdated(nil)
		b.RefreshApps()
	})
}

// brewSource is the Homebrew update source of the Updates page.
type brewSource struct{ b *Brew }

func (s *brewSource) ID() SourceID  { return SourceBrew }
func (s *brewSource) Title() string { return "Homebrew" }
func (s *brewSource) Icon() string  { return "package-x-generic" }
func (s *brewSource) Blurb() string {
	return "Formulae and casks installed for you. Pinned formulae are held."
}

func (s *brewSource) Status() SourceStatus {
	b := s.b
	st := SourceStatus{Available: b.sourceEnabled() && !b.unusable()}
	if !st.Available {
		return st
	}
	u := &b.updates
	st.Checking = b.have == brewUnknown || u.loading != 0 || u.tapsLoading != 0
	st.Err = u.err
	st.CheckedAt = u.checked
	st.Unknown = !u.known
	if b.enabled(brewUpdatesPage, groupBrewTrust) {
		if !u.tapsKnown {
			st.Unanswered = []string{"taps"}
		}
		for _, tap := range u.taps {
			st.BrewUntrustedTaps = append(st.BrewUntrustedTaps, tap.Name)
		}
	} else {
		st.BrewTapCheckOff = true
	}
	if len(st.Unanswered) > 0 || len(st.BrewUntrustedTaps) > 0 || st.BrewTapCheckOff {
		// No time of a check that did not answer for everything.
		st.CheckedAt = time.Time{}
	}
	items := s.Items()
	held := 0
	for _, it := range items {
		if it.Held {
			held++
		}
	}
	// Keep the counts of known items, but don't say "Up to date" on an
	// empty list from a check that failed or skipped part of Homebrew.
	checked := u.known && (len(items) > 0 || (st.Err == "" && !st.CheckedAt.IsZero()))
	st.Note = pageview.BrewSourceNote(checked, len(items), held, len(st.BrewUntrustedTaps))
	return st
}

// Items are the outdated packages.
func (s *brewSource) Items() []UpdateItem {
	b := s.b
	if !b.enabled(brewUpdatesPage, groupBrewUpdates) || b.unusable() {
		return nil
	}
	taps := b.updates.untrustedPackages()
	kinds := b.inv.kinds()
	items := make([]UpdateItem, 0, len(b.updates.outdated))
	for _, p := range b.updates.outdated {
		it := UpdateItem{Key: p.Name, Title: p.Name, From: p.Version, To: p.Latest, Action: "Upgrade"}
		var detail []string
		if kind, ok := kinds[p.Name]; ok {
			detail = append(detail, strings.ToLower(kind.DisplayName()))
		}
		tap := taps[p.Name]
		if tap != "" {
			detail = append(detail, tap)
		}
		it.Detail = strings.Join(detail, " · ")
		it.HeldWhy = brewHeldWhy(p, taps)
		it.Held = it.HeldWhy != ""
		items = append(items, it)
	}
	return items
}

func brewHeldWhy(p homebrew.Package, taps map[string]string) string {
	switch {
	case taps[p.Name] != "":
		return "tap not trusted"
	case p.Pinned:
		return "pinned"
	default:
		return ""
	}
}

// upgradable are the packages of keys (every package, without keys) that an
// upgrade may start for now: not held, and no upgrade of theirs in use.
func (s *brewSource) upgradable(keys []string) []homebrew.Package {
	b := s.b
	if !b.enabled(brewUpdatesPage, groupBrewUpdates) || b.unusable() {
		return nil
	}
	pkgs := b.updates.outdated
	byName := make(map[string]homebrew.Package, len(pkgs))
	for _, p := range pkgs {
		byName[p.Name] = p
	}
	if len(keys) == 0 {
		for _, p := range pkgs {
			keys = append(keys, p.Name)
		}
	}
	taps := b.updates.untrustedPackages()
	var out []homebrew.Package
	for _, key := range keys {
		p, ok := byName[key]
		if !ok || brewHeldWhy(p, taps) != "" || b.upgradeInUse(key) || b.rowInUse(key) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (s *brewSource) Refresh() {
	b := s.b
	if b.unusable() || s.Status().Checking {
		return
	}
	b.updates.dismissed = map[string]bool{}
	b.loadOutdated(nil)
	b.loadTaps()
}

func (s *brewSource) Jobs(keys ...string) []*frostui.Job {
	var jobs []*frostui.Job
	for _, p := range s.upgradable(keys) {
		if j := s.b.upgradeJob(p); j != nil {
			jobs = append(jobs, j)
		}
	}
	return jobs
}

func (s *brewSource) Update(key string) {
	if jobs := s.Jobs(key); len(jobs) > 0 {
		s.b.env.enqueueSoftwareChange(jobs...)
	}
}

// canReviewTaps reports whether Updates has warnings to review, including
// dismissed warnings that the review link can reopen.
func (b *Brew) canReviewTaps() bool {
	return !b.unusable() && b.enabled(brewUpdatesPage, groupBrewTrust) && len(b.updates.taps) > 0
}

// reviewTaps reopens any dismissed banners and takes the user to them, without
// changing trust or starting another check.
func (b *Brew) reviewTaps() {
	if !b.canReviewTaps() {
		return
	}
	clear(b.updates.dismissed)
	b.updates.revealTaps = true
	b.env.Navigate(navigation.Updates)
}

// visibleTaps are the untrusted taps whose banner shows.
func (s *brewSource) visibleTaps() []homebrew.UntrustedTap {
	b := s.b
	if !b.enabled(brewUpdatesPage, groupBrewTrust) || b.unusable() {
		return nil
	}
	var out []homebrew.UntrustedTap
	for _, t := range b.updates.taps {
		if !b.updates.dismissed[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// Extra makes a warning banner for each untrusted tap, whose action trusts
// it, and the control that updates Homebrew's own metadata. It makes itself
// anew on each Env.Version, so it also stays current outside the page.
func (s *brewSource) Extra() {
	ui.Dynamic(func() {
		b := s.b
		b.env.Version()
		taps := s.visibleTaps()
		meta := b.enabled(brewUpdatesPage, groupBrewUpdates) && b.have == brewInstalled
		if len(taps) == 0 && !meta {
			return
		}
		b.drawExtra(taps, meta)
	})
}

// drawExtra makes the tap banners and, when meta, the metadata row.
func (b *Brew) drawExtra(taps []homebrew.UntrustedTap, meta bool) {
	ui.Column().Style(s.Gap(frostui.SpaceS), s.Align(s.Stretch)).Children(func() {
		for i, tap := range taps {
			name := tap.Name
			text, label := pageview.BrewTrustBanner(name, tap.Formulae, tap.Casks)
			busy := false
			if a := b.updates.trusts[name]; a != nil && a.running != "" {
				text, label, busy = fmt.Sprintf("Trusting %s…", name), "", true
			}
			var onClose func()
			if !busy {
				onClose = func() {
					b.updates.dismissed[name] = true
					b.env.Changed()
				}
			}
			banner := ui.Column().Key("tap:" + name).Style(s.Align(s.Stretch)).
				Role(ui.RoleGroup).Label("Homebrew tap: " + name).TabStop(false).Children(func() {
				frostui.Banner(frostui.Warning, "changes-prevent", text, label, func() {
					b.AskTrust(name)
					b.env.Changed()
				}, onClose)
			})
			if i == 0 && b.updates.revealTaps {
				b.updates.revealTaps = false
				focusSection(banner)
			}
		}
		if meta {
			b.drawMetadata()
		}
	})
}

// drawMetadata is the "brew update" row: Homebrew's own definitions.
func (b *Brew) drawMetadata() {
	m := &b.updates.meta
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Padding(frostui.SpaceS, 0), s.Align(s.Center)).Children(func() {
		frostui.Icon("view-refresh").Style(s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
			frostui.Body("Homebrew metadata")
			frostui.Muted("Update Homebrew itself and all formulae definitions")
		})
		label := "Update metadata"
		if m.running != "" {
			label = m.running
		}
		ui.Button(label).Label("Update Homebrew metadata").Disabled(m.inUse() || b.pending("metadata")).OnClick(func() {
			b.UpdateMetadata()
			b.env.Changed()
		})
	})
}
