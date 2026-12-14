//go:build !mygo1pending

// A stand-in for the first-run window while its MyGo 1.0 port is
// pending. The files it replaces build only with the mygo1pending tag.

package window

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/reporting"
)

// View makes the stand-in first-run window: one line of text.
func (w *FirstRun) View() { pendingView() }

// reportingStepAvailable leaves the reporting step out while the
// first-run window is pending.
func reportingStepAvailable(*config.Config) (bool, reporting.Consent, string) {
	return false, reporting.Consent{}, ""
}

func pendingView() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text("ChairLift is moving to MyGo 1.0; this window comes back with the port.")
	})
}
