package views

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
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
	store := NewStore(env)
	f := store.Flatpak
	k.wire(f, dry)
	f.defaults.loadCore = func() ([]firstrun.App, error) { return core, nil }
	f.defaults.online = func(context.Context) bool { t.Error("unexpected connectivity check"); return false }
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
		k.set(func(k *fpFake) { k.probeErr, k.systemErr = nil, nil })
		defaultClick(t, tt, "Check installed apps again")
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
				fpApp("Calendar", "org.gnome.Calendar", "1", "flathub", true)) // core still needs the system scope
			cfg := defaultAppsConfig(t, true, true, true)
			cfg.ApplicationsPage["applications_installed_group"] = config.GroupConfig{Enabled: true}
			x := defaultAppsStart(t, cfg, defaultCoreList, k, false)
			x.env.DesktopApps = func() ([]mygo.InstalledApp, error) { return nil, nil }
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
			for _, name := range []string{"Installed", "Bundles", "Find more", "Not installed"} {
				a, ok := tt.AccessNamed(name)
				if !ok || a.Bounds.X < 0 || a.Bounds.X+a.Bounds.W > size.width+0.5 {
					t.Fatalf("header %q missing or clipped: %+v", name, a.Bounds)
				}
			}
			defaultClick(t, tt, "Not installed")
			if tt.HasText("Open Bazaar") {
				t.Fatal("the absent center is still offered")
			}
			for _, name := range []string{"Bazaar", "Calendar", "Firefox", "Chromium"} {
				if !tt.HasText(name) {
					t.Errorf("missing %q in %q", name, tt.Texts())
				}
			}
			if tt.HasText("Calculator") || tt.HasText("Already here") || len(x.f.selectedDefaultActions()) != 0 || checks.Load() != 0 {
				t.Fatalf("installed app shown, selection set, or network used unprompted: %q", tt.Texts())
			}
			snapshot(t, tt, "default-apps-"+size.name+"-missing")
			defaultClick(t, tt, "Bazaar")
			defaultClick(t, tt, "Firefox")
			defaultClick(t, tt, "Install selected apps")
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
			if !tt.HasText("Installing Bazaar") || !tt.HasText("Installing Firefox") || x.env.RunningUnstoppable() == nil {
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
			if !tt.HasText("Could not install Bazaar. Try again later.") || tt.HasText("Firefox") || len(x.f.selectedDefaultActions()) != 1 {
				t.Fatalf("partial failure: %q", tt.Texts())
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
