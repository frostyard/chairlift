package views

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

// The Starter apps tab runs on offline fakes: the catalogue is a JSON file
// in a temporary directory read by the real first-run loader, and every
// Flatpak call is a function field of the fake. The app IDs are examples,
// not the IDs of an image.

const starterCatalogue = `{
  "browsers": [
    {"name": "Alpha Browser", "id": "org.example.Alpha"},
    {"name": "Beta Browser", "id": "org.example.Beta", "active": false}
  ],
  "tools": [
    {"name": "Gamma Tool", "id": "org.example.Gamma", "active": true}
  ]
}`

// starterFake records what the starter install asks of Flatpak.
type starterFake struct {
	*fpFake
	mu         sync.Mutex
	calls      []string
	remoteErr  error
	installErr error
	// hold keeps the install running, after it is recorded, until closed.
	hold chan struct{}
}

func (k *starterFake) record(call string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls = append(k.calls, call)
}

func (k *starterFake) log() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.calls)
}

func (k *starterFake) setErrs(remote, install error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.remoteErr, k.installErr = remote, install
}

// starterConfig is fpConfig with the first-run apps group at path.
func starterConfig(path string, user, system, group bool) *config.Config {
	cfg := fpConfig(user, system, false)
	cfg.FirstRunPage = config.PageConfig{"first_run_apps_group": {Enabled: group, AppsPath: path}}
	return cfg
}

func starterFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "apps.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// starterFixture is the Apps page on a started Store with the fake.
type starterFixture struct {
	page *appsPage
	f    *Flatpak
	env  *Env
	loop *frostuitest.Loop
	fake *starterFake
}

// starterStart starts a Store whose Flatpak has no apps installed (Bazaar
// is not there either) and waits for the catalogue and the inventories.
func starterStart(t *testing.T, cfg *config.Config, dryRun bool, mutate func(*fpFake)) *starterFixture {
	t.Helper()
	base := &fpFake{present: true}
	if mutate != nil {
		mutate(base)
	}
	fake := &starterFake{fpFake: base}
	loop := frostuitest.NewLoop()
	env := NewEnv(cfg, dryRun, loop.Post)
	st := NewStore(env)
	f := st.Flatpak
	base.wire(f, dryRun)
	f.starter.addRemote = func() error {
		fake.record("remote-add --user flathub")
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.remoteErr
	}
	f.installApp = func(remote, id string, user bool) error {
		if remote != flatpak.FlathubRemoteName {
			t.Errorf("install from remote %q", remote)
		}
		fake.record("install " + fpWhere(user) + " " + id)
		fake.mu.Lock()
		hold := fake.hold
		fake.mu.Unlock()
		if hold != nil {
			<-hold
		}
		fake.mu.Lock()
		err := fake.installErr
		fake.mu.Unlock()
		if err == nil {
			// A successful install shows in the next inventory.
			fake.set(func(k *fpFake) {
				k.user = append(k.user, fpApp(id, id, "1", "flathub", user))
			})
		}
		return err
	}
	f.Start()
	loop.RunUntil(t, func() bool {
		return !f.appsLoading && (f.starter.loaded || !f.starterGroupsOn())
	})
	page := newAppsPage(st)
	page.brewApps = func() []AppEntry { return nil }
	page.brewStatus = func() AppsStatus { return AppsStatus{} }
	page.bundles = func() bool { return false }
	page.search = func() bool { return false }
	return &starterFixture{page: page, f: f, env: env, loop: loop, fake: fake}
}

func (x *starterFixture) tester(width float32) *ui.Tester {
	x.page.tab = appsTabStarter
	return ui.NewTesterWith(pageView(x.env, x.page), width, 900, ui.TesterOptions{})
}

func (x *starterFixture) settle(t *testing.T) {
	t.Helper()
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() && !x.f.appsLoading })
}

