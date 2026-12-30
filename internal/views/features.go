package views

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/chairlift/internal/featurecatalog"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/updateattempt"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/chairlift/internal/views/featurestatus"
	"github.com/frostyard/frostui"
)

// The Features page's configuration page and its one group.
const (
	featuresPage  = "features_page"
	featuresGroup = "features_group"
)

// featuresUpdateKey is the Key of the job that updates every feature at
// once. No feature can have it: a feature's name is the name of its
// .feature file, which never holds a slash.
const featuresUpdateKey = "/update"

// featureToggleKey, then the feature's name, is the Key of a job that turns a
// feature on or off. The Updates page leaves those jobs out of its run.
const featureToggleKey = "/toggle/"

// featureRow is one feature of the last listing, with optional image copy.
type featureRow struct {
	Name          string
	Description   string
	Documentation string
	Copy          featurecatalog.Entry
	On            bool // Effective setting, independent of version availability.
	// Masked features cannot be turned on or off: updex refuses them.
	Masked bool
	// Version is the version merged now, or else the one linked for the
	// next boot, when every component agrees on it; "" otherwise.
	Version string
	// Transfers are its components, active or not.
	Transfers []string
	// TransferStatus is the listing's running and next-boot state per
	// component, used to say when an off feature is still merged.
	TransferStatus []updex.TransferStatus
}

// Features holds updex's features (system extensions) and the features
// update source. It belongs to the UI thread.
//
// It ports the GTK Features page (features_page.go before the MyGo port):
// it lists the features as the ordinary user, checks the enabled ones for
// updates with the read-only client (which compares with the booted image
// when bootc refuses an unprivileged status, ADR-0011), and turns them on and
// off and updates them only through updex's root service (ADR-0020, ADR-0021).
type Features struct {
	env *Env

	// The backends, replaced in tests. installed is
	// updex.IsInstalledCached: it lists the feature definitions once.
	catalog   func() map[string]featurecatalog.Entry
	installed func() bool
	list      func(ctx context.Context) ([]updex.Feature, error)
	check     func(ctx context.Context) ([]updex.FeatureCheck, error)
	enable    func(ctx context.Context, name string) error
	disable   func(ctx context.Context, name string) error
	update    func(ctx context.Context) ([]updex.FeatureUpdate, error)

	// probed is true once installed answered; missing when updex has no
	// features here, which shows the "not available" card.
	probed, missing bool

	// The listing. listGate keeps an older listing that ends late from
	// replacing a newer one.
	listGate actionstate.RefreshGate
	loading  bool
	loaded   bool
	listErr  string
	features []featureRow
	// baseSubtitles holds each row's line before any update check answered
	// for it.
	baseSubtitles map[string]string

	// The update check. featureCheck is its generation gate, so an older
	// check that finishes late cannot replace a newer one's rows.
	featureCheck actionstate.RefreshGate
	checking     bool
	checkFailed  bool
	checkErr     string
	// checkedAt is when a check last answered for every feature that is on:
	// what a later check did not answer for is as old as that.
	checkedAt time.Time
	summary   featurestatus.Summary
	// checks are the results by feature that summary comes from: the last
	// completed check's, and earlier ones of what it did not answer for.
	checks map[string][]updex.CheckResult
	// unanswered names the features that are on and that the last completed
	// check did not answer for, at least in part.
	unanswered []string
	// noVersion records successful empty checks with no installed or merged
	// component. Unlike update offers, this evidence is not carried forward.
	noVersion map[string]bool
	// completed holds features updated live since the last successful check.
	// A failed recheck must not offer their completed update again.
	completed map[string]bool

	// asking holds the features whose confirmation is up, so a second
	// click does not queue a second question.
	asking map[string]bool

	// Saved settings waiting for the next accepted listing. Keep them across
	// superseded reads, so concurrent changes to different features each get
	// a result from a listing that started after their request finished.
	savedToggles []savedFeatureToggle

	source               *featureSource
	notice               featureNotice
	hasUnansweredRequest bool

	// started speaks the start of an update (see updateStart).
	started *updateStart
}

