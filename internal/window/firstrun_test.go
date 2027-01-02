package window

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/reporting"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

// firstRunApps is a list in first-setup's shape: Chromium starts off,
// every other app on.
const firstRunApps = `{
	"browsers": [{"name": "Firefox", "id": "org.mozilla.firefox"}, {"name": "Chromium", "id": "org.chromium.Chromium", "active": false}],
	"utilities": [{"name": "Flatseal", "id": "com.github.tchx84.Flatseal"}, {"name": "Extension Manager", "id": "com.mattjakeman.ExtensionManager"}],
	"office": [{"name": "LibreOffice", "id": "org.libreoffice.LibreOffice"}]
}`

// frOptions are what a first-run fixture starts with.
type frOptions struct {
	online    bool
	apps      bool
	appsJSON  string
	listApps  func(context.Context, bool) ([]flatpak.Application, error)
	settings  bool
	reporting bool
	consent   reporting.Consent
	cfgErr    *config.LoadError
	pathsErr  error
	dark      bool
	// gated makes each action wait for a token on frFixture.gate.
	gated bool
	// fail maps an app ID ("" for the Flathub remote) to its error.
	fail map[string]error
	// saveErr makes the consent save fail.
	saveErr error
}

// frFixture drives a FirstRun with fakes for every side effect: the dial,
// the color-scheme writer, the window appearance, the settings launcher,
// the Flatpak runner, the consent save, the quit, and markers under
// t.TempDir(). post queues the UI-thread functions; the test goroutine
// runs them (settle), as the window's Update would.
type frFixture struct {
	t     *testing.T
	fr    *FirstRun
	tt    *ui.Tester
	loop  *frostuitest.Loop
	paths firstrun.Paths

	online atomic.Bool
	gate   chan struct{}

	mu      sync.Mutex
	ran     []firstrun.Action
	written []firstrun.ColorScheme

	// UI thread only.
	appearance  []firstrun.ColorScheme
	launched    []firstrun.SettingsPanel
	consentPath string
	quits       int
}

func newFRFixture(t *testing.T, o frOptions) *frFixture {
	t.Helper()
	frostui.SetIcons(frostui.NewIcons(map[string][]byte{"org.frostyard.ChairLift-symbolic": LogoSVG()}))
	dir := t.TempDir()
	f := &frFixture{t: t, loop: frostuitest.NewLoop()}
	f.online.Store(o.online)
	if o.gated {
		f.gate = make(chan struct{})
	}
	paths, err := firstrun.ResolvePaths(func(key string) string {
		if key == "XDG_CONFIG_HOME" {
			return filepath.Join(dir, "config")
		}
		return ""
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	f.paths = paths
	var apps *firstrun.AppList
	if o.apps || o.appsJSON != "" {
		data := o.appsJSON
		if data == "" {
			data = firstRunApps
		}
		apps, err = firstrun.ParseApps([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
	}
	f.consentPath = filepath.Join(dir, "state", "chairlift", "reporting.json")
	save := reporting.SaveConsent
	if o.saveErr != nil {
		save = func(string, reporting.Consent) error { return o.saveErr }
	}
	f.fr = newFirstRun(f.loop.Post, firstRunDeps{
		cfgErr:      o.cfgErr,
		apps:        apps,
		listApps:    o.listApps,
		paths:       paths,
		pathsErr:    o.pathsErr,
		name:        "Ada Lovelace",
		settings:    o.settings,
		reportingOn: o.reporting,
		consent:     o.consent,
		consentPath: f.consentPath,
		scheme: firstrun.NewSchemeWriter(func(s firstrun.ColorScheme) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.written = append(f.written, s)
			return nil
		}),
		dial: func(context.Context, string, string) (net.Conn, error) {
			if !f.online.Load() {
				return nil, errors.New("network is unreachable")
			}
			client, server := net.Pipe()
			_ = server.Close()
			return client, nil
		},
		run: func(a firstrun.Action) error {
			f.mu.Lock()
			f.ran = append(f.ran, a)
			f.mu.Unlock()
			if f.gate != nil {
				<-f.gate
			}
			if a.Kind == firstrun.ActionAddFlathub {
				return o.fail[""]
			}
			return o.fail[a.App.ID]
		},
		launch: func(p firstrun.SettingsPanel) error {
			f.launched = append(f.launched, p)
			return nil
		},
		setAppearance: func(s firstrun.ColorScheme) { f.appearance = append(f.appearance, s) },
		saveConsent:   save,
		now:           func() time.Time { return time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC) },
		quit:          func() { f.quits++ },
	})
	f.tt = ui.NewTesterWith(f.fr.View, 760, 680, ui.TesterOptions{Dark: o.dark})
	return f
}

// settle runs the posted UI-thread functions until cond holds, then draws
// a frame.
func (f *frFixture) settle(what string, cond func() bool) {
	f.t.Helper()
	f.t.Logf("waiting for %s", what)
	f.loop.RunUntil(f.t, cond)
	f.tt.Frame()
}

func (f *frFixture) step() firstrun.Step { return f.fr.flow.Current() }

func (f *frFixture) click(label string) {
	f.t.Helper()
	if err := f.tt.Click(label); err != nil {
		f.t.Fatalf("click %q: %v; texts %q", label, err, f.tt.Texts())
	}
}

// clickRole clicks the element of role r named name at its center: a
// switch whose label is also a visible text.
func (f *frFixture) clickRole(r ui.AccessRole, name string) {
	f.t.Helper()
	info, ok := f.tt.AccessByRole(r, name)
	if !ok {
		f.t.Fatalf("no %v named %q; texts %q", r, name, f.tt.Texts())
	}
	f.tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
}

func (f *frFixture) wantStep(want firstrun.Step) {
	f.t.Helper()
	if got := f.step(); got != want {
		f.t.Fatalf("step = %s, want %s", got, want)
	}
}

func (f *frFixture) wantText(texts ...string) {
	f.t.Helper()
	for _, text := range texts {
		if !f.tt.HasText(text) {
			f.t.Errorf("missing %q in %q", text, f.tt.Texts())
		}
	}
}

func (f *frFixture) nextDisabled() bool {
	f.t.Helper()
	info, ok := f.tt.AccessByRole(ui.RoleButton, i18n.T(i18n.MsgNext))
	if !ok {
		f.t.Fatalf("no Next button; texts %q", f.tt.Texts())
	}
	return info.Disabled
}

// toConnectivity starts and waits for the connectivity check's result.
func (f *frFixture) toConnectivity() {
	f.t.Helper()
	f.click(i18n.T(i18n.MsgStart))
	f.wantStep(firstrun.StepConnectivity)
	f.settle("the connectivity check", func() bool { return f.fr.flow.Connectivity() != firstrun.ConnChecking })
}

// toDone walks from the current step to Done and waits for the Progress
// worker.
func (f *frFixture) toDone() {
	f.t.Helper()
	for f.step() != firstrun.StepProgress && f.step() != firstrun.StepDone {
		if _, ok := f.tt.AccessByRole(ui.RoleButton, i18n.T(i18n.MsgInstall)); f.step() == firstrun.StepApps && ok {
			f.click(i18n.T(i18n.MsgInstall))
		} else {
			f.click(i18n.T(i18n.MsgNext))
		}
	}
	f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
}

func (f *frFixture) ranActions() []firstrun.Action {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]firstrun.Action(nil), f.ran...)
}

func setFirstRunDryRun(t *testing.T) {
	t.Helper()
	firstrun.SetDryRun(true)
	t.Cleanup(func() { firstrun.SetDryRun(false) })
}

func TestFirstRunWelcomeReachesScreenReaderAfterFirstFrame(t *testing.T) {
	f := newFRFixture(t, frOptions{})
	f.tt.UseScreenReader()
	f.tt.Frame()
	want := "Welcome, Ada Lovelace\n" + i18n.T(i18n.MsgWelcomeDesc)
	start, ok := f.tt.AccessByRole(ui.RoleButton, i18n.T(i18n.MsgStart))
	if !ok || !start.Focused || start.Description != want {
		t.Errorf("focused Start introduction after screen reader attaches: found=%v focused=%v description=%q, want %q", ok, start.Focused, start.Description, want)
	}
	wantAnnouncements(t, f.tt)
}

func TestFirstRunStartMovesKeyboardFocusIntoConnectivity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		online bool
	}{{"online", true}, {"offline", false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFRFixture(t, frOptions{online: tc.online})
			f.tt.UseScreenReader()
			f.tt.Key(0, ui.KeyEnter)
			f.wantStep(firstrun.StepConnectivity)
			wantFocused(t, f.tt, ui.RoleButton, i18n.T(i18n.MsgBack))
			f.settle("the connectivity check", func() bool { return f.fr.flow.Connectivity() != firstrun.ConnChecking })
			// AccessByRole checks the accessible name a screen reader reads.
			next := wantFocused(t, f.tt, ui.RoleButton, i18n.T(i18n.MsgNext))
			if next.Disabled {
				t.Fatal("Next is disabled after the connectivity check")
			}
			f.tt.Key(0, ui.KeyEnter)
			f.wantStep(firstrun.StepStyle)
		})
	}
}

