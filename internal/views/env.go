// Package views holds ChairLift's command-center pages (Overview, Updates,
// What's new, Apps, Features, Problems, Maintenance) and the state they share, drawn
// with MyGo through the frostui kit.
//
// # Threads
//
// Views and every state struct here belong to the UI thread. A loader or
// action runs its backend call on a goroutine, copies what it needs before
// it starts (never reading state from the goroutine), and hands the result
// back with Env.Post. Mutations go through Env.Jobs, the serial queue, so
// one change runs at a time and its output streams to the console.
//
// # Configuration
//
// Each configurable card checks its own group with Env.Enabled(page, group); a
// disabled group's card is never drawn. Code that runs after an async action
// must not assume another group's state exists.
package views

import (
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/updateattempt"
	"github.com/frostyard/frostui"
)

// Env is what every page gets from the window.
type Env struct {
	Config *config.Config
	// ConfigErr is the configuration load error, nil when the file was
	// read; every configurable group is disabled then.
	ConfigErr error
	DryRun    bool

	// Post runs fn on the UI thread, then calls Changed, so the pages show
	// what fn did. It is safe from any goroutine.
	Post func(fn func())

	// postUI is the underlying post without Changed, for Live's own signals.
	postUI func(fn func())

	Jobs           *sessionJobs
	Console        *frostui.Console
	Dialogs        *frostui.Dialogs
	Activity       *activity.Log
	UpdateAttempts *updateattempt.Store

	// Now is the clock, replaceable in tests.
	Now func() time.Time
	// DesktopApps lists visible desktop entries on a worker; nil disables lookup.
	DesktopApps func() ([]mygo.InstalledApp, error)
	// LaunchDesktopApp and OpenURI dispatch user-initiated launches on
	// workers. A nil OpenURI leaves links to MyGo (live and headless tests).
	LaunchDesktopApp func(string) error
	OpenURI          func(string) error

	toasts   []ui.Toast
	toaster  func(ui.Toast)
	navigate func(page string)
	announce func(string)
	// imageState reports an active stager and a staged image even when the
	// image update source is off; nil where there is no System.
	imageState func() (running, staged bool)
	// brewUnchecked reports that Homebrew updates are on but this account
	// cannot check them (Brew.UpdatesNotice); nil where there is no Brew.
	brewUnchecked func() bool
	// onWindowActive is told when the window gets or loses the keyboard.
	onWindowActive func(on bool)
	// updateChecks tracks only user-requested checks, not startup or
	// background refreshes.
	updateChecks []updateCheck
	// appActionReturn is the Apps control to focus after its confirmation.
	appActionReturn appActionTarget
	// rev moves on each Changed: the pages, the rail and the status bar
	// read it (Version) to show the state anew.
	rev *ui.Signal[uint64]
}

// NewEnv returns an Env for tests and the window. post hands a function to
// the UI thread (MyGo's Window.Update); Env.Post adds a Changed after it.
// The window sets the navigation callback.
func NewEnv(cfg *config.Config, dryRun bool, post func(func())) *Env {
	e := &Env{Config: cfg, DryRun: dryRun, Now: time.Now, Dialogs: &frostui.Dialogs{}, postUI: post, rev: ui.NewSignal[uint64](0)}
	e.Post = func(fn func()) {
		post(func() {
			fn()
			e.Changed()
		})
	}
	e.LaunchDesktopApp = launchDesktopApp
	e.Console = frostui.NewConsole(5000)
	e.Jobs = &sessionJobs{Jobs: frostui.NewJobs(post, e.Console)}
	e.Jobs.OnIdle = e.Jobs.onIdle
	return e
}

// Changed tells the pages that the state changed, so that they show it
// anew. Env.Post calls it after each function it runs; a click handler or
// a dialog's OnConfirm that changes state calls it too. It runs on the UI
// thread.
func (e *Env) Changed() {
	e.announceUpdateResults()
	e.rev.Set(e.rev.Peek() + 1)
}

// SetAnnouncer routes non-toast announcements to the window's Context.
func (e *Env) SetAnnouncer(announce func(string)) { e.announce = announce }

// WindowActive tells the domains that the window got (on) or lost the
// keyboard, as when the password dialog opens. The window calls it.
func (e *Env) WindowActive(on bool) {
	if e.onWindowActive != nil {
		e.onWindowActive(on)
	}
}

func (e *Env) say(text string) {
	if e.announce != nil {
		e.announce(text)
	}
}

// Version is what the pages show anew on: each Changed and each move of
// the jobs. Reading it in a Dynamic, a Watch or a func the shell calls
// follows both.
func (e *Env) Version() [2]uint64 { return [2]uint64{e.rev.Get(), e.Jobs.Rev()} }

// Enabled reports whether the configuration enables group on page.
func (e *Env) Enabled(page, group string) bool {
	return e.Config != nil && e.Config.IsGroupEnabled(page, group)
}

// Group returns a group's configuration, nil when it has none.
func (e *Env) Group(page, group string) *config.GroupConfig {
	if e.Config == nil {
		return nil
	}
	return e.Config.GetGroupConfig(page, group)
}

