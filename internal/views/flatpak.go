package views

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/chairlift/internal/appautoupdate"
	"github.com/frostyard/chairlift/internal/desktopentry"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/chairlift/internal/views/flatpakstatus"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// Flatpak holds the installed Flatpak apps and the Flatpak update source.
//
// The installed apps are those of the installations whose groups are on:
// "flatpak_user_group" and "flatpak_system_group" of applications_page.
// The update inventory is updates_page's "flatpak_updates_group", which
// queries both installations, as the old Updates page did. Nothing loads
// for a disabled group, and nothing loads at all without the flatpak
// command.
//
// Both loads are generation-guarded with actionstate.RefreshGate: a load
// takes its generation on the UI thread and only the newest may publish,
// so a slow reload that a later one overtook cannot bring back a row the
// later one retired. A partial load replaces only the installations and
// remotes it answered; rows left unanswered stay, with them the count. A load
// that learned nothing keeps all the last known rows through
// actionstate.OutdatedRefresh. A per-app update does not wait for a reload
// either: a failure, a dry run or a command that leaves the installed commit
// unchanged keeps its row (and the row's button comes back as the job ends).
// A verified live success removes the row, which lowers the count, before the
// reload.
// A live uninstall removes the app's update row too, and retires an update
// check in flight with a newer one: the older check began before the
// uninstall and could list the app again.
type Flatpak struct {
	env *Env

	// The backend, replaceable in tests. The probe, lists, presentation, changes
	// and launch run on goroutines (launch through Env.launchApp: GIO's
	// lookup may block); dryRun is read on the UI thread.
	probe           func() (flatpak.ProbeStatus, uint64, error)
	listApps        func(user bool) ([]flatpak.Application, error)
	appPresentation func(user bool, apps []flatpak.Application) map[string]fpPresentation
	listUpdates     func(user bool) ([]flatpak.UpdateInfo, error)
	update          func(appID, branch string, user bool) (bool, error)
	uninstall       func(appID, branch string, user bool) error
	launch          func(appID string) error
	lookupCenter    func(appID string) (bool, error)
	dryRun          func() bool

	// defaults is the Apps page's Not installed tab.
	defaults   defaultApps
	autoUpdate flatpakAutoUpdate

	// tool is what the newest finished load learned of the flatpak
	// command; toolErr is why a failed probe could not tell. toolSeq is the
	// order number of the underlying probe outcome tool shows (assigned by
	// the probe when it finished, shared by every caller that joined it): an
	// earlier outcome never overrides a later one, so a stale failure cannot
	// hide a later success however late its waiter resumed.
	tool    fpTool
	toolErr error
	toolSeq uint64

	// The installed apps of each enabled installation. An installation
	// whose list failed keeps the apps it had, as the old page kept its
	// rows, and says why in its error.
	userApps, systemApps                 []flatpak.Application
	userErr, systemErr                   error
	userPresentation, systemPresentation map[string]fpPresentation
	// userKnown and systemKnown say that the last load of the installation
	// succeeded; a failed or missing load leaves it unknown, whatever rows
	// are kept.
	userKnown, systemKnown bool
	appsLoading            bool
	appsRefresh            actionstate.RefreshGate
	// A confirmation reserves its scoped key across inventory reloads.
	uninstallAsked map[string]bool
	// centerMissing is true only after a successful desktop inventory, with
	// no matching installed app in the Flatpak scopes that are checked.
	centerMissing bool

	// updates is the last authoritative update inventory, user
	// installation first; its length is the Flatpak update count.
	updates         []flatpak.UpdateInfo
	updatesStatus   flatpakstatus.Result
	updatesFailed   bool
	updatesChecking bool
	updatesChecked  time.Time
	// flatpakUpdatesRefresh bounds overlapping update reloads. Every live
	// update kicks a reload, so two finishing close together race; only
	// the newest generation may publish rows and count.
	flatpakUpdatesRefresh actionstate.RefreshGate
}

// fpTool is whether the flatpak command is there.
type fpTool int

const (
	fpToolUnknown fpTool = iota
	fpToolPresent
	fpToolMissing
	// fpToolFailed: the probe could not tell whether flatpak is there (a
	// timeout, a nonzero exit). Nothing is cached; the user's refresh
	// probes again.
	fpToolFailed
)

