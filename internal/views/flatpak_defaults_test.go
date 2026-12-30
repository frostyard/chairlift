package views

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

const defaultStarterList = `{"browsers":[{"name":"Firefox","id":"org.mozilla.firefox","active":true},{"name":"Chromium","id":"org.chromium.Chromium","active":false}],"tools":[{"name":"Already here","id":"org.example.Present"}]}`

var defaultCoreList = []firstrun.App{
	{Name: "Bazaar", ID: "io.github.kolunmi.Bazaar"},
	{Name: "Calculator", ID: "org.gnome.Calculator"},
	{Name: "Calendar", ID: "org.gnome.Calendar"},
}

func defaultAppsConfig(t *testing.T, user, system, starter bool) *config.Config {
	t.Helper()
	cfg := fpConfig(user, system, false)
	path := filepath.Join(t.TempDir(), "apps.json")
	if starter {
		if err := os.WriteFile(path, []byte(defaultStarterList), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg.FirstRunPage = config.PageConfig{"first_run_apps_group": {Enabled: true, AppsPath: path}}
	return cfg
}

type defaultAppsFixture struct {
	f    *Flatpak
	env  *Env
	page *appsPage
	loop *frostuitest.Loop
}

func defaultAppsStart(t *testing.T, cfg *config.Config, core []firstrun.App, k *fpFake, dry bool) *defaultAppsFixture {
	t.Helper()
	loop := frostuitest.NewLoop()
	env := NewEnv(cfg, dry, loop.Post)
	var err error
	env.Activity, err = activity.Open("", dry)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(env)
	f := store.Flatpak
	k.wire(f, dry)
	f.defaults.loadCore = func() ([]firstrun.App, error) { return core, nil }
	f.defaults.online = func(context.Context) bool { t.Error("unexpected connectivity check"); return false }
	f.defaults.canInstallSystem = func() (bool, error) { return true, nil }
	f.defaults.run = func(a firstrun.Action) error { t.Errorf("unexpected Flatpak action %v", a); return nil }
	f.Start()
	loop.RunUntil(t, func() bool { return !f.appsLoading && (!f.systemOn() || f.defaults.catalogue != nil) })
	return &defaultAppsFixture{f: f, env: env, page: newAppsPage(store), loop: loop}
}

func defaultClick(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click(name); err != nil {
		t.Fatalf("click %q: %v (%q)", name, err, tt.Texts())
	}
	tt.Frame()
}

func TestDefaultAppsOfferAvailability(t *testing.T) {
	for _, tc := range []struct {
		name                                            string
		user, system, starter, core, installed, present bool
		want                                            bool
	}{
		{"no lists", true, true, false, false, false, true, false},
		{"starter only", true, true, true, false, false, true, true},
		{"core only, system enabled", false, true, false, true, false, true, true},
		{"system disabled", true, false, true, true, false, true, false},
		{"starter needs both scopes", false, true, true, false, false, true, false},
		{"all core installed", true, true, false, true, true, true, false},
		{"Flatpak absent", true, true, true, true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := &fpFake{present: tc.present}
			var core []firstrun.App
			if tc.core {
				core = defaultCoreList
			}
			if tc.installed {
				for _, a := range core {
					k.system = append(k.system, fpApp(a.Name, a.ID, "1", "flathub", false))
				}
			}
			x := defaultAppsStart(t, defaultAppsConfig(t, tc.user, tc.system, tc.starter), core, k, false)
			if got := x.f.DefaultAppsAvailable(); got != tc.want {
				t.Errorf("availability = %t, want %t", got, tc.want)
			}
			if got := slices.ContainsFunc(x.page.tabs(x.f.AppsStatus(), AppsStatus{}), func(tab appsTab) bool { return tab.id == appsTabDefaults }); got != tc.want {
				t.Errorf("tab = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestDefaultAppsInventoryFailureCanBeRetried(t *testing.T) {
	for _, failProbe := range []bool{true, false} {
		k := &fpFake{present: true}
		if failProbe {
			k.probeErr = fpProbeFailure()
		} else {
			k.systemErr = errors.New("inventory failed")
		}
		x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, k, false)
		tt := ui.NewTesterWith(pageView(x.env, x.page), 780, 640, ui.TesterOptions{})
		defaultClick(t, tt, "Not installed")
		if tt.HasText("Firefox") || tt.HasText("Install selected apps") || !tt.HasText("Could not check which default apps are installed.") {
			t.Fatalf("unverified inventory: %q", tt.Texts())
		}
		const retry = "Check installed apps again"
		if err := tt.Focus(retry); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyEnter)
		wantBusyButtonFocus(t, tt, retry, true)
		x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
		tt.Frame()
		wantBusyButtonFocus(t, tt, retry, false)

		k.set(func(k *fpFake) { k.probeErr, k.systemErr = nil, nil })
		tt.Key(0, ui.KeyEnter)
		x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
		tt.Frame()
		if !tt.HasText("Firefox") {
			t.Fatalf("retry did not show Firefox: %q", tt.Texts())
		}
	}
}

// Exercise the actual UI and queue at both widths; capture the same frames
// when CHAIRLIFT_SNAPSHOT_DIR is set. The page works without Bazaar.
func TestSnapshotDefaultApps(t *testing.T) {
	t.Setenv("FROSTUI_ICON_THEME", "Adwaita")
	frostui.SetIcons(frostui.NewIcons(nil))
	defer frostui.SetIcons(nil)
	for _, size := range []struct {
		name  string
		width float32
	}{{"narrow", 780}, {"wide", 1200}} {
		t.Run(size.name, func(t *testing.T) {
			k := &fpFake{present: true}
			k.system = append(k.system, fpApp("Calculator", "org.gnome.Calculator", "1", "flathub", false))
			k.user = append(k.user,
				fpApp("Already here", "org.example.Present", "1", "flathub", true),
				fpApp("Calendar", "org.gnome.Calendar", "1", "flathub", true)) // user scope also satisfies a core app
			cfg := defaultAppsConfig(t, true, true, true)
			cfg.ApplicationsPage["applications_installed_group"] = config.GroupConfig{Enabled: true}
			x := defaultAppsStart(t, cfg, defaultCoreList, k, false)
			x.f.lookupCenter = func(string) (bool, error) { return false, nil }
			x.f.RefreshApps()
			x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
			x.page.bundles = func() bool { return true }
			x.page.search = func() bool { return true }
			var checks atomic.Int32
			var online atomic.Bool
			x.f.defaults.online = func(context.Context) bool { checks.Add(1); return online.Load() }
			hold := make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(hold) }) }
			t.Cleanup(release)
			var calls []string // only the queue worker writes; read after Done
			x.f.defaults.run = func(a firstrun.Action) error {
				if a.Kind == firstrun.ActionAddFlathub {
					calls = append(calls, "user remote")
					return nil
				}
				calls = append(calls, fpWhere(!a.System)+" "+a.App.ID)
				if a.System {
					select {
					case <-hold:
					case <-time.After(frostuitest.Timeout):
						return errors.New("install gate timed out")
					}
					return errors.New("synthetic install failure")
				}
				k.set(func(k *fpFake) { k.user = append(k.user, fpApp(a.App.Name, a.App.ID, "1", "flathub", true)) })
				return nil
			}
			tt := ui.NewTesterWith(pageView(x.env, x.page), size.width, 700, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
			for _, name := range []string{"Installed", "Bundles", "Search Homebrew", "Not installed"} {
				a, ok := tt.AccessNamed(name)
				if !ok || a.Bounds.X < 0 || a.Bounds.X+a.Bounds.W > size.width+0.5 {
					t.Fatalf("header %q missing or clipped: %+v", name, a.Bounds)
				}
			}
			defaultClick(t, tt, "Not installed")
			if tt.HasText("Open Bazaar") {
				t.Fatal("the absent center is still offered")
			}
			for _, name := range []string{"Bazaar", "Firefox", "Chromium"} {
				if !tt.HasText(name) {
					t.Errorf("missing %q in %q", name, tt.Texts())
				}
			}
			if tt.HasText("Calculator") || tt.HasText("Calendar") || tt.HasText("Already here") || len(x.f.selectedDefaultActions()) != 0 || checks.Load() != 0 {
				t.Fatalf("installed app shown, selection set, or network used unprompted: %q", tt.Texts())
			}
			snapshot(t, tt, "default-apps-"+size.name+"-missing")
			defaultClick(t, tt, "Bazaar")
			defaultClick(t, tt, "Firefox")
			defaultClick(t, tt, "Install selected apps")
			snapshot(t, tt, "default-apps-"+size.name+"-confirmation")
			defaultClick(t, tt, "Cancel")
			if x.env.Jobs.Busy() || checks.Load() != 0 {
				t.Fatal("cancel queued work")
			}
			defaultClick(t, tt, "Install selected apps")
			defaultClick(t, tt, "Install selected apps")
			x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() })
			tt.Frame()
			if !tt.HasText("Could not reach Flathub") || len(calls) != 0 || checks.Load() != 1 {
				t.Fatalf("offline state: %q, calls %v", tt.Texts(), calls)
			}
			snapshot(t, tt, "default-apps-"+size.name+"-offline")
			online.Store(true)
			defaultClick(t, tt, "Try again")
			defaultClick(t, tt, "Install selected apps")
			x.loop.RunUntil(t, func() bool { return len(x.f.defaults.states) > 0 && x.f.defaults.states[0] == firstrun.ActionRunning })
			tt.Frame()
			if !tt.HasText("Installing Bazaar") || !tt.HasText("Firefox") || tt.HasText("Installing Firefox") || x.env.RunningUnstoppable() == nil {
				t.Fatalf("running state: %q", tt.Texts())
			}
			snapshot(t, tt, "default-apps-"+size.name+"-installing")
			release()
			x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
			tt.Frame()
			want := []string{"system io.github.kolunmi.Bazaar", "user remote", "user org.mozilla.firefox"}
			if !slices.Equal(want, calls) {
				t.Errorf("calls = %v, want %v", calls, want)
			}
			if !tt.HasText("Could not install Bazaar: synthetic install failure") || tt.HasText("Firefox") || len(x.f.selectedDefaultActions()) != 1 {
				t.Fatalf("partial failure: %q", tt.Texts())
			}
			if toasts := x.env.TakeToasts(); !slices.ContainsFunc(toasts, func(toast ui.Toast) bool {
				return toast.Type == "error" && toast.Timeout < 0
			}) {
				t.Errorf("no persistent failure toast: %+v", toasts)
			}
			snapshot(t, tt, "default-apps-"+size.name+"-one-failed")
		})
	}
}