func TestFirstRunConnectivityResultKeepsFocusTheUserMoved(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, cfgErr: &config.LoadError{
		Path: "/etc/chairlift/config.yml", Kind: config.KindRead, Detail: "permission denied",
	}})
	f.click(i18n.T(i18n.MsgStart))
	wantFocused(t, f.tt, ui.RoleButton, i18n.T(i18n.MsgBack))
	close := i18n.T(i18n.MsgClose)
	if err := f.tt.Focus(close); err != nil {
		t.Fatal(err)
	}
	f.settle("the connectivity check", func() bool { return f.fr.flow.Connectivity() != firstrun.ConnChecking })
	wantFocused(t, f.tt, ui.RoleButton, close)
}

func TestFirstRunConnectivityRetryKeepsFocusTheUserMoved(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false})
	f.toConnectivity()
	retry := i18n.T(i18n.MsgCheckAgain)
	if err := f.tt.Focus(retry); err != nil {
		t.Fatal(err)
	}
	f.online.Store(true)
	f.tt.Key(0, ui.KeyEnter)
	wantFocused(t, f.tt, ui.RoleButton, retry)
	back := i18n.T(i18n.MsgBack)
	if err := f.tt.Focus(back); err != nil {
		t.Fatal(err)
	}
	f.settle("the online retry", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
	wantFocused(t, f.tt, ui.RoleButton, back)
}

func TestFirstRunAppsEntryKeepsPrimaryFocus(t *testing.T) {
	for _, step := range []firstrun.Step{firstrun.StepStyle, firstrun.StepReporting} {
		t.Run(step.String(), func(t *testing.T) {
			f := newFRFixture(t, frOptions{online: true, apps: true, reporting: step == firstrun.StepReporting})
			f.toConnectivity()
			next := i18n.T(i18n.MsgNext)
			f.click(next)
			if step == firstrun.StepReporting {
				f.click(next)
			}
			f.wantStep(step)
			if err := f.tt.Focus(next); err != nil {
				t.Fatal(err)
			}
			wantFocused(t, f.tt, ui.RoleButton, next)
			f.tt.Key(0, ui.KeyEnter)
			f.wantStep(firstrun.StepApps)
			wantFocused(t, f.tt, ui.RoleButton, i18n.T(i18n.MsgInstall))
		})
	}
}

func TestFirstRunAnnouncesEachStepAfterWelcome(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true, reporting: true})
	f.tt.UseScreenReader()
	f.toConnectivity()
	wantAnnouncements(t, f.tt,
		i18n.T(i18n.MsgCheckingConnection)+"\n"+i18n.T(i18n.MsgCheckingDesc),
		i18n.T(i18n.MsgConnectionAvailable)+"\n"+i18n.T(i18n.MsgConnectionDesc))
	f.click(i18n.T(i18n.MsgNext))
	wantAnnouncements(t, f.tt, i18n.T(i18n.MsgColorScheme)+"\n"+i18n.T(i18n.MsgColorSchemeDesc))
	f.click(i18n.T(i18n.MsgNext))
	wantAnnouncements(t, f.tt, "Problem Reports\nSnow Manager can send problem reports to frostyard so that problems get fixed. "+
		"Nothing is sent until you turn this on, and you can change it at any time on the Problems page.")
	f.click(i18n.T(i18n.MsgBack))
	wantAnnouncements(t, f.tt, i18n.T(i18n.MsgColorScheme)+"\n"+i18n.T(i18n.MsgColorSchemeDesc))
	f.fr.changed()
	f.tt.Frame()
	wantAnnouncements(t, f.tt)
	f.click(i18n.T(i18n.MsgNext))
	f.tt.Announcements()
	f.click(i18n.T(i18n.MsgNext))
	wantAnnouncements(t, f.tt, i18n.T(i18n.MsgApplications)+"\n"+i18n.T(i18n.MsgApplicationsDesc)+"\n"+i18n.T(i18n.MsgSelectApps))
	for _, category := range f.fr.apps.Categories {
		f.clickRole(ui.RoleSwitch, i18n.T(category.Title))
	}
	f.click(i18n.T(i18n.MsgNext))
	wantAnnouncements(t, f.tt, i18n.T(i18n.MsgProgress)+"\n"+i18n.T(i18n.MsgProgressDesc))
	f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
	wantAnnouncements(t, f.tt, i18n.T(i18n.MsgFinished)+"\n"+i18n.T(i18n.MsgFinishedDesc))
}

func TestFirstRunAnnouncesInstallProgressAndFailure(t *testing.T) {
	f := newFRFixture(t, frOptions{
		online: true, apps: true,
		fail: map[string]error{
			"":                    errors.New("raw remote error must not be spoken"),
			"org.mozilla.firefox": errors.New("raw install log must not be spoken"),
		},
	})
	f.tt.UseScreenReader()
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
	f.tt.Announcements()

	f.toDone()
	wantAnnouncements(t, f.tt,
		"Progress\n"+i18n.T(i18n.MsgProgressDesc),
		"Setting up Flathub", "Setup failed: Setting up Flathub", "Installing Firefox", "Could not install Firefox.",
		"Installing Flatseal", "Installing Extension Manager", "Installing LibreOffice",
		"Finished!\n"+i18n.T(i18n.MsgStarterIncomplete)+"\n"+i18n.T(i18n.MsgStarterIncompleteNote))
}

func TestFirstRunAnnouncesOfflineConnectivity(t *testing.T) {
	f := newFRFixture(t, frOptions{apps: true})
	f.tt.UseScreenReader()
	wantAnnouncements(t, f.tt)
	f.toConnectivity()
	wantAnnouncements(t, f.tt,
		i18n.T(i18n.MsgCheckingConnection)+"\n"+i18n.T(i18n.MsgCheckingDesc),
		i18n.T(i18n.MsgNoInternet)+"\n"+i18n.T(i18n.MsgOfflineDesc))
}

func TestFirstRunWalksTheStepsForwardAndBack(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true})
	f.wantStep(firstrun.StepWelcome)
	f.wantText(i18n.Format(i18n.T(i18n.MsgHello), "Ada Lovelace"), i18n.T(i18n.MsgWelcomeDesc), i18n.T(i18n.MsgStart))
	if f.tt.HasText(i18n.T(i18n.MsgNext)) || f.tt.HasText(i18n.T(i18n.MsgBack)) {
		t.Errorf("Welcome shows Back or Next: %q", f.tt.Texts())
	}

	f.click(i18n.T(i18n.MsgStart))
	f.wantStep(firstrun.StepConnectivity)
	f.wantText(i18n.T(i18n.MsgCheckingConnection))
	if !f.nextDisabled() {
		t.Error("Next is enabled while the connectivity check runs")
	}
	f.settle("online", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
	f.wantText(i18n.T(i18n.MsgConnectionAvailable), i18n.T(i18n.MsgBack))
	if f.nextDisabled() {
		t.Error("Next is disabled after the check")
	}

	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepStyle)
	f.click(i18n.T(i18n.MsgBack))
	f.wantStep(firstrun.StepConnectivity)
	f.settle("online after Back", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
	f.wantText(i18n.T(i18n.MsgApplications), i18n.T(i18n.MsgSelectApps), "Firefox", "org.mozilla.firefox")
	f.click(i18n.T(i18n.MsgBack))
	f.wantStep(firstrun.StepStyle)
	f.click(i18n.T(i18n.MsgBack))
	f.click(i18n.T(i18n.MsgBack))
	f.wantStep(firstrun.StepWelcome)
	if f.tt.HasText(i18n.T(i18n.MsgBack)) {
		t.Error("Welcome shows Back")
	}
}

func TestFirstRunRechecksConnectivityOnEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFRFixture(t, frOptions{online: true, apps: true})
		f.wantStep(firstrun.StepWelcome)
		// Leave Welcome open long enough for any initial check to finish,
		// then lose connectivity before pressing Start.
		synctest.Wait()
		f.loop.Flush()
		f.online.Store(false)
		f.click(i18n.T(i18n.MsgStart))
		f.wantStep(firstrun.StepConnectivity)
		if f.tt.HasText(i18n.T(i18n.MsgConnectionAvailable)) || !f.nextDisabled() {
			t.Fatalf("Start showed stale connectivity: %q", f.tt.Texts())
		}
		f.wantText(i18n.T(i18n.MsgCheckingConnection))
		f.settle("offline after Start", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOffline })
		f.wantText(i18n.T(i18n.MsgNoInternet), i18n.T(i18n.MsgOfflineDesc), i18n.T(i18n.MsgCheckAgain))
		f.click(i18n.T(i18n.MsgNext))
		f.wantStep(firstrun.StepStyle)

		// Back into Connectivity must recheck too, and allow the Apps step
		// again when the network is restored.
		f.online.Store(true)
		f.click(i18n.T(i18n.MsgBack))
		f.wantStep(firstrun.StepConnectivity)
		f.wantText(i18n.T(i18n.MsgCheckingConnection))
		f.settle("online after Back", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
		f.wantText(i18n.T(i18n.MsgConnectionAvailable))
		f.click(i18n.T(i18n.MsgNext))
		f.click(i18n.T(i18n.MsgNext))
		f.wantStep(firstrun.StepApps)
	})
}