// NewFlatpak returns the Flatpak state, wired to internal/flatpak.
func NewFlatpak(env *Env) *Flatpak {
	return &Flatpak{
		env:             env,
		probe:           flatpak.ProbeOrdered,
		listApps:        fpListApps,
		appPresentation: loadFlatpakPresentation,
		listUpdates:     flatpak.ListUpdates,
		update:          flatpak.UpdateAndVerify,
		uninstall:       flatpak.Uninstall,
		launch:          env.LaunchDesktopApp,
		lookupCenter:    desktopentry.Lookup,
		dryRun:          flatpak.IsDryRun,
		defaults:        newDefaultApps(),
		autoUpdate:      flatpakAutoUpdate{read: appautoupdate.Read, set: appautoupdate.Set},
	}
}

func fpListApps(user bool) ([]flatpak.Application, error) {
	if user {
		return flatpak.ListUserApplications()
	}
	return flatpak.ListSystemApplications()
}

func (f *Flatpak) userOn() bool    { return f.env.Enabled("applications_page", "flatpak_user_group") }
func (f *Flatpak) systemOn() bool  { return f.env.Enabled("applications_page", "flatpak_system_group") }
func (f *Flatpak) updatesOn() bool { return f.env.Enabled("updates_page", "flatpak_updates_group") }

// Start begins the first load of each enabled group.
func (f *Flatpak) Start() {
	f.loadApps()
	if f.updatesOn() {
		f.loadUpdates()
	}
	f.loadDefaultApps()
}

// setTool records a load's probe result, unless a load that began later
// already did. A failed probe also forgets nothing: the rows stay.
func (f *Flatpak) setTool(seq uint64, present bool, probeErr error) {
	if seq < f.toolSeq {
		return
	}
	f.toolSeq = seq
	switch {
	case probeErr != nil:
		f.tool, f.toolErr = fpToolFailed, probeErr
	case present:
		f.tool, f.toolErr = fpToolPresent, nil
	default:
		f.tool, f.toolErr = fpToolMissing, nil
	}
}

// fpProbe runs the probe and says whether flatpak is verified present; the
// error is non-nil when the probe could not tell.
// seq orders the underlying probe outcome (shared by callers that joined
// one probe).
func fpProbe(probe func() (flatpak.ProbeStatus, uint64, error)) (present bool, seq uint64, err error) {
	status, seq, err := probe()
	if err != nil || status == flatpak.ProbeFailed {
		if err == nil {
			err = &flatpak.ProbeError{Message: "Could not check for Flatpak"}
		}
		return false, seq, err
	}
	return status == flatpak.ProbePresent, seq, nil
}

// toolVerified reports whether the last probe found flatpak. Install and
// update actions need it.
func (f *Flatpak) toolVerified() bool { return f.tool == fpToolPresent }

// toolMessage is the check failure the pages show, "" unless the probe
// failed.
func (f *Flatpak) toolMessage(retry string) string {
	if f.tool != fpToolFailed || f.toolErr == nil {
		return ""
	}
	return fmt.Sprintf("Flatpak could not be checked: %v. %s", f.toolErr, retry)
}

// --- Installed apps ---------------------------------------------------------

type fpAppsResult struct {
	// present is a verified flatpak; probeErr is set instead when the probe
	// could not tell. Neither: flatpak is missing. seq numbers the probe.
	present            bool
	probeErr           error
	seq                uint64
	user, system       []flatpak.Application
	userErr, systemErr error
	centerMissing      bool
}

// RefreshApps reloads the installed apps.
func (f *Flatpak) RefreshApps() {
	f.loadApps()
}

