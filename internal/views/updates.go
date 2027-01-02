package views

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/frostui"
)

// updatesPage is the Updates page: the header with "Check now" and "Update
// everything", the update run across every source as a pipeline, and one
// card per source with a row per item.
//
// The page owns no update state: each source holds its own items and
// status, and the job queue holds every job's state. The page only keeps
// the last batch of jobs, so the rows and the pipeline still say what a
// run did after it ended (a source drops an item it updated), until the
// next batch or "Check now".
type updatesPage struct {
	env *Env
	// sources are the sources that apply, in run order: Store.Sources in
	// the app, fakes in tests.
	sources func() []UpdateSource
	// brewNotice says why this account gets no Homebrew updates, "" when it
	// does or Homebrew does not apply; nil in tests without Homebrew.
	brewNotice func() string

	// One-shot jumps from the Overview to specific source cards.
	revealFirmware bool
	revealImage    bool

	// run is the newest batch of jobs, in queue order, kept after it ends.
	run []*frostui.Job
	// shown is what each source's card lists: the source's items, and in
	// their place the items the run updated that the source dropped.
	shown map[SourceID][]UpdateItem
}

// NewUpdatesPage returns the Updates page.
func NewUpdatesPage(s *Store) Page {
	p := newUpdatesPage(s.Env, s.Sources)
	p.brewNotice = func() string { return s.Brew.UpdatesNotice() }
	return p
}

func newUpdatesPage(env *Env, sources func() []UpdateSource) *updatesPage {
	return &updatesPage{env: env, sources: sources, shown: map[SourceID][]UpdateItem{}}
}

// View makes the page; the window makes it anew on each Env.Version.
func (p *updatesPage) View(entry EntryFocus) {
	srcs := p.sources()
	revealFirmware, revealImage := p.revealFirmware, p.revealImage
	p.revealFirmware, p.revealImage = false, false
	p.track(srcs)
	facts := p.env.pageFacts(srcs)
	frostui.PageHeader("Updates", p.subtitle(srcs), func() { p.actions(entry, srcs) })
	ui.Show(facts.restart && !facts.shutdown, restartGuidance)
	notice := ""
	if p.brewNotice != nil {
		notice = p.brewNotice()
	}
	if len(srcs) == 0 && notice == "" {
		frostui.Card().Children(func() {
			frostui.Empty("software-update-available", "No update source applies here",
				"The system image, features, Flatpak, Homebrew and firmware are each turned off in the configuration, or their tools are not installed on this computer.")
		})
		return
	}
	// Keep the slot even when the run card is hidden: MyGo restores focus
	// by position, and starting a stage must not shift the source cards.
	ui.Show(p.updateRunBusy() || p.anyToShow(srcs), func() { p.runCard(srcs) })
	for _, src := range srcs {
		p.sourceCard(src, (revealFirmware && src.ID() == SourceFirmware) || (revealImage && src.ID() == SourceImage))
	}
	if notice != "" {
		frostui.Card().Key("brew-notice").Style(s.Gap(frostui.SpaceS)).Children(func() {
			ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
				frostui.IconTile("package-x-generic", frostui.Neutral, 32)
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					frostui.Heading("Homebrew")
					frostui.Muted(notice).Style(s.Wrap(true))
				})
			})
		})
	}
}

// track notes the batch that runs now and merges each source's items into
// what its card shows.
func (p *updatesPage) track(srcs []UpdateSource) {
	p.noteBatch()
	for _, src := range srcs {
		id := src.ID()
		p.shown[id] = updatesMerge(p.shown[id], knownItems(src.Items()), func(it UpdateItem) bool { return p.ranJob(id, it.jobKey()) != nil })
	}
}

// noteBatch remembers the source jobs from a batch the page sees running,
// excluding the non-update keys recognized by isNonUpdateJob.
func (p *updatesPage) noteBatch() {
	if !p.updateRunBusy() {
		return
	}
	p.run = p.run[:0:0]
	for _, j := range p.env.Jobs.BatchJobs() {
		switch SourceID(j.Source) {
		case SourceImage, SourceFeatures, SourceFlatpak, SourceBrew, SourceFirmware:
			if !isNonUpdateJob(j) {
				p.run = append(p.run, j)
			}
		}
	}
}