// NewFeatures returns the features state; nothing loads until Start.
func NewFeatures(env *Env) *Features {
	f := &Features{
		env:       env,
		catalog:   featurecatalog.Read,
		installed: updex.IsInstalledCached,
		list:      updex.ListFeatures,
		check:     updex.CheckFeatures,
		enable:    updex.EnableFeature,
		disable:   updex.DisableFeature,
		update:    updex.UpdateFeatures,
		asking:    map[string]bool{},
		completed: map[string]bool{},
	}
	f.source = &featureSource{f: f}
	f.started = newUpdateStart(env)
	env.onWindowActive = f.started.windowActive
	return f
}

// enabled reports whether the configuration shows the features group.
func (f *Features) enabled() bool { return f.env.Enabled(featuresPage, featuresGroup) }

// Start begins the first load: whether updex has features here, then the
// listing, then the update check. A disabled group loads nothing.
func (f *Features) Start() {
	if !f.enabled() {
		return
	}
	f.load()
}

type savedFeatureToggle struct {
	name, title string
	on          bool
}

// featureListing is what a listing goroutine hands back.
type featureListing struct {
	missing  bool
	features []updex.Feature
	catalog  map[string]featurecatalog.Entry
	err      error
	receipt  updateattempt.Receipt
}

// load lists the features and then checks them, on a fresh generation. It
// drops a check that still runs: that one began before the listing, and before
// the change that asked for it.
func (f *Features) load() {
	if !f.enabled() {
		return
	}
	generation := f.listGate.Begin()
	f.featureCheck.Begin()
	f.loading, f.checking = true, false
	f.notice = featureNotice{}
	attempts := f.env.updateAttempts()
	installed, list, catalog := f.installed, f.list, f.catalog
	Go(f.env, func() featureListing {
		receipt := attempts.Read(updateattempt.Features)
		if !installed() {
			return featureListing{missing: true, receipt: receipt}
		}
		ctx, cancel := updex.DefaultContext()
		defer cancel()
		features, err := list(ctx)
		if err != nil {
			return featureListing{err: err, receipt: receipt}
		}
		if len(features) == 0 {
			attempts.Clear(updateattempt.Features, receipt)
			return featureListing{}
		}
		return featureListing{features: features, catalog: catalog(), receipt: receipt}
	}, func(r featureListing) {
		if !f.listGate.IsCurrent(generation) {
			return
		}
		f.loading = false
		f.probed = true
		f.hasUnansweredRequest = !r.receipt.Started.IsZero()
		if r.missing {
			f.missing = true
			f.finishToggles(nil)
			return
		}
		f.missing = false
		if r.err != nil {
			// The rows of an earlier listing stay: a failed reload must
			// not replace what is known with nothing.
			log.Printf("features: list failed: %v", r.err)
			f.listErr = r.err.Error()
			f.finishToggles(nil)
			// The check reads the definitions itself, so it can still find
			// updates for the rows that stay.
			f.recheckFeatureUpdates(updateattempt.Receipt{})
			return
		}
		f.listErr = ""
		f.loaded = true
		f.features = make([]featureRow, 0, len(r.features))
		f.baseSubtitles = make(map[string]string, len(r.features))
		f.unanswered = nil
		f.noVersion = nil
		// An earlier result outlives the listing only for a component that
		// it still has, of a feature that is on.
		names, kept := make([]string, 0, len(r.features)), make([]updex.FeatureCheck, 0, len(r.features))
		earlier := f.checks
		f.checks = make(map[string][]updex.CheckResult, len(r.features))
		for _, feat := range r.features {
			row := featureRow{
				Name:           feat.Name,
				Description:    feat.Description,
				Documentation:  feat.Documentation,
				On:             feat.Enabled && !feat.Masked,
				Masked:         feat.Masked,
				Version:        featureVersion(feat),
				Transfers:      feat.Transfers,
				TransferStatus: feat.TransferStatus,
			}
			if feat.Origin == updex.FeatureOriginImage {
				row.Copy = r.catalog[feat.Name]
			}
			f.features = append(f.features, row)
			f.baseSubtitles[feat.Name] = baseSubtitle(row)
			if row.On {
				f.checks[row.Name] = slices.DeleteFunc(slices.Clone(earlier[row.Name]), func(res updex.CheckResult) bool {
					return !slices.Contains(row.Transfers, res.Component)
				})
				names, kept = append(names, row.Name), append(kept, updex.FeatureCheck{Feature: row.Name, Results: f.checks[row.Name]})
			}
		}
		f.summary = featurestatus.Summarize(names, kept)
		f.finishToggles(r.features)
		if len(f.features) == 0 {
			// Nothing to check is an answer too.
			f.checkFeatureUpdates(f.featureCheck.Begin(), nil, nil)
			return
		}
		f.recheckFeatureUpdates(r.receipt)
	})
}