func TestFirstRunIgnoresAnAbandonedConnectivityResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFRFixture(t, frOptions{online: true})
		synctest.Wait()
		if f.loop.Pending() != 0 {
			t.Fatal("Welcome started a connectivity check before Start")
		}
		f.click(i18n.T(i18n.MsgStart))
		synctest.Wait()
		if f.loop.Pending() != 1 {
			t.Fatal("expected the first check's result to be queued")
		}
		f.click(i18n.T(i18n.MsgBack))
		f.wantStep(firstrun.StepWelcome)

		f.online.Store(false)
		// Observe the state after the first check posts but before the second
		// check's post is applied. The old result must not enable Next.
		f.loop.Post(func() {
			if f.fr.flow.Connectivity() != firstrun.ConnChecking || f.fr.flow.CanNext() {
				t.Error("abandoned check replaced the new visit's pending state")
			}
		})
		f.click(i18n.T(i18n.MsgStart))
		f.settle("the new visit's offline result", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOffline })
		f.wantText(i18n.T(i18n.MsgNoInternet))
	})
}

func TestFirstRunWelcomeOpensAccessibilityOnlyWithSettings(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, settings: true})
	f.click(i18n.T(i18n.MsgAccessibility))
	if !slices.Equal(f.launched, []firstrun.SettingsPanel{firstrun.PanelAccessibility}) {
		t.Errorf("launched %v, want the accessibility panel", f.launched)
	}

	f = newFRFixture(t, frOptions{online: true})
	if f.tt.HasText(i18n.T(i18n.MsgAccessibility)) {
		t.Error("Accessibility shows without gnome-control-center")
	}
}

func TestFirstRunOfflineOffersRetryAndSettings(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, apps: true, settings: true})
	f.toConnectivity()
	f.wantText(i18n.T(i18n.MsgNoInternet), i18n.T(i18n.MsgOfflineDesc), i18n.T(i18n.MsgCheckAgain), i18n.T(i18n.MsgOpenSettings))
	if f.nextDisabled() {
		t.Error("offline users cannot go on")
	}
	f.click(i18n.T(i18n.MsgOpenSettings))
	if !slices.Equal(f.launched, []firstrun.SettingsPanel{firstrun.PanelWifi}) {
		t.Errorf("launched %v, want the wifi panel", f.launched)
	}

	retry := i18n.T(i18n.MsgCheckAgain)
	if err := f.tt.Focus(retry); err != nil {
		t.Fatal(err)
	}
	f.tt.Key(0, ui.KeyEnter)
	if got := wantFocused(t, f.tt, ui.RoleButton, retry); !got.Busy || got.Disabled {
		t.Fatal("Check Again should remain a busy, focusable button")
	}
	f.settle("offline retry", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOffline })
	if got, ok := f.tt.AccessByRole(ui.RoleButton, retry); !ok || got.Busy {
		t.Fatal("Check Again is still busy after the retry returned")
	}
	wantFocused(t, f.tt, ui.RoleButton, i18n.T(i18n.MsgNext))

	f.online.Store(true)
	if err := f.tt.Focus(retry); err != nil {
		t.Fatal(err)
	}
	f.tt.Key(0, ui.KeyEnter)
	if f.fr.flow.Connectivity() != firstrun.ConnChecking || !f.nextDisabled() {
		t.Error("Check Again does not start a check that holds Next")
	}
	f.settle("online", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
	wantFocused(t, f.tt, ui.RoleButton, i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
}

func TestFirstRunOfflineSkipsAppsAndRunsNoAction(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, apps: true})
	f.toConnectivity()
	if f.tt.HasText(i18n.T(i18n.MsgOpenSettings)) {
		t.Error("Open Settings shows without gnome-control-center")
	}
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepStyle)
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepProgress)
	f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
	if ran := f.ranActions(); len(ran) != 0 {
		t.Errorf("offline run ran %v", ran)
	}
}

func TestFirstRunThunderbirdOffer(t *testing.T) {
	const oldID = "org.mozilla.Thunderbird"
	const newID = "org.mozilla.thunderbird_esr"
	for _, tc := range []struct {
		name, listed, installed        string
		user, listFails, offer, hidden bool
	}{
		{name: "legacy user install", listed: newID, installed: oldID, user: true},
		{name: "legacy system install", listed: newID, installed: oldID},
		{name: "current system install", listed: newID, installed: newID},
		{name: "legacy user install despite system failure", listed: newID, installed: oldID, user: true, listFails: true},
		{name: "current user install with old image list", listed: oldID, installed: newID, user: true},
		{name: "fresh install", listed: newID, offer: true},
		{name: "unreadable scope", listed: newID, listFails: true, hidden: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			appsJSON := `{"office":[{"name":"Thunderbird","id":"` + tc.listed + `"},{"name":"LibreOffice","id":"org.libreoffice.LibreOffice"}]}`
			f := newFRFixture(t, frOptions{
				online: true, appsJSON: appsJSON,
				listApps: func(ctx context.Context, user bool) ([]flatpak.Application, error) {
					if _, ok := ctx.Deadline(); !ok {
						t.Error("inventory read has no deadline")
					}
					if tc.listFails && !user {
						return nil, errors.New("system inventory failed")
					}
					var apps []flatpak.Application
					if tc.installed != "" && user == tc.user {
						apps = append(apps, flatpak.Application{ApplicationID: tc.installed})
					}
					return apps, nil
				},
			})
			f.toConnectivity()
			f.click(i18n.T(i18n.MsgNext))
			f.wantStep(firstrun.StepStyle)
			f.click(i18n.T(i18n.MsgNext))
			f.wantStep(firstrun.StepApps)
			if tc.hidden {
				f.wantText("LibreOffice")
				if f.tt.HasText("Thunderbird") {
					t.Error("unreadable inventory still offers Thunderbird")
				}
			} else {
				f.wantText("Thunderbird", "LibreOffice")
			}
			if tc.offer {
				if info, ok := f.tt.AccessByRole(ui.RoleSwitch, "Thunderbird"); !ok || !info.Checked {
					t.Errorf("fresh Thunderbird has no enabled switch: %+v", info)
				}
				if _, ok := f.tt.AccessByRole(ui.RoleSwitch, i18n.T(i18n.MsgAlreadyInstalled)); ok {
					t.Error("fresh Thunderbird is marked as installed")
				}
			} else if !tc.hidden {
				if _, ok := f.tt.AccessByRole(ui.RoleSwitch, "Thunderbird"); ok {
					t.Error("installed Thunderbird still has a switch")
				}
				if !f.tt.HasText(i18n.T(i18n.MsgAlreadyInstalled)) {
					t.Error("installed Thunderbird is not marked as already installed")
				}
			}

			f.click(i18n.T(i18n.MsgInstall))
			f.wantStep(firstrun.StepProgress)
			f.settle("Progress completion", f.fr.flow.ProgressFinished)
			var ids []string
			for _, a := range f.ranActions() {
				if a.Kind == firstrun.ActionInstall {
					if a.System {
						t.Error("wizard selected a system install")
					}
					ids = append(ids, a.App.ID)
				}
			}
			want := []string{}
			if tc.offer {
				want = append(want, tc.listed)
			}
			want = append(want, "org.libreoffice.LibreOffice")
			if !slices.Equal(ids, want) {
				t.Errorf("installed IDs = %v, want %v", ids, want)
			}
		})
	}
}

func TestFirstRunDryRunUnreadableInventoryHidesThunderbird(t *testing.T) {
	setFirstRunDryRun(t)
	flatpak.SetDryRun(true)
	t.Cleanup(func() { flatpak.SetDryRun(false) })

	f := newFRFixture(t, frOptions{
		online:   true,
		appsJSON: firstRunThunderbirdApps,
		listApps: flatpak.ListApplicationsContext,
	})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
	f.wantText("LibreOffice")
	if f.tt.HasText("Thunderbird") {
		t.Error("dry-run unreadable inventory still offers Thunderbird")
	}
	if _, ok := f.tt.AccessByRole(ui.RoleSwitch, "Thunderbird"); ok {
		t.Error("dry-run unreadable inventory has a Thunderbird switch")
	}
}

func TestFirstRunUnreadableInventoryDropsEmptyCategory(t *testing.T) {
	f := newFRFixture(t, frOptions{
		online: true,
		appsJSON: `{
			"browsers":[
				{"name":"Firefox","id":"org.mozilla.firefox"},
				{"name":"Chromium","id":"org.chromium.Chromium","active":false},
				{"name":"Thunderbird","id":"org.mozilla.thunderbird_esr"}
			],
			"mail-only":[{"name":"Thunderbird","id":"org.mozilla.Thunderbird"}]
		}`,
		listApps: func(_ context.Context, user bool) ([]flatpak.Application, error) {
			if user {
				return nil, errors.New("user inventory failed")
			}
			return []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, nil
		},
	})
	f.toConnectivity()
	f.click("Next")
	f.click("Next")
	f.wantStep(firstrun.StepApps)
	f.wantText("Firefox", "Chromium", i18n.T(i18n.MsgAlreadyInstalled))
	for _, hidden := range []string{"mail-only", "Thunderbird"} {
		if f.tt.HasText(hidden) {
			t.Errorf("unreadable inventory still shows %q", hidden)
		}
	}
	if info, ok := f.tt.AccessByRole(ui.RoleSwitch, "Chromium"); !ok || info.Checked {
		t.Errorf("non-default Chromium switch = %+v, want visible and off", info)
	}
}