func TestDefaultAppsRechecksScopeAfterConfirmation(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	tt := ui.NewTesterWith(pageView(x.env, x.page), 800, 700, ui.TesterOptions{})
	defaultClick(t, tt, "Not installed")
	defaultClick(t, tt, "Firefox")
	defaultClick(t, tt, "Install selected apps")
	k.set(func(k *fpFake) {
		k.system = append(k.system, fpApp("Firefox", "org.mozilla.firefox", "1", "flathub", false))
	})
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	tt.Frame()
	if tt.HasText("Firefox") {
		t.Fatalf("late install is still offered: %q", tt.Texts())
	}
}

func TestDefaultAppsDryRunKeepsSelection(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, false, true, false), defaultCoreList, k, true)
	x.f.defaults.run = func(a firstrun.Action) error {
		if !a.System || a.App.ID != defaultCoreList[0].ID {
			t.Errorf("wrong dry-run action: %v", a)
		}
		return nil
	}
	tt := ui.NewTesterWith(pageView(x.env, x.page), 800, 700, ui.TesterOptions{})
	defaultClick(t, tt, "Not installed")
	defaultClick(t, tt, "Bazaar")
	defaultClick(t, tt, "Install selected apps")
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() })
	tt.Frame()
	if !tt.HasText("Bazaar") || len(x.f.selectedDefaultActions()) != 1 {
		t.Fatalf("dry run changed selection or rows: %q", tt.Texts())
	}
	if entries := x.env.Activity.Recent(5); len(entries) != 0 {
		t.Fatalf("activity after preview: %v", entries)
	}
	if toasts := x.env.TakeToasts(); len(toasts) != 1 || toasts[0].Title != "[DRY-RUN] Preview: no apps were installed" {
		t.Errorf("dry-run toasts = %v", toasts)
	}
}