// loadApps starts a generation-guarded load of the enabled installations.
// Call it on the UI thread, so loads take generations in the order they
// were asked for.
func (f *Flatpak) loadApps() {
	user, system := f.userOn(), f.systemOn()
	center, lookup := configuredAppsCenter(f.env), f.lookupCenter
	if !user && !system && (center == "" || lookup == nil) {
		return
	}
	generation := f.appsRefresh.Begin()
	f.appsLoading = true
	probe, list, presentation := f.probe, f.listApps, f.appPresentation
	Go(f.env, func() fpAppsResult {
		var r fpAppsResult
		if center != "" && lookup != nil {
			found, err := lookup(center)
			r.centerMissing = err == nil && !found
		}
		if !user && !system {
			return r
		}
		r.present, r.seq, r.probeErr = fpProbe(probe)
		if !r.present {
			r.centerMissing = r.centerMissing && r.probeErr == nil
			return r
		}
		// A user install satisfies a core app even if the user group is hidden.
		if user || system {
			if r.user, r.userErr = list(true); r.userErr != nil {
				log.Printf("Error loading user flatpak applications: %v", r.userErr)
			}
		}
		if system {
			if r.system, r.systemErr = list(false); r.systemErr != nil {
				log.Printf("Error loading system flatpak applications: %v", r.systemErr)
			}
		}
		id := strings.TrimSuffix(center, ".desktop")
		r.centerMissing = r.centerMissing && (!user || (r.userErr == nil && !hasFlatpak(r.user, id))) &&
			r.systemErr == nil && !hasFlatpak(r.system, id)
		return r
	}, func(r fpAppsResult) {
		f.applyApps(generation, r)
		if !f.appsRefresh.IsCurrent(generation) || !r.present || presentation == nil {
			return
		}
		// Rows and Refresh are ready before the optional metadata load starts.
		if user && r.userErr == nil && len(r.user) != 0 {
			f.loadAppsPresentation(generation, true, r.user, presentation)
		}
		if system && r.systemErr == nil && len(r.system) != 0 {
			f.loadAppsPresentation(generation, false, r.system, presentation)
		}
	})
}

func (f *Flatpak) loadAppsPresentation(generation uint64, user bool, apps []flatpak.Application,
	load func(bool, []flatpak.Application) map[string]fpPresentation,
) {
	apps = slices.Clone(apps)
	Go(f.env, func() map[string]fpPresentation { return load(user, apps) }, func(result map[string]fpPresentation) {
		if !f.appsRefresh.IsCurrent(generation) {
			return
		}
		if user {
			f.userPresentation = result
		} else {
			f.systemPresentation = result
		}
	})
}

// applyApps publishes one load, while its generation is the newest.
func (f *Flatpak) applyApps(generation uint64, r fpAppsResult) {
	if !f.appsRefresh.IsCurrent(generation) {
		return
	}
	f.appsLoading = false
	f.centerMissing = r.centerMissing
	if !f.userOn() && !f.systemOn() {
		return // desktop inventory only; there was no Flatpak probe
	}
	f.setTool(r.seq, r.present, r.probeErr)
	if r.probeErr != nil {
		// The probe could not tell: nothing was listed, so the rows are
		// kept for display, but neither inventory is verified.
		f.userKnown, f.systemKnown = false, false
		return
	}
	if !r.present {
		f.userApps, f.systemApps, f.userErr, f.systemErr = nil, nil, nil, nil
		f.userKnown, f.systemKnown = false, false
		f.userPresentation, f.systemPresentation = nil, nil
		return
	}
	f.userKnown, f.systemKnown = r.userErr == nil, r.systemErr == nil
	if r.userErr == nil {
		f.userApps, f.userPresentation = r.user, nil
	}
	if r.systemErr == nil {
		f.systemApps, f.systemPresentation = r.system, nil
	}
	f.userErr, f.systemErr = r.userErr, r.systemErr
	f.forgetInstalledDefaults()
}

// AppsStatus is the state of the installed-apps load.
func (f *Flatpak) AppsStatus() AppsStatus {
	st := AppsStatus{
		Available: (f.userOn() || f.systemOn()) && f.tool != fpToolMissing,
		Loading:   f.appsLoading,
	}
	if msg := f.toolMessage("Refresh to try again."); msg != "" {
		st.Err = msg
		return st
	}
	var errs []string
	if f.userErr != nil && f.userOn() {
		errs = append(errs, "user installation: "+f.userErr.Error())
	}
	if f.systemErr != nil && f.systemOn() {
		errs = append(errs, "system installation: "+f.systemErr.Error())
	}
	st.Err = strings.Join(errs, "; ")
	return st
}

