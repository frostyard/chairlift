package views_test

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
)

func TestRestartGuidanceTakesKeyboardFocusWithoutRestarting(t *testing.T) {
	const guidance = "To restart, open the system menu at the top right of your screen, then open the power menu and choose Restart."
	for _, page := range []string{navigation.Overview, navigation.Updates, navigation.Maintenance, navigation.WhatsNew} {
		t.Run(page, func(t *testing.T) {
			st := views.PageLinkFixture(t, "")
			m := window.NewMain(st.Env, st)
			m.Navigate(page)
			tt := ui.NewTester(m.View, 1360, 940)
			t.Cleanup(tt.Close)
			for range 60 {
				tt.Key(0, ui.KeyTab)
				if a := focusedAccess(t, tt); a.Name == guidance {
					if a.Role == ui.RoleButton || a.Role == ui.RoleLink || a.Offscreen {
						t.Fatalf("restart guidance should be visible plain text, got %+v", a)
					}
					tt.Key(0, ui.KeyEnter)
					if m.Shell.Selected() != page || st.Env.Jobs.Busy() || st.Env.Dialogs.Showing() {
						t.Fatal("restart guidance should not perform an action")
					}
					return
				}
			}
			t.Fatal("Tab never reached the restart instructions")
		})
	}
}

func TestMaintenanceRollbackGuideDoesNotRequireAKnownPreviousVersion(t *testing.T) {
	const (
		label = "How to go back after an update"
		guide = "https://frostyard.org/docs/images/install-update/#roll-back"
	)
	for _, mode := range []string{"live", "rehearsal"} {
		t.Run(mode, func(t *testing.T) {
			st := views.PageLinkFixture(t, "")
			opened := make(chan string, 1)
			if mode == "rehearsal" {
				st.Env.DryRun = true
				st.Env.OpenURI = func(uri string) error {
					opened <- uri
					return nil
				}
			}
			m := window.NewMain(st.Env, st)
			m.Navigate(navigation.Maintenance)
			tt := ui.NewTester(m.View, 1360, 940)
			t.Cleanup(tt.Close)
			if !tt.HasText("Deployments") || !tt.HasText("Snow Manager can't tell yet which earlier Snow is kept.") || tt.HasText("No previous version") {
				t.Fatalf("unexpected deployment text: %v", tt.Texts())
			}
			for range 60 {
				tt.Key(0, ui.KeyTab)
				if a := focusedAccess(t, tt); a.Name != label || a.Role != ui.RoleLink {
					continue
				}
				tt.Key(0, ui.KeyEnter)
				if mode == "live" {
					if got := tt.OpenedURLs(); !slices.Equal(got, []string{guide}) {
						t.Fatalf("Maintenance opened %q, want the rollback guide", got)
					}
					return
				}
				if got := tt.OpenedURLs(); len(got) != 0 {
					t.Fatalf("rehearsal bypassed its opener and opened %q", got)
				}
				select {
				case got := <-opened:
					if got != guide {
						t.Fatalf("rehearsal opened %q, want %q", got, guide)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("rollback guide did not call the rehearsal opener")
				}
				return
			}
			t.Fatal("Tab never reached the rollback guide")
		})
	}
}
