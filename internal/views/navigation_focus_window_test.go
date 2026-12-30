package views_test

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
)

func TestPageLinksMoveFocusToTheDestination(t *testing.T) {
	const (
		overview    = navigation.Overview
		updates     = navigation.Updates
		problems    = navigation.Problems
		features    = navigation.Features
		maintenance = navigation.Maintenance
		button      = ui.RoleButton
		link        = ui.RoleLink
	)
	for _, tc := range []struct {
		name, from, to, scenario string
		role                     ui.AccessRole
		section, sectionTab      string
		description, tabFrom     string
	}{
		{name: "Updates: 1", role: button, from: overview, to: updates},
		{name: "Problems: 0", role: button, from: overview, to: problems},
		{name: "Features on: 0 of 1", role: button, from: overview, to: features},
		{name: "Free space: 250 GB", role: button, from: overview, to: maintenance},
		{name: "Free up space", role: button, from: overview, to: maintenance},
		{name: "Find Check and download for the system image", role: link, from: overview, to: updates, scenario: "unchecked image", section: "System image", sectionTab: "Check and download"},
		{name: "Review updates", role: button, from: overview, to: updates, scenario: "held"},
		{name: "Review firmware", role: button, from: overview, to: updates, section: "Firmware", sectionTab: "Install Demo device"},
		{name: "Review firmware", role: button, from: overview, to: updates, scenario: "no stage", section: "Firmware", sectionTab: "Install Demo device"},
		{name: "Review Homebrew taps", role: button, from: overview, to: updates, scenario: "taps", section: "Homebrew tap: example/tap", sectionTab: "Trust demo"},
		{name: "Homebrew warning on Updates", role: link, from: navigation.Apps, to: updates, scenario: "taps", tabFrom: "Filter apps", section: "Homebrew tap: example/tap", sectionTab: "Trust demo"},
		{name: "9 changes come with the restart", role: link, from: updates, to: navigation.WhatsNew},
		{name: "Features", role: link, from: navigation.Apps, to: features, tabFrom: "Open Bazaar"},
		{name: "1 update", description: "Open Updates", role: button, from: overview, to: updates},
		{name: "0 problems", description: "Open Problems", role: button, from: overview, to: problems},
		{name: "0123456789ab staged", description: "Open Overview for restart instructions", role: button, from: updates, to: overview},
	} {
		for _, keyboard := range []bool{true, false} {
			via := "click"
			if keyboard {
				via = "Enter"
			}
			t.Run(strings.Join([]string{tc.name, tc.scenario, via}, "/"), func(t *testing.T) {
				st := views.PageLinkFixture(t, tc.scenario)
				m := window.NewMain(st.Env, st)
				tt := ui.NewTester(m.View, 1360, 940)
				t.Cleanup(tt.Close)
				// Visit the source and destination by their actual, compacted
				// shortcuts to get the expected destination and Tab stop.
				press := func(page string) {
					for i, item := range m.Items {
						if item.Name == page {
							tt.Key(ui.Alt, ui.Key1+ui.Key(i))
							if m.Shell.Selected() != page {
								t.Fatalf("shortcut selected %q, want %q", m.Shell.Selected(), page)
							}
							return
						}
					}
					t.Fatalf("no shortcut for %q", page)
				}
				press(tc.from)
				press(tc.to)
				want := focusedAccess(t, tt)
				tt.Key(0, ui.KeyTab)
				wantTab := focusedAccess(t, tt)
				press(tc.from)
				a, ok := tt.AccessByRole(tc.role, tc.name)
				if !ok {
					t.Fatalf("source control %q is missing", tc.name)
				}
				if tc.description != "" && a.Description != tc.description {
					t.Fatalf("source control %q describes %q, want %q", tc.name, a.Description, tc.description)
				}
				if keyboard {
					if tc.tabFrom != "" {
						// The Tester focuses inline links by tabbing from
						// the preceding control, not by their text.
						if err := tt.Focus(tc.tabFrom); err != nil {
							t.Fatal(err)
						}
						tt.Key(0, ui.KeyTab)
					} else if err := tt.Focus(tc.name); err != nil {
						t.Fatal(err)
					}
					if got := focusedAccess(t, tt); got.Role != tc.role || got.Name != tc.name {
						t.Fatalf("focused %q (%v), want %q (%v)", got.Name, got.Role, tc.name, tc.role)
					}
					tt.Key(0, ui.KeyEnter)
				} else {
					if a.Offscreen {
						t.Fatal("source control is offscreen")
					}
					tt.ClickAt(a.Bounds.Center())
				}
				if m.Shell.Selected() != tc.to {
					t.Fatalf("activation selected %q, want %q", m.Shell.Selected(), tc.to)
				}
				got := focusedAccess(t, tt)
				if tc.section != "" {
					if got.Name != tc.section || got.Offscreen {
						t.Fatalf("focused %q (offscreen %t), want visible %q", got.Name, got.Offscreen, tc.section)
					}
					if st.Env.Dialogs.Showing() || st.Env.Jobs.Busy() {
						t.Fatal("jump should not activate an action")
					}
					tt.Key(0, ui.KeyTab)
					st.Env.Changed()
					tt.Frame()
					if tab := focusedAccess(t, tt); tab.Name != tc.sectionTab || tab.Role != button {
						t.Fatalf("next Tab focused %q, want %q", tab.Name, tc.sectionTab)
					}
					return
				}
				if got.Role != want.Role || got.Name != want.Name || got.Offscreen {
					t.Fatalf("focused %q (%v, offscreen %t), shortcut focuses %q (%v)", got.Name, got.Role, got.Offscreen, want.Name, want.Role)
				}
				tt.Key(0, ui.KeyTab)
				if tab := focusedAccess(t, tt); tab.Name != wantTab.Name || tab.Role != wantTab.Role {
					t.Fatalf("next Tab focused %q, shortcut then Tab focuses %q", tab.Name, wantTab.Name)
				}
			})
		}
	}
}

func focusedAccess(t *testing.T, tt *ui.Tester) ui.AccessInfo {
	t.Helper()
	for _, a := range tt.AccessAll() {
		if a.Focused {
			return a
		}
	}
	t.Fatal("no accessible focus")
	return ui.AccessInfo{}
}
