package views

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/frostui"
)

// DrawInstallFraction draws the completion bar for the same actions as the list.
func DrawInstallFraction(states []firstrun.ActionState) {
	ended := 0
	for _, st := range states {
		if st == firstrun.ActionSucceeded || st == firstrun.ActionFailed {
			ended++
		}
	}
	ui.ProgressBar(float64(ended) / float64(len(states))).Label(i18n.T(i18n.MsgProgress))
}

// DrawInstallProgress shows the planned actions with their states.
func DrawInstallProgress(actions []firstrun.Action, states []firstrun.ActionState) {
	ui.Column().Style(s.Radius(frostui.RadiusCard), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Align(s.Stretch)).Role(ui.RoleList).Label(i18n.T(i18n.MsgProgress)).Children(func() {
		for i, action := range actions {
			state := states[i]
			title := action.Title()
			if action.Kind == firstrun.ActionInstall && state != firstrun.ActionRunning {
				// Waiting and finished rows are not installing. Keep the
				// success text neutral: a dry run also reaches that state.
				title = action.App.Name
				if state == firstrun.ActionFailed {
					title = i18n.Format(i18n.T(i18n.MsgInstallFailed), action.App.Name)
				}
			}
			ui.Column().Key(i).Style(s.Align(s.Stretch)).Children(func() {
				if i > 0 {
					frostui.RowDivider()
				}
				opacity := float32(1)
				if state == firstrun.ActionPending {
					opacity = 0.6
				}
				ui.Row().Style(s.Gap(frostui.SpaceM), s.Padding(11, 14), s.Align(s.Center), s.Opacity(opacity)).
					Role(ui.RoleListItem).Label(title).Children(func() {
					ui.Box().Style(s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						switch state {
						case firstrun.ActionRunning:
							ui.Spinner().Style(s.Width(16), s.Height(16)).Label(title)
						case firstrun.ActionSucceeded:
							frostui.Icon("object-select").Style(s.TextColor(s.Palette.Success))
						case firstrun.ActionFailed:
							frostui.Icon("dialog-warning").Style(s.TextColor(s.Palette.Warning))
						default:
							frostui.Icon("content-loading").Style(s.TextColor(s.Palette.TextMuted))
						}
					})
					frostui.Body(title).Style(s.Grow(1), s.Wrap(true), s.MinWidth(0))
				})
			})
		}
	})
}
