package window

import (
	"context"
	"log"
	"os"
	"os/exec"
	"os/user"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/reporting"
	"github.com/frostyard/chairlift/internal/selfreport"
	"github.com/frostyard/chairlift/internal/sessioninhibit"
)

// FirstRun is the window of `chairlift --first-run` (ADR-0014): a calm
// centered wizard that walks the steps of internal/firstrun. Every decision
// (step order and visibility, the application list, the actions, the
// completion) comes from internal/firstrun; this file and its
// firstrun_*.go siblings only draw state and move the flow. All text goes
// through i18n.T.
//
// Its state belongs to the UI thread. Worker goroutines (the connectivity
// check and the Progress actions) copy their inputs first and hand their
// results back through post (the window's Update); the color-scheme writer
// is a firstrun.SchemeWriter with a worker of its own.
type FirstRun struct {
	// Quit ends the app: the Done step's Exit. NewFirstRun sets
	// mygo.App.Quit, whose close goes through the window's close guard.
	Quit func()

	post func(func())

	// rev is the wizard's revision: changed bumps it after a handler or a
	// posted result, and the card's ui.Dynamic is made anew (View).
	rev *ui.Signal[uint64]
	// toaster and openURL are the window's AddToast and OpenURLThen, set
	// by View; toasts holds what arrives before it ran.
	toaster func(ui.Toast)
	openURL func(string, func(error))
	// externalURI overrides MyGo's opener in rehearsal.
	externalURI func(string) error
	announce    func(string)

	cfgErr    *config.LoadError
	toasts    []ui.Toast
	flow      *firstrun.Flow
	scheme    *firstrun.SchemeWriter
	paths     firstrun.Paths
	pathsErr  error
	apps      *firstrun.AppList
	selection *firstrun.Selection
	name      string
	settings  bool // gnome-control-center is on PATH
	logo      *ui.SVG

	dial          firstrun.DialFunc
	listApps      func(context.Context, bool) ([]flatpak.Application, error)
	run           firstrun.Runner
	inhibitApps   func() func()
	launch        func(firstrun.SettingsPanel) error
	setAppearance func(firstrun.ColorScheme)

	// checkCancel is non-nil while the current connectivity check runs.
	// checkingAgain keeps the retry button present while it is busy.
	checkCancel   context.CancelFunc
	checkingAgain bool
	appsPrepared  bool // keep the starter offer and choices after the first online result
	// backEl and retryEl are the controls that keep focus during their
	// check. focusNext requests Next for one frame when that control still
	// has focus as the result arrives.
	backEl    ui.Element
	retryEl   ui.Element
	focusNext bool

	// chosen is the color scheme the Style step chose last, "" before the
	// first choice (the step then shows the desktop's).
	chosen firstrun.ColorScheme

	// The optional problem-reporting step (ADR-0015):
	// firstrun_reporting.go. reportingRecord is the one authority for the
	// switch.
	reportingRecord reporting.Consent
	reportingPath   string
	saveConsent     func(string, reporting.Consent) error
	now             func() time.Time

	progressStarted bool
	actions         []firstrun.Action
	states          []firstrun.ActionState

	done         firstrun.Done
	errorLogOpen *ui.Signal[bool]
}

// firstRunDeps is everything the window reads from the machine or changes
// on it. NewFirstRun fills it with the production parts; tests inject
// fakes.
type firstRunDeps struct {
	cfgErr      *config.LoadError
	apps        *firstrun.AppList
	paths       firstrun.Paths
	pathsErr    error
	name        string
	settings    bool
	reportingOn bool
	consent     reporting.Consent
	consentPath string

	scheme        *firstrun.SchemeWriter
	dial          firstrun.DialFunc
	listApps      func(context.Context, bool) ([]flatpak.Application, error)
	run           firstrun.Runner
	inhibitApps   func() func()
	launch        func(firstrun.SettingsPanel) error
	setAppearance func(firstrun.ColorScheme)
	saveConsent   func(string, reporting.Consent) error
	now           func() time.Time
	quit          func()
}

