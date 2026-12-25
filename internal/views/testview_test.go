package views

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/frostui"
)

// pageView makes p as the shell's content area does, on the theme's
// background, made anew on each env.Version as the window makes it, with
// the confirmations over it. A test that changes state outside Env.Post
// calls env.Changed, then the Tester's Frame.
func pageView(env *Env, p Page) func() {
	return func() {
		frostui.Adapt()
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(frostui.SpaceXL, 28), s.Background(s.Palette.Background)).Children(func() {
			ui.Column().Style(s.Gap(18), s.Align(s.Stretch)).Children(func() {
				ui.Dynamic(func() {
					env.Version()
					p.View(nil)
				})
			})
		})
		env.Dialogs.View()
	}
}

func wantBusyButtonFocus(t *testing.T, tt *ui.Tester, label string, busy bool) {
	t.Helper()
	if got, ok := tt.AccessByRole(ui.RoleButton, label); !ok || !got.Focused || got.Disabled || got.Busy != busy {
		t.Fatalf("%q must be focused (busy %v), found=%v: %+v", label, busy, ok, got)
	}
}