// Apps are the installed Flatpak apps of the enabled installations, for the
// Apps table: system apps first, then the user's.
func (f *Flatpak) Apps() []AppEntry {
	if f.tool == fpToolMissing {
		return nil
	}
	updates := map[string]string{}
	for _, u := range f.updates {
		to := u.NewVersion
		if to == "" {
			to = "latest"
		}
		updates[fpUpdateKey(u)] = to
	}
	var out []AppEntry
	seen := map[string]bool{}
	add := func(user bool, apps []flatpak.Application, presentation map[string]fpPresentation) {
		kind := AppFlatpakSystem
		if user {
			kind = AppFlatpakUser
		}
		for _, a := range apps {
			key := fpKey(user, a.ApplicationID, a.Branch)
			if seen[key] {
				continue
			}
			seen[key] = true
			display := presentation[key]
			if display.name == "" {
				display.name = pageview.FlatpakName(a.Name, a.ApplicationID)
			}
			e := AppEntry{
				Key:        key,
				Kind:       kind,
				Name:       display.name,
				Icon:       display.icon,
				ID:         a.ApplicationID,
				Version:    a.Version,
				Branch:     a.Branch,
				Origin:     a.Origin,
				Update:     updates[key],
				Confirming: f.uninstallAsked[key],
				Busy:       f.pendingChange(key),
			}
			// Update and uninstall need a verified flatpak; the rows stay
			// for display while a failed check hides them.
			if e.Update != "" && f.toolVerified() {
				e.Actions = append(e.Actions, ActUpdate)
			}
			e.Actions = append(e.Actions, ActOpen)
			if f.toolVerified() {
				e.Actions = append(e.Actions, ActUninstall)
			}
			out = append(out, e)
		}
	}
	if f.systemOn() {
		add(false, f.systemApps, f.systemPresentation)
	}
	if f.userOn() {
		add(true, f.userApps, f.userPresentation)
	}
	return out
}

// Act does action to the entry with key: an update queues the same job as
// the Updates page's row, Open starts the app, and Uninstall asks first.
func (f *Flatpak) Act(key string, action AppAction) {
	var entry AppEntry
	found := false
	for _, e := range f.Apps() {
		if e.Key == key {
			entry, found = e, true
			break
		}
	}
	if !found {
		return
	}
	switch action {
	case ActUpdate:
		if slices.Contains(entry.Actions, ActUpdate) {
			f.queueUpdate(key)
		}
	case ActOpen:
		f.LaunchApp(entry.ID)
	case ActUninstall:
		if slices.Contains(entry.Actions, ActUninstall) {
			f.confirmUninstall(entry)
		}
	}
}

// LaunchApp starts the desktop app with the ID appID (a Flatpak app, or
// the configured software center) on a goroutine and does not wait for it;
// a failure comes back as an error toast (Env.launchApp). It changes
// nothing on the system, so a dry run launches too, as the old page did.
func (f *Flatpak) LaunchApp(appID string) {
	f.env.launchApp(f.launch, appID)
}

// Uninstalls share the app's busy gate with updates, but are not update jobs.
const fpUninstallKeyPrefix = "uninstall:"

func (f *Flatpak) pendingChange(key string) bool {
	return f.env.Jobs.Pending(string(SourceFlatpak), key) ||
		f.env.Jobs.Pending(string(SourceFlatpak), fpUninstallKeyPrefix+key)
}

func (f *Flatpak) changeInUse(key string) bool {
	return f.uninstallAsked[key] || f.pendingChange(key)
}

func (f *Flatpak) confirmUninstall(e AppEntry) {
	if f.changeInUse(e.Key) {
		return
	}
	if f.uninstallAsked == nil {
		f.uninstallAsked = make(map[string]bool)
	}
	f.uninstallAsked[e.Key] = true
	release := func() { delete(f.uninstallAsked, e.Key) }
	user := e.Kind == AppFlatpakUser
	where := "the system installation, for everyone on this computer"
	if user {
		where = "your user installation"
	}
	f.env.askAppAction(installedAppAction(e.Key, ActUninstall), frostui.Confirm{
		Title:       fmt.Sprintf("Uninstall %s?", e.Name),
		Body:        fmt.Sprintf("Flatpak will remove %s from %s. Its data in ~/.var/app stays.", e.ID, where),
		Details:     fpConfirmDetails(e),
		Action:      "Uninstall",
		Destructive: true,
		OnCancel:    release,
		OnConfirm: func() {
			release()
			f.env.Jobs.Enqueue(f.uninstallJob(e))
		},
	})
}