// updateRunBusy leaves a setting-only batch out of the update run.
func (p *updatesPage) updateRunBusy() bool {
	return p.env.Jobs.Busy() && slices.ContainsFunc(p.env.Jobs.BatchJobs(), func(j *frostui.Job) bool {
		return j.Source != appAutoSource
	})
}

// isNonUpdateJob distinguishes other actions from updates of the same rows.
func isNonUpdateJob(j *frostui.Job) bool {
	return j.Source == appAutoSource || (j.Source == string(SourceFeatures) && strings.HasPrefix(j.Key, featureToggleKey)) ||
		(j.Source == string(SourceFlatpak) && strings.HasPrefix(j.Key, fpUninstallKeyPrefix))
}

// progress is the queue's Batch and BatchFraction without non-update jobs.
// An unmeasured image job shows activity instead of a zero fraction.
func (p *updatesPage) progress() (done, total int, fraction float64) {
	var running float64
	var unmeasuredImage, finishedWork bool
	for _, j := range p.env.Jobs.BatchJobs() {
		if isNonUpdateJob(j) {
			continue
		}
		total++
		if j.State.Ended() {
			done++
			finishedWork = finishedWork || !j.Started.IsZero()
		} else if j.State == frostui.JobRunning {
			running = max(j.Fraction, 0)
			unmeasuredImage = isImageStageJob(j) && j.Fraction < 0
		}
	}
	if unmeasuredImage && !finishedWork {
		return done, total, -1
	}
	if total > 0 {
		fraction = (float64(done) + running) / float64(total)
	}
	return done, total, fraction
}

// updatesMerge returns the items a card lists: prev's order, each item
// replaced by its current form; items that left cur only while kept says
// so (the run updated them); then the new items of cur.
func updatesMerge(prev, cur []UpdateItem, kept func(it UpdateItem) bool) []UpdateItem {
	now := make(map[string]UpdateItem, len(cur))
	for _, it := range cur {
		now[it.Key] = it
	}
	out := make([]UpdateItem, 0, len(cur))
	seen := make(map[string]bool, len(prev))
	for _, it := range prev {
		if c, ok := now[it.Key]; ok {
			out = append(out, c)
			seen[it.Key] = true
		} else if kept(it) {
			out = append(out, it)
			seen[it.Key] = true
		}
	}
	for _, it := range cur {
		if !seen[it.Key] {
			out = append(out, it)
		}
	}
	return out
}

// ranJob is the newest job of the kept batch for an item.
func (p *updatesPage) ranJob(id SourceID, key string) *frostui.Job {
	for i := len(p.run) - 1; i >= 0; i-- {
		if j := p.run[i]; j.Source == string(id) && j.Key == key {
			return j
		}
	}
	return nil
}

// jobOf is the job that shows on an item: the queue's own, else the kept
// batch's.
func (p *updatesPage) jobOf(id SourceID, key string) *frostui.Job {
	if j := p.env.Jobs.Find(string(id), key); j != nil {
		return j
	}
	return p.ranJob(id, key)
}

// anyToShow reports whether any source lists an update, or still offers a
// look for one that ran, wherever it was started.
func (p *updatesPage) anyToShow(srcs []UpdateSource) bool {
	for _, src := range srcs {
		for _, it := range src.Items() {
			if !it.Look || slices.ContainsFunc(p.env.Jobs.History(), func(j *frostui.Job) bool {
				return j.Source == string(src.ID()) && j.Key == it.jobKey() && (!isImageStageJob(j) || !j.Started.IsZero())
			}) {
				return true
			}
		}
	}
	return false
}

// updatesDefault counts what a source's default Jobs covers: its items that
// are neither held nor need a confirmation.
func updatesDefault(src UpdateSource) int {
	n := 0
	for _, it := range src.Items() {
		if !it.Held && !it.Confirm {
			n++
		}
	}
	return n
}