func TestStarterTabAvailability(t *testing.T) {
	good := starterFile(t, starterCatalogue)
	for _, tc := range []struct {
		name string
		cfg  func() *config.Config
		want bool
		mut  func(*fpFake)
	}{
		{"valid catalogue", func() *config.Config { return starterConfig(good, true, true, true) }, true, nil},
		{"absent file", func() *config.Config { return starterConfig(filepath.Join(t.TempDir(), "none.json"), true, true, true) }, false, nil},
		{"invalid file", func() *config.Config {
			return starterConfig(starterFile(t, `{"x": [{"name": "A", "id": "bad"}]}`), true, true, true)
		}, false, nil},
		{"empty catalogue", func() *config.Config { return starterConfig(starterFile(t, `{}`), true, true, true) }, false, nil},
		{"first-run apps group off", func() *config.Config { return starterConfig(good, true, true, false) }, false, nil},
		{"user scope off", func() *config.Config { return starterConfig(good, false, true, true) }, false, nil},
		{"system scope off", func() *config.Config { return starterConfig(good, true, false, true) }, false, nil},
		{"flatpak missing", func() *config.Config { return starterConfig(good, true, true, true) }, false, func(k *fpFake) { k.present = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := starterStart(t, tc.cfg(), false, tc.mut)
			if got := x.f.StarterAvailable(); got != tc.want {
				t.Fatalf("StarterAvailable = %t, want %t", got, tc.want)
			}
			has := slices.ContainsFunc(x.page.tabs(x.page.flatpakStatus(), AppsStatus{}), func(tab appsTab) bool { return tab.id == appsTabStarter })
			if has != tc.want {
				t.Errorf("tab offered = %t, want %t", has, tc.want)
			}
		})
	}
}

// TestStarterTabNeedsNeitherBazaarNorTheSoftwareCenter: the fixture has no
// applications_installed_group and no Bazaar installed, and Installed
// stays the default tab.
func TestStarterTabNeedsNeitherBazaarNorTheSoftwareCenter(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	tabs := x.page.tabs(x.page.flatpakStatus(), AppsStatus{})
	if len(tabs) != 2 || tabs[0].id != appsTabInstalled || tabs[1].id != appsTabStarter {
		t.Fatalf("tabs = %+v", tabs)
	}
	tt := ui.NewTesterWith(pageView(x.env, x.page), 1000, 900, ui.TesterOptions{})
	if x.page.tab != appsTabInstalled {
		t.Errorf("default tab = %q", x.page.tab)
	}
	if tt.HasText("Open Bazaar") {
		t.Error("the page offers a software center the configuration turned off")
	}
	if err := tt.Click("Starter apps"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Alpha Browser") {
		t.Errorf("Starter apps tab = %q", tt.Texts())
	}
}

func TestStarterShowsWholeCatalogueWithoutPreselection(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	tt := x.tester(900)
	for _, name := range []string{"Alpha Browser", "Beta Browser", "Gamma Tool"} {
		if !tt.HasText(name) {
			t.Errorf("missing %q in %q", name, tt.Texts())
		}
		// "active": false and true alike: every app only offers Install.
		if !starterAsks(t, x, tt, "Install "+name) {
			t.Errorf("no Install for %q", name)
			continue
		}
		fpConfirm(t, x.env, "Cancel")
		tt.Frame()
	}
	if calls := x.fake.log(); len(calls) != 0 || x.env.Jobs.Busy() {
		t.Errorf("viewing and asking changed something: %v", calls)
	}
}

func TestStarterShowsInstalledScopesAndLateInstalls(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, func(k *fpFake) {
		k.user = []flatpak.Application{fpApp("Alpha Browser", "org.example.Alpha", "1", "flathub", true)}
		k.system = []flatpak.Application{fpApp("Beta Browser", "org.example.Beta", "1", "flathub", false)}
	})
	tt := x.tester(900)
	if starterAsks(t, x, tt, "Install Alpha Browser") || starterAsks(t, x, tt, "Install Beta Browser") {
		t.Error("an installed app offers Install")
	}
	if n := starterCountText(tt, "INSTALLED"); n != 2 {
		t.Errorf("installed pills shown %d times, want 2: %q", n, tt.Texts())
	}
	if !starterAsks(t, x, tt, "Install Gamma Tool") {
		t.Fatal("Gamma offers no Install")
	}

	// Gamma lands in the system installation while the question is open.
	x.fake.set(func(k *fpFake) {
		k.system = append(k.system, fpApp("Gamma Tool", "org.example.Gamma", "1", "flathub", false))
	})
	fpConfirm(t, x.env, "Install")
	x.settle(t)
	if calls := x.fake.log(); len(calls) != 0 {
		t.Fatalf("a late install still ran: %v", calls)
	}
	if got := fpToasts(x.env); !slices.Equal(got, []string{"Gamma Tool is already installed"}) {
		t.Errorf("toasts = %q", got)
	}
	tt.Frame()
	if starterAsks(t, x, tt, "Install Gamma Tool") || starterCountText(tt, "INSTALLED") != 3 {
		t.Errorf("the late install is not shown as installed after the refresh: %q", tt.Texts())
	}
}