func fpConfirmDetails(e AppEntry) []frostui.KeyValue {
	rows := []frostui.KeyValue{{Key: "ID", Value: e.ID, Mono: true}}
	if e.Branch != "" {
		rows = append(rows, frostui.KeyValue{Key: "Branch", Value: e.Branch})
	}
	if e.Version != "" {
		rows = append(rows, frostui.KeyValue{Key: "Version", Value: e.Version})
	}
	if e.Origin != "" {
		rows = append(rows, frostui.KeyValue{Key: "Origin", Value: e.Origin})
	}
	return rows
}

func (f *Flatpak) uninstallJob(e AppEntry) *frostui.Job {
	key, appID, branch, user := e.Key, e.ID, e.Branch, e.Kind == AppFlatpakUser
	name := f.uninstallActionName(e)
	uninstall := f.uninstall
	// The backend runs flatpak from its own context with the 30-minute
	// mutation timeout and never sees the job's, so a stop could not end
	// it: the job is Unstoppable.
	return &frostui.Job{
		Source:      string(SourceFlatpak),
		Key:         fpUninstallKeyPrefix + key,
		Title:       "Uninstalling " + name,
		Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error {
			return uninstall(appID, branch, user)
		},
		Done: func(err error) { f.finishUninstall(key, appID, name, err) },
	}
}

// finishUninstall applies an uninstall's result: a failure or a dry run
// leaves everything as it was; a live success drops the app's update row,
// records it and reloads the installed apps.
//
// An update check in flight began before the uninstall, so it may still
// list the app: a live success starts a newer check, whose generation
// retires the one in flight, so its result cannot bring the row back. The
// newer check, which began after the uninstall, publishes the truth.
func (f *Flatpak) finishUninstall(key, appID, name string, err error) {
	dryRun := f.dryRun()
	decision := actionstate.PackageUninstall(err == nil, dryRun)
	if err != nil {
		switch {
		case errors.Is(err, flatpak.ErrAdministratorRequired):
			f.env.ToastError("An administrator has to remove system apps.")
		case !errors.Is(err, context.Canceled):
			f.env.ToastError(fmt.Sprintf("Uninstall failed: %v", err))
		}
		return
	}
	if !decision.Refresh {
		f.env.Toast(actionmsg.Uninstall(dryRun, name))
		return
	}
	f.env.ToastSuccess(actionmsg.Uninstall(dryRun, name))
	f.env.Record(string(SourceFlatpak), "Uninstalled "+name, appID)
	// An app that is gone has nothing to update.
	f.removeUpdate(key)
	if f.updatesChecking {
		f.loadUpdates()
	}
	f.loadApps()
}

// --- Updates ----------------------------------------------------------------

type fpUpdatesResult struct {
	present            bool
	probeErr           error // the probe could not tell; see fpAppsResult
	seq                uint64
	updates            []flatpak.UpdateInfo
	userErr, systemErr error
	failed             bool
}

// loadUpdates starts a generation-guarded refresh of the update
// inventory. Only the newest request may publish, so a slow reload that a
// later one overtook cannot re-add a row the later one retired. Call it on
// the UI thread so concurrent completions take generations in the order
// they finished.
func (f *Flatpak) loadUpdates() {
	if !f.updatesOn() {
		return
	}
	generation := f.flatpakUpdatesRefresh.Begin()
	f.updatesChecking = true
	probe, list := f.probe, f.listUpdates
	Go(f.env, func() fpUpdatesResult {
		var r fpUpdatesResult
		r.present, r.seq, r.probeErr = fpProbe(probe)
		if !r.present {
			return r
		}
		// The updates are kept even with an error: a remote failure
		// (*flatpak.RemoteError) still returns the healthy remotes'
		// updates, while an aborted query returns none.
		userUpdates, userErr := list(true)
		if userErr != nil {
			log.Printf("Error loading user flatpak updates: %v", userErr)
		}
		systemUpdates, systemErr := list(false)
		if systemErr != nil {
			log.Printf("Error loading system flatpak updates: %v", systemErr)
		}
		r.updates = append(append(r.updates, userUpdates...), systemUpdates...)
		r.userErr, r.systemErr = userErr, systemErr
		r.failed = userErr != nil || systemErr != nil
		return r
	}, func(r fpUpdatesResult) { f.applyUpdates(generation, r) })
}