// Toast shows a short message that closes on its own. Messages are plain
// text: MyGo toasts parse no markup.
func (e *Env) Toast(message string) {
	e.AddToast(ui.Toast{Title: message, Type: "info"})
}

// ToastSuccess shows a message about something that went well.
func (e *Env) ToastSuccess(message string) {
	e.AddToast(ui.Toast{Title: message, Type: "success"})
}

// ToastError shows a failure that stays until the user closes it.
func (e *Env) ToastError(message string) {
	e.toastError(message, "")
}

// toastError also accepts a separate diagnostic for messages that name the app.
func (e *Env) toastError(message, diagnostic string) {
	if diagnostic == "" {
		diagnostic = message
	}
	log.Printf("error: %s", diagnostic)
	e.AddToast(ui.Toast{Title: message, Type: "error", Timeout: -1})
}

// AddToast shows t through the window's toaster (SetToaster), or keeps
// it for TakeToasts while there is none. It runs on the UI thread.
func (e *Env) AddToast(t ui.Toast) {
	if e.toaster != nil {
		e.toaster(t)
		return
	}
	e.toasts = append(e.toasts, t)
}

// SetToaster makes AddToast show toasts with show, MyGo's Context.AddToast
// of the window, and shows the toasts kept until now. The window sets it.
func (e *Env) SetToaster(show func(ui.Toast)) {
	e.toaster = show
	for _, t := range e.TakeToasts() {
		show(t)
	}
}

// TakeToasts returns the toasts kept since the last call, while no window
// shows them: the tests of a page read them.
func (e *Env) TakeToasts() []ui.Toast {
	t := e.toasts
	e.toasts = nil
	return t
}

// SetNavigate sets the function Navigate calls; the window sets it.
func (e *Env) SetNavigate(fn func(page string)) { e.navigate = fn }

// Navigate shows page, when it is visible.
func (e *Env) Navigate(page string) {
	if e.navigate != nil {
		e.navigate(page)
	}
}

// Go runs work on a goroutine and then apply on the UI thread with work's
// result: the loader pattern. Copy every input before calling Go.
func Go[T any](e *Env, work func() T, apply func(T)) {
	go func() {
		v := work()
		e.Post(func() { apply(v) })
	}()
}

// RunningUnstoppable returns the job that runs now when a cancel cannot
// stop it (frostui.Job.Unstoppable), nil otherwise: a stoppable job, or an
// unstoppable one that only waits in the queue, holds nothing. The window
// refuses to close while it is not nil (window.Main.CanClose). Every job
// whose Run does not end with its context is Unstoppable: pkexec, firmware,
// updex, and the Homebrew and Flatpak backends, which run their commands
// from their own contexts. It runs on the UI thread.
func (e *Env) RunningUnstoppable() *frostui.Job {
	if e.Jobs == nil {
		return nil
	}
	if job := e.Jobs.Current(); job != nil && job.Unstoppable {
		return job
	}
	return nil
}

// Record adds an entry to the activity log, unless in dry run: a dry run
// changed nothing.
func (e *Env) Record(source, title, detail string) {
	if e.DryRun || e.Activity == nil {
		return
	}
	if err := e.Activity.Add(source, title, detail); err != nil {
		log.Printf("activity: %v", err)
	}
}

// ExternalLink keeps MyGo's link widget and live behavior. In rehearsal the
// default opener would pass ChairLift's private cache to the handler.
func (e *Env) ExternalLink(label, uri string) ui.Element {
	launch := e.OpenURI
	if launch == nil {
		return ui.Link(label, uri)
	}
	// OnClick replaces MyGo's default callback but keeps the link target
	// exposed to assistive technology in rich text.
	return ui.Link(label, uri).OnClick(func() {
		go func() {
			if err := launch(uri); err != nil {
				log.Printf("open %s: %v", uri, err)
			}
		}()
	})
}

// launchDesktopApp starts a desktop application by its desktop file ID and
// shows the launch in the console (cmdlog.Launch). frostui.LaunchDesktopApp
// resolves the desktop entry and launches it in process through GIO: no
// launcher program runs, and the app does not inherit ChairLift's stdout or
// stderr. A missing or unlaunchable entry fails with GIO's reason. The
// lookup and the launch are synchronous and may block, so it runs on a
// worker (launchApp), never on the UI thread.
func launchDesktopApp(id string) error {
	trace := cmdlog.Launch(id)
	err := frostui.LaunchDesktopApp(id)
	trace.End(err)
	return err
}

// launchApp starts the desktop application id with launch, a page's
// backend (launchDesktopApp, or a test's fake), and does not wait for the
// application. Called on the UI thread, it runs launch on a goroutine and
// hands the result back with Post: a failure is an error toast, with the
// reason in the log. In a dry run these launches are real; the external application is not
// in rehearsal.
func (e *Env) launchApp(launch func(id string) error, id string) {
	e.launchNamedApp(launch, id, id)
}

func (e *Env) launchNamedApp(launch func(id string) error, id, name string) {
	log.Printf("Launching app: %s", id)
	Go(e, func() error { return launch(id) }, func(err error) {
		if err != nil {
			log.Printf("Failed to launch app %s: %v", id, err)
			e.ToastError("Failed to launch " + name)
		}
	})
}