func TestDefaultAppsDroppedJobNeverStarts(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, false, true, false), defaultCoreList, k, false)
	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	t.Cleanup(release)
	x.env.Jobs.Enqueue(&frostui.Job{
		Title: "Earlier job", Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error { <-hold; return nil },
	})
	tt := ui.NewTesterWith(pageView(x.env, x.page), 800, 700, ui.TesterOptions{})
	defaultClick(t, tt, "Not installed")
	defaultClick(t, tt, "Bazaar")
	defaultClick(t, tt, "Install selected apps")
	defaultClick(t, tt, "Install selected apps")
	if !tt.HasText("Waiting for other tasks to finish") || len(x.env.Jobs.Queued()) != 1 {
		t.Fatalf("the batch did not wait: %q", tt.Texts())
	}
	x.env.Jobs.CancelAll()
	release()
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() })
	tt.Frame()
	if len(x.f.selectedDefaultActions()) != 1 || !tt.HasText("Bazaar") || tt.HasText("Could not install Bazaar") {
		t.Fatalf("dropping the job did not restore the offer: %q", tt.Texts())
	}
}

func openDefaultSelection(t *testing.T, x *defaultAppsFixture, names ...string) *ui.Tester {
	t.Helper()
	tt := ui.NewTesterWith(pageView(x.env, x.page), 800, 720, ui.TesterOptions{})
	defaultClick(t, tt, "Not installed")
	for _, name := range names {
		defaultClick(t, tt, name)
	}
	defaultClick(t, tt, "Install selected apps")
	return tt
}