// NewFirstRun builds the first-run window's state. post runs a function on
// the UI thread (the window's Post); the window draws itself anew after
// each. It loads the configuration and the
// application list (a failure hides the Apps step and is logged) and
// resolves the marker paths. Connectivity is checked on entry to that step.
// A configuration error also stays on screen as a persistent toast
// (ADR-0003); the user can still finish.
func NewFirstRun(post func(func())) *FirstRun {
	cfg, cfgErr := config.Load()
	if cfgErr != nil {
		log.Printf("first-run: configuration error; the Apps step is hidden: %v", cfgErr)
		selfreport.Error(selfreport.CodeConfigLoadFailed, cfgErr)
	}
	apps, appsErr := firstrun.LoadConfiguredApps(cfg)
	if appsErr != nil {
		log.Printf("first-run: Apps step hidden: %v", appsErr)
	}
	home, _ := os.UserHomeDir()
	paths, pathsErr := firstrun.ResolvePaths(os.Getenv, home)
	if pathsErr != nil {
		log.Printf("first-run: cannot find the config home: %v", pathsErr)
	}
	// The optional problem-reporting step (ADR-0015) needs the reporting
	// group and the system problem file; its switch shows the saved consent.
	reportingOn, consent, consentPath := reportingStepAvailable(cfg)
	u, err := user.Current()

	return newFirstRun(post, firstRunDeps{
		cfgErr:      cfgErr,
		apps:        apps,
		paths:       paths,
		pathsErr:    pathsErr,
		name:        firstrun.WelcomeName(u, err, os.Getenv),
		settings:    firstrun.SettingsAvailable(exec.LookPath),
		reportingOn: reportingOn,
		consent:     consent,
		consentPath: consentPath,

		scheme:        firstrun.NewSchemeWriter(firstrun.ApplyColorScheme),
		dial:          firstrun.DefaultDial,
		listApps:      flatpak.ListApplicationsContext,
		run:           firstrun.FlatpakRunner,
		inhibitApps:   func() func() { return sessioninhibit.Hold(i18n.T(i18n.MsgInstallingDefaultApps)) },
		launch:        firstrun.LaunchSettings,
		setAppearance: forceAppearance,
		saveConsent:   reporting.SaveConsent,
		now:           time.Now,
		quit:          mygo.App.Quit,
	})
}

// SetExternalLaunchers routes first-run launches through the rehearsal's
// environment-preserving openers. Call before creating the window.
func (w *FirstRun) SetExternalLaunchers(uri func(string) error, settings func(firstrun.SettingsPanel) error) {
	w.externalURI = uri
	w.launch = settings
}

// newFirstRun builds the window's state from d.
func newFirstRun(post func(func()), d firstRunDeps) *FirstRun {
	w := &FirstRun{
		Quit:            d.quit,
		rev:             ui.NewSignal[uint64](0),
		errorLogOpen:    ui.NewSignal(false),
		cfgErr:          d.cfgErr,
		flow:            firstrun.NewFlowWithReporting(d.apps != nil, d.reportingOn),
		scheme:          d.scheme,
		paths:           d.paths,
		pathsErr:        d.pathsErr,
		apps:            d.apps,
		selection:       firstrun.NewSelection(d.apps),
		name:            d.name,
		settings:        d.settings,
		logo:            ui.MustParseSVG(logoSVG),
		dial:            d.dial,
		listApps:        d.listApps,
		run:             d.run,
		inhibitApps:     d.inhibitApps,
		launch:          d.launch,
		setAppearance:   d.setAppearance,
		reportingRecord: d.consent,
		reportingPath:   d.consentPath,
		saveConsent:     d.saveConsent,
		now:             d.now,
		done:            firstrun.Done{Description: i18n.MsgFinishedDesc},
	}
	w.post = func(fn func()) {
		post(func() {
			fn()
			w.changed()
		})
	}
	if cfgErr := w.cfgErr; cfgErr != nil {
		// MyGo toasts are plain text, so a path with <, > or & shows as it
		// is; a negative timeout keeps the diagnostic until it is
		// dismissed, as the main window's (ADR-0003).
		w.toasts = append(w.toasts, ui.Toast{ID: "config-error", Title: cfgErr.ToastMessage(), Type: "error", Timeout: -1})
	}
	return w
}