func starterCountText(tt *ui.Tester, want string) int {
	n := 0
	for _, s := range tt.Texts() {
		if s == want {
			n++
		}
	}
	return n
}

func TestStarterFailedListOffersNoInstallAndRetries(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, func(k *fpFake) {
		k.systemErr = errors.New("system list broke")
	})
	tt := x.tester(900)
	if starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Fatal("Install is offered while the system installation is unknown")
	}
	if !tt.HasText("system list broke") && !strings.Contains(strings.Join(tt.Texts(), "|"), "system list broke") {
		t.Errorf("the failure is not shown: %q", tt.Texts())
	}
	x.f.AskStarterInstall(starterCatalogueApp(t, x.f, "org.example.Alpha"))
	if x.env.Dialogs.Showing() {
		t.Fatal("a confirmation opened with an unknown inventory")
	}

	x.fake.set(func(k *fpFake) { k.systemErr = nil })
	if err := tt.Click("Check installed apps again"); err != nil {
		t.Fatal(err)
	}
	x.loop.RunUntil(t, func() bool { return !x.f.appsLoading })
	tt.Frame()
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Error("Install is not offered after the retry")
	}
}

func TestStarterLoadingOffersNoInstall(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	x.f.appsLoading = true
	tt := x.tester(900)
	if starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Error("Install is offered while the inventory loads")
	}
	x.f.appsLoading = false
	x.f.userKnown = false
	x.env.Changed()
	tt.Frame()
	if starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Error("Install is offered while an inventory is unknown")
	}
}

func TestStarterConfirmationNamesTheAppScopeAndRemote(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	tt := x.tester(900)
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Fatal("no confirmation")
	}
	dialog := ui.NewTester(x.env.Dialogs.View, 900, 700)
	text := strings.Join(dialog.Texts(), "\n")
	for _, want := range []string{"Install Alpha Browser?", "org.example.Alpha", "for your user account only", "adds the Flathub remote to your user installation"} {
		if !strings.Contains(text, want) {
			t.Errorf("the confirmation lacks %q:\n%s", want, text)
		}
	}
	// Nothing runs before the answer, and a second ask waits for it.
	if x.env.Jobs.Busy() || len(x.fake.log()) != 0 {
		t.Fatal("something ran before the confirmation")
	}
	x.f.AskStarterInstall(starterCatalogueApp(t, x.f, "org.example.Beta"))
	fpConfirm(t, x.env, "Cancel")
	if x.env.Dialogs.Showing() {
		t.Error("a second confirmation was queued behind the first")
	}
	x.settle(t)
	if calls := x.fake.log(); len(calls) != 0 {
		t.Errorf("Cancel changed something: %v", calls)
	}
	tt.Frame()
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Error("Cancel left the app without its Install")
	}
}

func TestStarterInstallsOneAppForTheUserAfterTheRemote(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	tt := x.tester(900)
	if !starterAsks(t, x, tt, "Install Beta Browser") {
		t.Fatal("no confirmation")
	}
	fpConfirm(t, x.env, "Install")
	x.settle(t)
	want := []string{"remote-add --user flathub", "install user org.example.Beta"}
	if got := x.fake.log(); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if got := fpToasts(x.env); !slices.Equal(got, []string{"Beta Browser installed"}) {
		t.Errorf("toasts = %q", got)
	}
	tt.Frame()
	if starterAsks(t, x, tt, "Install Beta Browser") || !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Errorf("after the install: %q", tt.Texts())
	}
}