// updatesReady counts the updates that src's default Jobs covers. A look for
// an update is not one: it runs along, but is no reason to offer a run.
func updatesReady(src UpdateSource) int {
	n := 0
	for _, it := range src.Items() {
		if !it.Held && !it.Confirm && !it.Look {
			n++
		}
	}
	return n
}

// sourcePending reports whether a job of src waits or runs.
func (p *updatesPage) sourcePending(src UpdateSource) bool {
	for _, it := range src.Items() {
		if p.env.Jobs.Pending(string(src.ID()), it.jobKey()) {
			return true
		}
	}
	return false
}

func (p *updatesPage) subtitle(srcs []UpdateSource) string {
	return p.env.pageHeader(srcs)
}

func (p *updatesPage) actions(entry EntryFocus, srcs []UpdateSource) {
	check := BusyButton(checkNowButton(p.env.DryRun), func() bool {
		p.env.Version()
		return updatesChecking(p.sources())
	}, p.checkNow)
	entry.Offer(check)
	if updatesChecking(srcs) {
		check.Tooltip("A check is running. " + UpdateCheckDescription(p.env.DryRun))
	}
	reason := p.everythingReason(srcs)
	all := frostui.LabeledButton("software-update-available", "Update everything", true).Disabled(reason != "").OnClick(p.updateEverything)
	if reason != "" {
		all.Tooltip(reason)
	}
}

// updatesUnchecked reports whether a source has no check to speak for it: none
// answered (CheckedAt is zero), not even in part, and none failed.
func updatesUnchecked(st SourceStatus) bool {
	return st.CheckedAt.IsZero() && st.Err == "" && len(st.Unanswered) == 0 &&
		len(st.BrewUntrustedTaps) == 0 && !st.BrewTapCheckOff
}

func updatesChecking(srcs []UpdateSource) bool {
	for _, src := range srcs {
		if src.Status().Checking {
			return true
		}
	}
	return false
}

// everythingReason says why "Update everything" cannot run now, "" when it
// can.
func (p *updatesPage) everythingReason(srcs []UpdateSource) string {
	if p.env.Jobs.Busy() {
		return "Wait for the running job to finish"
	}
	for _, src := range srcs {
		if updatesReady(src) > 0 {
			return ""
		}
	}
	return "Nothing to update"
}

// checkNow refreshes update status, as Store.CheckAll does, and forgets
// the last run. It does not download updates.
func (p *updatesPage) checkNow() {
	if !p.env.Jobs.Busy() {
		p.run = nil
	}
	p.env.checkUpdates(p.sources)
	p.env.Changed()
}

const updatesCheckingText = "Checking for updates…"

// checkUpdates starts the all-source check from the page, Overview and shell.
func (e *Env) checkUpdates(sources func() []UpdateSource) {
	e.startUpdateCheck(updateCheck{
		start:   updatesCheckingText,
		sources: sources,
		result:  e.pageHeader,
	})
}

// updateCheck describes a manual check and its spoken result. The zero
// source ID means all sources; a scoped check has its own completion.
type updateCheck struct {
	id      SourceID
	start   string
	sources func() []UpdateSource
	result  func([]UpdateSource) string
}

// startUpdateCheck is the shared entry for all manual update checks, both
// the all-source check and the Features-only check or retry.
func (e *Env) startUpdateCheck(check updateCheck) {
	srcs := check.sources()
	if len(srcs) > 0 {
		e.say(check.start)
	}
	// Arm the result after every source has entered Refresh, in case one
	// changes state synchronously. Keep any checks with a different scope.
	e.updateChecks = slices.DeleteFunc(e.updateChecks, func(pending updateCheck) bool { return pending.id == check.id })
	for _, src := range srcs {
		src.Refresh()
	}
	e.updateChecks = append(e.updateChecks, check)
	e.announceUpdateResults()
}