// featureVersion is the version every component of feat runs, or else the
// one every component links for the next boot; "" when they disagree or
// none is known.
func featureVersion(feat updex.Feature) string {
	running := make([]string, len(feat.TransferStatus))
	linked := make([]string, len(feat.TransferStatus))
	for i, status := range feat.TransferStatus {
		running[i], linked[i] = status.RunningVersion, status.LinkedVersion
	}
	if v := agreedVersion(running); v != "" {
		return v
	}
	return agreedVersion(linked)
}

// agreedVersion is the version every entry names; "" when there is none,
// one is empty or "unknown" (merged without a recorded version), or they
// differ.
func agreedVersion(versions []string) string {
	if len(versions) == 0 {
		return ""
	}
	for _, v := range versions {
		if v == "" || v == "unknown" || v != versions[0] {
			return ""
		}
	}
	return versions[0]
}

// baseSubtitle is a row's line while no check answered for it: empty, as
// the switch says on or off and the version has its own column, except
// for a masked feature, whose switch cannot say why it is off, and a
// feature that is off while its extension is still merged.
func baseSubtitle(row featureRow) string {
	var lines []string
	if row.Masked {
		lines = append(lines, "This computer's settings keep this feature off")
	}
	if !row.On {
		if fact := featurestatus.OffButRunning(row.TransferStatus); fact != "" {
			lines = append(lines, fact)
		}
	}
	switch len(lines) {
	case 0:
		return ""
	case 1:
		return lines[0]
	default:
		return lines[0] + ". " + lines[1]
	}
}

// featureCheckResult is what a check goroutine hands back.
type featureCheckResult struct {
	checks  []updex.FeatureCheck
	err     error
	notice  featureNotice
	pending bool
}

// recheckFeatureUpdates runs the feature update check again on a fresh
// generation. It is the reason a row stops reading "update available"
// after an update: the startup check says that before anything is staged,
// and only a new check reads the staged, not yet linked image as waiting
// for a newer OS image. UI thread only.
func (f *Features) recheckFeatureUpdates(receipt updateattempt.Receipt) {
	if !f.enabled() || !f.loaded || len(f.features) == 0 {
		return
	}
	generation := f.featureCheck.Begin()
	f.checking = true
	check, rows, attempts := f.check, f.features, f.env.updateAttempts()
	Go(f.env, func() featureCheckResult {
		ctx, cancel := updex.DefaultContext()
		defer cancel()
		checks, err := check(ctx)
		notice, resolved := reconcileFeatures(receipt, rows, checks, err)
		if resolved {
			attempts.Clear(updateattempt.Features, receipt)
		}
		return featureCheckResult{checks: checks, err: err, notice: notice, pending: !receipt.Started.IsZero() && !resolved}
	}, func(r featureCheckResult) {
		if f.featureCheck.IsCurrent(generation) {
			f.notice = r.notice
			if f.listErr == "" {
				f.hasUnansweredRequest = r.pending
			}
		}
		f.checkFeatureUpdates(generation, r.checks, r.err)
	})
}