func TestFirstRunSkipsAppsWhenOnlyOfferIsHidden(t *testing.T) {
	for _, name := range []string{"unreadable live inventory", "dry run"} {
		t.Run(name, func(t *testing.T) {
			list := func(context.Context, bool) ([]flatpak.Application, error) {
				return nil, errors.New("inventory failed")
			}
			if name == "dry run" {
				setFirstRunDryRun(t)
				flatpak.SetDryRun(true)
				t.Cleanup(func() { flatpak.SetDryRun(false) })
				list = flatpak.ListApplicationsContext
			}
			f := newFRFixture(t, frOptions{
				online: true, listApps: list,
				appsJSON: `{"office":[{"name":"Thunderbird","id":"org.mozilla.thunderbird_esr"}]}`,
			})
			f.toConnectivity()
			f.click("Next")
			f.wantStep(firstrun.StepStyle)
			f.click("Next")
			f.wantStep(firstrun.StepProgress)
			f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
			if ran := f.ranActions(); len(ran) != 0 {
				t.Errorf("hidden-only list ran %v, want no action", ran)
			}
		})
	}
}

const firstRunThunderbirdApps = `{"office":[
	{"name":"Thunderbird","id":"org.mozilla.thunderbird_esr"},
	{"name":"LibreOffice","id":"org.libreoffice.LibreOffice"}
]}`

func TestFirstRunConnectivityRecheckKeepsAppChoices(t *testing.T) {
	var inventoryUnavailable atomic.Bool
	f := newFRFixture(t, frOptions{
		online: true, appsJSON: firstRunThunderbirdApps,
		listApps: func(context.Context, bool) ([]flatpak.Application, error) {
			if inventoryUnavailable.Load() {
				return nil, errors.New("Flatpak inventory unavailable")
			}
			return nil, nil
		},
	})
	f.toConnectivity()
	next, back := i18n.T(i18n.MsgNext), i18n.T(i18n.MsgBack)
	f.click(next)
	f.click(next)
	f.wantStep(firstrun.StepApps)
	f.wantText("Thunderbird")
	f.clickRole(ui.RoleSwitch, "LibreOffice")
	if f.appSwitchOn("LibreOffice") {
		t.Fatal("LibreOffice did not turn off")
	}

	// A fresh network check must not redo the inventory and reset the
	// choices just because the inventory would now fail.
	inventoryUnavailable.Store(true)
	f.click(back) // Style
	f.click(back) // Connectivity
	f.wantStep(firstrun.StepConnectivity)
	f.wantText(i18n.T(i18n.MsgCheckingConnection))
	f.settle("online after Back", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
	f.click(next)
	f.click(next)
	f.wantStep(firstrun.StepApps)
	f.wantText("Thunderbird")
	if f.appSwitchOn("LibreOffice") {
		t.Error("rechecking connectivity turned LibreOffice back on")
	}
}

func TestFirstRunOfflineRetryMarksInstalledThunderbird(t *testing.T) {
	f := newFRFixture(t, frOptions{
		appsJSON: firstRunThunderbirdApps,
		listApps: func(_ context.Context, user bool) ([]flatpak.Application, error) {
			if !user {
				return []flatpak.Application{{ApplicationID: "org.mozilla.Thunderbird"}}, nil
			}
			return nil, nil
		},
	})
	f.retryOnlineToApps()
	f.wantText("Thunderbird", "LibreOffice", i18n.T(i18n.MsgAlreadyInstalled))
	if _, ok := f.tt.AccessByRole(ui.RoleSwitch, "Thunderbird"); ok {
		t.Error("retrying online offered a switch for installed Thunderbird")
	}
}

func TestFirstRunInstalledSuggestionsSkipActions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		installedUser bool
		systemErr     error
		userErr       error
	}{
		{name: "Firefox installed system wide"},
		{name: "Firefox installed for this account", installedUser: true},
		{name: "positive in user despite system failure", installedUser: true, systemErr: errors.New("system unreadable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFRFixture(t, frOptions{
				online: true, apps: true,
				listApps: func(ctx context.Context, user bool) ([]flatpak.Application, error) {
					if _, ok := ctx.Deadline(); !ok {
						t.Error("inventory read has no deadline")
					}
					if user {
						if tc.userErr != nil {
							return nil, tc.userErr
						}
						if tc.installedUser {
							return []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, nil
						}
						return nil, nil
					}
					if tc.systemErr != nil {
						return nil, tc.systemErr
					}
					if !tc.installedUser {
						return []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, nil
					}
					return nil, nil
				},
			})
			f.toConnectivity()
			f.click(i18n.T(i18n.MsgNext))
			f.click(i18n.T(i18n.MsgNext))
			f.wantStep(firstrun.StepApps)
			f.wantText("Firefox", i18n.T(i18n.MsgAlreadyInstalled))
			if _, ok := f.tt.AccessByRole(ui.RoleSwitch, "Firefox"); ok {
				t.Error("installed Firefox still has a switch")
			}
			if !f.tt.HasExactText("3 apps selected") {
				t.Errorf("installed Firefox changed the selected count: %q", f.tt.Texts())
			}

			f.click(i18n.T(i18n.MsgInstall))
			f.wantStep(firstrun.StepProgress)
			f.settle("Progress completion", f.fr.flow.ProgressFinished)
			var ids []string
			for _, a := range f.ranActions() {
				if a.Kind == firstrun.ActionInstall {
					ids = append(ids, a.App.ID)
				}
			}
			want := []string{"com.github.tchx84.Flatseal", "com.mattjakeman.ExtensionManager", "org.libreoffice.LibreOffice"}
			if !slices.Equal(ids, want) {
				t.Errorf("installed IDs = %v, want %v", ids, want)
			}
			if slices.Contains(ids, "org.mozilla.firefox") {
				t.Error("Firefox was installed again")
			}
		})
	}
}

func TestFirstRunUnreadableInventoryKeepsDefaults(t *testing.T) {
	for _, tc := range []struct {
		name      string
		userErr   error
		systemErr error
	}{
		{name: "both unreadable", userErr: errors.New("user unreadable"), systemErr: errors.New("system unreadable")},
		{name: "only user unreadable", userErr: errors.New("user unreadable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFRFixture(t, frOptions{
				online: true, apps: true,
				listApps: func(context.Context, bool) ([]flatpak.Application, error) {
					return nil, tc.userErr
				},
			})
			// Give the system place a separate result when needed.
			f.fr.listApps = func(_ context.Context, user bool) ([]flatpak.Application, error) {
				if user {
					return nil, tc.userErr
				}
				return nil, tc.systemErr
			}
			f.toConnectivity()
			f.click(i18n.T(i18n.MsgNext))
			f.click(i18n.T(i18n.MsgNext))
			f.wantStep(firstrun.StepApps)
			if info, ok := f.tt.AccessByRole(ui.RoleSwitch, "Firefox"); !ok || !info.Checked {
				t.Errorf("unreadable inventory changed Firefox default: %+v", info)
			}
			if f.tt.HasText(i18n.T(i18n.MsgAlreadyInstalled)) {
				t.Error("unreadable inventory marked an app as installed")
			}
		})
	}
}

func TestFirstRunEverythingAlreadyInstalledFinishesNormally(t *testing.T) {
	f := newFRFixture(t, frOptions{
		online:   true,
		appsJSON: `{"browsers":[{"name":"Firefox","id":"org.mozilla.firefox"}]}`,
		listApps: func(_ context.Context, user bool) ([]flatpak.Application, error) {
			if user {
				return nil, nil
			}
			return []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, nil
		},
	})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
	f.wantText("Firefox", i18n.T(i18n.MsgAlreadyInstalled))
	if _, ok := f.tt.AccessByRole(ui.RoleSwitch, "Firefox"); ok {
		t.Error("the only installed app still has a switch")
	}
	if !f.tt.HasExactText("0 apps selected") {
		t.Errorf("nothing-left count = %q, want zero", f.tt.Texts())
	}
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepProgress)
	f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
	if ran := f.ranActions(); len(ran) != 0 {
		t.Errorf("everything already installed ran %+v, want no action", ran)
	}
	f.wantText(i18n.T(i18n.MsgFinished))
}