func TestStarterRemoteFailureInstallsNothingAndRetries(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	x.fake.setErrs(errors.New("no network"), nil)
	tt := x.tester(900)
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Fatal("no confirmation")
	}
	fpConfirm(t, x.env, "Install")
	x.settle(t)
	if got := x.fake.log(); !slices.Equal(got, []string{"remote-add --user flathub"}) {
		t.Fatalf("calls = %v: the install must not run after a failed remote step", got)
	}
	toasts := fpToasts(x.env)
	if len(toasts) != 1 || !strings.Contains(toasts[0], "Could not install Alpha Browser") || !strings.Contains(toasts[0], "no network") {
		t.Errorf("toasts = %q", toasts)
	}
	apps0, _ := x.fake.counts()
	if apps0 < 2 {
		t.Error("the installed status was not refreshed after the failure")
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "no network") {
		t.Errorf("the failure is not shown on the tab: %q", tt.Texts())
	}

	// Retry is the user's own choice, asked again; it works once the
	// network is back.
	x.fake.setErrs(nil, nil)
	if starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Error("the failed app still says Install, not Retry")
	}
	if !starterAsks(t, x, tt, "Retry Alpha Browser") {
		t.Fatal("no Retry")
	}
	fpConfirm(t, x.env, "Install")
	x.settle(t)
	want := []string{"remote-add --user flathub", "remote-add --user flathub", "install user org.example.Alpha"}
	if got := x.fake.log(); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if x.f.starter.failed["org.example.Alpha"] != "" {
		t.Error("a successful retry kept the failure")
	}
}

func TestStarterInstallFailureShowsAndRetries(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	x.fake.setErrs(nil, errors.New("disk full"))
	tt := x.tester(900)
	if !starterAsks(t, x, tt, "Install Gamma Tool") {
		t.Fatal("no confirmation")
	}
	fpConfirm(t, x.env, "Install")
	x.settle(t)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "disk full") || !starterAsks(t, x, tt, "Retry Gamma Tool") {
		t.Errorf("after a failed install: %q", tt.Texts())
	}
}

func TestStarterInstallHoldsTheWindowAndAllowsNoSecondAction(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	release := make(chan struct{})
	x.fake.mu.Lock()
	x.fake.hold = release
	x.fake.mu.Unlock()
	tt := x.tester(900)
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Fatal("no confirmation")
	}
	fpConfirm(t, x.env, "Install")
	x.loop.RunUntil(t, func() bool { return slices.Contains(x.fake.log(), "install user org.example.Alpha") })

	job := x.env.RunningUnstoppable()
	if job == nil || job.Title != "Installing Alpha Browser" {
		t.Fatalf("the window can close during the install: %+v", x.env.Jobs.Current())
	}
	x.env.Jobs.CancelAll() // Stop: an unstoppable job still runs
	if x.env.RunningUnstoppable() != job {
		t.Error("Stop released the window")
	}
	tt.Frame()
	for _, name := range []string{"Alpha Browser", "Beta Browser", "Gamma Tool"} {
		if starterAsks(t, x, tt, "Install "+name) {
			t.Errorf("Install %s is offered while an install runs", name)
		}
	}
	x.f.AskStarterInstall(starterCatalogueApp(t, x.f, "org.example.Beta"))
	if x.env.Dialogs.Showing() {
		t.Error("a second install was asked while one runs")
	}
	close(release)
	x.settle(t)
	if got := x.fake.log(); len(got) != 2 {
		t.Errorf("calls = %v, want the remote step and one install", got)
	}
	if x.env.RunningUnstoppable() != nil {
		t.Error("the window stays held after the install")
	}
}

func TestStarterDryRunChangesAndRefreshesNothing(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), true, nil)
	tt := x.tester(900)
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Fatal("no confirmation")
	}
	text := strings.Join(ui.NewTester(x.env.Dialogs.View, 900, 700).Texts(), "\n")
	if !strings.Contains(text, "dry run") {
		t.Errorf("the confirmation does not say it is a dry run:\n%s", text)
	}
	apps0, _ := x.fake.counts()
	fpConfirm(t, x.env, "Install")
	x.loop.RunUntil(t, func() bool { return !x.env.Jobs.Busy() })
	want := "[DRY-RUN] Preview: Alpha Browser would be installed — no changes made"
	if got := fpToasts(x.env); !slices.Equal(got, []string{want}) {
		t.Errorf("toasts = %q", got)
	}
	// The job rechecked both installations (2 lists) and nothing reloaded.
	if apps1, _ := x.fake.counts(); apps1 != apps0+2 || x.f.appsLoading {
		t.Errorf("list calls %d→%d, loading %t", apps0, apps1, x.f.appsLoading)
	}
}

func TestStarterTabFitsTheMinimumWidth(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	const width = 560
	tt := x.tester(width)
	for _, name := range []string{"Alpha Browser", "Beta Browser", "Gamma Tool"} {
		el, ok := tt.Find("Install " + name)
		if !ok {
			t.Fatalf("no Install %s", name)
		}
		if el.X < 0 || el.X+el.W > width {
			t.Errorf("Install %s spans %v..%v of %d", name, el.X, el.X+el.W, width)
		}
	}
}