// applyUpdates publishes one update load, while its generation is the
// newest.
func (f *Flatpak) applyUpdates(generation uint64, r fpUpdatesResult) {
	if !f.flatpakUpdatesRefresh.IsCurrent(generation) {
		return
	}
	f.updatesChecking = false
	f.updatesChecked = f.env.Now()
	f.setTool(r.seq, r.present, r.probeErr)
	if r.probeErr != nil {
		// Could not tell: keep the known rows, show a check failure.
		f.updatesFailed = true
		f.updatesStatus = flatpakstatus.Result{Subtitle: f.toolMessage("Check now tries again.")}
		if f.updatesStatus.Subtitle == "" {
			// A newer probe already settled the tool; its load reports.
			f.updatesStatus.Subtitle = "Flatpak could not be checked. Check now tries again."
		}
		return
	}
	if !r.present {
		f.updates, f.updatesFailed = nil, false
		f.updatesStatus = flatpakstatus.Result{Subtitle: "Flatpak not installed"}
		return
	}
	updates, status := flatpakstatus.ReconcileUpdates(
		f.updates,
		r.updates,
		r.userErr,
		r.systemErr,
	)
	f.updatesStatus, f.updatesFailed = status, r.failed
	// A load in which neither installation returned a usable answer learned
	// nothing, so it keeps the last known rows, and with them the count.
	// Partial answers replace only what they answered. The count is the rows'
	// length, so the two cannot drift apart.
	refresh := actionstate.OutdatedRefresh(status.Authoritative, len(f.updates), len(updates))
	if !refresh.ReplaceRows {
		return
	}
	f.updates = updates
}

// removeUpdate retires the update row with key, reporting whether there
// was one.
func (f *Flatpak) removeUpdate(key string) bool {
	for i, u := range f.updates {
		if fpUpdateKey(u) == key {
			f.updates = append(f.updates[:i:i], f.updates[i+1:]...)
			return true
		}
	}
	return false
}

// Source is the Flatpak update source, nil when flatpak_updates_group is
// off.
func (f *Flatpak) Source() UpdateSource {
	if !f.updatesOn() {
		return nil
	}
	return fpSource{f}
}

func (f *Flatpak) sourceStatus() SourceStatus {
	st := SourceStatus{
		Available: f.updatesOn() && f.tool != fpToolMissing,
		Checking:  f.updatesChecking,
		CheckedAt: f.updatesChecked,
	}
	note := f.updatesStatus.CurrentSubtitle(len(f.updates))
	if f.updatesFailed {
		st.Err = note
	} else {
		st.Note = note
	}
	return st
}

// items are the update rows, with the installed version when the
// installation's apps are listed.
func (f *Flatpak) items() []UpdateItem {
	if len(f.updates) == 0 {
		return nil
	}
	installed := map[string]string{}
	for _, a := range f.userApps {
		installed[fpKey(true, a.ApplicationID, a.Branch)] = a.Version
	}
	for _, a := range f.systemApps {
		installed[fpKey(false, a.ApplicationID, a.Branch)] = a.Version
	}
	items := make([]UpdateItem, 0, len(f.updates))
	seen := map[string]bool{}
	for _, u := range f.updates {
		key := fpUpdateKey(u)
		if seen[key] {
			continue
		}
		seen[key] = true
		row := pageview.FlatpakUpdate(u.Name, u.ApplicationID, u.NewVersion, u.Installation)
		detail := u.ApplicationID
		if u.Branch != "" {
			detail += " // " + u.Branch
		}
		if u.Installation == "user" {
			detail += " (user)"
		}
		item := UpdateItem{
			Key:    key,
			Title:  row.Title,
			Detail: detail,
			From:   installed[key],
			To:     u.NewVersion,
			Action: "Update",
		}
		if !f.toolVerified() {
			item.Held, item.HeldWhy = true, "Flatpak could not be checked"
		}
		items = append(items, item)
	}
	return items
}