// checkFeatureUpdates applies a check's result to the rows, when the check
// is still the newest one. UI thread only.
func (f *Features) checkFeatureUpdates(generation uint64, checks []updex.FeatureCheck, err error) {
	if !f.featureCheck.IsCurrent(generation) {
		return
	}
	f.checking = false
	if err != nil {
		// Keep earlier update facts, but do not treat this check as
		// evidence that a feature has no version.
		log.Printf("Feature update check failed: %v", err)
		f.checkFailed = true
		f.checkErr = err.Error()
		return
	}
	names := make([]string, 0, len(f.features))
	for _, row := range f.features {
		names = append(names, row.Name)
	}
	earlier := f.checks
	f.checks = make(map[string][]updex.CheckResult, len(checks))
	byName := make(map[string]updex.FeatureCheck, len(checks))
	for _, c := range checks {
		f.checks[c.Feature], byName[c.Feature] = c.Results, c
	}
	f.unanswered = nil
	f.noVersion = make(map[string]bool)
	for _, row := range f.features {
		check, present := byName[row.Name]
		if row.On && present && f.listErr == "" && featurestatus.NoVersionFound(row.Transfers, row.TransferStatus, check) {
			f.noVersion[row.Name] = true
			continue
		}
		// The check decides which features are on: the listing can be older.
		if (present || row.On) && !featurestatus.Answered(row.Transfers, check.Results, check.Inactive) {
			f.unanswered = append(f.unanswered, row.Name)
			if !f.completed[row.Name] {
				f.checks[row.Name] = keepUnanswered(earlier[row.Name], check.Results, check.Inactive)
				// Summarize takes a feature's last entry.
				checks = append(checks, updex.FeatureCheck{Feature: row.Name, Results: f.checks[row.Name]})
			}
		}
	}
	if len(f.unanswered) == 0 {
		f.checkedAt = f.env.Now()
	}
	f.summary = featurestatus.Summarize(names, checks)
	clear(f.completed)
	f.checkFailed = false
	f.checkErr = ""
}

// keepUnanswered adds to a feature's new results the earlier ones of each
// component that the new check did not answer for: only an answer takes back an
// update. An earlier wait for a newer image does not hide an update that the
// new check offers.
func keepUnanswered(earlier, results []updex.CheckResult, inactive []updex.InactiveTransfer) []updex.CheckResult {
	offered := slices.ContainsFunc(results, func(r updex.CheckResult) bool { return r.UpdateAvailable })
	out := slices.Clone(results)
	for _, r := range earlier {
		if (r.NeedsImage == "" || !offered) &&
			!featurestatus.Answered([]string{r.Component}, results, inactive) {
			out = append(out, r)
		}
	}
	return out
}

// subtitle is the line under a feature's title: what is known of its updates,
// that the check did not answer for it, or its base subtitle.
func (f *Features) subtitle(name string) string {
	status, ok := f.summary.Rows[name]
	if f.versionNotFound(name) {
		return "No version for this Snow was found."
	}
	if (f.noVersion[name] || slices.Contains(f.unanswered, name)) &&
		!status.HasUpdate && !status.WaitingForImage && !status.PendingReboot && !status.Held {
		return name + " — could not check"
	}
	if ok {
		return status.Subtitle
	}
	return f.baseSubtitles[name]
}

// status is the last check's status of a feature; ok is false when the
// check did not answer for it.
func (f *Features) status(name string) (featurestatus.Status, bool) {
	status, ok := f.summary.Rows[name]
	return status, ok
}

// groupDescription says how the features' updates stand, in the words of the
// Updates page's header.
func (f *Features) groupDescription() string {
	return updateHeader([]UpdateSource{f.source}, f.env.Now())
}

// row returns the listed feature called name.
func (f *Features) row(name string) (featureRow, bool) {
	for _, row := range f.features {
		if row.Name == name {
			return row, true
		}
	}
	return featureRow{}, false
}

// updatable are the features the last check found an update for, in
// listing order, excluding successful live updates since that check.
func (f *Features) updatable() []featureRow {
	var out []featureRow
	for _, row := range f.features {
		if status, ok := f.summary.Rows[row.Name]; ok && status.HasUpdate && !f.completed[row.Name] {
			out = append(out, row)
		}
	}
	return out
}

