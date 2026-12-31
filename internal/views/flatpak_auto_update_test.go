package views

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/appautoupdate"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/flatpak"
)

func TestFlatpakAutoUpdateKeepsVerifiedSwitchState(t *testing.T) {
	env, loop := updEnv(t, false, "flatpak_updates_group")
	f := NewFlatpak(env)
	f.autoUpdate.read = func() (appautoupdate.State, error) { return appautoupdate.On, nil }
	release := make(chan struct{})
	f.autoUpdate.set = func(want bool) (appautoupdate.State, error) {
		<-release
		if want {
			return appautoupdate.Unknown, errors.New("unexpected request")
		}
		return appautoupdate.On, errors.New("mask failed")
	}
	p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{f.Source()} })
	f.refreshAutoUpdate()
	loop.RunUntil(t, func() bool { return !f.autoUpdate.reading })
	tt := ui.NewTester(pageView(env, p), 1100, 620)
	switchNode := func() ui.AccessInfo {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleSwitch, appAutoLabel)
		if !ok || !n.Checked {
			t.Fatalf("switch does not show the verified on state: %+v", n)
		}
		return n
	}
	n := switchNode()
	tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	if !env.Dialogs.Showing() || env.Jobs.Busy() {
		t.Fatal("switch did not ask before queuing the change")
	}
	if err := tt.Click("Turn off"); err != nil {
		t.Fatal(err)
	}
	job := env.Jobs.Current()
	if job == nil || !job.Unstoppable || !switchNode().Busy {
		t.Fatalf("switch or job not busy: %+v", job)
	}
	if tt.HasText("Update run") {
		t.Fatal("setting change appeared as an update run")
	}
	env.Jobs.CancelAll()
	if !env.Jobs.Busy() {
		t.Fatal("Stop released a change still running")
	}
	close(release)
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if switchNode().Busy || !tt.HasText(appAutoChangeError) {
		t.Fatal("failure did not restore the verified switch and display an error")
	}
}

func TestFlatpakAutoUpdateAbsentOrUnknownHasNoSwitch(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		state                     appautoupdate.State
		readErr, dryRun, disabled bool
	}{
		{name: "no timer", state: appautoupdate.Unavailable},
		{name: "unreadable", state: appautoupdate.Unknown, readErr: true},
		{name: "rehearsal has no read", dryRun: true},
		{name: "disabled group has no read", disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, loop := updEnv(t, tc.dryRun, "flatpak_updates_group")
			env.Config.UpdatesPage["flatpak_updates_group"] = config.GroupConfig{Enabled: !tc.disabled}
			f := NewFlatpak(env)
			called := make(chan struct{}, 1)
			f.autoUpdate.read = func() (appautoupdate.State, error) {
				called <- struct{}{}
				if tc.readErr {
					return tc.state, errors.New("cannot read")
				}
				return tc.state, nil
			}
			f.refreshAutoUpdate()
			wantRead := !tc.dryRun && !tc.disabled
			if f.autoUpdate.reading != wantRead {
				t.Fatal("incorrect read eligibility")
			}
			loop.RunUntil(t, func() bool { return !f.autoUpdate.reading })
			if read := len(called) != 0; read != wantRead {
				t.Fatalf("read called = %v", read)
			}
			p := newUpdatesPage(env, func() []UpdateSource {
				if src := f.Source(); src == nil || !src.Status().Available {
					return nil
				}
				return []UpdateSource{f.Source()}
			})
			tt := ui.NewTester(pageView(env, p), 1100, 620)
			if _, ok := tt.AccessByRole(ui.RoleSwitch, appAutoLabel); ok || tt.HasText(appAutoReadError) != tc.readErr {
				t.Fatalf("unexpected setting controls: %v", tt.Texts())
			}
		})
	}
}

func TestSnapshotFlatpakAutoUpdate(t *testing.T) {
	updIcons(t)
	for _, tc := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		env, _ := updEnv(t, false, "flatpak_updates_group")
		f := NewFlatpak(env)
		f.updatesChecked = time.Now()
		f.tool = fpToolPresent
		f.updates = []flatpak.UpdateInfo{{Name: "Firefox", ApplicationID: "org.mozilla.firefox",
			NewVersion: "146.0.2", Branch: "stable", Installation: "user"}}
		f.autoUpdate.state = appautoupdate.On
		p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{f.Source()} })
		tt := ui.NewTesterWith(pageView(env, p), 1040, 520, ui.TesterOptions{Dark: tc.dark})
		if n, ok := tt.AccessByRole(ui.RoleSwitch, appAutoLabel); !ok || !n.Checked {
			t.Fatal("snapshot has no on switch")
		}
		snapshot(t, tt, "updates-app-auto-update-"+tc.name)
	}
}

func TestFlatpakAutoUpdateCancelThenShowNewSetting(t *testing.T) {
	env, loop := updEnv(t, false, "flatpak_updates_group")
	f := NewFlatpak(env)
	f.autoUpdate.state = appautoupdate.Off
	requests := make(chan bool, 1)
	f.autoUpdate.set = func(want bool) (appautoupdate.State, error) {
		requests <- want
		return appautoupdate.On, nil
	}
	p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{f.Source()} })
	tt := ui.NewTester(pageView(env, p), 1100, 620)
	clickSwitch := func() {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleSwitch, appAutoLabel)
		if !ok || n.Checked {
			t.Fatalf("expected the verified off switch, got %+v", n)
		}
		tt.ClickAt(ui.Point{X: n.Bounds.X + n.Bounds.W/2, Y: n.Bounds.Y + n.Bounds.H/2})
	}
	clickSwitch()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if n, ok := tt.AccessByRole(ui.RoleSwitch, appAutoLabel); !ok || !n.Focused || n.Busy || env.Jobs.Busy() {
		t.Fatalf("cancel did not return focus to the available switch: %+v", n)
	}
	clickSwitch()
	if err := tt.Click("Turn on"); err != nil {
		t.Fatal(err)
	}
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if len(requests) != 1 || !<-requests {
		t.Fatal("expected exactly one confirmed turn-on request")
	}
	if n, ok := tt.AccessByRole(ui.RoleSwitch, appAutoLabel); !ok || !n.Checked || n.Busy {
		t.Fatalf("switch did not publish the verified on state: %+v", n)
	}
}