// announceUpdateResults speaks the corresponding result line once the
// sources publish. Leaving the page that started a check does not lose it.
func (e *Env) announceUpdateResults() {
	e.updateChecks = slices.DeleteFunc(e.updateChecks, func(check updateCheck) bool {
		srcs := check.sources()
		if updatesChecking(srcs) {
			return false
		}
		e.say(check.result(srcs))
		return true
	})
}

// updateEverything queues every source's default jobs in source order, as
// Store.UpdateEverything does: no held item and no firmware.
func (p *updatesPage) updateEverything() {
	if p.env.Jobs.Busy() {
		p.env.Toast("Wait for the running job to finish")
		return
	}
	var jobs []*frostui.Job
	for _, src := range p.sources() {
		jobs = append(jobs, src.Jobs()...)
	}
	if len(jobs) == 0 {
		p.env.Toast("Nothing to update")
		return
	}
	p.env.enqueueSoftwareChange(jobs...)
	p.noteBatch()
	p.env.Changed()
}

// updateSource queues one source's default jobs, leaving out any that
// already wait or run.
func (p *updatesPage) updateSource(src UpdateSource) {
	var jobs []*frostui.Job
	for _, j := range src.Jobs() {
		if !p.env.Jobs.Pending(j.Source, j.Key) {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) == 0 {
		p.env.Toast("Nothing to update")
		return
	}
	p.env.enqueueSoftwareChange(jobs...)
	p.noteBatch()
	p.env.Changed()
}

// runCard makes the update run: one pipeline stage per source.
func (p *updatesPage) runCard(srcs []UpdateSource) {
	confirm, ticking := false, false
	stages := make([]frostui.Stage, 0, len(srcs))
	now := p.env.Now()
	for _, src := range srcs {
		st, asks, running := p.stage(src, now)
		confirm = confirm || asks
		ticking = ticking || running
		stages = append(stages, st)
	}
	if ticking {
		// The running job's time ticks: the page shows anew in a second,
		// unless something else made it anew before.
		stop := ui.Current().After(time.Second, p.env.Changed)
		ui.OnCleanup(stop)
	}
	sub := "Each source in order."
	if confirm {
		sub += " Firmware waits for you, device by device."
	}
	frostui.Card().Key("run").Children(func() {
		frostui.CardHeader("Update run", sub, func() {
			if done, total, frac := p.progress(); done < total {
				ui.Column().Style(s.Gap(6), s.Align(s.End)).Children(func() {
					ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
						frostui.Caption(fmt.Sprintf("Job %d of %d", min(done+1, total), total)).Style(s.SingleLine(true))
						if frac >= 0 {
							ui.Text(strconv.Itoa(int(frac*100))+"%").Style(s.FontSize(textSize(12.5)), s.FontWeight(s.Bold), s.SingleLine(true))
						}
					})
					ui.ProgressBar(frac).Style(s.Width(160)).Label("Update run progress")
				})
			} else if summary := frostui.RunSummary(p.run); summary != "" {
				frostui.Caption("Last run: " + summary).Style(s.SingleLine(true))
			}
		})
		frostui.Pipeline(stages).Label("Update run")
	})
}