// rowOffersUpdate reports whether the feature's row has an Update button.
func (f *Features) rowOffersUpdate(row featureRow) bool {
	status, checked := f.status(row.Name)
	return checked && status.HasUpdate && row.On
}

// versionNotFound is evidence from the current check only, not a setting.
func (f *Features) versionNotFound(name string) bool {
	return !f.loading && !f.checking && !f.checkFailed && f.noVersion[name]
}

// countedOn is shared by the "on" counts and the On now strip. The list
// switch still reflects the setting even when a check found no version.
func (f *Features) countedOn(row featureRow) bool {
	return row.On && !f.versionNotFound(row.Name)
}

// onCount counts the listed features that appear as on.
func (f *Features) onCount() int {
	n := 0
	for _, row := range f.features {
		if f.countedOn(row) {
			n++
		}
	}
	return n
}

// available reports whether the features apply here: the group is on and
// updex has features.
func (f *Features) available() bool {
	return f.enabled() && f.probed && !f.missing
}

// busy reports whether the change is queued, running or being checked.
func (f *Features) busy(name string) bool {
	return f.env.Jobs.Pending(string(SourceFeatures), featureToggleKey+name) ||
		slices.ContainsFunc(f.savedToggles, func(change savedFeatureToggle) bool { return change.name == name })
}

// updating reports whether the features update waits or runs.
func (f *Features) updating() bool {
	return f.env.Jobs.Pending(string(SourceFeatures), featuresUpdateKey)
}

// Summary is what the Overview shows.
func (f *Features) Summary() FeatureSummary {
	if !f.available() || !f.loaded {
		return FeatureSummary{}
	}
	return FeatureSummary{Known: true, On: f.onCount(), Total: len(f.features)}
}

// Refresh lists the features again and then checks them for updates, unless a
// load or check runs. The listing comes first because features are also turned
// on and off outside ChairLift.
func (f *Features) Refresh() {
	if !f.enabled() || f.loading || f.checking {
		return
	}
	f.load()
}

// AskToggle asks whether to turn a feature on (on true) or off, and queues
// the change when the user agrees. The switch follows the listing, not the
// requested setting.
func (f *Features) AskToggle(name string, on bool) {
	f.askToggle(name, on, nil)
}

func (f *Features) askToggle(name string, on bool, onClose func()) {
	row, ok := f.row(name)
	if !ok || row.Masked || row.On == on || f.busy(name) || f.asking[name] {
		return
	}
	title, _ := featureRowText(row)
	verb := "off"
	body := fmt.Sprintf("Snow will try to turn off %s. This won't remove any files.", title)
	if on {
		verb = "on"
		body = fmt.Sprintf("Snow will download what %s needs and try to turn it on. This can also apply other feature changes.", title)
	}
	note := "You may be asked for an administrator password."
	if f.env.DryRun {
		note = "Dry run: " + launchmode.DisplayName + " only logs the request it would make."
	}
	closed := func() {
		delete(f.asking, name)
		if onClose != nil {
			onClose()
		}
	}
	f.asking[name] = true
	f.env.Dialogs.Ask(frostui.Confirm{
		Title:       fmt.Sprintf("Turn %s %s?", verb, title),
		Body:        body,
		Note:        note,
		Action:      "Turn " + verb,
		Destructive: !on,
		OnConfirm: func() {
			closed()
			f.toggle(name, title, on)
			f.env.Changed()
		},
		OnCancel: func() {
			closed()
			f.env.Changed()
		},
	})
}