// updateJobs returns the jobs that update the rows with keys, every row
// for none. It skips rows reserved for an uninstall confirmation or
// an active or queued change.
func (f *Flatpak) updateJobs(keys ...string) []*frostui.Job {
	if !f.toolVerified() {
		return nil
	}
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	var jobs []*frostui.Job
	seen := map[string]bool{}
	for _, u := range f.updates {
		key := fpUpdateKey(u)
		if seen[key] || (len(keys) > 0 && !want[key]) || f.changeInUse(key) {
			continue
		}
		seen[key] = true
		jobs = append(jobs, f.updateJob(key, u))
	}
	return jobs
}

// queueUpdate queues one row's update unless its key is already in use.
func (f *Flatpak) queueUpdate(key string) {
	if jobs := f.updateJobs(key); len(jobs) > 0 {
		f.env.enqueueSoftwareChange(jobs...)
	}
}

type fpNotUpdatedError struct{ name string }

func (e *fpNotUpdatedError) Error() string { return e.name + " was not updated" }

type fpUnknownUpdateError struct {
	name    string
	outcome *flatpak.OutcomeUnknownError
}

func (e *fpUnknownUpdateError) Error() string { return e.outcome.DisplayMessage(e.name) }
func (e *fpUnknownUpdateError) Unwrap() error { return e.outcome }

func (f *Flatpak) updateJob(key string, u flatpak.UpdateInfo) *frostui.Job {
	appID, branch, user, to := u.ApplicationID, u.Branch, u.Installation == "user", u.NewVersion
	name := f.updateActionName(u)
	update, dryRun := f.update, f.dryRun()
	var changed bool
	// Unstoppable for the same reason as uninstallJob.
	job := &frostui.Job{
		Source:      string(SourceFlatpak),
		Key:         key,
		Title:       "Updating " + name,
		Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error {
			var err error
			changed, err = update(appID, branch, user)
			if err != nil {
				return err
			}
			if !dryRun && !changed {
				// A zero-exit no-op must not become a done job: the Updates
				// page would label its retained row "Updated".
				return &fpNotUpdatedError{name: name}
			}
			return nil
		},
	}
	job.Done = func(err error) {
		var unknown *flatpak.OutcomeUnknownError
		if errors.As(err, &unknown) {
			displayErr := &fpUnknownUpdateError{name: name, outcome: unknown}
			// The queue logs the original error before Done runs. Keep its ID
			// in that diagnostic, but use the captured name in the row's error.
			job.Err = displayErr
			err = displayErr
		}
		f.finishUpdate(key, appID, name, to, changed, err)
	}
	return job
}

// finishUpdate applies one update's result on the UI thread. The row must
// not depend on the reload: a reload in which no installation returned a
// usable result keeps the old rows. So a verified live success retires the
// row now and then reloads. A failure, a dry run or an unchanged installed
// commit leaves the row, whose button comes back as its job ended, records
// no activity and does not reload.
func (f *Flatpak) finishUpdate(key, appID, name, to string, changed bool, err error) {
	dryRun := f.dryRun()
	decision := actionstate.PackageUpgrade(err == nil && changed, dryRun)
	var notUpdated *fpNotUpdatedError
	var unknown *flatpak.OutcomeUnknownError
	switch {
	case errors.As(err, &notUpdated):
		f.env.Toast(notUpdated.Error())
		return
	case errors.As(err, &unknown):
		f.env.toastError(err.Error(), unknown.Error())
		return
	case err != nil:
		if !errors.Is(err, context.Canceled) {
			f.env.ToastError(fmt.Sprintf("Update failed: %v", err))
		}
		return
	}
	if decision.RemoveRow {
		f.removeUpdate(key)
		detail := appID
		if to != "" {
			detail += " → " + to
		}
		f.env.Record(string(SourceFlatpak), "Updated "+name, detail)
		f.env.ToastSuccess(actionmsg.Update(dryRun, name))
	} else if dryRun {
		f.env.Toast(actionmsg.Update(dryRun, name))
	} else {
		f.env.Toast(name + " was not updated")
	}
	// Reload on the UI thread, so concurrent completions take
	// generations in the order they finished. The installed apps reload
	// too: the Apps table shows the new version.
	if decision.Refresh {
		f.loadUpdates()
		if f.userOn() || f.systemOn() {
			f.loadApps()
		}
	}
}