func TestFirstRunAppsCountFollowsSwitches(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true})
	f.toConnectivity()
	f.click("Next")
	f.click("Next")
	f.wantStep(firstrun.StepApps)

	wantFooter := func(count, button, absent string) {
		t.Helper()
		if !f.tt.HasExactText(count) {
			t.Errorf("missing %q in %q", count, f.tt.Texts())
		}
		if info, ok := f.tt.AccessByRole(ui.RoleButton, button); !ok || info.Disabled {
			t.Errorf("no enabled %q button: %q", button, f.tt.Texts())
		}
		if _, ok := f.tt.AccessByRole(ui.RoleButton, absent); ok {
			t.Errorf("unexpected %q button: %q", absent, f.tt.Texts())
		}
	}
	wantFooter("4 apps selected", "Install", "Next")
	f.clickRole(ui.RoleSwitch, "Chromium")
	wantFooter("5 apps selected", "Install", "Next")
	f.clickRole(ui.RoleSwitch, "Common Utilities")
	wantFooter("3 apps selected", "Install", "Next")
	f.clickRole(ui.RoleSwitch, "Browsers")
	wantFooter("1 app selected", "Install", "Next")
	f.clickRole(ui.RoleSwitch, "Office")
	wantFooter("0 apps selected", "Next", "Install")
	f.clickRole(ui.RoleSwitch, "Browsers")
	wantFooter("2 apps selected", "Install", "Next") // remembers both switches
	f.clickRole(ui.RoleSwitch, "Browsers")
	wantFooter("0 apps selected", "Next", "Install")

	f.click("Next")
	f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
	if ran := f.ranActions(); len(ran) != 0 {
		t.Errorf("zero choices ran %+v, want no app or remote actions", ran)
	}
}

func TestFirstRunAppSelectionReachesPlanActions(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
	f.wantText("Flatseal", "Chromium")

	f.clickRole(ui.RoleSwitch, i18n.T(i18n.MsgUtilities))
	if f.fr.selection.CategoryOn("utilities") {
		t.Fatal("the utilities switch did not turn the category off")
	}
	if f.tt.HasText("Flatseal") {
		t.Error("an app of a category that is off still shows")
	}
	if info, _ := f.tt.AccessByRole(ui.RoleSwitch, "Chromium"); info.Checked {
		t.Error("Chromium starts on; its list entry says active false")
	}
	f.clickRole(ui.RoleSwitch, "Chromium")
	f.clickRole(ui.RoleSwitch, "Firefox")

	f.toDone()
	apps, _ := firstrun.ParseApps([]byte(firstRunApps))
	sel := firstrun.NewSelection(apps)
	sel.SetCategory("utilities", false)
	sel.SetApp("org.chromium.Chromium", true)
	sel.SetApp("org.mozilla.firefox", false)
	want := firstrun.PlanActions(sel.Selected())
	got := f.ranActions()
	if len(got) != 3 || !slices.EqualFunc(got, want, func(a, b firstrun.Action) bool { return a.Kind == b.Kind && a.App.ID == b.App.ID }) {
		t.Errorf("ran %+v, want %+v", got, want)
	}
}

// TestFirstRunAppsKeepTheirScrollWhenASwitchFlips scrolls the Apps list
// and flips a switch there: the list stays where it was, and the switch
// under the pointer is the one that flipped.
func TestFirstRunAppsKeepTheirScrollWhenASwitchFlips(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
	before, ok := f.tt.AccessByRole(ui.RoleSwitch, "Flatseal")
	if !ok {
		t.Fatal("no Flatseal switch")
	}
	f.tt.Scroll(ui.Point{X: before.Bounds.X, Y: before.Bounds.Y}, 0, 80)
	f.tt.Advance(time.Second)
	scrolled, _ := f.tt.AccessByRole(ui.RoleSwitch, "Flatseal")
	if scrolled.Bounds.Y >= before.Bounds.Y {
		t.Fatalf("the list did not scroll: Flatseal at %v, then %v", before.Bounds.Y, scrolled.Bounds.Y)
	}
	f.clickRole(ui.RoleSwitch, "Flatseal")
	f.tt.Advance(time.Second)
	after, _ := f.tt.AccessByRole(ui.RoleSwitch, "Flatseal")
	if after.Bounds.Y != scrolled.Bounds.Y {
		t.Errorf("the switch moved from %v to %v: the list lost its scroll", scrolled.Bounds.Y, after.Bounds.Y)
	}
	if f.fr.selection.AppOn("com.github.tchx84.Flatseal") || after.Checked {
		t.Error("the Flatseal switch did not turn off")
	}
}

func TestFirstRunCannotCloseWhileProgressRuns(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true, gated: true, fail: map[string]error{"org.mozilla.firefox": errors.New("install failed")}})
	var holds, releases atomic.Int32
	f.fr.inhibitApps = func() func() {
		holds.Add(1)
		return sync.OnceFunc(func() { releases.Add(1) })
	}
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	if !f.fr.CanClose() || holds.Load() != 0 {
		t.Fatal("the window is already held before Progress")
	}
	f.click(i18n.T(i18n.MsgInstall))
	f.wantStep(firstrun.StepProgress)
	if f.fr.CanClose() {
		t.Fatal("the window may close while the actions run")
	}
	f.settle("the first action", func() bool { return len(f.fr.states) > 0 && f.fr.states[0] == firstrun.ActionRunning })
	if holds.Load() != 1 || releases.Load() != 0 {
		t.Fatal("the first action ran without a hold")
	}
	f.wantText("Setting up Flathub", "Firefox")
	if f.tt.HasText("Installing Firefox") {
		t.Error("Firefox is labeled Installing while Flathub setup is running")
	}
	if f.tt.HasText(i18n.T(i18n.MsgBack)) || !f.nextDisabled() {
		t.Error("Progress offers Back or Next while it runs")
	}
	f.gate <- struct{}{}
	f.settle("the second action", func() bool { return f.fr.states[1] == firstrun.ActionRunning })
	f.wantText("Installing Firefox", "Flatseal")
	if f.tt.HasText("Installing Flatseal") {
		t.Error("Flatseal is labeled Installing before its turn")
	}
	if canClose := f.fr.CanClose(); f.fr.states[0] != firstrun.ActionSucceeded || canClose {
		t.Errorf("states %v, CanClose %v", f.fr.states, canClose)
	}
	f.loop.Flush()
	f.tt.Frame()
	const notice = "You can close this window once setup finishes, including any app installs."
	if got := strings.Count(strings.Join(f.tt.Texts(), "\n"), notice); got != 1 {
		t.Errorf("want one close refusal toast after repeated attempts, got %d in %q", got, f.tt.Texts())
	}
	if holds.Load() != 1 || releases.Load() != 0 {
		t.Fatal("the install did not inherit the hold")
	}
	f.gate <- struct{}{}
	f.settle("the third action", func() bool { return f.fr.states[2] == firstrun.ActionRunning })
	f.wantText("Could not install Firefox.", "Installing Flatseal")
	f.gate <- struct{}{}
	f.settle("the fourth action", func() bool { return f.fr.states[3] == firstrun.ActionRunning })
	f.wantText("Flatseal", "Installing Extension Manager")
	if f.tt.HasText("Installing Firefox") || f.tt.HasText("Installing Flatseal") {
		t.Error("a finished action is still labeled Installing")
	}
	close(f.gate)
	f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
	if !f.fr.CanClose() || holds.Load() != 1 || releases.Load() != 1 {
		t.Error("the window or session is still held after the failed install")
	}
}

func TestFirstRunCompletionWritesMarkersAndExits(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true})
	f.toConnectivity()
	f.toDone()
	for _, marker := range f.paths.MarkerPaths() {
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("marker %s: %v", marker, err)
		}
	}
	if !firstrun.IsDone(f.paths) {
		t.Error("the gate would run the first run again")
	}
	f.wantText(i18n.T(i18n.MsgFinished), i18n.T(i18n.MsgFinishedDesc), i18n.T(i18n.MsgExit))
	if f.tt.HasText(i18n.T(i18n.MsgErrorLog)) || f.tt.HasText(i18n.T(i18n.MsgNext)) {
		t.Errorf("Done shows an error log or Next: %q", f.tt.Texts())
	}
	f.click(i18n.T(i18n.MsgExit))
	if f.quits != 1 {
		t.Errorf("Exit quit %d times", f.quits)
	}
}

func TestFirstRunDryRunWritesNoMarkers(t *testing.T) {
	setFirstRunDryRun(t)
	f := newFRFixture(t, frOptions{online: true, apps: true})
	f.toConnectivity()
	f.toDone()
	if firstrun.IsDone(f.paths) {
		t.Error("a dry run wrote a marker")
	}
	// This fixture walks to Done, so it is the completion marker gate: the
	// E2E first-run test stops at the Welcome step and never reaches here.
	for _, marker := range f.paths.MarkerPaths() {
		info, err := os.Stat(marker)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			t.Errorf("the dry-run marker %s could not be checked: %v", marker, err)
		default:
			t.Errorf("a dry run wrote the marker %s (mode %v)", marker, info.Mode())
		}
	}
	info, err := os.Stat(f.paths.ConfigHome)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		t.Errorf("the dry-run config home %s could not be checked: %v", f.paths.ConfigHome, err)
	default:
		t.Errorf("a dry run created the config home %s (mode %v)", f.paths.ConfigHome, info.Mode())
	}
	f.wantText(i18n.T(i18n.MsgDryRunFinished))
	// Only a run whose every assertion passed, the Done text included, names
	// the absent config home.
	if !t.Failed() {
		t.Logf("completion fixture: dry-run completion wrote no marker and left the config home absent: %s", f.paths.ConfigHome)
	}
}

