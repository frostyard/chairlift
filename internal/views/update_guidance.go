package views

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// UpdateCheckDescription describes the shared manual check. The image
// source only re-reads local status; its download is a separate action.
const UpdateCheckDescription = "Checks for app, feature and firmware updates and reads the last system image result. It does not download updates."

func checkNowButton() ui.Element {
	return frostui.LabeledButton("view-refresh", "Check now", false).
		Tooltip(UpdateCheckDescription).Description(UpdateCheckDescription)
}

// restartGuidance is text, not a restart action. It takes keyboard focus so
// the instructions can be read directly without a pointer or a tooltip.
func restartGuidance() {
	frostui.Muted(pageview.RestartGuidance).Style(s.Wrap(true)).Focusable()
}