// CanClose reports whether closing the window now is safe: false while the
// first run's actions run (Flow.CanClose), since a close would end the app
// and lose the Flatpak installs and the completion markers. The app vetoes
// the window's close, and so mygo.App.Quit and SIGTERM too, while it is
// false; it is true again once finishProgress ran. A refusal shows one
// toast on the next frame.
func (w *FirstRun) CanClose() bool {
	canClose := w.flow.CanClose()
	if !canClose {
		w.post(func() {
			if w.toaster != nil {
				w.toaster(ui.Toast{ID: "close-refused", Title: i18n.T(i18n.MsgSetupCloseRefused)})
			}
		})
	}
	return canClose
}

// Presented logs the readiness marker the end-to-end test and the lab read
// (ADR-0008, ADR-0014).
func (w *FirstRun) Presented() {
	log.Println("first-run: window presented")
}

// toast shows a plain-text toast, or keeps it until the view runs.
func (w *FirstRun) toast(text string) {
	t := ui.Toast{Title: text}
	if w.toaster != nil {
		w.toaster(t)
		return
	}
	w.toasts = append(w.toasts, t)
}

// forceAppearance shows the chosen scheme in this window at once, as the
// GTK window did through its style manager; the desktop follows when the
// SchemeWriter's gsettings write lands (not in dry run).
func forceAppearance(scheme firstrun.ColorScheme) {
	source := mygo.ThemeLight
	if scheme == firstrun.SchemeDark {
		source = mygo.ThemeDark
	}
	mygo.Theme.SetSource(source)
}

// startConnectivityCheck clears the previous status before the step redraws
// and runs a fresh check on a worker. The first online result also prepares
// the starter offer; later checks leave the offer and the user's choices alone.
func (w *FirstRun) startConnectivityCheck(retry bool) {
	if w.checkCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.checkCancel = cancel
	w.checkingAgain = retry
	w.focusNext = false
	w.flow.SetConnectivity(firstrun.ConnChecking)
	dial, list, apps, post := w.dial, w.listApps, w.apps, w.post
	prepareApps := !w.appsPrepared
	go func() {
		status := firstrun.CheckConnectivity(ctx, dial)
		var installed []flatpak.Application
		var err error
		if status == firstrun.ConnOnline && prepareApps && apps != nil && list != nil {
			installed, err = firstrun.CheckInstalledApps(ctx, list)
			if err != nil {
				apps = firstrun.HideUnverifiedThunderbird(apps, installed)
			}
		}
		post(func() {
			if ctx.Err() != nil {
				return // Back left this check's visit, even if its result was already queued.
			}
			cancel()
			w.checkCancel = nil
			w.checkingAgain = false
			if status == firstrun.ConnOnline && prepareApps {
				w.appsPrepared = true
				if err != nil {
					log.Printf("first-run: installed app inventory could not be read: %v", err)
				}
				w.apps = apps
				w.selection = firstrun.NewSelection(apps)
				w.flow.SetAppsAvailable(apps != nil)
				if apps != nil {
					for _, category := range apps.Categories {
						for _, app := range category.Apps {
							if firstrun.DefaultAppInstalled(installed, app.ID) {
								w.selection.MarkInstalled(app.ID)
							}
						}
					}
				}
			}
			w.flow.SetConnectivity(status)
			origin := w.backEl
			if retry {
				origin = w.retryEl
			}
			w.focusNext = w.flow.Current() == firstrun.StepConnectivity && w.flow.CanNext() && ui.Untrack(origin.Focused)
		})
	}()
}

// launchSettings opens a GNOME Settings panel. It is a launch, not a state
// change, so it also runs in dry run.
func (w *FirstRun) launchSettings(panel firstrun.SettingsPanel) {
	if err := w.launch(panel); err != nil {
		log.Printf("first-run: open settings %s: %v", panel, err)
	}
}

// applyColorScheme shows the scheme in this window and asks the serial
// writer to write it with gsettings (dry run: logged only). The writer runs
// one write at a time, and the latest choice wins.
func (w *FirstRun) applyColorScheme(scheme firstrun.ColorScheme) {
	w.chosen = scheme
	w.setAppearance(scheme)
	w.scheme.Request(scheme)
	w.changed()
}