// stage builds a source's pipeline stage from what its card shows, and
// reports whether it has an item that waits for a confirmation and whether
// one of its jobs runs.
func (p *updatesPage) stage(src UpdateSource, now time.Time) (st frostui.Stage, asks, running bool) {
	status := src.Status()
	facts := updateFactsOf([]UpdateSource{src})
	short := facts.short()
	st = frostui.Stage{Title: src.Title(), Icon: src.Icon(), Empty: strings.ToUpper(short[:1]) + short[1:]}
	switch {
	case status.Running, status.Checking:
	case status.Err != "":
		st.Empty = "Check failed"
	case src.ID() == SourceImage && status.Restart:
		st.Empty = "Ready"
	case updatesUnchecked(status) && !status.Restart && !status.RollbackQueued:
		st.Empty = "Not checked yet"
	case src.ID() == SourceFirmware && facts.current() && status.Note != "":
		// The single-line stage chip has less room than the source card.
		st.Empty = "None found"
	}
	var spent time.Duration
	counted := map[int]bool{} // items that share a job count its time once
	for _, it := range p.shown[src.ID()] {
		job := p.jobOf(src.ID(), it.jobKey())
		step := frostui.Step{Title: it.Title, State: updatesStepState(it, job)}
		if d, ok := updatesJobTime(job, now); ok {
			step.Note = frostui.Duration(d)
			if !counted[job.ID] {
				counted[job.ID] = true
				spent += d
			}
			running = running || job.State == frostui.JobRunning
		}
		asks = asks || (it.Confirm && !it.Held)
		st.Steps = append(st.Steps, step)
	}
	// The look for a system image is no item. Its time counts, but it is a step
	// only while its job waits or runs; what it found is the source's status.
	if src.ID() == SourceImage {
		job := p.jobOf(SourceImage, imageItemKey)
		d, ok := updatesJobTime(job, now)
		spent += d
		if p.env.Jobs.Pending(string(SourceImage), imageItemKey) {
			step := frostui.Step{Title: imageCheckLabel, State: frostui.StateOf(job)}
			if ok {
				step.Note, running = frostui.Duration(d), true
			}
			st.Steps = append(st.Steps, step)
		}
	}
	if spent > 0 {
		st.Note = frostui.Duration(spent)
	}
	return st, asks, running
}

// updatesStepState is an item's step: its job's state, else held for a
// held item and for one that waits for a confirmation, else ready.
func updatesStepState(it UpdateItem, job *frostui.Job) frostui.StepState {
	if job != nil {
		return frostui.StateOf(job)
	}
	if it.Held || it.Confirm {
		return frostui.StepHeld
	}
	return frostui.StepReady
}

// updatesJobTime is how long a job ran, or runs so far.
func updatesJobTime(j *frostui.Job, now time.Time) (time.Duration, bool) {
	if j == nil || j.Started.IsZero() {
		return 0, false
	}
	end := j.Ended
	if j.State == frostui.JobRunning || end.IsZero() {
		end = now
	}
	return max(end.Sub(j.Started), 0), true
}