// installedDefaultRunner updates the fake inventory the next reload reads.
func installedDefaultRunner(k *fpFake, a firstrun.Action) error {
	if a.Kind == firstrun.ActionInstall {
		k.set(func(k *fpFake) {
			app := fpApp(a.App.Name, a.App.ID, "1", "flathub", !a.System)
			if a.System {
				k.system = append(k.system, app)
			} else {
				k.user = append(k.user, app)
			}
		})
	}
	return nil
}

func TestDefaultAppsRecordAndAnnounceOnlyRealInstalls(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, false, true, false), defaultCoreList, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	x.f.defaults.run = func(a firstrun.Action) error { return installedDefaultRunner(k, a) }
	tt := openDefaultSelection(t, x, "Bazaar", "Calculator", "Calendar")
	// Bazaar was installed externally after the last UI refresh: the
	// in-job recheck skips it, but the other two really install.
	k.set(func(k *fpFake) {
		k.system = append(k.system, fpApp("Bazaar", defaultCoreList[0].ID, "1", "flathub", false))
	})
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	tt.Frame()
	if x.f.DefaultAppsAvailable() || x.page.tab != appsTabInstalled {
		t.Fatalf("offer not retired: %q", tt.Texts())
	}
	entries := x.env.Activity.Recent(10)
	if len(entries) != 2 || entries[0].Title != "Installed Calendar" || entries[0].Detail != defaultCoreList[2].ID ||
		entries[1].Title != "Installed Calculator" || entries[1].Detail != defaultCoreList[1].ID ||
		entries[0].Source != string(SourceFlatpak) || entries[1].Source != string(SourceFlatpak) {
		t.Errorf("activity should record both real installs, not the skipped Bazaar: %+v", entries)
	}
	if toasts := x.env.TakeToasts(); len(toasts) != 1 || toasts[0].Type != "success" || toasts[0].Title != "Installed 2 apps" {
		t.Errorf("success should outlive the offer: %+v", toasts)
	}
}

func TestDefaultAppInstallAnnouncesOutcomeOnce(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"success", nil, "Installed Calculator"},
		{"failure", errors.New("fixture install failed"), "Some apps could not be installed. Review the offer and try again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := &fpFake{present: true}
			x := defaultAppsStart(t, defaultAppsConfig(t, false, true, false), defaultCoreList, k, false)
			x.f.defaults.online = func(context.Context) bool { return true }
			x.f.defaults.run = func(a firstrun.Action) error {
				if tc.err != nil {
					return tc.err
				}
				return installedDefaultRunner(k, a)
			}
			draw := pageView(x.env, x.page)
			tt := ui.NewTester(func() {
				c := ui.Current()
				x.env.SetToaster(func(t ui.Toast) { c.AddToast(t) })
				draw()
			}, 800, 720)
			t.Cleanup(tt.Close)
			tt.UseScreenReader()
			defaultClick(t, tt, "Not installed")
			defaultClick(t, tt, "Calculator")
			defaultClick(t, tt, "Install selected apps")
			tt.Announcements()
			defaultClick(t, tt, "Install selected apps")
			x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
			tt.Frame()
			wantViewAnnouncements(t, tt, tc.want)
			x.env.Changed()
			tt.Frame()
			wantViewAnnouncements(t, tt)
		})
	}
}