// goNext moves to the next visible step and starts its worker if needed.
func (w *FirstRun) goNext() {
	w.focusNext = false
	if !w.flow.Next() {
		return
	}
	switch w.flow.Current() {
	case firstrun.StepConnectivity:
		w.startConnectivityCheck(false)
	case firstrun.StepProgress:
		w.startProgress()
	}
	w.changed()
}

// goBack moves to the previous visible step. Leaving Connectivity while a
// check is pending abandons it so re-entry cannot reuse it.
func (w *FirstRun) goBack() {
	w.focusNext = false
	if !w.flow.Back() {
		return
	}
	if w.checkCancel != nil {
		w.checkCancel()
		w.checkCancel = nil
	}
	if w.flow.Current() == firstrun.StepConnectivity {
		w.startConnectivityCheck(false)
	}
	w.changed()
}

// startProgress plans the actions once and runs them, then the drain of the
// color-scheme writer, the completion and the gate read, on a worker
// goroutine through firstrun.RunProgress. The flow is already on Progress,
// so CanClose is false before the worker starts and until finishProgress.
func (w *FirstRun) startProgress() {
	if w.progressStarted {
		return
	}
	w.progressStarted = true

	var selected []firstrun.App
	if w.flow.Visible(firstrun.StepApps) {
		selected = w.selection.Selected()
	}
	actions := firstrun.PlanActions(selected)
	w.actions = actions
	w.states = make([]firstrun.ActionState, len(actions))

	dryRun := firstrun.IsDryRun()
	skipped := w.flow.AppsSkippedOffline()
	paths, pathsErr := w.paths, w.pathsErr
	post, inhibitApps := w.post, w.inhibitApps
	// RunProgress runs the actions, waits for the color-scheme writer to
	// drain, then records the completion (also when some actions failed)
	// before the Done step shows and the window may close again.
	steps := firstrun.ProgressSteps{
		Run: w.run,
		Emit: func(event firstrun.Event) {
			post(func() { w.showActionState(event) })
		},
		Drain: w.scheme.Wait,
		Complete: func() firstrun.Completion {
			return firstrun.CompleteAt(dryRun, paths, pathsErr)
		},
		Gate:        func() firstrun.GateState { return firstrun.GateStateAt(paths, pathsErr) },
		AppsSkipped: skipped,
	}
	go func() {
		if !dryRun && len(actions) != 0 && inhibitApps != nil {
			if release := inhibitApps(); release != nil {
				defer release() // also disconnect if an action panics
				drain := steps.Drain
				steps.Drain = func() {
					release() // the last install ended; no hold for marker writes
					drain()
				}
			}
		}
		decision, done := firstrun.RunProgress(actions, steps)
		// CompleteAt logs nothing itself; its Log line carries the dry-run
		// preview, the markers written, or the failure, which the Done
		// step also shows.
		log.Println(decision.Log)
		if decision.Err != nil {
			selfreport.Error(selfreport.CodeFirstRunCompleteFailed, decision.Err)
		}
		post(func() { w.finishProgress(done) })
	}()
}

// showActionState records an action's new state.
func (w *FirstRun) showActionState(event firstrun.Event) {
	if event.Index < 0 || event.Index >= len(w.states) {
		return
	}
	w.states[event.Index] = event.State
	if w.announce == nil {
		return
	}
	action := w.actions[event.Index]
	switch event.State {
	case firstrun.ActionRunning:
		w.announce(action.Title())
	case firstrun.ActionFailed:
		// The error itself belongs in the log, not the announcement.
		if action.Kind == firstrun.ActionInstall {
			w.announce(i18n.Format(i18n.T(i18n.MsgInstallFailed), action.App.Name))
		} else {
			w.announce(i18n.T(i18n.MsgSetupFailed) + action.Title())
		}
	}
}

// finishProgress ends the Progress step, so the window may close again,
// keeps what the Done step shows, and moves to Done once.
func (w *FirstRun) finishProgress(done firstrun.Done) {
	w.flow.FinishProgress()
	w.done = done
	for _, entry := range done.Entries {
		log.Printf("first-run: %s: %s", entry.Title, entry.Message)
	}
	if w.flow.Current() == firstrun.StepProgress {
		w.flow.Next()
	}
}

// exit ends the app from the Done step.
func (w *FirstRun) exit() {
	if w.Quit != nil {
		w.Quit()
	}
}