// toggle queues the job that turns a feature on or off through updex's root
// service (updex.EnableFeature or DisableFeature).
func (f *Features) toggle(name, title string, on bool) {
	if f.busy(name) {
		return
	}
	run := f.disable
	attempts := f.env.updateAttempts()
	jobTitle := "Turning off " + title
	if on {
		run = f.enable
		jobTitle = "Turning on " + title
	}
	// Run writes these on its goroutine; Done reads them on the UI thread after
	// the queue posted the job's end.
	var (
		ran        bool
		unanswered error
	)
	// A change that has started goes on in the service without its caller, so
	// the job is Unstoppable, has no deadline and finishes first.
	job := &frostui.Job{
		Source: string(SourceFeatures), Key: featureToggleKey + name, Title: jobTitle, Unstoppable: true,
	}
	job.Run = func(ctx context.Context, _ *frostui.Progress) error {
		ran = true
		var finishEnable func(keep, success bool)
		if on {
			finishEnable = attempts.Begin(updateattempt.Features, updateattempt.Receipt{Enable: name})
		}
		err := run(ctx, name)
		unknown := featureOutcomeUnknown(err)
		if finishEnable != nil {
			finishEnable(unknown, err == nil)
		} else if err == nil {
			// Saving off supersedes this feature's older enable request.
			// The fresh listing still decides the effective setting.
			receipt := attempts.Read(updateattempt.Features)
			if receipt.Enable == name {
				attempts.Clear(updateattempt.Features, receipt)
			}
		}
		if unknown {
			// The change may have finished, and the queue has no state for an
			// unknown result. An error would make the job a failed one, so it
			// ends without one, as a system image update without a result
			// does, and its title and message say what is unknown.
			unanswered = err
			f.env.Post(func() { job.Title = jobTitle + ": result unknown" })
			return nil
		}
		return err
	}
	job.Done = func(err error) {
		if !ran && errors.Is(err, context.Canceled) {
			// Dropped from the queue: the service was never called. Read
			// back what the system has now.
			f.env.Toast("Canceled: " + jobTitle)
			f.load()
			return
		}
		if err == nil {
			err = unanswered
		}
		f.toggled(name, title, on, err)
	}
	f.env.enqueueSoftwareChange(job)
}

// toggled applies a finished toggle job on the UI thread.
func (f *Features) toggled(name, title string, on bool, err error) {
	if err != nil {
		log.Printf("features: setting %s to on=%v returned an error: %v", name, on, err)
	}
	decision := actionmsg.FeatureToggle(f.env.DryRun, on, title, err)
	if decision.Record {
		f.savedToggles = append(f.savedToggles, savedFeatureToggle{name: name, title: title, on: on})
	} else if decision.Persistent {
		f.env.toastError(decision.Toast, decision.ToastLog)
	} else {
		f.env.Toast(decision.Toast)
	}
	// Only a fresh listing and check can show the effective setting and
	// extension status, including after a partial failure or lost reply.
	if decision.Recheck {
		f.load()
	}
}

// finishToggles reports saved settings using only this listing, never rows
// kept from a failed read. Activity records the request, not a claim that
// the feature was installed or stopped.
func (f *Features) finishToggles(features []updex.Feature) {
	for _, change := range f.savedToggles {
		var feature *updex.Feature
		if i := slices.IndexFunc(features, func(feat updex.Feature) bool { return feat.Name == change.name }); i >= 0 {
			feature = &features[i]
		}
		toast := actionmsg.FeatureToggleResult(change.on, change.title, feature)
		f.env.Toast(toast)
		action := "Asked to turn off "
		if change.on {
			action = "Asked to turn on "
		}
		f.env.Record(string(SourceFeatures), action+change.title, toast)
	}
	f.savedToggles = nil
}

// UpdateAll queues the features update. One call to updex's service updates
// every feature that is on, so there is never more than one such job. It
// asks nothing first, as the old page's Update button did not.
func (f *Features) UpdateAll() {
	if !f.available() || f.updating() {
		return
	}
	f.env.enqueueSoftwareChange(f.updateJob())
}