func TestDefaultAppsFailedRecheckBlocksTheWholeSelection(t *testing.T) {
	for _, scope := range []string{"system", "user"} {
		t.Run(scope, func(t *testing.T) {
			k := &fpFake{present: true}
			x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, k, false)
			x.f.defaults.online = func(context.Context) bool { return true }
			var attempts atomic.Int32
			x.f.defaults.run = func(firstrun.Action) error { attempts.Add(1); return nil }
			tt := openDefaultSelection(t, x, "Bazaar", "Firefox")
			failed := errors.New(scope + " recheck failed")
			k.set(func(k *fpFake) {
				if scope == "system" {
					k.systemErr = failed
				} else {
					k.userErr = failed
				}
			})
			defaultClick(t, tt, "Install selected apps")
			x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
			tt.Frame()
			history := x.env.Jobs.History()
			if attempts.Load() != 0 || len(history) != 1 || !errors.Is(history[0].Err, failed) || len(x.env.Activity.Recent(10)) != 0 {
				t.Errorf("recheck failure allowed work: attempts=%d history=%+v, activity=%+v", attempts.Load(), history, x.env.Activity.Recent(10))
			}
			if !tt.HasText("No apps were installed.") || !tt.HasText(scope+" recheck failed") {
				t.Errorf("recheck failure not explained: %q", tt.Texts())
			}
		})
	}
}

func TestDefaultAppsOfferDuplicateOnlyAsCore(t *testing.T) {
	k := &fpFake{present: true}
	core := []firstrun.App{{Name: "Firefox", ID: "org.mozilla.firefox"}}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), core, k, false)
	tt := ui.NewTesterWith(pageView(x.env, x.page), 800, 700, ui.TesterOptions{})
	defaultClick(t, tt, "Not installed")
	var copies int
	for _, text := range tt.Texts() {
		if text == "Firefox" {
			copies++
		}
	}
	defaultClick(t, tt, "Firefox")
	actions := x.f.selectedDefaultActions()
	if copies != 1 || len(actions) != 1 || actions[0].Kind != firstrun.ActionInstall || actions[0].App.ID != core[0].ID || !actions[0].System {
		t.Fatalf("expected one system-only offer for a duplicate ID, saw %d rows and actions %+v", copies, actions)
	}
}

func TestDefaultAppsUserFlathubFailureStopsStarterInstalls(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	var calls []string
	remoteErr := errors.New("remote permission denied")
	x.f.defaults.run = func(a firstrun.Action) error {
		if a.Kind == firstrun.ActionAddFlathub {
			calls = append(calls, "user remote")
			return remoteErr
		}
		calls = append(calls, a.App.ID)
		return installedDefaultRunner(k, a)
	}
	tt := openDefaultSelection(t, x, "Bazaar", "Firefox", "Chromium")
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	tt.Frame()
	if !slices.Equal(calls, []string{defaultCoreList[0].ID, "user remote"}) {
		t.Fatalf("Flathub setup failure attempted a starter install: %v", calls)
	}
	if !tt.HasText("Could not set up Flathub for your account: remote permission denied") ||
		!tt.HasText("Could not install Firefox: Flathub could not be set up") || len(x.f.selectedDefaultActions()) != 3 {
		t.Fatalf("remote error and retry: %q", tt.Texts())
	}
	remoteErr = nil
	defaultClick(t, tt, "Install selected apps")
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	if !slices.Equal(calls, []string{defaultCoreList[0].ID, "user remote", "user remote", "org.mozilla.firefox", "org.chromium.Chromium"}) {
		t.Errorf("retry did not install remaining starter apps: %v", calls)
	}
}

func TestDefaultAppsCancelReturnsKeyboardFocus(t *testing.T) {
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, false), defaultCoreList, &fpFake{present: true}, true)
	tt := ui.NewTesterWith(pageView(x.env, x.page), 800, 720, ui.TesterOptions{})
	defaultClick(t, tt, "Not installed")
	defaultClick(t, tt, "Bazaar")
	const install = "Install selected apps"
	if err := tt.Focus(install); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	if !x.env.Dialogs.Showing() {
		t.Fatal("Enter did not open the install confirmation")
	}
	// A page redraw while the dialog has focus must not lose the return target.
	x.env.Changed()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if x.env.Dialogs.Showing() || x.env.Jobs.Busy() || !x.f.defaults.selected["io.github.kolunmi.Bazaar"] {
		t.Fatal("Escape must close the confirmation without queuing a job or clearing the selection")
	}
	wantBusyButtonFocus(t, tt, install, false)

	tt.Key(0, ui.KeyTab)
	x.env.Changed()
	tt.Frame()
	if !tt.Focused("Bazaar") {
		t.Fatal("a later redraw must not pull focus back from the next control")
	}
}