// fpSource is the Flatpak update source of the Updates page.
type fpSource struct{ f *Flatpak }

func (s fpSource) ID() SourceID { return SourceFlatpak }
func (s fpSource) Title() string {
	return "Flatpak"
}
func (s fpSource) Icon() string { return "system-software-install" }
func (s fpSource) Blurb() string {
	return "Apps from Flatpak remotes such as Flathub, for you and for everyone on this computer."
}
func (s fpSource) Status() SourceStatus { return s.f.sourceStatus() }
func (s fpSource) Items() []UpdateItem  { return s.f.items() }

// Refresh starts a check, unless one runs.
func (s fpSource) Refresh() {
	s.f.refreshAutoUpdate()
	if !s.f.updatesOn() || s.f.updatesChecking {
		return
	}
	s.f.loadUpdates()
}

func (s fpSource) Jobs(keys ...string) []*frostui.Job { return s.f.updateJobs(keys...) }
func (s fpSource) Update(key string)                  { s.f.queueUpdate(key) }
func (s fpSource) Extra()                             { s.f.autoUpdateRow() }

// --- Keys and names ---------------------------------------------------------

const fpAppKeyPrefix = "flatpak:"

// fpKey is the key of an installed app or of its update, shared by the
// Apps table and the Updates page so that a job shows on both:
// "flatpak:user:<id>" or "flatpak:system:<id>", with "//<branch>" for a
// branch other than stable, as a second branch of the same app needs.
func fpKey(user bool, appID, branch string) string {
	installation := "system"
	if user {
		installation = "user"
	}
	key := fpAppKeyPrefix + installation + ":" + appID
	if branch != "" && branch != "stable" {
		key += "//" + branch
	}
	return key
}

func fpUpdateKey(u flatpak.UpdateInfo) string {
	return fpKey(u.Installation == "user", u.ApplicationID, u.Branch)
}

func fpMessageApp(name, appID, branch, installation string) pageview.FlatpakApp {
	return pageview.FlatpakApp{
		Name:          name,
		ApplicationID: appID,
		Branch:        branch,
		Installation:  installation,
	}
}

func (f *Flatpak) updateActionName(u flatpak.UpdateInfo) string {
	others := make([]pageview.FlatpakApp, 0, len(f.updates)+len(f.userApps)+len(f.systemApps))
	for _, other := range f.updates {
		others = append(others, fpMessageApp(other.Name, other.ApplicationID, other.Branch, other.Installation))
	}
	addInstalled := func(apps []flatpak.Application) {
		for _, other := range apps {
			others = append(others, fpMessageApp(other.Name, other.ApplicationID, other.Branch, other.Installation))
		}
	}
	if f.userOn() {
		addInstalled(f.userApps)
	}
	if f.systemOn() {
		addInstalled(f.systemApps)
	}
	target := fpMessageApp(u.Name, u.ApplicationID, u.Branch, u.Installation)
	return pageview.FlatpakActionName(target, others)
}

func (f *Flatpak) uninstallActionName(e AppEntry) string {
	installation := "system"
	if e.Kind == AppFlatpakUser {
		installation = "user"
	}
	apps := f.Apps()
	others := make([]pageview.FlatpakApp, 0, len(apps))
	for _, other := range apps {
		otherInstallation := "system"
		if other.Kind == AppFlatpakUser {
			otherInstallation = "user"
		}
		others = append(others, fpMessageApp(other.Name, other.ID, other.Branch, otherInstallation))
	}
	target := fpMessageApp(e.Name, e.ID, e.Branch, installation)
	return pageview.FlatpakActionName(target, others)
}