func TestFirstRunFailedActionShowsErrorLogAndStillCompletes(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true, fail: map[string]error{"org.mozilla.firefox": errors.New("exit status 1: no remote refs")}})
	f.toConnectivity()
	f.toDone()
	if !f.fr.done.Warning || len(f.fr.done.Entries) != 1 {
		t.Fatalf("done = %+v, want one warning entry", f.fr.done)
	}
	if !firstrun.IsDone(f.paths) {
		t.Error("the completion is not recorded after a failed action")
	}
	f.wantText(i18n.T(i18n.MsgErrorLog))
	entry := i18n.T(i18n.MsgSetupFailed) + i18n.T(i18n.MsgInstalling) + " Firefox"
	if f.tt.HasText(entry) {
		t.Error("the error log starts open")
	}
	f.click(i18n.T(i18n.MsgErrorLog))
	f.tt.Advance(time.Second)
	f.wantText(entry, "exit status 1: no remote refs")
}

func TestFirstRunCompletionFailureWithoutConfigHome(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, pathsErr: errors.New("neither XDG_CONFIG_HOME nor HOME is set")})
	f.toConnectivity()
	f.toDone()
	if f.fr.done.Description != i18n.MsgFinishedWithErrors || !f.fr.done.Warning {
		t.Errorf("done = %+v, want the finished-with-errors warning (GateUnknown)", f.fr.done)
	}
	f.wantText(i18n.T(i18n.MsgFinishedWithErrors), i18n.T(i18n.MsgErrorLog))
	f.click(i18n.T(i18n.MsgErrorLog))
	f.tt.Advance(time.Second)
	f.wantText(i18n.T(i18n.MsgSetupFailed) + i18n.T(i18n.MsgCompletionFailed))
}

func TestFirstRunStyleWritesSchemeSerially(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepStyle)
	if info, ok := f.tt.AccessByRole(ui.RoleRadio, i18n.T(i18n.MsgLight)); !ok || !info.Checked {
		t.Fatalf("the light desktop's scheme is not the one chosen: %+v", info)
	}
	f.clickRole(ui.RoleRadio, i18n.T(i18n.MsgLight))
	if len(f.appearance) != 0 {
		t.Error("choosing the scheme that shows wrote it")
	}
	f.clickRole(ui.RoleRadio, i18n.T(i18n.MsgDark))
	f.clickRole(ui.RoleRadio, i18n.T(i18n.MsgDark))
	f.clickRole(ui.RoleRadio, i18n.T(i18n.MsgLight))
	if !slices.Equal(f.appearance, []firstrun.ColorScheme{firstrun.SchemeDark, firstrun.SchemeLight}) {
		t.Errorf("appearance %v, want dark then light", f.appearance)
	}
	if info, _ := f.tt.AccessByRole(ui.RoleRadio, i18n.T(i18n.MsgLight)); !info.Checked {
		t.Error("Light is not shown as chosen after the last choice")
	}
	f.fr.scheme.Wait()
	f.mu.Lock()
	written := append([]firstrun.ColorScheme(nil), f.written...)
	f.mu.Unlock()
	if len(written) == 0 || written[len(written)-1] != firstrun.SchemeLight {
		t.Errorf("written %v, want the last choice (light) last", written)
	}
}

// TestFirstRunSchemeTilesDrawTheFrostyardThemes reads the window sketch of
// each Color Scheme tile: each draws the kit's Frostyard theme of its
// darkness, the one frostui.Adapt sets for the window, whatever the
// window's own theme.
func TestFirstRunSchemeTilesDrawTheFrostyardThemes(t *testing.T) {
	for _, dark := range []bool{false, true} {
		f := newFRFixture(t, frOptions{online: true, dark: dark})
		f.toConnectivity()
		f.click(i18n.T(i18n.MsgNext))
		f.wantStep(firstrun.StepStyle)
		img := f.tt.Image()
		for _, tile := range []struct {
			name string
			dark bool
		}{{i18n.T(i18n.MsgLight), false}, {i18n.T(i18n.MsgDark), true}} {
			info, ok := f.tt.AccessByRole(ui.RoleRadio, tile.name)
			if !ok {
				t.Fatalf("no %s tile", tile.name)
			}
			// The sketch's window ground, between its side bar and its
			// card: the tile's padding (10) plus the sketch's title bar (18)
			// and the side bar (28% of 196), a few DIPs in.
			x := int(info.Bounds.X + 10 + 196*0.28 + 5)
			y := int(info.Bounds.Y + 10 + 18 + 5)
			got := img.RGBAAt(x, y)
			want := frostui.FrostyardTheme(tile.dark).Background
			if got.R != want.R || got.G != want.G || got.B != want.B {
				t.Errorf("window dark=%v: the %s sketch's ground at (%d, %d) is %v, want the Frostyard ground %v",
					dark, tile.name, x, y, got, want)
			}
		}
	}
}

func TestFirstRunReportingConsentIsOffAndSaves(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true, reporting: true})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepReporting)
	f.wantText(i18n.T(i18n.MsgReportingTitle), i18n.T(i18n.MsgReportingOff), i18n.T(i18n.MsgReportingWhat))
	if err := f.tt.Focus(i18n.T(i18n.MsgReportingReportFields)); err != nil {
		t.Fatal(err)
	}
	for _, msg := range []string{i18n.MsgReportingReportFields, i18n.MsgReportingCountFields, i18n.MsgReportingExcluded} {
		text := i18n.T(msg)
		if a, ok := f.tt.AccessByRole(ui.RoleText, text); !ok || !a.Focused || a.Bounds.Empty() {
			t.Fatalf("paragraph %q missing, unfocused, or not visible: %+v", text, a)
		}
		f.tt.Key(0, ui.KeyTab)
	}
	if a, ok := f.tt.AccessByRole(ui.RoleLink, i18n.T(i18n.MsgReportingPrivacyPage)); !ok || !a.Focused {
		t.Fatal("Tab after the last paragraph did not focus the optional link")
	}
	if got := f.tt.OpenedURLs(); len(got) != 0 {
		t.Fatalf("reading the summary opened %v", got)
	}
	name := i18n.T(i18n.MsgReportingSwitch)
	if info, ok := f.tt.AccessByRole(ui.RoleSwitch, name); !ok || info.Checked {
		t.Fatalf("the consent switch is not off by default: %+v", info)
	}

	f.clickRole(ui.RoleSwitch, name)
	saved, err := reporting.LoadConsent(f.consentPath)
	if err != nil || !saved.Allows() || saved.Mode != reporting.ModeAsk {
		t.Fatalf("saved %+v, %v; want on in ask mode", saved, err)
	}
	f.tt.Frame()
	f.wantText(i18n.T(i18n.MsgReportingOn), actionmsg.ReportingConsent(false, true, string(reporting.ModeAsk)).Toast)

	f.clickRole(ui.RoleSwitch, name)
	saved, _ = reporting.LoadConsent(f.consentPath)
	if saved.Allows() {
		t.Error("turning the switch off did not save off")
	}

	f.click(i18n.T(i18n.MsgReportingPrivacyPage))
	if !slices.Contains(f.tt.OpenedURLs(), reporting.PrivacyURL) {
		t.Errorf("opened %v, want the privacy page", f.tt.OpenedURLs())
	}
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
}

func TestFirstRunReportingDryRunSavesNothing(t *testing.T) {
	setFirstRunDryRun(t)
	f := newFRFixture(t, frOptions{online: true, reporting: true})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.clickRole(ui.RoleSwitch, i18n.T(i18n.MsgReportingSwitch))
	if _, err := os.Stat(f.consentPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a dry run wrote the consent file: %v", err)
	}
	if !f.fr.reportingRecord.Allows() {
		t.Error("a dry run does not keep the choice for this run")
	}
	f.tt.Frame()
	f.wantText(i18n.T(i18n.MsgReportingPreview), actionmsg.ReportingConsent(true, true, string(reporting.ModeAsk)).Toast)

	opened := make(chan string, 1)
	f.fr.SetExternalLaunchers(func(url string) error { opened <- url; return nil }, f.fr.launch)
	f.click(i18n.T(i18n.MsgReportingPrivacyPage))
	select {
	case got := <-opened:
		if got != reporting.PrivacyURL {
			t.Errorf("rehearsal opened %q, want %q", got, reporting.PrivacyURL)
		}
	case <-time.After(time.Second):
		t.Error("rehearsal privacy link bypassed the external launcher")
	}
	if got := f.tt.OpenedURLs(); len(got) != 0 {
		t.Errorf("rehearsal used MyGo's default opener: %v", got)
	}
}