func TestDefaultAppsConfirmationFiltersRefreshedOffer(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	var calls []firstrun.Action
	x.f.defaults.run = func(a firstrun.Action) error {
		calls = append(calls, a)
		return installedDefaultRunner(k, a)
	}
	tt := openDefaultSelection(t, x, "Bazaar", "Firefox")
	texts := tt.Texts()
	for label, name := range map[string]string{"For everyone if allowed": "Bazaar", "For you only": "Firefox"} {
		i := slices.Index(texts, label)
		if i < 0 || i+1 >= len(texts) || texts[i+1] != name {
			t.Errorf("confirmation missing %q: %q in %q", label, name, texts)
		}
	}
	k.set(func(k *fpFake) {
		k.user = append(k.user, fpApp("Firefox", "org.mozilla.firefox", "1", "flathub", true))
	})
	x.f.RefreshApps()
	x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
	tt.Frame()
	// It left the offer during the ask, then was removed externally again.
	// The later job recheck alone wouldn't see that it left the offer.
	k.set(func(k *fpFake) { k.user = nil })
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	if len(calls) != 1 || calls[0].App.ID != defaultCoreList[0].ID || !calls[0].System {
		t.Errorf("confirmation didn't filter the changed offer: %v", calls)
	}
}

func TestDefaultAppsConfirmationDuringRefreshExplainsRetry(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, k, false)
	tt := openDefaultSelection(t, x, "Bazaar")
	list := x.f.listApps
	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	t.Cleanup(release)
	x.f.listApps = func(user bool) ([]flatpak.Application, error) {
		<-hold
		return list(user)
	}
	x.f.RefreshApps()
	tt.Frame()
	defaultClick(t, tt, "Install selected apps")
	if x.env.Jobs.Busy() || x.env.Dialogs.Showing() {
		t.Fatal("confirmation shouldn't queue jobs while inventory is being checked")
	}
	if toasts := x.env.TakeToasts(); len(toasts) != 1 || !strings.Contains(toasts[0].Title, "confirm your selection again") {
		t.Errorf("no explanation for interrupted confirmation: %+v", toasts)
	}
	release()
	x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
	if len(x.f.selectedDefaultActions()) != 1 {
		t.Error("blocked confirmation lost the selection")
	}
}

func TestDefaultAppsForgetInstalledSelectionAndFailure(t *testing.T) {
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, k, false)
	tt := ui.NewTesterWith(pageView(x.env, x.page), 800, 700, ui.TesterOptions{})
	defaultClick(t, tt, "Not installed")
	defaultClick(t, tt, "Firefox")
	x.f.defaults.failed["org.mozilla.firefox"] = "old failure"
	k.set(func(k *fpFake) {
		k.user = append(k.user, fpApp("Firefox", "org.mozilla.firefox", "1", "flathub", true))
	})
	x.f.RefreshApps()
	x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
	k.set(func(k *fpFake) { k.user = nil })
	x.f.RefreshApps()
	x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
	tt.Frame()
	if !tt.HasText("Firefox") || tt.HasText("old failure") || len(x.f.selectedDefaultActions()) != 0 {
		t.Errorf("a deliberately removed app should have a fresh offer: %q", tt.Texts())
	}
}

func TestDefaultAppsConfirmationExplainsCoreFallback(t *testing.T) {
	for _, tc := range []struct {
		app  string
		warn bool
	}{{"Bazaar", true}, {"Firefox", false}} {
		t.Run(tc.app, func(t *testing.T) {
			x := defaultAppsStart(t, defaultAppsConfig(t, true, true, true), defaultCoreList, &fpFake{present: true}, false)
			tt := openDefaultSelection(t, x, tc.app)
			if got := tt.HasText("Snow Manager installs them for your account only"); got != tc.warn {
				t.Errorf("core fallback explanation = %t, want %t: %q", got, tc.warn, tt.Texts())
			}
		})
	}
}

