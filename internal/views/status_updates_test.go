package views_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

type statusSource struct {
	id    views.SourceID
	st    views.SourceStatus
	items []views.UpdateItem
}

func (s *statusSource) ID() views.SourceID            { return s.id }
func (s *statusSource) Title() string                 { return string(s.id) }
func (s *statusSource) Icon() string                  { return "package-x-generic" }
func (s *statusSource) Blurb() string                 { return "" }
func (s *statusSource) Status() views.SourceStatus    { return s.st }
func (s *statusSource) Items() []views.UpdateItem     { return s.items }
func (s *statusSource) Refresh()                      {}
func (s *statusSource) Jobs(...string) []*frostui.Job { return nil }
func (s *statusSource) Update(string)                 {}
func (s *statusSource) Extra()                        {}

func TestStatusBarUpdatesWhenImageReady(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scenario string
		shot     string
		sources  []views.UpdateSource
		want     string
		unwanted []string
	}{
		{name: "nothing waiting", scenario: "no stage", want: "0 updates"},
		{name: "ready only", shot: "updates-ready-ready-only", want: "Restart to finish", unwanted: []string{"0 updates"}},
		{name: "ready plus firmware shutdown", sources: []views.UpdateSource{&statusSource{
			id: views.SourceFirmware,
			st: views.SourceStatus{Available: true, Shutdown: true},
		}}, want: "Shut down to finish", unwanted: []string{"0 updates", "Restart to finish"}},
		{name: "ready plus apps", shot: "updates-ready-ready-plus-apps", sources: []views.UpdateSource{&statusSource{
			id:    views.SourceFlatpak,
			st:    views.SourceStatus{Available: true, CheckedAt: time.Date(2026, 12, 29, 17, 48, 0, 0, time.UTC)},
			items: []views.UpdateItem{{Key: "a", Title: "A"}, {Key: "b", Title: "B"}},
		}}, want: "2 updates", unwanted: []string{"0 updates", "3 updates", "Restart to finish"}},
		{name: "not checked", scenario: "no stage", sources: []views.UpdateSource{&statusSource{
			id: views.SourceFlatpak,
			st: views.SourceStatus{Available: true, Unknown: true, NotChecked: true},
		}}, want: "0 updates"},
		{name: "failed source", scenario: "no stage", sources: []views.UpdateSource{&statusSource{
			id: views.SourceFlatpak,
			st: views.SourceStatus{Available: true, Err: "offline"},
		}}, want: "0 updates"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := frostuitest.NewLoop()
			st := views.PageLinkFixture(t, tc.scenario)
			st.Env.Post = q.Post
			if tc.sources == nil {
				st.SourcesOverride = func() []views.UpdateSource { return nil }
			} else {
				st.SourcesOverride = func() []views.UpdateSource { return tc.sources }
			}
			m := window.NewMain(st.Env, st)
			tt := ui.NewTester(m.View, 1040, 880)
			t.Cleanup(tt.Close)
			q.Flush()
			tt.Frame()
			if statusButton(tt, tc.want) == nil {
				t.Fatalf("status bar does not show %q: %q", tc.want, tt.Texts())
			}
			for _, bad := range tc.unwanted {
				if statusButton(tt, bad) != nil {
					t.Errorf("status bar still shows %q", bad)
				}
			}
			a, ok := tt.AccessByRole(ui.RoleButton, tc.want)
			if !ok || a.Description != "Open Updates" {
				t.Errorf("update button = %+v, found=%v; want Open Updates", a, ok)
			}
			if tc.shot != "" {
				ready := st.System.Info().Staged.Version + " ready"
				if statusButton(tt, ready) == nil {
					t.Fatalf("status bar does not show the separate %q button", ready)
				}
				whatsNewShot(t, tt, tc.shot)
			}
		})
	}
}

func statusButton(tt *ui.Tester, text string) *ui.AccessInfo {
	footer, ok := tt.AccessByRole(ui.RoleGroup, "Status bar")
	if !ok || footer.Offscreen {
		return nil
	}
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == text && !a.Offscreen &&
			footer.Bounds.Contains(a.Bounds.Center()) {
			return &a
		}
	}
	return nil
}

func TestStatusBarKeepsReadyNoticeDuringImageCheck(t *testing.T) {
	for _, scenario := range []string{"staged", "queued return"} {
		t.Run(scenario, func(t *testing.T) {
			st, wait := views.WaitingImageCheckFixture(t, scenario == "queued return")
			m := window.NewMain(st.Env, st)
			m.Navigate(navigation.Updates)
			tt := ui.NewTester(m.View, 1040, 880)
			t.Cleanup(tt.Close)
			if err := tt.Click("Check and download"); err != nil {
				t.Fatal(err)
			}
			wait()
			tt.Frame()
			if statusButton(tt, "Restart to finish") == nil || statusButton(tt, "0 updates") != nil {
				t.Errorf("status bar lost the restart notice: %q", tt.Texts())
			}
			bar, ok := tt.AccessByRole(ui.RoleProgress, "Progress")
			if !ok || bar.Now >= bar.Min {
				t.Errorf("rail progress should have unknown length, got %+v", bar)
			}
			job := statusButton(tt, "System update")
			if job == nil || job.Description != "Show the console" {
				t.Errorf("job status button = %+v, want only its console description", job)
			}
		})
	}
}
