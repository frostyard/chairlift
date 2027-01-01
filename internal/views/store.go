package views

import (
	"context"
	"slices"

	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/frostui"
)

// Store is ChairLift's state: one part per domain, each owned by its file,
// and the pages that draw them. It belongs to the UI thread.
type Store struct {
	Env *Env

	System   *System      // system.go: deployments, the image source, host facts
	Live     *Live        // live.go: processor, memory, disk, sampled each second
	Features *Features    // features.go: updex features and their source
	Flatpak  *Flatpak     // flatpak.go: apps and the Flatpak source
	Brew     *Brew        // brew.go: packages, taps, bundles and the Homebrew source
	Firmware *Firmware    // firmware.go: fwupd devices and the firmware source
	Problems *Problems    // problems.go: problem records and reporting
	Maint    *Maintenance // maintenance.go: cleanups

	// SourcesOverride, when set, replaces the domains' update sources:
	// tests of the window give it fakes, so no check reaches a backend.
	SourcesOverride func() []UpdateSource

	pages map[string]Page
}

// NewStore builds every domain and page. Nothing loads until Start.
func NewStore(env *Env) *Store {
	s := &Store{Env: env}
	s.System = NewSystem(env)
	env.imageState = func() (bool, bool) { return s.System.imageRunning, s.System.Info().Staged.Present }
	s.Live = NewLive(env)
	s.Features = NewFeatures(env)
	s.Flatpak = NewFlatpak(env)
	s.Brew = NewBrew(env)
	env.brewUnchecked = func() bool { return s.Brew.UpdatesNotice() != "" }
	s.Firmware = NewFirmware(env)
	s.Problems = NewProblems(env)
	s.Maint = NewMaintenance(env, s)
	s.pages = map[string]Page{
		navigation.Overview:    NewOverviewPage(s),
		navigation.Updates:     NewUpdatesPage(s),
		navigation.WhatsNew:    &whatsNewPage{system: s.System},
		navigation.Apps:        NewAppsPage(s),
		navigation.Features:    NewFeaturesPage(s),
		navigation.Problems:    NewProblemsPage(s),
		navigation.Maintenance: NewMaintenancePage(s),
	}
	return s
}

// Start begins every domain's first load.
func (s *Store) Start(ctx context.Context) {
	if page, ok := s.pages[navigation.Overview].(*overviewPage); ok {
		page.loadHealthApp()
	}
	s.System.Start(ctx)
	s.Live.Start()
	s.Features.Start()
	s.Flatpak.Start()
	s.Brew.Start()
	s.Firmware.Start()
	s.Problems.Start()
	s.Maint.Start()
}

// VisiblePages is the shared navigation inventory for this window.
func (s *Store) VisiblePages() []navigation.Item {
	return navigation.VisibleItems(s.Env.Enabled, s.System.runningNotes.Available())
}

// Page returns the page with a navigation ID, nil for an unknown one.
func (s *Store) Page(id string) Page { return s.pages[id] }

// RefreshAppShellChoices is called when Apps is shown or its window gets
// focus. The page only reads the shell files on the Bundles tab.
func (s *Store) RefreshAppShellChoices() {
	if p, ok := s.pages[navigation.Apps].(*appsPage); ok {
		p.refreshShellChoices()
	}
}

// RefreshAppAutoUpdate rechecks the Flatpak setting on Updates entry or focus.
func (s *Store) RefreshAppAutoUpdate() { s.Flatpak.refreshAutoUpdate() }

// RefreshPhoneLink rechecks this account’s phone link on Features entry or focus.
func (s *Store) RefreshPhoneLink() {
	if p, ok := s.pages[navigation.Features].(*featuresView); ok {
		p.phone.refresh()
	}
}

// Sources are the update sources that apply here, in run order: the
// system image, features, Flatpak, Homebrew, firmware.
func (s *Store) Sources() []UpdateSource {
	if s.SourcesOverride != nil {
		return s.SourcesOverride()
	}
	all := []UpdateSource{s.System.Source(), s.Features.Source(), s.Flatpak.Source(), s.Brew.Source(), s.Firmware.Source()}
	out := all[:0]
	for _, src := range all {
		if src != nil && src.Status().Available {
			out = append(out, src)
		}
	}
	return out
}

// knownItems are the items that are updates, not a look for one.
func knownItems(items []UpdateItem) []UpdateItem {
	return slices.DeleteFunc(slices.Clone(items), func(it UpdateItem) bool { return it.Look })
}

func knownUpdates(items []UpdateItem) int { return len(knownItems(items)) }

// UpdateCount is the number of updates all sources know, held ones
// included, and how many sources have any.
func (s *Store) UpdateCount() (items, sources int) {
	for _, src := range s.Sources() {
		if n := knownUpdates(src.Items()); n > 0 {
			items += n
			sources++
		}
	}
	return items, sources
}

// EverythingJobs returns the jobs "Update everything" runs: each source's
// default set, in source order. Firmware gives none: it asks first, device
// by device.
func (s *Store) EverythingJobs() []*frostui.Job {
	var jobs []*frostui.Job
	for _, src := range s.Sources() {
		jobs = append(jobs, src.Jobs()...)
	}
	return jobs
}

// UpdateEverything queues EverythingJobs; their output streams to the
// console. It does nothing while jobs run.
func (s *Store) UpdateEverything() {
	if s.Env.Jobs.Busy() {
		s.Env.Toast("Wait for the running job to finish")
		return
	}
	jobs := s.EverythingJobs()
	if len(jobs) == 0 {
		s.Env.Toast("Nothing to update")
		return
	}
	s.Env.enqueueSoftwareChange(jobs...)
}

// CheckAll refreshes every source without queuing downloads.
func (s *Store) CheckAll() { s.Env.checkUpdates(s.Sources) }

// CheckNow runs the Updates page's own Check now action: it refreshes every
// source without queuing downloads and forgets the last run.
func (s *Store) CheckNow() {
	if p, ok := s.pages[navigation.Updates].(*updatesPage); ok {
		p.checkNow()
	}
}

// DecisionDialogShowing reports whether a dialog waits for the person's
// decision: a confirmation in the shell, or the Problems page's Report
// dialog. A launcher action leaves such a dialog exactly as it is.
func (s *Store) DecisionDialogShowing() bool {
	return s.Env.Dialogs.Showing() || s.Problems.ReportDialogShowing()
}

// Checking reports whether any source checks now.
func (s *Store) Checking() bool {
	for _, src := range s.Sources() {
		if src.Status().Checking {
			return true
		}
	}
	return false
}