func TestDefaultAppsLateRefreshKeepsOffline(t *testing.T) {
	x := defaultAppsStart(t, defaultAppsConfig(t, false, true, false), defaultCoreList, &fpFake{present: true}, false)
	connection, refresh := make(chan struct{}), make(chan struct{})
	finishConnection := sync.OnceFunc(func() { close(connection) })
	finishRefresh := sync.OnceFunc(func() { close(refresh) })
	defer finishConnection()
	defer finishRefresh()
	x.f.defaults.online = func(context.Context) bool { <-connection; return false }
	var listing atomic.Bool
	list := x.f.listApps
	x.f.listApps = func(user bool) ([]flatpak.Application, error) {
		listing.Store(true)
		<-refresh
		return list(user)
	}
	tt := openDefaultSelection(t, x, "Bazaar")
	defaultClick(t, tt, "Install selected apps")
	x.f.RefreshApps()
	x.loop.RunUntil(t, listing.Load)
	finishConnection()
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() })
	tt.Frame()
	if !tt.HasText("Could not reach Flathub") || !tt.HasText("Try again") {
		t.Fatalf("offline result did not show its message and retry button: %q", tt.Texts())
	}
	finishRefresh()
	x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
	tt.Frame()
	if !tt.HasText("Could not reach Flathub") || !tt.HasText("Try again") {
		t.Errorf("late refresh hid the offline message or retry button: %q", tt.Texts())
	}
}

