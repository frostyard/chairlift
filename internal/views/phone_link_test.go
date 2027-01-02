package views

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/phonelink"
	"github.com/frostyard/frostui/frostuitest"
)

func phoneLinkTestPage(t *testing.T, dryRun, enabled bool) (*featuresView, *Env, *frostuitest.Loop) {
	t.Helper()
	loop := frostuitest.NewLoop()
	env := NewEnv(&config.Config{FeaturesPage: config.PageConfig{"features_group": {Enabled: enabled}}}, dryRun, loop.Post)
	store := NewStore(env)
	page, ok := store.Page(navigation.Features).(*featuresView)
	if !ok {
		t.Fatal("no Features page")
	}
	// None of these tests checks the logged-in session.
	page.phone.read, page.phone.set = nil, nil
	return page, env, loop
}

func TestPhoneLinkAsksOnlyToTurnOnAndKeepsKeyboardFocus(t *testing.T) {
	page, env, loop := phoneLinkTestPage(t, false, true)
	page.phone.state = phonelink.Off
	changes := make(chan bool, 2)
	page.phone.set = func(on bool) (phonelink.State, error) {
		changes <- on
		if on {
			return phonelink.On, nil
		}
		return phonelink.Off, nil
	}
	tt := ui.NewTester(pageView(env, page), 900, 640)
	switchNode := func() ui.AccessInfo {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleSwitch, phoneLinkLabel)
		if !ok {
			t.Fatal("phone link switch missing")
		}
		return n
	}
	for i := 0; i < 10 && !switchNode().Focused; i++ {
		tt.Key(0, ui.KeyTab)
	}
	if n := switchNode(); !n.Focused || n.Checked {
		t.Fatalf("phone switch not reachable with Tab or not off: %+v", n)
	}
	tt.Key(0, ui.KeySpace)
	if !env.Dialogs.Showing() || !tt.HasText(phoneLinkNetwork) || env.Jobs.Busy() {
		t.Fatalf("turn on did not wait for network consent: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if n := switchNode(); !n.Focused || n.Checked || env.Dialogs.Showing() || len(changes) != 0 {
		t.Fatalf("cancelling did not leave a focused, off switch: %+v", n)
	}
	tt.Key(0, ui.KeySpace)
	if err := tt.Click("Turn on"); err != nil {
		t.Fatal(err)
	}
	if job := env.Jobs.Current(); job == nil || !job.Unstoppable {
		t.Fatalf("phone change didn't stay in the queue: %+v", job)
	}
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if n := switchNode(); !n.Checked || !n.Focused || !tt.HasText(phoneLinkStatus(phonelink.On, false)) {
		t.Fatalf("confirmed turn on did not display the observed result: %+v, %v", n, tt.Texts())
	}
	tt.Key(0, ui.KeySpace)
	if env.Dialogs.Showing() || !env.Jobs.Busy() {
		t.Fatal("turning off did not go straight to the queue")
	}
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if n := switchNode(); n.Checked || n.Busy || !n.Focused {
		t.Fatalf("off result did not leave a focused, off switch: %+v", n)
	}
	if len(changes) != 2 || !<-changes || <-changes {
		t.Fatal("wanted exactly one on and one off request")
	}
}

func TestPhoneLinkRefreshesAfterFailedChange(t *testing.T) {
	page, env, loop := phoneLinkTestPage(t, false, true)
	page.phone.state = phonelink.Off
	page.phone.set = func(bool) (phonelink.State, error) {
		return phonelink.Off, errors.New("change could not be verified")
	}
	page.phone.read = func() (phonelink.State, error) { return phonelink.Off, nil }
	tt := ui.NewTester(pageView(env, page), 900, 640)
	page.phone.enqueue(true)
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() && page.phone.cancel == nil })
	tt.Frame()
	if !tt.HasText(phoneLinkFailure) {
		t.Fatalf("failure line disappeared with unchanged state: %v", tt.Texts())
	}

	page.phone.read = func() (phonelink.State, error) { return phonelink.On, nil }
	page.phone.refresh()
	loop.RunUntil(t, func() bool { return page.phone.cancel == nil })
	tt.Frame()
	n, ok := tt.AccessByRole(ui.RoleSwitch, phoneLinkLabel)
	if !ok || !n.Checked || tt.HasText(phoneLinkFailure) || !tt.HasText(phoneLinkStatus(phonelink.On, false)) {
		t.Fatalf("fresh state did not clear the failure line: %+v, %v", n, tt.Texts())
	}
}

func TestPhoneLinkRefreshRereadsAnExternalTileChange(t *testing.T) {
	page, env, loop := phoneLinkTestPage(t, false, true)
	page.phone.state = phonelink.On
	page.phone.read = func() (phonelink.State, error) { return phonelink.TileOff, nil }
	tt := ui.NewTester(pageView(env, page), 900, 640)
	page.phone.refresh()
	loop.RunUntil(t, func() bool { return page.phone.cancel == nil })
	tt.Frame()
	n, ok := tt.AccessByRole(ui.RoleSwitch, phoneLinkLabel)
	if !ok || n.Checked || !tt.HasText(phoneLinkStatus(phonelink.TileOff, false)) {
		t.Fatalf("reread did not show the tile's opt-out: %+v, %v", n, tt.Texts())
	}
}

