//go:build !mygo1pending

// Stand-ins for the main and first-run windows while their MyGo 1.0 port
// is pending. The files they replace build only with the mygo1pending tag;
// the port's later changes move each window back and delete what it needs
// here.

package window

import (
	_ "embed"
	"log"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/reporting"
	"github.com/frostyard/chairlift/internal/views"
)

//go:embed assets/chairlift-symbolic.svg
var logoSVG []byte

// LogoSVG is ChairLift's symbolic icon, as data/icons ships it.
func LogoSVG() []byte { return logoSVG }

// pendingNote is what both stand-in windows show.
const pendingNote = "ChairLift is moving to MyGo 1.0; this window comes back with the port."

// Main stands in for the main window.
type Main struct {
	Env   *views.Env
	Store *views.Store
	// Quit ends the app; the stand-in never calls it.
	Quit func()
}

// NewMain makes the stand-in main window over env and store.
func NewMain(env *views.Env, store *views.Store) *Main {
	return &Main{Env: env, Store: store}
}

// View makes the stand-in: one line of text.
func (m *Main) View() { pendingView() }

// CanClose reports whether closing the window now is safe: false while a
// job a cancel cannot stop runs. A refusal shows a toast. It runs on the UI
// thread.
func (m *Main) CanClose() bool {
	job := m.Env.RunningUnstoppable()
	if job == nil {
		return true
	}
	title := job.Title
	log.Printf("window: close refused while %q runs", title)
	m.Env.Post(func() {
		m.Env.AddToast(ui.Toast{ID: "close-refused", Title: "ChairLift cannot close yet: " + title + " must finish first.", Type: "info"})
	})
	return false
}

// Describe is a one-line description of the window for logs.
func (m *Main) Describe() string { return "MyGo 1.0 port pending" }

// Ready logs the startup marker the end-to-end test waits for (ADR-0008).
func Ready(since time.Time) {
	log.Printf("app: window presented in %s (since activate)", time.Since(since))
}

// View makes the stand-in first-run window: one line of text.
func (w *FirstRun) View() { pendingView() }

// reportingStepAvailable leaves the reporting step out while the
// first-run window is pending.
func reportingStepAvailable(*config.Config) (bool, reporting.Consent, string) {
	return false, reporting.Consent{}, ""
}

func pendingView() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(pendingNote)
	})
}