func TestFirstRunReportingSaveFailureKeepsTheSwitchOff(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, reporting: true, saveErr: errors.New("read-only file system")})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.clickRole(ui.RoleSwitch, i18n.T(i18n.MsgReportingSwitch))
	f.tt.Frame()
	if info, _ := f.tt.AccessByRole(ui.RoleSwitch, i18n.T(i18n.MsgReportingSwitch)); info.Checked || f.fr.reportingRecord.Allows() {
		t.Error("a grant that was not saved shows on")
	}
	f.wantText(i18n.T(i18n.MsgReportingSaveFailed))
}

func TestFirstRunHidesTheReportingStepWhenUnavailable(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true})
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
}

func TestFirstRunConfigErrorToastStays(t *testing.T) {
	cfgErr := &config.LoadError{Path: "/etc/chairlift/config.yml", Kind: config.KindRead, Detail: "a <bad> & broken file"}
	f := newFRFixture(t, frOptions{online: true, cfgErr: cfgErr})
	f.tt.Frame()
	f.wantText(cfgErr.ToastMessage())
	f.tt.Advance(time.Minute)
	f.wantText(cfgErr.ToastMessage())
	// The toast covers neither Start nor Next: the user can still finish.
	f.toConnectivity()
	f.click(i18n.T(i18n.MsgNext))
	f.wantText(cfgErr.ToastMessage())
	// The user can close it, as the GTK toast's close button did.
	f.click(i18n.T(i18n.MsgClose))
	f.tt.Advance(time.Second)
	if f.tt.HasText(cfgErr.ToastMessage()) {
		t.Error("the close button does not close the configuration toast")
	}
	f.toDone()
}

func TestFirstRunPresentedLogsTheReadinessMarker(t *testing.T) {
	var buf bytes.Buffer
	out := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(out) })
	newFRFixture(t, frOptions{online: true}).fr.Presented()
	if !strings.Contains(buf.String(), "first-run: window presented\n") {
		t.Errorf("log = %q", buf.String())
	}
}

// firstRunSnapshot saves what tt shows as <name>.png in
// $CHAIRLIFT_SNAPSHOT_DIR, when it is set:
// CHAIRLIFT_SNAPSHOT_DIR=/tmp/shots go test ./internal/window -run SnapshotFirstRun
func firstRunSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("CHAIRLIFT_SNAPSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
	t.Logf("snapshot: %s", f.Name())
}

func TestSnapshotFirstRunSteps(t *testing.T) {
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		shot := func(f *frFixture, name string) {
			f.tt.Frame()
			firstRunSnapshot(t, f.tt, "firstrun-"+name+"-"+theme)
		}

		f := newFRFixture(t, frOptions{online: true, apps: true, settings: true, reporting: true, gated: true, dark: dark,
			listApps: func(_ context.Context, user bool) ([]flatpak.Application, error) {
				if user {
					return nil, nil
				}
				return []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, nil
			},
			fail: map[string]error{"org.libreoffice.LibreOffice": errors.New("error: Unable to load summary from remote flathub: Could not resolve hostname")}})
		shot(f, "welcome")
		f.click(i18n.T(i18n.MsgStart))
		shot(f, "connectivity-checking")
		f.settle("online", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
		shot(f, "connectivity-online")
		f.click(i18n.T(i18n.MsgNext))
		shot(f, "style")
		f.click(i18n.T(i18n.MsgNext))
		shot(f, "reporting")
		f.click(i18n.T(i18n.MsgNext))
		f.clickRole(ui.RoleSwitch, "Chromium")
		shot(f, "apps")
		// The window's minimum size (internal/app: 640 x 560).
		f.tt.Resize(640, 560)
		shot(f, "apps-small")
		f.tt.Resize(760, 680)
		f.click(i18n.T(i18n.MsgInstall))
		f.gate <- struct{}{}
		f.gate <- struct{}{}
		f.settle("the third action", func() bool { return f.fr.states[2] == firstrun.ActionRunning })
		shot(f, "progress")
		close(f.gate)
		f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })
		f.click(i18n.T(i18n.MsgErrorLog))
		f.tt.Advance(time.Second)
		shot(f, "done-errors")

		f = newFRFixture(t, frOptions{online: false, settings: true, dark: dark,
			cfgErr: &config.LoadError{Path: "/etc/chairlift/config.yml", Kind: config.KindRead, Detail: "permission denied"}})
		f.toConnectivity()
		shot(f, "connectivity-offline")
		f.toDone()
		shot(f, "done")
	}
}

// frGateEnv is the next normal (non-root) login's environment for the
// chairlift-first-run gate: the same isolated config home as the fixture.
func frGateEnv(f *frFixture) firstrun.GateEnv {
	return firstrun.GateEnv{
		UID: 1000,
		Getenv: func(key string) string {
			if key == "XDG_CONFIG_HOME" {
				return f.paths.ConfigHome
			}
			return ""
		},
		Home: filepath.Join(f.t.TempDir(), "home-not-used"),
	}
}

// wantGateLaunches fails unless the gate would start the first run.
func wantGateLaunches(t *testing.T, env firstrun.GateEnv, why string) {
	t.Helper()
	got := firstrun.Gate(env)
	if got.ExecPath != firstrun.ChairLiftPath || !slices.Equal(got.ExecArgv, []string{"chairlift", "--first-run"}) {
		t.Fatalf("%s: Gate() = %+v, want an exec of %s --first-run", why, got, firstrun.ChairLiftPath)
	}
}

// retryOnlineToApps walks an offline fixture through Check Again to the Apps step.
func (f *frFixture) retryOnlineToApps() {
	f.t.Helper()
	f.toConnectivity()
	if f.fr.flow.Connectivity() != firstrun.ConnOffline {
		f.t.Fatalf("connectivity = %v, want offline first", f.fr.flow.Connectivity())
	}
	f.wantText(i18n.T(i18n.MsgNoInternet), i18n.T(i18n.MsgCheckAgain))
	f.online.Store(true)
	f.click(i18n.T(i18n.MsgCheckAgain))
	f.settle("online", func() bool { return f.fr.flow.Connectivity() == firstrun.ConnOnline })
	f.click(i18n.T(i18n.MsgNext))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepApps)
}

// TestFirstRunOfflineCompletionSkipsTheNextLogin follows an offline first
// hour to its outcome: no Flatpak action, the guidance to install later,
// a recorded completion, and a gate that starts nothing at the next login
// even once the network is back.
func TestFirstRunOfflineCompletionSkipsTheNextLogin(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, apps: true})
	env := frGateEnv(f)
	// Positive control: with no marker the gate does launch the first run.
	wantGateLaunches(t, env, "fresh, unmarked config")

	f.toConnectivity()
	f.wantText(i18n.T(i18n.MsgNoInternet), i18n.T(i18n.MsgOfflineDesc))
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepStyle)
	f.click(i18n.T(i18n.MsgNext))
	f.wantStep(firstrun.StepProgress)
	f.settle("the Done step", func() bool { return f.step() == firstrun.StepDone })

	if ran := f.ranActions(); len(ran) != 0 {
		t.Errorf("offline run ran %+v, want no Flatpak action (not even the Flathub remote)", ran)
	}
	f.wantText(i18n.T(i18n.MsgFinished), i18n.T(i18n.MsgFinishedDesc))
	if f.fr.done.Warning || len(f.fr.done.Entries) != 0 || f.tt.HasText(i18n.T(i18n.MsgErrorLog)) {
		t.Errorf("done = %+v, want a clean completion", f.fr.done)
	}
	for _, marker := range f.paths.MarkerPaths() {
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("marker %s: %v", marker, err)
		}
	}

	// The next normal login, with connectivity back: nothing starts.
	f.online.Store(true)
	got := firstrun.Gate(env)
	if got.Code != 0 || got.ExecPath != "" || len(got.ExecArgv) != 0 || !strings.Contains(got.Stderr, "already done") {
		t.Errorf("next login: Gate() = %+v, want exit 0 \"already done\" and no exec", got)
	}
	if ran := f.ranActions(); len(ran) != 0 {
		t.Errorf("after the next login ran %+v, want none", ran)
	}
}

// appSwitchOn reports whether the visible switch named name is on.
func (f *frFixture) appSwitchOn(name string) bool {
	f.t.Helper()
	info, ok := f.tt.AccessByRole(ui.RoleSwitch, name)
	if !ok {
		f.t.Fatalf("no switch named %q; texts %q", name, f.tt.Texts())
	}
	return info.Checked
}