func TestPhoneLinkBlockedAndUnavailableStatesHaveNoSwitch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state phonelink.State
		card  bool
	}{
		{"not shipped or no GNOME", phonelink.Unavailable, false},
		{"unknown", phonelink.Unknown, true},
		{"global control off", phonelink.ExtensionsOff, true},
		{"user installation", phonelink.OwnCopy, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, env, _ := phoneLinkTestPage(t, false, true)
			page.phone.state = tc.state
			tt := ui.NewTester(pageView(env, page), 900, 640)
			if _, ok := tt.AccessByRole(ui.RoleSwitch, phoneLinkLabel); ok || tt.HasText(phoneLinkTitle) != tc.card ||
				(tc.card && !tt.HasText(phoneLinkStatus(tc.state, false))) {
				t.Fatalf("wrong card or switch visibility: %v", tt.Texts())
			}
		})
	}
}

func TestPhoneLinkNamesTheGlobalSwitch(t *testing.T) {
	page, env, _ := phoneLinkTestPage(t, false, true)
	page.phone.state = phonelink.ExtensionsOff
	tt := ui.NewTester(pageView(env, page), 1040, 640)
	t.Cleanup(tt.Close)
	const note = "GNOME’s user extensions are off. Open Extension Manager and turn on Use Extensions to use the phone link."
	if !tt.HasExactText(note) {
		t.Fatalf("missing global switch directions: %v", tt.Texts())
	}
}

func TestPhoneLinkDoesNotReadOrChangeInRehearsalOrWhenDisabled(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		page, env, _ := phoneLinkTestPage(t, dryRun, dryRun)
		page.phone.state = phonelink.On
		page.phone.read = func() (phonelink.State, error) { panic("unexpected phone link read") }
		page.phone.set = func(bool) (phonelink.State, error) { panic("unexpected phone link change") }
		page.phone.refresh()
		page.phone.toggle(false)
		tt := ui.NewTester(pageView(env, page), 900, 640)
		if tt.HasText(phoneLinkTitle) || env.Jobs.Busy() || page.phone.cancel != nil {
			t.Fatalf("unavailable phone link was shown or touched (dry run %v)", dryRun)
		}
	}
}

func TestPhoneLinkWaitsForReadinessButTimesOut(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ready     bool
		transient error
	}{
		{name: "becomes ready", ready: true},
		{name: "never ready"},
		{name: "ready after a failed read", ready: true, transient: errors.New("read failed")},
		{name: "ready after a timed-out read", ready: true, transient: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var states []phonelink.State
				var done []bool
				observePhoneLink(t.Context(), func() (phonelink.State, error) {
					if tc.transient != nil && time.Since(start) == time.Second {
						time.Sleep(time.Second)
						return phonelink.Unknown, tc.transient
					}
					if tc.ready && time.Since(start) >= 3*time.Second {
						return phonelink.On, nil
					}
					return phonelink.Starting, nil
				}, phonelink.Off, time.Time{}, func(state phonelink.State, _ time.Time, _, final bool) {
					states = append(states, state)
					done = append(done, final)
				})
				want := []phonelink.State{phonelink.Starting, phonelink.Starting}
				elapsed := 15 * time.Second
				if tc.ready {
					want[1], elapsed = phonelink.On, 3*time.Second
				}
				if !reflect.DeepEqual(states, want) || !reflect.DeepEqual(done, []bool{false, true}) || time.Since(start) != elapsed {
					t.Fatalf("published %v (done %v) after %v", states, done, time.Since(start))
				}
			})
		})
	}
	page, env, loop := phoneLinkTestPage(t, false, true)
	page.phone.state, page.phone.waitingSince = phonelink.Starting, time.Now().Add(-phoneLinkWait)
	page.phone.set = func(on bool) (phonelink.State, error) {
		if on {
			t.Error("timeout recovery requested on instead of off")
		}
		return phonelink.Off, nil
	}
	tt := ui.NewTester(pageView(env, page), 900, 640)
	if n, ok := tt.AccessByRole(ui.RoleSwitch, phoneLinkLabel); !ok || n.Checked || !tt.HasText(phoneLinkStatus(phonelink.Starting, true)) {
		t.Fatalf("timed out phone link should not say on: %+v, %v", n, tt.Texts())
	}
	if err := tt.Click("Turn off"); err != nil {
		t.Fatal(err)
	}
	if env.Dialogs.Showing() || !env.Jobs.Busy() {
		t.Fatal("timeout recovery did not queue opt-out without a dialog")
	}
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if n, ok := tt.AccessByRole(ui.RoleSwitch, phoneLinkLabel); !ok || n.Checked || n.Busy {
		t.Fatalf("off switch not usable after timeout recovery: %+v", n)
	}
}

func TestSnapshotPhoneLink(t *testing.T) {
	updIcons(t)
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		for _, tc := range []struct {
			name  string
			state phonelink.State
		}{
			{"off", phonelink.Off}, {"starting", phonelink.Starting}, {"on", phonelink.On},
		} {
			t.Run(tc.name+"-"+theme.name, func(t *testing.T) {
				page, env, _ := phoneLinkTestPage(t, false, true)
				page.phone.state = tc.state
				tt := ui.NewTesterWith(pageView(env, page), 880, 440, ui.TesterOptions{Dark: theme.dark})
				n, ok := tt.AccessByRole(ui.RoleSwitch, phoneLinkLabel)
				if !ok || n.Checked != (tc.state == phonelink.On) || !tt.HasText(phoneLinkStatus(tc.state, false)) {
					t.Fatalf("wrong snapshot state: %+v, %v", n, tt.Texts())
				}
				snapshot(t, tt, "phone-link-"+tc.name+"-"+theme.name)
			})
		}
	}
}