// sourceCard makes one source: its header, what only it shows, its status
// and a row per item.
func (p *updatesPage) sourceCard(src UpdateSource, reveal bool) {
	status := src.Status()
	items := p.shown[src.ID()]
	current := updateFactsOf([]UpdateSource{src}).current()
	noteRepeatsError := src.ID() == SourceImage && !status.Checking && status.Note == status.Err
	noteIsCurrent := current && status.Note != "" &&
		(src.ID() == SourceImage || (len(items) == 0 && (src.ID() == SourceBrew || src.ID() == SourceFlatpak)))
	frostui.Card().Key(src.ID()).Style(s.Gap(frostui.SpaceS)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center), s.Padding(0, 0, frostui.SpaceXS, 0)).Children(func() {
			frostui.IconTile(src.Icon(), frostui.Accent, 32)
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				heading := frostui.Heading(src.Title())
				if src.ID() == SourceFirmware || src.ID() == SourceImage {
					heading.TabStop(false)
					if reveal {
						focusSection(heading)
					}
				}
				frostui.Muted(src.Blurb()).Style(s.Wrap(true))
			})
			if n := updatesDefault(src); n > 1 {
				ui.Button("Update all").Label("Update all of " + src.Title()).Disabled(p.sourcePending(src)).
					OnClick(func() { p.updateSource(src) })
			}
		})
		src.Extra()
		switch {
		case status.Running:
			if p.env.Jobs.currentImage() == nil {
				frostui.Loading(imageRunningText)
			}
		case status.Checking:
			frostui.Loading("Checking for updates…")
		case status.Err != "":
			frostui.Problem(status.Err)
		}
		// The prior check note is stale only for the image. A confirmed
		// next-boot deployment and its notes still apply during a retry.
		waitingForRestart := status.Restart || status.RollbackQueued
		hideNote := src.ID() == SourceImage && (status.Running || status.Checking) && !waitingForRestart
		if noteIsCurrent {
			updatesCurrent(status.Note)
		} else if !hideNote && status.Note != "" && !noteRepeatsError {
			frostui.Muted(status.Note).Style(s.Wrap(true))
		}
		if image, ok := src.(*imageSource); ok {
			image.imageNotesLink()
		}
		if status.Running {
			return
		}
		if len(items) == 0 {
			if noteIsCurrent || (src.ID() == SourceImage && status.Note != "" && !status.Restart) {
				return // The note said it all.
			}
			if !status.Checking && updatesUnchecked(status) && !status.Restart {
				ui.Row().Style(s.Gap(frostui.SpaceS), s.Padding(frostui.SpaceXS, 0), s.Align(s.Center)).Children(func() {
					if src.ID() == SourceImage {
						frostui.Muted("Not checked yet · use " + imageCheckLabel)
					} else {
						frostui.Muted("Not checked yet · Check now looks for updates")
					}
				})
			} else if !status.Checking && status.Err == "" {
				if current {
					// The firmware note reports what the query found, not whether any devices are current.
					if src.ID() != SourceFirmware || status.Note == "" {
						updatesCurrent("Up to date")
					}
					return
				}
				ui.Row().Style(s.Gap(frostui.SpaceS), s.Padding(frostui.SpaceXS, 0), s.Align(s.Center)).Children(func() {
					frostui.Muted(updateHeader([]UpdateSource{src}, p.env.Now())).Style(s.Wrap(true))
				})
			}
			return
		}
		ui.Column().Style(s.Align(s.Stretch)).Children(func() {
			for i, it := range items {
				if i > 0 {
					frostui.RowDivider().Key([2]any{"div", it.Key})
				}
				p.itemRow(src, it)
			}
		})
	})
}

// updatesCurrent is the line of a source with nothing newer.
func updatesCurrent(text string) {
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Padding(frostui.SpaceXS, 0), s.Align(s.Center)).Children(func() {
		frostui.Icon("object-select").Style(s.TextColor(s.Palette.Success))
		frostui.Muted(text)
	})
}

// itemRow is one item: its name and detail, the versions, and its button
// or what its job did.
func (p *updatesPage) itemRow(src UpdateSource, it UpdateItem) {
	job := p.jobOf(src.ID(), it.jobKey())
	ui.Row().Key([2]any{"row", it.Key}).Style(s.Gap(frostui.SpaceM), s.Padding(frostui.SpaceS, 0), s.Align(s.Center)).Children(func() {
		ui.Avatar(it.Title, nil).Style(s.Size(32, 32))
		ui.Column().Style(s.Grow(1), s.Gap(1)).Children(func() {
			frostui.Strong(it.Title).Style(s.SingleLine(true))
			if it.Detail != "" {
				frostui.Muted(it.Detail).Style(s.SingleLine(true))
			}
		})
		if it.From != "" || it.To != "" {
			frostui.VersionChange(it.From, it.To)
		}
		ui.Row().Style(s.Width(170), s.Gap(frostui.SpaceS), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			p.itemAction(src, it, job)
		})
	})
}

