package views_test

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui"
)

func TestWhatsNewWindowWithAndWithoutNotes(t *testing.T) {
	for _, tc := range []struct {
		mode, shot string
		dark       bool
	}{
		{mode: "waiting", shot: "update-waiting-light"},
		{mode: "after restart", shot: "after-restart-dark", dark: true},
		{mode: "notes only"},
		{mode: "older"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			st := views.WhatsNewWindowFixture(t, tc.mode)
			m := window.NewMain(st.Env, st)
			tt := ui.NewTesterWith(m.View, 1360, 880, ui.TesterOptions{Dark: tc.dark})
			t.Cleanup(tt.Close)
			const pageName = "What's new"
			wantPage := tc.mode != "older"
			if got := tt.HasExactText(pageName); got != wantPage {
				t.Fatalf("What's new in rail = %v, want %v", got, wantPage)
			}
			palette := slices.ContainsFunc(m.Commands(), func(cmd frostui.Command) bool {
				return cmd.Title == "Go to "+pageName
			})
			if palette != wantPage {
				t.Fatalf("What's new in palette = %v, want %v", palette, wantPage)
			}
			tt.Key(ui.Alt, ui.Key3)
			if !wantPage {
				if m.Shell.Selected() != navigation.Apps {
					t.Fatalf("without notes Alt+3 selected %q, not Apps", m.Shell.Selected())
				}
				return
			}
			if m.Shell.Selected() != navigation.WhatsNew {
				t.Fatalf("Alt+3 selected %q", m.Shell.Selected())
			}
			if region, ok := tt.AccessByRole(ui.RoleGroup, "What's new content"); !ok || !region.Focused {
				t.Fatalf("keyboard did not focus the What's new region: %+v", region)
			}
			tt.Key(ui.Alt, ui.Key4)
			if m.Shell.Selected() != navigation.Apps {
				t.Fatalf("Alt+4 selected %q, not Apps", m.Shell.Selected())
			}
			tt.Key(ui.Alt, ui.Key2)
			const link = "9 changes come with the restart"
			const disclosure = "All 7 package changes"
			if a, ok := tt.AccessByRole(ui.RoleLink, link); ok != (tc.mode == "waiting") || (ok && a.Description != "Open What's new") {
				t.Fatalf("unexpected System image link: %+v, %v", a, ok)
			}
			if tc.mode == "waiting" {
				whatsNewShot(t, tt, "system-image-card-light")
				if err := tt.Focus(link); err != nil {
					t.Fatal(err)
				}
				tt.Key(0, ui.KeyEnter)
				if m.Shell.Selected() != navigation.WhatsNew || !tt.HasExactText("After the next restart") {
					t.Fatalf("link did not open notes: %q", tt.Texts())
				}
			} else {
				tt.Key(ui.Alt, ui.Key3)
				if tt.HasExactText("After the next restart") {
					t.Fatal("shows waiting notes without a staged update")
				}
			}
			if !tt.HasExactText("On this computer") || !tt.HasExactText("An update check no longer cancels a queued rollback.") {
				t.Fatalf("missing running notes: %q", tt.Texts())
			}
			if tc.mode == "notes only" {
				if tt.HasExactText(disclosure) {
					t.Fatal("inferred package changes without a sidecar or history")
				}
				return
			}
			if a, ok := tt.AccessByRole(ui.RoleButton, disclosure); !ok || a.Expanded || tt.HasText("libfoo:i386") {
				t.Fatalf("full list is not initially folded: %+v, %v", a, ok)
			}
			if tc.mode == "waiting" {
				whatsNewShot(t, tt, tc.shot)
			} else if !tt.HasText("Updated on this computer today") {
				t.Fatal("package changes are not dated by this boot")
			}
			if err := tt.Focus(disclosure); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			if a, ok := tt.AccessByRole(ui.RoleButton, disclosure); !ok || !a.Expanded || !a.Focused {
				t.Fatalf("disclosure did not stay focused and announce expanded: %+v, %v", a, ok)
			}
			if !slices.ContainsFunc(tt.Texts(), func(text string) bool {
				return strings.Contains(text, "libfoo:i386  Removed 1.0") && strings.Contains(text, "libwidget  Added 2:1.0+deb13u2")
			}) {
				t.Fatalf("full package list missing: %q", tt.Texts())
			}
			st.Env.Changed()
			tt.Frame()
			if a, ok := tt.AccessByRole(ui.RoleButton, disclosure); !ok || !a.Expanded {
				t.Fatal("package list collapsed on unrelated redraw")
			}
			if tc.dark {
				whatsNewShot(t, tt, tc.shot)
			}
		})
	}
}

func whatsNewShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("CHAIRLIFT_SNAPSHOT_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}