// TestFirstRunRetryOnlineWithEverythingOffRunsNoAction reconnects through
// Check Again, turns every offered category off, and finishes: no action.
func TestFirstRunRetryOnlineWithEverythingOffRunsNoAction(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, apps: true})
	f.retryOnlineToApps()
	for _, name := range []string{i18n.T(i18n.MsgBrowsers), i18n.T(i18n.MsgUtilities), i18n.T(i18n.MsgOffice)} {
		if !f.appSwitchOn(name) {
			t.Fatalf("category %q starts off", name)
		}
		f.clickRole(ui.RoleSwitch, name)
		if f.appSwitchOn(name) {
			t.Fatalf("category %q did not turn off", name)
		}
	}
	for _, app := range []string{"Firefox", "Chromium", "Flatseal", "Extension Manager", "LibreOffice"} {
		if f.tt.HasText(app) {
			t.Errorf("app %q still shows with every category off", app)
		}
	}

	f.toDone()
	if ran := f.ranActions(); len(ran) != 0 {
		t.Errorf("ran %+v, want no action with every selection off", ran)
	}
	f.wantText(i18n.T(i18n.MsgFinished))
	if !firstrun.IsDone(f.paths) {
		t.Error("the completion is not recorded")
	}
}

// TestFirstRunRetryOnlineWithOnlyChromiumInstallsIt reconnects, leaves only
// Chromium on, and expects the Flathub remote then that one install.
func TestFirstRunRetryOnlineWithOnlyChromiumInstallsIt(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, apps: true})
	f.retryOnlineToApps()
	f.clickRole(ui.RoleSwitch, i18n.T(i18n.MsgUtilities))
	f.clickRole(ui.RoleSwitch, i18n.T(i18n.MsgOffice))
	f.clickRole(ui.RoleSwitch, "Firefox")
	f.clickRole(ui.RoleSwitch, "Chromium")
	if f.appSwitchOn("Firefox") || !f.appSwitchOn("Chromium") {
		t.Fatalf("switches: Firefox %v, Chromium %v; want only Chromium on", f.appSwitchOn("Firefox"), f.appSwitchOn("Chromium"))
	}

	f.toDone()
	got := f.ranActions()
	if len(got) != 2 {
		t.Fatalf("ran %+v, want the Flathub remote then Chromium", got)
	}
	if got[0].Kind != firstrun.ActionAddFlathub {
		t.Errorf("first action = %+v, want adding the Flathub remote", got[0])
	}
	if got[1].Kind != firstrun.ActionInstall || got[1].App.ID != "org.chromium.Chromium" {
		t.Errorf("second action = %+v, want the install of org.chromium.Chromium", got[1])
	}
	f.wantText(i18n.T(i18n.MsgFinished))
	if !firstrun.IsDone(f.paths) {
		t.Error("the completion is not recorded")
	}
}

// wantNoStarterNote fails when the Done step shows a starter-app note.
func (f *frFixture) wantNoStarterNote() {
	f.t.Helper()
	if f.fr.done.Note != "" {
		f.t.Errorf("done note = %q, want none", f.fr.done.Note)
	}
	for _, id := range []string{i18n.MsgStarterSkippedOffline, i18n.MsgStarterIncompleteNote, i18n.MsgStarterIncomplete} {
		if f.tt.HasText(i18n.T(id)) {
			f.t.Errorf("Done shows %q", id)
		}
	}
}

// TestFirstRunOfflineDoneSaysStarterAppsWereSkipped: offline with a list.
// It also checks the 640x560 minimum size and that no action ran.
func TestFirstRunOfflineDoneSaysStarterAppsWereSkipped(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, apps: true})
	f.tt.Resize(640, 560)
	f.toConnectivity()
	f.toDone()
	f.wantText(i18n.T(i18n.MsgFinishedDesc), i18n.T(i18n.MsgStarterSkippedOffline), i18n.T(i18n.MsgExit))
	if ran := f.ranActions(); len(ran) != 0 {
		t.Errorf("ran %+v, want none", ran)
	}
	if f.fr.done.Warning || !firstrun.IsDone(f.paths) {
		t.Errorf("done = %+v, want a normal recorded success", f.fr.done)
	}
	if info, ok := f.tt.AccessByRole(ui.RoleButton, i18n.T(i18n.MsgExit)); !ok || info.Bounds.Y+info.Bounds.H > 560 || info.Bounds.X+info.Bounds.W > 640 {
		t.Errorf("Exit is not inside 640x560: %+v", info)
	}
	if info, ok := f.tt.AccessByRole(ui.RoleButton, i18n.T(i18n.MsgExit)); ok && f.quits == 0 {
		f.tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
		if f.quits != 1 {
			t.Errorf("Exit did not quit: %d", f.quits)
		}
	}
}

func TestFirstRunOfflineWithoutListSaysNothingAboutStarterApps(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false})
	f.toConnectivity()
	f.toDone()
	f.wantText(i18n.T(i18n.MsgFinishedDesc))
	f.wantNoStarterNote()
}

func TestFirstRunOfflineDryRunKeepsThePreviewText(t *testing.T) {
	setFirstRunDryRun(t)
	f := newFRFixture(t, frOptions{online: false, apps: true})
	f.toConnectivity()
	f.toDone()
	f.wantText(i18n.T(i18n.MsgDryRunFinished), i18n.T(i18n.MsgStarterSkippedOffline))
	if f.tt.HasText(i18n.T(i18n.MsgFinishedDesc)) || firstrun.IsDone(f.paths) {
		t.Error("dry run claims or records a change")
	}
}

func TestFirstRunOfflineCompletionFailureKeepsItsTextAndNote(t *testing.T) {
	f := newFRFixture(t, frOptions{online: false, apps: true, pathsErr: errors.New("neither XDG_CONFIG_HOME nor HOME is set")})
	f.toConnectivity()
	f.toDone()
	f.wantText(i18n.T(i18n.MsgFinishedWithErrors), i18n.T(i18n.MsgStarterSkippedOffline), i18n.T(i18n.MsgErrorLog))
}

func TestFirstRunOnlineDeselectedOrRetriedSuccessHasNoStarterNote(t *testing.T) {
	// Everything deselected after a successful online retry.
	f := newFRFixture(t, frOptions{online: false, apps: true})
	f.retryOnlineToApps()
	for _, name := range []string{i18n.T(i18n.MsgBrowsers), i18n.T(i18n.MsgUtilities), i18n.T(i18n.MsgOffice)} {
		f.clickRole(ui.RoleSwitch, name)
	}
	f.toDone()
	f.wantText(i18n.T(i18n.MsgFinishedDesc))
	f.wantNoStarterNote()

	// A successful online retry that installs.
	f = newFRFixture(t, frOptions{online: false, apps: true})
	f.retryOnlineToApps()
	f.toDone()
	if len(f.ranActions()) == 0 {
		t.Fatal("the retry installed nothing")
	}
	f.wantText(i18n.T(i18n.MsgFinishedDesc))
	f.wantNoStarterNote()
}

// TestFirstRunPartialFailureIsNotSuccess: one install fails, the others
// succeed: incomplete text, recovery note, error log, completion recorded.
func TestFirstRunPartialFailureIsNotSuccess(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true, fail: map[string]error{"org.mozilla.firefox": errors.New("no remote refs")}})
	f.tt.Resize(640, 560)
	f.toConnectivity()
	f.toDone()
	f.wantText(i18n.T(i18n.MsgStarterIncomplete), i18n.T(i18n.MsgStarterIncompleteNote), i18n.T(i18n.MsgErrorLog), i18n.T(i18n.MsgExit))
	if f.tt.HasText(i18n.T(i18n.MsgFinishedDesc)) || f.tt.HasText(i18n.T(i18n.MsgStarterSkippedOffline)) {
		t.Errorf("Done claims success or a skip: %q", f.tt.Texts())
	}
	if !f.fr.done.Warning || !firstrun.IsDone(f.paths) {
		t.Errorf("done = %+v, marker %v", f.fr.done, firstrun.IsDone(f.paths))
	}
	if n := len(f.ranActions()); n != 5 {
		t.Errorf("ran %d actions, want 5 (remote + 4 default apps, no retry)", n)
	}
	// The error log opens and Exit works at 640x560.
	f.click(i18n.T(i18n.MsgErrorLog))
	f.tt.Advance(time.Second)
	f.wantText(i18n.T(i18n.MsgSetupFailed)+i18n.T(i18n.MsgInstalling)+" Firefox", "no remote refs")
	if info, ok := f.tt.AccessByRole(ui.RoleButton, i18n.T(i18n.MsgExit)); !ok || info.Bounds.Y+info.Bounds.H > 560 || info.Bounds.X+info.Bounds.W > 640 {
		t.Fatalf("Exit is not inside 640x560: %+v", info)
	}
	f.click(i18n.T(i18n.MsgExit))
	if f.quits != 1 {
		t.Errorf("Exit did not quit: %d", f.quits)
	}
}

// TestFirstRunFlathubFailureAloneDoesNotClaimIncompleteInstall: the remote
// fails but every app installs: warning and log, no incomplete-install text.
func TestFirstRunFlathubFailureAloneDoesNotClaimIncompleteInstall(t *testing.T) {
	f := newFRFixture(t, frOptions{online: true, apps: true, fail: map[string]error{"": errors.New("remote exists")}})
	f.toConnectivity()
	f.toDone()
	f.wantText(i18n.T(i18n.MsgErrorLog))
	f.wantNoStarterNote()
	if !f.fr.done.Warning || !firstrun.IsDone(f.paths) {
		t.Errorf("done = %+v, want a warning with the marker recorded", f.fr.done)
	}
}
