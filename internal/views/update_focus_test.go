package views

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/updex"
)

// The password dialog takes the keyboard from the window while an update
// starts. Whatever its answer, the keyboard must return to the button that
// was pressed, or to the feature's row once that button is gone.
func TestUpdateButtonRegainsFocusAfterThePasswordDialog(t *testing.T) {
	const rowSwitch = "docker, Docker Containers"
	for _, button := range []string{"Update features", "Update Docker Containers"} {
		for _, tc := range []struct {
			name string
			err  error
			// failedCheck: the check after the update cannot answer.
			failedCheck bool
			gone        bool
		}{
			{name: "approved", gone: true},
			{name: "refused", err: &updex.NotPermittedError{}},
			{name: "failed", err: &updex.Error{Message: "the disk is full"}},
			{name: "check failed", failedCheck: true, gone: button == "Update features"},
		} {
			t.Run(button+"/"+tc.name, func(t *testing.T) {
				hold := make(chan struct{})
				fake := &fakeUpdex{features: snowFeatures(), checks: snowChecks(), hold: hold, updateErr: tc.err}
				if tc.err == nil {
					fake.results = []updex.FeatureUpdate{{Feature: "docker", Results: []updex.TransferUpdate{{Component: "docker", Downloaded: true, Linked: true}}}}
				}
				h := newFeaturesHarness(t, enabledFeatures(), false, fake)
				h.start(t)
				tt := ui.NewTester(h.view, 1360, 2000)
				t.Cleanup(tt.Close)

				if err := tt.Focus(button); err != nil {
					t.Fatal(err)
				}
				tt.Key(0, ui.KeyEnter)
				h.ui.RunUntil(t, func() bool { return h.fake.count("update") == 1 })
				tt.Frame()
				// MyGo keeps the focused element while the window has no
				// keyboard. The Tester's SetFocused drops it, so do not use it.
				tt.SetWindowActive(false)
				h.env.Changed() // The page is remade behind the dialog.
				tt.Frame()

				tt.SetWindowActive(true)
				tt.Frame()
				wantBusyButtonFocus(t, tt, button, true)
				tt.Key(0, ui.KeyEnter) // A second press starts nothing.

				h.fake.set(func(u *fakeUpdex) {
					switch {
					case tc.failedCheck:
						u.checkErr = errors.New("offline")
					case tc.gone:
						u.checks = snowChecks()[1:]
					}
				})
				close(hold)
				h.ui.settle(t)
				tt.Frame()
				tt.Frame()
				if n := h.fake.count("update"); n != 1 {
					t.Errorf("the update ran %d times, want once", n)
				}
				if !tc.gone {
					wantBusyButtonFocus(t, tt, button, false)
					return
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, button); ok {
					t.Fatalf("%q still shows", button)
				}
				switches := featureSwitches(tt, rowSwitch)
				if len(switches) != 2 || !switches[1].Focused {
					t.Errorf("the focus is not on the feature's row: %+v", switches)
				}
			})
		}
	}
}

func TestFinishedUpdateLeavesMovedFocusAlone(t *testing.T) {
	hold := make(chan struct{})
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), hold: hold})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 2000)
	t.Cleanup(tt.Close)
	if err := tt.Focus("Update Docker Containers"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	h.ui.RunUntil(t, func() bool { return h.fake.count("update") == 1 })
	if err := tt.Focus("Check for updates"); err != nil {
		t.Fatal(err)
	}
	h.fake.set(func(u *fakeUpdex) { u.checks = snowChecks()[1:] })
	close(hold)
	h.ui.settle(t)
	tt.Frame()
	wantBusyButtonFocus(t, tt, "Check for updates", false)
}