// updateJob is the job that updates every feature that is on, through
// updex's root service (updex.UpdateFeatures).
func (f *Features) updateJob() *frostui.Job {
	update := f.update
	attempts, targets := f.env.updateAttempts(), f.featureTargets()
	// Run writes these on its goroutine; Done reads them on the UI thread
	// after the queue posted the job's end.
	var (
		ran       bool
		results   []updex.FeatureUpdate
		updateErr error
	)
	return &frostui.Job{
		Source: string(SourceFeatures),
		Key:    featuresUpdateKey,
		Title:  "Updating features",
		// An update that has started goes on in the service without its
		// caller, so the job finishes first. It has no deadline.
		Unstoppable: true,
		Run: func(ctx context.Context, p *frostui.Progress) error {
			ran = true
			p.Set(-1, "Updating features")
			f.env.Post(func() { f.started.setRunning(true) })
			finish := attempts.Begin(updateattempt.Features, updateattempt.Receipt{Targets: targets})
			results, updateErr = update(ctx)
			unknown := featureOutcomeUnknown(updateErr) || (updateErr == nil && results == nil)
			finish(unknown, updateErr == nil)
			logFeatureUpdate(results, updateErr, p.Log)
			return updateErr
		},
		Done: func(err error) {
			f.started.setRunning(false)
			if !ran && errors.Is(err, context.Canceled) {
				// Dropped from the queue: the service was never called.
				f.env.Toast("Canceled: Updating features")
				return
			}
			f.updated(results, updateErr)
		},
	}
}

// updated applies a finished features update on the UI thread.
func (f *Features) updated(results []updex.FeatureUpdate, err error) {
	decision := actionmsg.FeatureUpdate(f.env.DryRun, results, err)
	if decision.Persistent {
		f.env.toastError(decision.Toast, decision.ToastLog)
	} else {
		f.env.Toast(decision.Toast)
	}
	if changed(results, err) {
		f.env.Record(string(SourceFeatures), "Updated features", decision.Toast)
	}
	if !f.env.DryRun && err == nil {
		for _, outcome := range updex.SummarizeUpdate(results).Of(updex.ClassUpdated) {
			f.completed[outcome.Feature] = true
		}
	}
	// The rows still show the state of the last check, which read "update
	// available" because nothing was staged yet. Check again so they show
	// what the update did.
	if decision.Recheck {
		f.load()
	}
}

// changed reports whether an update run changed something: a feature the
// classified outcomes call updated, or a merge whose activation did not
// finish. An all-current or empty run changed nothing.
func changed(results []updex.FeatureUpdate, err error) bool {
	var activation *updex.ActivationIncompleteError
	if errors.As(err, &activation) {
		return true
	}
	return len(updex.SummarizeUpdate(results).Of(updex.ClassUpdated)) > 0
}

// logFeatureUpdate logs the update's error, each feature's classified
// outcome and each transfer's result, so a held or failed feature is
// diagnosable from the log after its toast is gone. Each outcome also goes
// to the console through console, which may be nil.
func logFeatureUpdate(results []updex.FeatureUpdate, err error, console func(frostui.Level, string, ...any)) {
	say := func(level frostui.Level, format string, args ...any) {
		if console != nil {
			console(level, format, args...)
		}
	}
	// The queue itself logs a canceled job.
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("Feature update returned an error: %v", err)
	}
	summary := updex.SummarizeUpdate(results)
	for _, outcome := range summary.Features {
		log.Printf("Feature update: feature=%q outcome=%s reason=%q", outcome.Feature, outcome.Class, outcome.Reason)
		level := frostui.LevelInfo
		switch outcome.Class {
		case updex.ClassFailed:
			level = frostui.LevelError
		case updex.ClassWaitingForImage, updex.ClassHeld:
			level = frostui.LevelWarn
		}
		if outcome.Reason != "" {
			say(level, "%s: %s (%s)", outcome.Feature, outcome.Class, outcome.Reason)
		} else {
			say(level, "%s: %s", outcome.Feature, outcome.Class)
		}
	}
	for _, feature := range results {
		for _, t := range feature.Results {
			log.Printf(
				"Feature update: feature=%q component=%q version=%q downloaded=%v linked=%v installed=%v held=%v needs_image=%q not_linked=%v error=%q message=%q",
				feature.Feature, t.Component, t.Version, t.Downloaded, t.Linked, t.Installed, t.Held, t.NeedsImage, t.NotLinked, t.Error, t.NextActionMessage,
			)
		}
	}
	if summary.RefreshSkipped != "" {
		log.Printf("Feature update: sysext refresh skipped: %s", summary.RefreshSkipped)
		say(frostui.LevelWarn, "sysext refresh skipped: %s", summary.RefreshSkipped)
	}
}