func starterCatalogueApp(t *testing.T, f *Flatpak, id string) firstrun.App {
	t.Helper()
	for _, c := range starterCategories(f.starter.list) {
		for _, a := range c.Apps {
			if a.ID == id {
				return a
			}
		}
	}
	t.Fatalf("%s is not in the catalogue", id)
	return firstrun.App{}
}

// starterAsks clicks the Install (or Retry) button labelled label and
// reports whether a confirmation opened.
func starterAsks(t *testing.T, x *starterFixture, tt *ui.Tester, label string) bool {
	t.Helper()
	if x.env.Dialogs.Showing() {
		t.Fatal("a confirmation is already open")
	}
	if err := tt.Click(label); err != nil {
		return false
	}
	return x.env.Dialogs.Showing()
}

// TestStarterTabIsClickableInTheFullHeader: with the software center,
// Bundles, Find more and Starter apps all on, at the content width of the
// smallest window (1040 less the sidebar) and 1.5x text, every header
// control shows whole and Starter apps takes a click.
func TestStarterTabIsClickableInTheFullHeader(t *testing.T) {
	const width = 780
	for _, scale := range []float32{1, 1.5} {
		cfg := starterConfig(starterFile(t, starterCatalogue), true, true, true)
		cfg.ApplicationsPage["applications_installed_group"] = config.GroupConfig{Enabled: true}
		x := starterStart(t, cfg, false, nil)
		x.page.bundles = func() bool { return true }
		x.page.search = func() bool { return true }
		tt := ui.NewTesterWith(pageView(x.env, x.page), width, 640, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
		tt.Frame()
		for _, name := range []string{"Open Bazaar", "Installed", "Bundles", "Find more", "Starter apps"} {
			a, ok := tt.AccessNamed(name)
			if !ok {
				t.Fatalf("%gx: %q is not there", scale, name)
			}
			if a.Bounds.X < 0 || a.Bounds.X+a.Bounds.W > width+0.5 {
				t.Errorf("%gx: %q is cut by the window: %+v", scale, name, a.Bounds)
			}
		}
		if err := tt.Click("Starter apps"); err != nil {
			t.Fatalf("%gx: Starter apps takes no click: %v", scale, err)
		}
		tt.Frame()
		if !tt.HasText("Alpha Browser") {
			t.Errorf("%gx: Starter apps tab = %q", scale, tt.Texts())
		}
	}
}

// starterHold holds the next install open until the returned release runs;
// release is idempotent and also runs at cleanup, so a failing test never
// leaves the job goroutine blocked.
func starterHold(t *testing.T, x *starterFixture) (release func()) {
	t.Helper()
	ch := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(ch) }) }
	t.Cleanup(release)
	x.fake.mu.Lock()
	x.fake.hold = ch
	x.fake.mu.Unlock()
	return release
}

// starterRowY is the vertical centre of the element showing text.
func starterRowY(t *testing.T, tt *ui.Tester, text string) float32 {
	t.Helper()
	el, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no %q in %q", text, tt.Texts())
	}
	return el.Y + el.H/2
}