func (p *updatesPage) itemAction(src UpdateSource, it UpdateItem, job *frostui.Job) {
	switch {
	case job != nil && job.State == frostui.JobQueued:
		frostui.JobStatus(frostui.RowStatus{State: frostui.StepQueued, Text: "Queued", Label: "Queued: " + it.Title, Compact: true})
		return
	case job != nil && job.State == frostui.JobRunning:
		doing := updatesDoing(it.Action)
		frostui.JobStatus(frostui.RowStatus{State: frostui.StepRunning, Text: doing, Label: doing + " " + it.Title, Compact: true})
		return
	case job != nil && job.State == frostui.JobDone:
		done := updatesDone(it.Action)
		if p.env.DryRun {
			// A preview changed nothing (ADR-0009).
			done = "Previewed"
		}
		frostui.JobStatus(frostui.RowStatus{State: frostui.StepDone, Text: done, Compact: true})
		return
	case job != nil && job.State == frostui.JobFailed:
		msg := "Failed"
		if job.Err != nil {
			msg = job.Err.Error()
		}
		frostui.JobStatus(frostui.RowStatus{State: frostui.StepFailed, Text: "Failed", Tooltip: msg, Compact: true})
	}
	if src.ID() == SourceImage && it.Held {
		frostui.Muted(it.HeldWhy).Style(s.Wrap(true))
		return
	}
	label := strings.TrimSuffix(it.Action, "…") + " " + it.Title
	if it.Held {
		frostui.Icon("changes-prevent").Style(s.TextColor(s.Palette.TextMuted)).Tooltip(it.HeldWhy)
	}
	key := it.Key
	b := ui.Button(it.Action).Label(label).OnClick(func() {
		src.Update(key)
		p.env.Changed()
	})
	if it.Held {
		b.Disabled(true).Tooltip(it.HeldWhy)
	}
}

// updatesDoing is what a running job of an item with action does.
func updatesDoing(action string) string {
	switch strings.TrimSuffix(action, "…") {
	case "Stage":
		return "Preparing"
	case "Install":
		return "Installing"
	}
	return "Updating"
}

// updatesDone is what an item with action shows once its job worked. An
// action that is already an outcome, as firmware's "Restart required",
// stays as it is.
func updatesDone(action string) string {
	switch strings.TrimSuffix(action, "…") {
	case "Stage":
		return "Ready"
	case "Install":
		return "Installed"
	case "Update", "":
		return "Updated"
	}
	return action
}

// updatesSourceCommand names the palette command that runs a source's
// default jobs.
func updatesSourceCommand(src UpdateSource) string {
	switch src.ID() {
	case SourceFeatures:
		return "Update features"
	case SourceFlatpak:
		return "Update Flatpak apps"
	case SourceBrew:
		return "Update Homebrew packages"
	}
	return "Update " + src.Title()
}

// Commands are "Update everything", one command per source with something
// to update, and one per firmware device (which asks first).
func (p *updatesPage) Commands() []frostui.Command {
	srcs := p.sources()
	reason := p.everythingReason(srcs)
	cmds := []frostui.Command{{
		ID: "update-everything", Title: "Update everything", Group: "Actions", Icon: "software-update-available",
		Hint: "upgrade all updates", Disabled: reason != "", Reason: reason, Run: p.updateEverything,
	}}
	for _, src := range srcs {
		// Overview already offers the system image check to the palette.
		if src.ID() != SourceImage && updatesDefault(src) > 0 {
			pending := p.sourcePending(src)
			cmds = append(cmds, frostui.Command{
				ID: "updates-source-" + string(src.ID()), Title: updatesSourceCommand(src), Group: "Actions", Icon: src.Icon(),
				Hint: src.Title(), Disabled: pending, Reason: "Its updates are running", Run: func() { p.updateSource(src) },
			})
		}
		for _, it := range src.Items() {
			if !it.Confirm || it.Held {
				continue
			}
			title := strings.TrimSuffix(it.Action, "…") + " " + it.Title
			if src.ID() == SourceFirmware {
				title = "Install firmware for " + it.Title
			}
			key := it.Key
			cmds = append(cmds, frostui.Command{
				ID: "updates-item-" + string(src.ID()) + "-" + key, Title: title, Group: "Actions", Icon: src.Icon(),
				Hint: it.Detail, Disabled: p.env.Jobs.Pending(string(src.ID()), key), Reason: "It is installing",
				Run: func() { src.Update(key) },
			})
		}
	}
	return cmds
}

// Badge is the number of updates every source knows, held ones included.
func (p *updatesPage) Badge() (string, frostui.Tone) {
	n := 0
	for _, src := range p.sources() {
		n += knownUpdates(src.Items())
	}
	if n == 0 {
		return "", frostui.Neutral
	}
	return strconv.Itoa(n), frostui.Accent
}