func TestDefaultInstallReason(t *testing.T) {
	long := strings.Repeat("é", 161)
	for _, tc := range []struct{ name, input, want string }{
		{"error line", "Flatpak command failed: Warning: example\nerror: Permission denied\nMore details", "Permission denied"},
		{"length limit", long, strings.Repeat("é", 159) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := defaultInstallReason(errors.New(tc.input)); got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDefaultAppsCoreAlreadyInstalledForUser(t *testing.T) {
	app := defaultCoreList[0]
	k := &fpFake{present: true, user: []flatpak.Application{fpApp(app.Name, app.ID, "1", "flathub", true)}}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, false), []firstrun.App{app}, k, false)
	if x.f.DefaultAppsAvailable() {
		t.Fatal("the core app already installed for this account was offered again")
	}
}

func TestDefaultAppsNoSystemPermissionInstallsOnceForUser(t *testing.T) {
	app := defaultCoreList[0]
	k := &fpFake{present: true}
	cfg := defaultAppsConfig(t, true, true, false)
	cfg.ApplicationsPage["applications_installed_group"] = config.GroupConfig{Enabled: true}
	x := defaultAppsStart(t, cfg, []firstrun.App{app}, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	var calls []string
	x.f.defaults.canInstallSystem = func() (bool, error) {
		calls = append(calls, "permission check")
		return false, nil
	}
	x.f.defaults.run = func(a firstrun.Action) error {
		if a.Kind == firstrun.ActionAddFlathub {
			calls = append(calls, "user remote")
		} else {
			calls = append(calls, fpWhere(!a.System)+" "+a.App.ID)
		}
		return installedDefaultRunner(k, a)
	}
	tt := openDefaultSelection(t, x, app.Name)
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	tt.Frame()
	if want := []string{"permission check", "user remote", "user " + app.ID}; !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	if x.f.DefaultAppsAvailable() || !appsShows(tt, app.ID) || !appsShows(tt, "Installed for you only") {
		t.Errorf("scope not shown or offer not retired: %q", tt.Texts())
	}
}

func TestDefaultAppsNoSystemPermissionDoesNotWriteDisabledUserScope(t *testing.T) {
	app := defaultCoreList[0]
	x := defaultAppsStart(t, defaultAppsConfig(t, false, true, false), []firstrun.App{app}, &fpFake{present: true}, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	x.f.defaults.canInstallSystem = func() (bool, error) { return false, nil }
	// The fixture runner fails the test if called for any mutation.
	tt := openDefaultSelection(t, x, app.Name)
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	if h := x.env.Jobs.History(); len(h) != 1 || !errors.Is(h[0].Err, flatpak.ErrAdministratorRequired) {
		t.Errorf("job history = %+v", h)
	}
}

func TestDefaultAppsRecheckSkipsLateUserCoreInstall(t *testing.T) {
	app := defaultCoreList[0]
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, false), []firstrun.App{app}, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	x.f.defaults.canInstallSystem = func() (bool, error) { t.Error("already installed app reached permission probe"); return true, nil }
	// Confirm while the visible inventory is still stale. A live recheck,
	// not the dialog's offer filter, must skip the now-installed app.
	tt := openDefaultSelection(t, x, app.Name)
	k.set(func(k *fpFake) { k.user = append(k.user, fpApp(app.Name, app.ID, "1", "flathub", true)) })
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	if x.f.DefaultAppsAvailable() || len(x.env.Activity.Recent(5)) != 0 {
		t.Error("late user install did not retire the offer, or was credited to this job")
	}
}

func TestDefaultAppsThunderbirdOffer(t *testing.T) {
	const oldID = "org.mozilla.Thunderbird"
	const newID = "org.mozilla.thunderbird_esr"
	for _, tc := range []struct {
		name       string
		user, late bool
	}{
		{name: "user", user: true},
		{name: "system"},
		{name: "installed after opening the dialog", user: true, late: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := &fpFake{present: true}
			addLegacy := func(k *fpFake) {
				app := fpApp("Thunderbird", oldID, "1", "flathub", tc.user)
				if tc.user {
					k.user = append(k.user, app)
				} else {
					k.system = append(k.system, app)
				}
			}
			if !tc.late {
				k.set(addLegacy)
			}
			cfg := defaultAppsConfig(t, true, true, true)
			path := cfg.FirstRunPage["first_run_apps_group"].AppsPath
			if err := os.WriteFile(path, []byte(`{"office":[{"name":"Thunderbird","id":"`+newID+`"}]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			x := defaultAppsStart(t, cfg, nil, k, false)
			if tc.late {
				x.f.defaults.online = func(context.Context) bool { return true }
				tt := openDefaultSelection(t, x, "Thunderbird")
				k.set(addLegacy)
				defaultClick(t, tt, "Install selected apps")
				x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
				if len(x.env.Activity.Recent(5)) != 0 {
					t.Error("the skipped install was recorded as a mutation")
				}
			}
			if x.f.DefaultAppsAvailable() {
				t.Error("installed Thunderbird was offered as missing")
			}
		})
	}
}

func TestDefaultAppsUsesSystemPermissionProbe(t *testing.T) {
	got := reflect.ValueOf(newDefaultApps().canInstallSystem).Pointer()
	if got != reflect.ValueOf(flatpak.SystemInstallAllowed).Pointer() {
		t.Fatal("default Apps runner is not wired to the Flatpak system install permission check")
	}
}

func TestDefaultAppsUnavailablePermissionProbeKeepsSystemInstall(t *testing.T) {
	app := defaultCoreList[0]
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, false), []firstrun.App{app}, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	x.f.defaults.canInstallSystem = func() (bool, error) { return false, errors.New("could not contact PolicyKit") }
	var calls []firstrun.Action
	x.f.defaults.run = func(a firstrun.Action) error {
		calls = append(calls, a)
		return installedDefaultRunner(k, a)
	}
	tt := openDefaultSelection(t, x, app.Name)
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	if want := []firstrun.Action{{Kind: firstrun.ActionInstall, App: app, System: true}}; !slices.Equal(calls, want) {
		t.Errorf("calls = %+v, want %+v", calls, want)
	}
}

func TestDefaultAppsFallbackFlathubFailureExplainedWithoutInstalling(t *testing.T) {
	app := defaultCoreList[0]
	k := &fpFake{present: true}
	x := defaultAppsStart(t, defaultAppsConfig(t, true, true, false), []firstrun.App{app}, k, false)
	x.f.defaults.online = func(context.Context) bool { return true }
	x.f.defaults.canInstallSystem = func() (bool, error) { return false, nil }
	var calls []firstrun.Action
	x.f.defaults.run = func(a firstrun.Action) error {
		calls = append(calls, a)
		return errors.New("Flatpak command failed: error: Unable to resolve the Flathub host")
	}
	tt := openDefaultSelection(t, x, app.Name)
	defaultClick(t, tt, "Install selected apps")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
	tt.Frame()
	if want := []firstrun.Action{{Kind: firstrun.ActionAddFlathub}}; !slices.Equal(calls, want) {
		t.Errorf("calls = %+v, want only remote setup", calls)
	}
	const want = "Could not install Bazaar: Flathub could not be set up for your account."
	if why := x.f.defaults.failed[app.ID]; why != "Flathub could not be set up for your account." || !tt.HasText(want) {
		t.Errorf("row message = %q; rendered %q", why, tt.Texts())
	}
}