// TestStarterProgressBelongsOnlyToTheRunningApp: while Alpha's job is held,
// exactly one progress indication shows, on Alpha's row; Beta and Gamma are
// disabled, cannot ask even by direct call, and get their actions back
// after the release and refresh.
func TestStarterProgressBelongsOnlyToTheRunningApp(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, func(k *fpFake) {
		k.user = []flatpak.Application{fpApp("Gamma Tool", "org.example.Gamma", "1", "flathub", true)}
	})
	release := starterHold(t, x)
	tt := x.tester(900)
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Fatal("no confirmation")
	}
	// An unrelated job holds the queue, so Alpha's job is queued, not yet
	// running, for the first frame. The barrier is released at cleanup too.
	gate := make(chan struct{})
	var gateOnce sync.Once
	openGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(openGate)
	x.env.Jobs.Enqueue(&frostui.Job{Source: "test", Key: "gate", Title: "Gate", Run: func(context.Context, *frostui.Progress) error {
		<-gate
		return nil
	}})
	fpConfirm(t, x.env, "Install")

	// Queued behind the gate, then running held inside the install.
	check := func(stage string) {
		t.Helper()
		tt.Frame()
		if n := starterCountText(tt, "Installing…"); n != 1 {
			t.Fatalf("%s: %d progress indications, want 1: %q", stage, n, tt.Texts())
		}
		ay, by := starterRowY(t, tt, "Alpha Browser"), starterRowY(t, tt, "Beta Browser")
		iy := starterRowY(t, tt, "Installing…")
		if d := iy - ay; d < -30 || d > 30 || iy-by > -30 && iy-by < 30 {
			t.Errorf("%s: progress at %v is not on Alpha (%v), Beta is at %v", stage, iy, ay, by)
		}
		if starterCountText(tt, "INSTALLED") != 1 {
			t.Errorf("%s: installed precedence lost: %q", stage, tt.Texts())
		}
		if _, ok := tt.Find("Install Beta Browser"); !ok {
			t.Errorf("%s: Beta shows no disabled Install", stage)
		}
		for _, name := range []string{"Beta Browser", "Alpha Browser"} {
			if starterAsks(t, x, tt, "Install "+name) {
				t.Errorf("%s: Install %s opened a dialog", stage, name)
				fpConfirm(t, x.env, "Cancel")
			}
			x.f.AskStarterInstall(starterCatalogueApp(t, x.f, "org.example."+name[:len(name)-len(" Browser")]))
			if x.env.Dialogs.Showing() {
				t.Errorf("%s: a direct ask opened a dialog for %s", stage, name)
			}
		}
		if starterCountText(tt, "Installing…") != 1 {
			t.Errorf("%s: progress changed after the clicks", stage)
		}
	}
	if !x.env.Jobs.Pending(string(SourceFlatpak), starterKey("org.example.Alpha")) {
		t.Fatal("the job is not pending right after the confirmation")
	}
	if cur := x.env.Jobs.Current(); cur == nil || cur.Key != "gate" || len(x.env.Jobs.Queued()) != 1 {
		t.Fatalf("Alpha is not queued behind the gate: current=%v queued=%d", cur, len(x.env.Jobs.Queued()))
	}
	check("queued")
	openGate()
	x.loop.RunUntil(t, func() bool { return slices.Contains(x.fake.log(), "install user org.example.Alpha") })
	check("running")
	x.f.AskStarterInstall(starterCatalogueApp(t, x.f, "org.example.Gamma"))
	if x.env.Dialogs.Showing() {
		t.Error("an installed app asked")
	}

	release()
	x.settle(t)
	tt.Frame()
	if n := starterCountText(tt, "Installing…"); n != 0 {
		t.Errorf("progress remains after release: %q", tt.Texts())
	}
	if !starterAsks(t, x, tt, "Install Beta Browser") {
		t.Fatalf("Beta has no action after release: %q", tt.Texts())
	}
	fpConfirm(t, x.env, "Cancel")
	if got := x.fake.log(); !slices.Equal(got, []string{"remote-add --user flathub", "install user org.example.Alpha"}) {
		t.Errorf("calls = %v, want only Alpha's install", got)
	}
}

// TestStarterOtherRowKeepsItsFailureAndRetriesAfterRelease: Beta's earlier
// failure stays visible and its Retry is disabled while Alpha installs.
func TestStarterOtherRowKeepsItsFailureAndRetriesAfterRelease(t *testing.T) {
	x := starterStart(t, starterConfig(starterFile(t, starterCatalogue), true, true, true), false, nil)
	tt := x.tester(900)
	x.f.starter.failed["org.example.Beta"] = "disk full"
	x.env.Changed()
	tt.Frame()
	release := starterHold(t, x)
	if !starterAsks(t, x, tt, "Install Alpha Browser") {
		t.Fatal("no confirmation")
	}
	fpConfirm(t, x.env, "Install")
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "disk full") {
		t.Errorf("failure detail lost: %q", tt.Texts())
	}
	if starterAsks(t, x, tt, "Retry Beta Browser") {
		t.Error("Retry is actionable while Alpha installs")
		fpConfirm(t, x.env, "Cancel")
	}
	if _, ok := tt.Find("Retry Beta Browser"); !ok {
		t.Error("no disabled Retry for Beta")
	}
	if n := starterCountText(tt, "Installing…"); n != 1 {
		t.Errorf("%d progress indications: %q", n, tt.Texts())
	}
	release()
	x.settle(t)
	tt.Frame()
	if !starterAsks(t, x, tt, "Retry Beta Browser") {
		t.Errorf("no Retry after release: %q", tt.Texts())
	}
}