// updateVersions are the versions an update of the feature brings, when
// exactly one of its components has one.
func (f *Features) updateVersions(name string) (from, to string) {
	var updates []updex.CheckResult
	for _, r := range f.checks[name] {
		if r.UpdateAvailable {
			updates = append(updates, r)
		}
	}
	if len(updates) != 1 {
		return "", ""
	}
	return updates[0].CurrentVersion, updates[0].NewestVersion
}

// Source is the features update source. It is never nil; its Status says
// whether it applies.
func (f *Features) Source() UpdateSource { return f.source }

// featureSource is the Features part of the Updates page.
type featureSource struct{ f *Features }

func (s *featureSource) ID() SourceID  { return SourceFeatures }
func (s *featureSource) Title() string { return "Features" }
func (s *featureSource) Icon() string  { return "application-x-addon" }
func (s *featureSource) Blurb() string {
	return "System extensions that add to /usr without changing the image"
}

func (s *featureSource) Status() SourceStatus {
	f := s.f
	st := SourceStatus{
		// Until the first load knows better, the features count as being checked.
		Available: f.available() || f.enabled() && !f.probed && f.loading,
		Checking:  f.loading || f.checking,
		CheckedAt: f.checkedAt,
	}
	switch {
	case f.listErr != "":
		st.Err = f.listErr
	case f.checkFailed:
		st.Err = f.checkErr
	}
	st.Unanswered = f.unanswered
	for _, row := range f.features {
		status, results := f.summary.Rows[row.Name], f.checks[row.Name]
		// A linked version can wait for the restart beside any other fact.
		st.Restart = st.Restart || slices.ContainsFunc(results, func(r updex.CheckResult) bool { return r.PendingReboot })
		switch {
		case status.WaitingForImage:
			st.Waiting++
		case !status.HasUpdate && featurestatus.Held(results):
			st.Held++
		}
	}
	if f.loaded {
		parts := []string{fmt.Sprintf("%d of %d on", f.onCount(), len(f.features))}
		if st.Waiting > 0 {
			parts = append(parts, fmt.Sprintf("%d waiting for a newer OS image", st.Waiting))
		}
		if len(f.updatable()) > 1 {
			parts = append(parts, "one update covers them all")
		}
		st.Note = strings.Join(parts, " · ")
	}
	return st
}

// Items are the features the last check found an update for. Their Action
// is "Update", and every one of them is updated by the same single call
// to updex's service, which updates every feature that is on.
func (s *featureSource) Items() []UpdateItem {
	f := s.f
	if !f.available() {
		return nil
	}
	rows := f.updatable()
	items := make([]UpdateItem, 0, len(rows))
	for _, row := range rows {
		from, to := f.updateVersions(row.Name)
		items = append(items, UpdateItem{
			Key:    row.Name,
			Title:  featureTitle(row),
			Detail: row.Name,
			From:   from,
			To:     to,
			Action: "Update",
			// One call updates every feature: its job is each row's.
			JobKey: featuresUpdateKey,
		})
	}
	return items
}

func (s *featureSource) Refresh() { s.f.Refresh() }

// Jobs returns the one job that updates every feature that is on, whatever
// keys it is given: updex's service does not update one feature alone. It returns
// none when nothing has an update or the update already waits or runs.
func (s *featureSource) Jobs(keys ...string) []*frostui.Job {
	f := s.f
	if !f.available() || f.updating() || len(f.updatable()) == 0 {
		return nil
	}
	return []*frostui.Job{f.updateJob()}
}

// Update queues the features update; key does not matter (see Jobs).
func (s *featureSource) Update(string) { s.f.UpdateAll() }
