package views_test

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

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
			when := "After the next restart"
			if tc.mode == "after restart" {
				when = st.Env.Now().In(time.Local).Format("Today, 2 January")
			}
			const visibleChange = "0.18.0 → 0.21.0"
			assertPackageLabel(t, tt, "Snow Manager, changed from 0.18.0 to 0.21.0. "+when)
			if !tt.HasExactText("Snow Manager") || !tt.HasExactText(visibleChange) {
				t.Fatal("summary no longer shows the package name and version columns")
			}
			if _, ok := tt.AccessByRole(ui.RoleText, visibleChange); ok {
				t.Fatal("summary exposes a separate version label")
			}
			removed := "libfoo:i386, removed version 1.0. " + when
			if _, ok := tt.AccessByRole(ui.RoleText, removed); ok {
				t.Fatal("collapsed package list exposes a removed package")
			}
			if tc.mode == "waiting" {
				whatsNewShot(t, tt, tc.shot)
			} else if !tt.HasExactText("Package changes on this computer today") {
				t.Fatal("package changes are not dated by this boot")
			}
			if err := tt.Focus(disclosure); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			if a, ok := tt.AccessByRole(ui.RoleButton, disclosure); !ok || !a.Expanded || !a.Focused {
				t.Fatalf("disclosure did not stay focused and announce expanded: %+v, %v", a, ok)
			}
			if !tt.HasExactText("libfoo:i386  Removed 1.0") || !tt.HasExactText("libwidget  Added 2:1.0+deb13u2") {
				t.Fatalf("full package list missing: %q", tt.Texts())
			}
			assertPackageLabel(t, tt, removed)
			assertPackageLabel(t, tt, "libfoo:amd64, changed from 1.1 to 1.0. "+when)
			assertPackageLabel(t, tt, "libwidget, added at version 2:1.0+deb13u2. "+when)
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

func TestWhatsNewAfterRollback(t *testing.T) {
	st := views.WhatsNewWindowFixture(t, "after rollback")
	m := window.NewMain(st.Env, st)
	tt := ui.NewTester(m.View, 1360, 880)
	t.Cleanup(tt.Close)
	tt.Key(ui.Alt, ui.Key3)
	if !tt.HasExactText("0.21.0 → 0.18.0") {
		t.Fatalf("missing package change back to the previous version: %q", tt.Texts())
	}
	if tt.HasText("Updated on this computer") {
		t.Errorf("boot history presents the rollback as an update: %q", tt.Texts())
	}
	for _, subtitle := range []string{"Package changes on this computer today", "Package changes on this computer that day"} {
		if !tt.HasExactText(subtitle) {
			t.Errorf("missing boot history subtitle %q", subtitle)
		}
	}
	when := st.Env.Now().In(time.Local).Format("Today, 2 January")
	assertPackageLabel(t, tt, "Snow Manager, changed from 0.21.0 to 0.18.0. "+when)
}

func assertPackageLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	var count int
	for _, a := range tt.AccessAll() {
		if a.Name == label {
			count++
			if a.Role != ui.RoleText || a.Focusable {
				t.Errorf("package label %q is not static text: %+v", label, a)
			}
		}
	}
	if count != 1 {
		t.Errorf("package label %q appears %d times, want once", label, count)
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
