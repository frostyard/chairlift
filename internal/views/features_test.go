package views

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
	updexapi "github.com/frostyard/updex/v2/updex"
)

// featuresUIThread stands in for the UI thread: Env.Post queues functions, and
// the test runs them with settle.
type featuresUIThread struct{ frostuitest.Loop }

func newFeaturesUIThread() *featuresUIThread { return &featuresUIThread{} }

// settle runs posted functions until none arrives for a while: the
// backends' goroutines have ended and their results are applied.
func (u *featuresUIThread) settle(*testing.T) { u.Settle(60 * time.Millisecond) }

// fakeUpdex records what the Features domain asks of updex. It never runs
// updex or its service.
type fakeUpdex struct {
	mu        sync.Mutex
	calls     []string
	missing   bool
	features  []updex.Feature
	listErr   error
	checks    []updex.FeatureCheck
	checkErr  error
	toggleErr error
	results   []updex.FeatureUpdate
	updateErr error
	// hold, when set, keeps enable, disable and update running until it
	// is closed.
	hold chan struct{}
}

func (u *fakeUpdex) record(call string) {
	u.mu.Lock()
	u.calls = append(u.calls, call)
	u.mu.Unlock()
}

// Calls returns the calls so far, as "list", "check", "enable docker",
// "disable dev" and "update".
func (u *fakeUpdex) Calls() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.calls...)
}

func (u *fakeUpdex) count(call string) int {
	n := 0
	for _, c := range u.Calls() {
		if c == call {
			n++
		}
	}
	return n
}

// wait holds a change until hold closes or the job is canceled, as the real
// client returns when its context ends.
func (u *fakeUpdex) wait(ctx context.Context) error {
	if u.hold == nil {
		return nil
	}
	select {
	case <-u.hold:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (u *fakeUpdex) install(f *Features) {
	f.installed = func() bool { return !u.missing }
	f.list = func(context.Context) ([]updex.Feature, error) {
		u.record("list")
		u.mu.Lock()
		defer u.mu.Unlock()
		return append([]updex.Feature(nil), u.features...), u.listErr
	}
	f.check = func(context.Context) ([]updex.FeatureCheck, error) {
		u.record("check")
		u.mu.Lock()
		defer u.mu.Unlock()
		return append([]updex.FeatureCheck(nil), u.checks...), u.checkErr
	}
	f.enable = func(ctx context.Context, name string) error {
		u.record("enable " + name)
		if err := u.wait(ctx); err != nil {
			return err
		}
		return u.toggleErr
	}
	f.disable = func(ctx context.Context, name string) error {
		u.record("disable " + name)
		if err := u.wait(ctx); err != nil {
			return err
		}
		return u.toggleErr
	}
	f.update = func(ctx context.Context) ([]updex.FeatureUpdate, error) {
		u.record("update")
		if err := u.wait(ctx); err != nil {
			return nil, err
		}
		return u.results, u.updateErr
	}
}

// set changes what the fake answers, as the system would after a change.
func (u *fakeUpdex) set(fn func(u *fakeUpdex)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	fn(u)
}

func fakeFeature(name, description string, on bool, version string) updex.Feature {
	f := updex.Feature{Name: name, Description: description, Enabled: on}
	if version != "" {
		f.Transfers = []string{name}
		f.TransferStatus = []updexapi.TransferStatus{{Component: name, RunningVersion: version, LinkedVersion: version}}
	}
	return f
}

// snowFeatures are features as Snow Linux defines them, two of them on.
func snowFeatures() []updex.Feature {
	return []updex.Feature{
		fakeFeature("docker", "Docker Containers", true, "28.5.1"),
		fakeFeature("dev", "Development Tools", true, "2026.10"),
		fakeFeature("incus", "Incus", false, ""),
		fakeFeature("tailscale", "Tailscale VPN", false, ""),
		fakeFeature("podman", "Podman Containers", false, ""),
		fakeFeature("nix", "Nix Package Manager", false, ""),
	}
}

// snowChecks: docker has an update, dev is current.
func snowChecks() []updex.FeatureCheck {
	return []updex.FeatureCheck{
		{Feature: "docker", Results: []updex.CheckResult{{Component: "docker", CurrentVersion: "28.5.1", NewestVersion: "28.5.2", UpdateAvailable: true}}},
		{Feature: "dev", Results: []updex.CheckResult{{Component: "dev", CurrentVersion: "2026.10", NewestVersion: "2026.10"}}},
	}
}

type featuresHarness struct {
	env  *Env
	ui   *featuresUIThread
	fake *fakeUpdex
	f    *Features
	st   *Store
	page Page
}

func newFeaturesHarness(t *testing.T, cfg *config.Config, dryRun bool, fake *fakeUpdex) *featuresHarness {
	t.Helper()
	frostui.SetIcons(frostui.NewIcons(nil))
	u := newFeaturesUIThread()
	env := NewEnv(cfg, dryRun, u.Post)
	env.Now = func() time.Time { return time.Date(2026, 11, 10, 9, 30, 0, 0, time.Local) }
	f := NewFeatures(env)
	fake.install(f)
	st := &Store{Env: env, Features: f, System: NewSystem(env)}
	return &featuresHarness{env: env, ui: u, fake: fake, f: f, st: st, page: NewFeaturesPage(st)}
}

func (h *featuresHarness) start(t *testing.T) {
	t.Helper()
	h.f.Start()
	h.ui.settle(t)
}

// view makes the page and the confirmations, as the window does.
func (h *featuresHarness) view() { pageView(h.env, h.page)() }

func (h *featuresHarness) toasts() []string {
	var out []string
	for _, t := range h.env.TakeToasts() {
		out = append(out, t.Type+": "+t.Title)
	}
	return out
}

func enabledFeatures() *config.Config {
	return &config.Config{FeaturesPage: config.PageConfig{"features_group": {Enabled: true}}}
}

func TestFeaturesBackendsAreUpdexsOwn(t *testing.T) {
	f := NewFeatures(NewEnv(enabledFeatures(), false, func(fn func()) { fn() }))
	same := func(a, b any) bool { return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer() }
	for name, pair := range map[string][2]any{
		"installed": {f.installed, updex.IsInstalledCached},
		"list":      {f.list, updex.ListFeatures},
		"check":     {f.check, updex.CheckFeatures},
		"enable":    {f.enable, updex.EnableFeature},
		"disable":   {f.disable, updex.DisableFeature},
		"update":    {f.update, updex.UpdateFeatures},
	} {
		if !same(pair[0], pair[1]) {
			t.Errorf("%s is not internal/updex's own function", name)
		}
	}
}

func TestFeaturesListThenCheck(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)

	if got := h.fake.Calls(); strings.Join(got, ",") != "list,check" {
		t.Fatalf("calls = %v, want list then check", got)
	}
	if got := h.f.Summary(); got != (FeatureSummary{Known: true, On: 2, Total: 6}) {
		t.Errorf("Summary = %+v", got)
	}
	if got := h.f.groupDescription(); got != "1 ready · checked today at 09:30" {
		t.Errorf("description = %q", got)
	}
	if got := h.f.subtitle("docker"); got != "docker — update available for docker (v28.5.1 → v28.5.2)" {
		t.Errorf("docker subtitle = %q", got)
	}
	if got := h.f.subtitle("incus"); got != "" {
		t.Errorf("incus subtitle = %q, want its base subtitle", got)
	}
	if badge, tone := h.page.Badge(); badge != "1" || tone != frostui.Accent {
		t.Errorf("Badge = %q %v", badge, tone)
	}

	tt := ui.NewTester(h.view, 1360, 2000)
	for _, want := range []string{"Features", "2 of 6 on · system extensions that add to /usr without changing the image", "Docker Containers", "docker", "On · 28.5.1 · update ready", "Update available for docker (v28.5.1 → v28.5.2)", "Update features", "Check for updates", "1 ready · checked today at 09:30"} {
		if !tt.HasText(want) {
			t.Errorf("page lacks %q; it shows %q", want, tt.Texts())
		}
	}
	if sw := featureSwitches(tt, "docker, Docker Containers"); len(sw) != 2 || !sw[0].Checked || !sw[1].Checked {
		t.Errorf("docker tile and switch = %+v", sw)
	}
	// incus's description, "Incus", only repeats its name.
	if sw := featureSwitches(tt, "incus"); len(sw) != 1 || sw[0].Checked {
		t.Errorf("incus switch = %+v", sw)
	}
}

func TestFeaturesAnnounceManualChecksAndRetries(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
		features: snowFeatures(), checks: snowChecks(), listErr: errors.New("raw list output"),
	})
	tt := ui.NewTester(func() {
		h.env.SetAnnouncer(ui.Current().Announce)
		h.view()
	}, 1360, 2000)
	tt.UseScreenReader()
	h.start(t)
	tt.Frame()
	wantViewAnnouncements(t, tt) // Startup isn't a manual check.

	activate := func(label string) {
		t.Helper()
		if err := tt.Focus(label); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyEnter)
		wantBusyButtonFocus(t, tt, label, true)
		tt.Key(0, ui.KeyEnter) // Do not start another check while busy.
	}
	settle := func(want string) {
		t.Helper()
		h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
		tt.Frame()
		wantViewAnnouncements(t, tt, want)
	}
	const checking = "Checking features for updates…"
	activate("Try again")
	wantViewAnnouncements(t, tt, checking)
	settle("Could not list the features.")
	wantBusyButtonFocus(t, tt, "Try again", false)
	h.fake.set(func(fake *fakeUpdex) { fake.listErr = nil })
	activate("Try again")
	wantViewAnnouncements(t, tt, checking)
	settle("1 ready · checked today at 09:30")
	wantBusyButtonFocus(t, tt, "Check for updates", false)

	h.fake.set(func(fake *fakeUpdex) { fake.checkErr = errors.New("raw check output") })
	activate("Check for updates")
	wantViewAnnouncements(t, tt, checking)
	settle("1 ready · could not check Features")
	wantBusyButtonFocus(t, tt, "Check for updates", false)
	h.fake.set(func(fake *fakeUpdex) { fake.checkErr = nil })
	cmd := findCommand(h.page.Commands(), "features.check")
	if cmd == nil || cmd.Disabled {
		t.Fatal("Features check palette command is not available")
	}
	cmd.Run()
	h.env.Changed()
	tt.Frame()
	wantViewAnnouncements(t, tt, checking)
	settle("1 ready · checked today at 09:30")
}

func TestFeaturesOfferTheHeaderCheckOnEntryEvenWhenBusy(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures()})
	h.start(t)
	for _, busy := range []bool{false, true} {
		h.f.checking = busy
		tt := ui.NewTester(func() {
			var offered bool
			h.page.View(func(el ui.Element) {
				if !offered {
					el.AutoFocus()
					offered = true
				}
			})
		}, 1360, 1000)
		wantBusyButtonFocus(t, tt, "Check for updates", busy)
		tt.Close()
	}
}

func TestFeaturesKeepFocusOnRetryWithStaleListing(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures()})
	h.start(t)
	h.fake.set(func(f *fakeUpdex) { f.listErr = errors.New("listing failed") })
	h.f.load()
	h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
	tt := ui.NewTester(h.view, 1360, 1000)
	const retry = "Try again"
	if err := tt.Focus(retry); err != nil {
		t.Fatal(err)
	}
	h.fake.set(func(f *fakeUpdex) { f.listErr = nil })
	tt.Key(0, ui.KeyEnter)
	wantBusyButtonFocus(t, tt, retry, true)
	h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
	tt.Frame()
	wantBusyButtonFocus(t, tt, "Check for updates", false)
}

func TestFeaturesKeepFocusWithoutScrollingOnRedraw(t *testing.T) {
	for _, retry := range []bool{false, true} {
		name, role, label := "tile", ui.RoleSwitch, "demo-00"
		if retry {
			name, role, label = "retry", ui.RoleButton, "Try again"
		}
		t.Run(name, func(t *testing.T) {
			var features []updex.Feature
			for i := range 40 {
				features = append(features, updex.Feature{Name: fmt.Sprintf("demo-%02d", i), Enabled: i == 0})
			}
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features})
			h.start(t)
			if retry {
				// A failed re-list keeps the old rows under its retry banner.
				h.fake.set(func(f *fakeUpdex) { f.listErr = errors.New("listing failed") })
				h.f.load()
				h.ui.RunUntil(t, func() bool { return !h.f.loading })
			}
			tt := ui.NewTester(h.view, 1360, 700)
			before, ok := tt.AccessByRole(role, label)
			if !ok {
				t.Fatalf("%q not found", label)
			}
			if retry {
				if err := tt.Focus(label); err != nil {
					t.Fatal(err)
				}
			} else {
				// Focus the tile via mouse, dismissing its confirmation.
				tt.ClickAt(before.Bounds.Center())
				tt.Key(0, ui.KeyEscape)
			}
			tt.Scroll(ui.Point{X: 800, Y: 400}, 0, 660)
			before, ok = tt.AccessByRole(role, label)
			if !ok || !before.Offscreen || !before.Focused {
				t.Fatalf("expected focus to remain on the scrolled-away %q: %+v", label, before)
			}
			h.env.Changed()
			tt.Frame()
			after, ok := tt.AccessByRole(role, label)
			if !ok || !after.Focused || !after.Offscreen || after.UnclippedBounds != before.UnclippedBounds {
				t.Fatalf("redraw moved focus or scroll for %q: before %+v, after %+v", label, before, after)
			}
		})
	}
}

func TestFeaturesEnableAsksThenShowsTheInstalledFeatureWithoutAnUpdate(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 2000)

	if err := tt.Click("incus"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Turn on Incus?") || !tt.HasText("Needs administrator authentication.") {
		t.Fatalf("no confirmation: %q", tt.Texts())
	}
	if h.fake.count("enable incus") != 0 {
		t.Fatal("enable ran before the user agreed")
	}
	if row, _ := h.f.row("incus"); row.On {
		t.Fatal("incus flipped before the job ran")
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	if h.fake.count("enable incus") != 0 {
		t.Fatal("enable ran after Cancel")
	}

	if err := tt.Click("incus"); err != nil {
		t.Fatal(err)
	}
	// The service installs and activates the extension during Enable. These
	// are the state reads after it returns; no UpdateFeatures call is needed.
	h.fake.set(func(u *fakeUpdex) {
		u.features[2] = fakeFeature("incus", "Incus", true, "6.0.1")
		u.checks = append(u.checks, updex.FeatureCheck{Feature: "incus", Results: []updex.CheckResult{
			{Component: "incus", CurrentVersion: "6.0.1", NewestVersion: "6.0.1"},
		}})
	})
	if err := tt.Click("Turn on"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	tt.Frame()
	if h.fake.count("enable incus") != 1 {
		t.Fatalf("calls = %v, want one enable incus", h.fake.Calls())
	}
	if got := h.toasts(); len(got) != 1 || got[0] != "info: Saved the on setting for incus. Checking its current state." {
		t.Errorf("toasts = %q", got)
	}
	// After the change the page lists and checks again.
	if h.fake.count("list") != 2 || h.fake.count("check") != 2 {
		t.Errorf("calls = %v, want a second list and check", h.fake.Calls())
	}
	if h.fake.count("update") != 0 {
		t.Errorf("enable called the bulk update: %v", h.fake.Calls())
	}
	row, _ := h.f.row("incus")
	if !row.On || row.Version != "6.0.1" || !tt.HasText("On · 6.0.1") {
		t.Errorf("new feature not shown as on at 6.0.1: row %+v, view %q", row, tt.Texts())
	}
	if h.f.rowOffersUpdate(row) || slices.ContainsFunc(h.f.updatable(), func(r featureRow) bool { return r.Name == row.Name }) {
		t.Errorf("just-installed incus offered as an update: %s", h.f.subtitle(row.Name))
	}
}

func TestFeaturesEnableWaitsForTheEffectiveSetting(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	// Even a clean reply only confirms the save. An administrator override
	// still leaves the feature off, both before and after the listing.
	h.f.toggled("incus", "Incus", true, nil)
	if row, _ := h.f.row("incus"); row.On {
		t.Fatal("incus flipped before the effective setting was read")
	}
	h.ui.settle(t)
	if row, _ := h.f.row("incus"); row.On {
		t.Error("incus shows on even though its effective setting is off")
	}
}

func TestFeaturesEnableFailureCanLeaveTheSettingOn(t *testing.T) {
	failure := &updex.Error{Message: "The extensions could not be installed."}
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), toggleErr: failure})
	h.start(t)
	h.fake.set(func(u *fakeUpdex) {
		u.features[2].Enabled = true
		u.features[2].Transfers = []string{"incus"}
	})
	h.f.toggle("incus", "Incus", true)
	h.ui.settle(t)
	row, _ := h.f.row("incus")
	if !row.On || row.Version != "" {
		t.Errorf("partial change must show the effective setting but no installed version: %+v", row)
	}
	want := []string{"error: Could not finish turning on incus: " + failure.Message}
	if got := h.toasts(); !slices.Equal(got, want) {
		t.Errorf("toasts = %q, want %q", got, want)
	}
	if h.fake.count("enable incus") != 1 || h.fake.count("update") != 0 {
		t.Errorf("enable was retried or followed by a bulk update: %v", h.fake.Calls())
	}
}

func TestFeatureSwitchRegainsKeyboardFocusAfterConfirmation(t *testing.T) {
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	// A single off feature makes its tile appear when work starts, so this
	// also catches a shift in the list's identity during the rebuild.
	features := []updex.Feature{{Name: "incus"}}
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features, hold: hold})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 1000)
	const name = "incus"
	wantSwitch := func(busy bool) {
		t.Helper()
		switches := featureSwitches(tt, name)
		if len(switches) == 0 || !switches[len(switches)-1].Focused || switches[len(switches)-1].Busy != busy {
			t.Fatalf("list switch must be focused (busy %v): %+v", busy, switches)
		}
	}
	for range 6 {
		tt.Key(0, ui.KeyTab)
		if sw, ok := tt.AccessByRole(ui.RoleSwitch, name); ok && sw.Focused {
			break
		}
	}
	wantSwitch(false)
	tt.Key(0, ui.KeyEnter)
	if !h.env.Dialogs.Showing() {
		t.Fatal("Enter did not open the confirmation")
	}
	tt.Key(0, ui.KeyEscape)
	wantSwitch(false)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEnter) // Confirm; the fake service waits for the authentication result.
	wantSwitch(true)
	tt.SetWindowActive(false) // Simulate the authentication agent becoming active.
	h.fake.set(func(u *fakeUpdex) { u.features = []updex.Feature{{Name: name, Enabled: true}} })
	release()
	h.ui.settle(t)
	tt.SetWindowActive(true)
	tt.Frame()
	wantSwitch(false)
	if calls := h.fake.count("enable incus"); calls != 1 {
		t.Errorf("enable ran %d times, want once", calls)
	}
}

func TestFeatureTileRegainsKeyboardFocusAfterConfirmation(t *testing.T) {
	for _, moveFocus := range []bool{false, true} {
		name := "focus follows the removed tile to its list switch"
		if moveFocus {
			name = "the result does not steal focus after the user moves"
		}
		t.Run(name, func(t *testing.T) {
			hold := make(chan struct{})
			release := sync.OnceFunc(func() { close(hold) })
			t.Cleanup(release)
			const feature = "incus"
			features := []updex.Feature{{Name: feature, Enabled: true}, {Name: "dev", Enabled: true}}
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features, hold: hold})
			h.start(t)
			tt := ui.NewTester(h.view, 1360, 1000)
			wantTile := func(busy bool) {
				t.Helper()
				switches := featureSwitches(tt, feature)
				if len(switches) != 2 || !switches[0].Focused || switches[0].Busy != busy || switches[0].Disabled {
					t.Fatalf("tile must be focused (busy %v): %+v", busy, switches)
				}
			}
			for range 6 {
				tt.Key(0, ui.KeyTab)
				if sw, ok := tt.AccessByRole(ui.RoleSwitch, feature); ok && sw.Focused {
					break
				}
			}
			wantTile(false)
			tt.Key(0, ui.KeyEnter)
			if !h.env.Dialogs.Showing() {
				t.Fatal("Enter did not open the tile confirmation")
			}
			tt.Key(0, ui.KeyEscape)
			wantTile(false)
			tt.Key(0, ui.KeyEnter)
			if err := tt.Focus("Turn off"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			wantTile(true)
			tt.Key(0, ui.KeyEnter)
			if h.env.Dialogs.Showing() {
				t.Fatal("the busy tile reopened its confirmation")
			}
			if moveFocus {
				if err := tt.Focus("Check for updates"); err != nil {
					t.Fatal(err)
				}
			}
			h.fake.set(func(u *fakeUpdex) { u.features = []updex.Feature{{Name: feature}, {Name: "dev", Enabled: true}} })
			release()
			h.ui.settle(t)
			tt.Frame()
			switches := featureSwitches(tt, feature)
			if len(switches) != 1 || switches[0].Focused == moveFocus || switches[0].Busy || switches[0].Checked {
				t.Fatalf("wrong list switch after the tile was removed: %+v", switches)
			}
			if moveFocus {
				wantBusyButtonFocus(t, tt, "Check for updates", false)
			}
			if calls := h.fake.count("disable incus"); calls != 1 {
				t.Errorf("disable ran %d times, want once", calls)
			}
		})
	}
}

func TestFeaturesTurnOffRunsDisable(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	activityLog, err := activity.Open("", false)
	if err != nil {
		t.Fatal(err)
	}
	h.env.Activity = activityLog
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 2000)

	// The list's switch, after the tile of the same name, asks as the
	// tile does.
	sw := featureSwitches(tt, "dev, Development Tools")
	if len(sw) != 2 {
		t.Fatalf("dev tile and switch = %+v", sw)
	}
	tt.ClickAt(sw[1].Bounds.Center())
	if !tt.HasText("Turn off Development Tools?") {
		t.Fatalf("no confirmation: %q", tt.Texts())
	}
	// Another setting can keep the feature on, and updex's disable without
	// --now removes no file, so the text promises neither.
	const body = "This asks to set dev to off. An administrator setting can keep it on. No files are removed now."
	if !tt.HasText(body) {
		t.Errorf("confirmation texts = %q, want %q", tt.Texts(), body)
	}
	if err := tt.Click("Turn off"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	if got := h.fake.Calls(); !slices.Contains(got, "disable dev") || slices.Contains(got, "enable dev") {
		t.Errorf("calls = %v, want disable dev", got)
	}
	if got := h.toasts(); len(got) != 1 || got[0] != "info: dev set to off. No files were removed. An administrator setting can keep it on." {
		t.Errorf("toasts = %q", got)
	}
	if got := h.env.Activity.Recent(1); len(got) != 1 || got[0].Title != "Set to off: Development Tools" {
		t.Errorf("activity = %+v", got)
	}
}

func TestFeaturesToggleShowsBusyWhileItRuns(t *testing.T) {
	hold := make(chan struct{})
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), hold: hold})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 2000)

	h.f.AskToggle("incus", true)
	tt.Frame()
	if err := tt.Click("Turn on"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !h.f.busy("incus") {
		t.Fatal("no job pending for incus")
	}
	// The off feature has a tile while its job runs ("Working…"), and its
	// switch is marked busy beside a spinner.
	if !tt.HasText("Working…") || !tt.HasText("Working on Incus") {
		t.Errorf("no busy state: %q", tt.Texts())
	}
	// A second ask while the job runs asks nothing.
	h.f.AskToggle("incus", true)
	if h.env.Dialogs.Showing() {
		t.Error("asked again while the job runs")
	}
	close(hold)
	h.ui.settle(t)
	if h.f.busy("incus") {
		t.Error("incus is still busy")
	}
}

func TestFeaturesCanceledJobs(t *testing.T) {
	hold := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(hold) }) }
	defer release()
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), hold: hold})
	h.start(t)

	h.f.toggle("incus", "Incus", true)
	h.f.UpdateAll()
	if !h.f.busy("incus") || !h.f.updating() {
		t.Fatal("the jobs are not pending")
	}
	h.env.Jobs.CancelAll()
	h.ui.settle(t)
	if h.fake.count("update") != 0 {
		t.Error("the dropped update ran")
	}
	// The service goes on without its client: a stop cannot stop the toggle,
	// so it finishes first and the queue stays busy until it does.
	if !h.f.busy("incus") || !h.env.Jobs.Busy() || !h.env.Jobs.Stopping() {
		t.Fatalf("busy %v queue %v stopping %v: the queue freed while the toggle runs",
			h.f.busy("incus"), h.env.Jobs.Busy(), h.env.Jobs.Stopping())
	}
	release()
	h.ui.settle(t)
	got := h.toasts()
	if !slices.Contains(got, "info: Canceled: Updating features") {
		t.Errorf("toasts = %q, want the dropped update canceled", got)
	}
	if slices.Contains(got, "info: Canceled: Turning on Incus") {
		t.Errorf("toasts = %q: the toggle that ran was reported canceled", got)
	}
	if !slices.Contains(h.fake.Calls(), "enable incus") {
		t.Errorf("calls = %v, want the toggle's enable to have run", h.fake.Calls())
	}
	if h.env.Jobs.Busy() {
		t.Error("the queue is still busy after the toggle ended")
	}
}

// manyFeatures are thirty features, the first three on, as an image that
// ships dozens of them.
func manyFeatures() []updex.Feature {
	names := []string{
		"docker", "dev", "tailscale", "1password-cli", "1password", "bitwarden", "chatgpt", "claude-desktop",
		"coder", "code-server", "debdev", "edge", "gitdesktop", "github-copilot", "himmelblau", "incus",
		"k3s", "lemonade", "localsend", "lodge", "maild", "moonlight", "nix", "notesd", "obsidian",
		"paseo", "podman", "sunshine", "voxtype", "vscode",
	}
	out := make([]updex.Feature, 0, len(names))
	for i, name := range names {
		version := ""
		if i < 3 {
			version = "1.0"
		}
		out = append(out, fakeFeature(name, strings.ToUpper(name[:1])+name[1:]+" feature", i < 3, version))
	}
	return out
}

// countText is how many times s is drawn.
func countText(tt *ui.Tester, s string) int {
	n := 0
	for _, text := range tt.Texts() {
		if text == s {
			n++
		}
	}
	return n
}

func TestFeaturesTilesShowOnlyFeaturesThatAreOn(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: manyFeatures()})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 2600)

	// A feature that is on has a tile and a row, each with a switch named
	// by its name and description; one that is off only a row.
	if sw := featureSwitches(tt, "docker, Docker feature"); len(sw) != 2 {
		t.Errorf("docker has %d switches, want a tile and a row", len(sw))
	}
	if sw := featureSwitches(tt, "incus, Incus feature"); len(sw) != 1 {
		t.Errorf("incus, which is off, has %d switches, want only its row", len(sw))
	}
	if n := countText(tt, "incus"); n != 1 {
		t.Errorf("incus is drawn %d times, want only its row", n)
	}
	if !tt.HasText("27 more in the list below") {
		t.Errorf("no count of the others: %q", tt.Texts())
	}
	// Clicking a tile asks, as the switch does.
	if err := tt.Click("tailscale, Tailscale feature"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Turn off Tailscale feature?") {
		t.Errorf("the tile did not ask: %q", tt.Texts())
	}
	// An off feature's row says nothing more than its switch.
	if tt.HasText("Off") {
		t.Error("a row still reads Off")
	}

	none := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures()[2:]})
	none.start(t)
	tt = ui.NewTester(none.view, 1360, 1200)
	if !tt.HasText("No features are on. Turn one on in the list below.") {
		t.Errorf("page shows %q", tt.Texts())
	}
	if tt.HasText("more in the list below") {
		t.Error("counted the others although no tile is shown")
	}
}

// featureSwitches returns what assistive technology reads of the switches
// named label, in reading order: a tile's first, then the list's.
func featureSwitches(tt *ui.Tester, label string) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleSwitch && a.Name == label {
			out = append(out, a)
		}
	}
	return out
}

// A feature's tile and row show its sysext name first, as its title, and
// its description after it in the row only; the tile and the row's switch
// are named by both, and a feature with no description shows its name
// once.
func TestFeaturesShowTheNameFirst(t *testing.T) {
	const (
		desc    = "Bitwarden password manager, with its browser integration and command line"
		version = "5+29.10.2-1~debian.13~trixie"
	)
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: []updex.Feature{
		fakeFeature("bitwarden", desc, true, version),
		fakeFeature("incus", "Containers and virtual machines", false, ""),
		fakeFeature("obsidian", "", false, ""),
	}})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 1200)

	// The tile: a switch named by the name and the description, which
	// shows the name as its title and the version on its line.
	sw := featureSwitches(tt, "bitwarden, "+desc)
	if len(sw) != 2 {
		t.Fatalf("bitwarden has %d switches named by name and description, want a tile and a row: %q", len(sw), tt.Texts())
	}
	if want := "On · " + version; sw[0].Description != want {
		t.Errorf("bitwarden tile describes itself as %q, want %q", sw[0].Description, want)
	}
	if n := countText(tt, "bitwarden"); n != 2 {
		t.Errorf("bitwarden's name is drawn %d times, want the tile's title and the row's", n)
	}
	if n := countText(tt, desc); n != 1 {
		t.Errorf("bitwarden's description is drawn %d times, want only in its row", n)
	}

	// The row: the name, then the description on its right.
	name, okName := tt.Find("incus")
	line, okLine := tt.Find("Containers and virtual machines")
	if !okName || !okLine {
		t.Fatalf("incus row lacks its name or description: %q", tt.Texts())
	}
	if name.X >= line.X {
		t.Errorf("incus row shows its description at x=%.0f before its name at x=%.0f", line.X, name.X)
	}
	if sw := featureSwitches(tt, "incus, Containers and virtual machines"); len(sw) != 1 {
		t.Errorf("incus has %d switches named by name and description, want its row's", len(sw))
	}

	// No description: the name drawn once (Texts holds the switch's name
	// too), and the switch named by it.
	sw = featureSwitches(tt, "obsidian")
	if len(sw) != 1 {
		t.Errorf("obsidian has %d switches named obsidian, want its row's", len(sw))
	}
	if n := countText(tt, "obsidian") - len(sw); n != 1 {
		t.Errorf("obsidian is drawn %d times, want once", n)
	}
}

func TestFeaturesToggleDryRunChangesNothing(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), true, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)

	h.f.AskToggle("incus", true)
	tt := ui.NewTester(h.view, 1360, 2000)
	if !tt.HasText("Dry run: Snow Manager only logs the request it would make.") {
		t.Errorf("the dry-run confirmation says %q", tt.Texts())
	}
	if err := tt.Click("Turn on"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	if row, _ := h.f.row("incus"); row.On {
		t.Error("a dry run turned incus on")
	}
	if got := h.toasts(); len(got) != 1 || got[0] != "info: [DRY-RUN] Preview: would turn on incus and try to install and activate its extensions — no changes made" {
		t.Errorf("toasts = %q", got)
	}
	if h.fake.count("list") != 1 {
		t.Errorf("a dry run listed again: %v", h.fake.Calls())
	}
}

func TestFeaturesToggleFailureKeepsTheState(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), toggleErr: errors.New("not authorized")})
	h.start(t)

	h.f.AskToggle("docker", false)
	tt := ui.NewTester(h.view, 1360, 2000)
	if err := tt.Click("Turn off"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	tt.Frame()
	if row, _ := h.f.row("docker"); !row.On {
		t.Error("a failed disable turned docker off")
	}
	if sw := featureSwitches(tt, "docker, Docker Containers"); len(sw) != 2 || !sw[0].Checked || !sw[1].Checked {
		t.Errorf("docker tile and switch = %+v; want them on again", sw)
	}
	if got := h.toasts(); len(got) != 1 || got[0] != "error: Could not set docker to off: not authorized" {
		t.Errorf("toasts = %q", got)
	}
	if h.fake.count("list") != 2 {
		t.Errorf("calls = %v, want a second list to show the real state", h.fake.Calls())
	}
}

// What the page says after a change comes from the service's answer. After a
// lost connection or an unreadable answer it says that it does not know, claims
// and records nothing, and reads the state again: the change can have finished.
func TestFeaturesToggleSaysWhatHappened(t *testing.T) {
	const (
		failed     = "Turning on Incus failed: "
		canceled   = "Canceled: Turning on Incus"
		unanswered = "✓ Turning on Incus: result unknown"
	)
	for name, tc := range map[string]struct {
		err   error
		toast string
		// console starts the line that ends the job in the console.
		console string
		state   frostui.JobState
	}{
		"the service's own text": {
			&updex.Error{Message: "This system has no feature with this name. Nothing was changed."},
			"error: Could not finish turning on incus: This system has no feature with this name. Nothing was changed.",
			failed, frostui.JobFailed,
		},
		"no permission": {
			&updex.NotPermittedError{},
			"info: Canceled: incus was not set to on. Administrator permission was not given, so nothing changed.",
			canceled, frostui.JobCanceled,
		},
		"not started": {
			&updex.NotStartedError{Reason: "the updex service is not available"},
			"error: Nothing was changed: the updex service is not available.",
			failed, frostui.JobFailed,
		},
		"old system": {
			&updex.NotStartedError{Reason: updex.NeedsNewerSystem},
			"error: Nothing was changed: this needs a newer system, with systemd 262 or later.",
			failed, frostui.JobFailed,
		},
		"connection lost": {
			&updex.OutcomeUnknownError{Err: errors.New("EOF")},
			"error: Snow Manager lost the connection to the updex service and does not know whether incus was set to on. It lists the features again now.",
			unanswered, frostui.JobDone,
		},
		"unreadable answer": {
			&updex.OutcomeUnknownError{Err: errors.New("not JSON"), Unreadable: true},
			"error: Snow Manager could not read the answer of the updex service and does not know whether incus was set to on. It lists the features again now.",
			unanswered, frostui.JobDone,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), toggleErr: tc.err})
			activityLog, err := activity.Open("", false)
			if err != nil {
				t.Fatal(err)
			}
			h.env.Activity = activityLog
			h.start(t)
			h.f.toggle("incus", "Incus", true)
			h.ui.settle(t)
			if got := h.toasts(); !slices.Equal(got, []string{tc.toast}) {
				t.Errorf("toasts = %q, want %q", got, tc.toast)
			}
			if hist := h.env.Jobs.History(); len(hist) != 1 || hist[0].State != tc.state {
				t.Errorf("job history = %+v, want one job in state %v", hist, tc.state)
			}
			var said []string
			for _, line := range h.env.Console.Lines(nil, "") {
				said = append(said, line.Text)
			}
			if !slices.ContainsFunc(said, func(line string) bool { return strings.HasPrefix(line, tc.console) }) {
				t.Errorf("console says %q, want %q", said, tc.console)
			}
			if tc.state != frostui.JobFailed && strings.Contains(strings.Join(said, "\n"), "failed") {
				t.Errorf("console says %q, want no failure", said)
			}
			if got := activityLog.Recent(1); len(got) != 0 {
				t.Errorf("recorded %+v, want nothing", got)
			}
			if row, _ := h.f.row("incus"); row.On {
				t.Error("incus shows on, but updex lists it as off")
			}
			if h.fake.count("enable incus") != 1 || h.fake.count("list") != 2 {
				t.Errorf("calls = %v, want one enable and a second list", h.fake.Calls())
			}

			// The change did finish: the listing shows it.
			h.fake.set(func(u *fakeUpdex) {
				u.features = snowFeatures()
				for i := range u.features {
					u.features[i].Enabled = u.features[i].Enabled || u.features[i].Name == "incus"
				}
			})
			h.f.toggle("incus", "Incus", true)
			h.ui.settle(t)
			if row, _ := h.f.row("incus"); !row.On {
				t.Error("incus shows off, but updex lists it as on")
			}
		})
	}
}

// A panic in the call must not read as a saved setting.
func TestFeaturesTogglePanicIsNoSuccess(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	activityLog, err := activity.Open("", false)
	if err != nil {
		t.Fatal(err)
	}
	h.env.Activity = activityLog
	h.start(t)
	h.f.enable = func(context.Context, string) error { panic("boom") }
	h.f.toggle("incus", "Incus", true)
	h.ui.settle(t)
	if got := h.toasts(); len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], "boom") {
		t.Errorf("toasts = %q, want one error that names the panic", got)
	}
	if got := activityLog.Recent(1); len(got) != 0 {
		t.Errorf("recorded %+v, want nothing", got)
	}
	if row, _ := h.f.row("incus"); row.On {
		t.Error("incus shows on after a panic")
	}
	if h.fake.count("list") != 2 {
		t.Errorf("calls = %v, want a second list", h.fake.Calls())
	}
}

func TestUpdatesFeatureOfferDoesNotPromiseARestart(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	updates := newUpdatesPage(h.env, func() []UpdateSource { return []UpdateSource{h.f.Source()} })
	tt := ui.NewTester(pageView(h.env, updates), 1128, 1600)
	if !tt.HasText("One update covers all features that are on. Changes can take effect right away.") {
		t.Errorf("feature update offer should explain live activation; page shows %q", tt.Texts())
	}
	for _, text := range tt.Texts() {
		lower := strings.ToLower(text)
		if strings.Contains(lower, "restart") || strings.Contains(lower, "reboot") {
			t.Errorf("feature update offer mentions a restart without an update result: %q", text)
		}
	}
}

// A switch is no update: the Updates page counts it neither in the progress of
// the run nor in its summary, but it still counts an update beside it.
func TestUpdatesRunLeavesOutFeatureToggles(t *testing.T) {
	hold := make(chan struct{})
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
		features: snowFeatures(), checks: snowChecks(), hold: hold,
		toggleErr: &updex.OutcomeUnknownError{Err: errors.New("EOF")},
	})
	h.start(t)
	srcs := []UpdateSource{h.f.Source()}
	updates := newUpdatesPage(h.env, func() []UpdateSource { return srcs })
	h.f.toggle("incus", "Incus", true)
	if !h.f.busy("incus") {
		t.Error("the change does not show as running")
	}
	updates.track(srcs)
	if len(updates.run) != 0 {
		t.Errorf("the run holds %v, want no job of a switch", updKeys(updates.run))
	}
	jobs := func() (out []string) {
		for _, text := range ui.NewTester(pageView(h.env, updates), 1128, 3000).Texts() {
			if strings.HasPrefix(text, "Job ") || strings.HasSuffix(text, "%") {
				out = append(out, text)
			}
		}
		return out
	}
	if got := jobs(); len(got) != 0 {
		t.Errorf("a switch alone shows the progress %q, want none", got)
	}
	h.f.UpdateAll()
	if got := jobs(); !slices.Equal(got, []string{"Job 1 of 1", "0%"}) {
		t.Errorf("a switch and one update show the progress %q, want only the update", got)
	}
	close(hold)
	h.ui.settle(t)
	if s := frostui.RunSummary(updates.run); s != "1 done" {
		t.Errorf("run summary = %q, want only the update", s)
	}
}

// The run card shows progress only while an update waits or runs. A switch that
// queued before, after or between updates changes nothing in it.
func TestUpdatesRunCardBesideFeatureToggles(t *testing.T) {
	for _, c := range []struct {
		name string
		jobs []string // "switch", or how an update ends
		want []string // the card while each job runs, then after the last
	}{
		{"switch alone", []string{"switch"}, []string{"", ""}},
		{"update alone", []string{"done"}, []string{"Job 1 of 1 0%", "Last run: 1 done"}},
		{"failed then done", []string{"failed", "done"}, []string{"Job 1 of 2 0%", "Job 2 of 2 50%", "Last run: 1 done · 1 failed"}},
		{"switch before done", []string{"switch", "done"}, []string{"Job 1 of 1 0%", "Job 1 of 1 0%", "Last run: 1 done"}},
		{"switch before failed", []string{"switch", "failed"}, []string{"Job 1 of 1 0%", "Job 1 of 1 0%", "Last run: 1 failed"}},
		{"switch after done", []string{"done", "switch"}, []string{"Job 1 of 1 0%", "Last run: 1 done", "Last run: 1 done"}},
		{"switch after failed", []string{"failed", "switch"}, []string{"Job 1 of 1 0%", "Last run: 1 failed", "Last run: 1 failed"}},
		{"switch between", []string{"failed", "switch", "done"}, []string{"Job 1 of 2 0%", "Job 2 of 2 50%", "Job 2 of 2 50%", "Last run: 1 done · 1 failed"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, q, p, _, _, _, _ := updSetup(t)
			card := func() string {
				var out []string
				for _, text := range ui.NewTester(pageView(env, p), 1128, 1780).Texts() {
					if strings.HasPrefix(text, "Job ") || strings.HasSuffix(text, "%") || strings.HasPrefix(text, "Last run: ") {
						out = append(out, text)
					}
				}
				return strings.Join(out, " ")
			}
			var jobs []*frostui.Job
			var release []chan struct{}
			for i, kind := range c.jobs {
				key, hold := fmt.Sprintf("update-%d", i), make(chan struct{})
				if kind == "switch" {
					key = featureToggleKey + "incus"
				}
				release = append(release, hold)
				jobs = append(jobs, &frostui.Job{Source: string(SourceFeatures), Key: key, Run: func(context.Context, *frostui.Progress) error {
					<-hold
					if kind == "failed" {
						return errors.New("no network")
					}
					return nil
				}})
			}
			env.Jobs.Enqueue(jobs...)
			for i, job := range jobs {
				if got := card(); got != c.want[i] {
					t.Errorf("while job %d runs the card shows %q, want %q", i+1, got, c.want[i])
				}
				close(release[i])
				q.RunUntil(t, func() bool { return job.State.Ended() })
			}
			if got := card(); got != c.want[len(jobs)] {
				t.Errorf("after the run the card shows %q, want %q", got, c.want[len(jobs)])
			}
		})
	}
}

// updex's answer to a change does not say whether a restart is needed, so the
// page claims none; its check does say so, and the row shows it.
func TestFeaturesToggleShowsARestartOnlyFromUpdex(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures()})
	h.start(t)
	h.f.AskToggle("incus", true)
	tt := ui.NewTester(h.view, 1360, 2000)
	const body = "Turning on incus asks updex to download and activate its extensions now. This can also apply other pending extension changes. An administrator setting can keep the feature off."
	if !tt.HasText(body) {
		t.Errorf("the confirmation says %q, want %q", tt.Texts(), body)
	}
	for _, text := range tt.Texts() {
		if strings.Contains(strings.ToLower(text), "reboot") || strings.Contains(strings.ToLower(text), "restart") {
			t.Errorf("%q claims a restart before updex named one", text)
		}
	}
	if err := tt.Click("Turn on"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	for _, toast := range h.toasts() {
		if strings.Contains(strings.ToLower(toast), "reboot") || strings.Contains(strings.ToLower(toast), "restart") {
			t.Errorf("toast %q claims a restart that updex did not name", toast)
		}
	}

	h.fake.set(func(u *fakeUpdex) {
		u.checks = []updex.FeatureCheck{{Feature: "docker", Results: []updex.CheckResult{{Component: "docker", CurrentVersion: "1", NewestVersion: "1", PendingReboot: true}}}}
	})
	h.f.toggle("docker", "Docker", false)
	h.ui.settle(t)
	tt.Frame()
	if !tt.HasText("Changes apply after reboot") {
		t.Errorf("page shows %q, want the restart that updex reports", tt.Texts())
	}
}

func TestFeaturesMaskedCannotBeToggled(t *testing.T) {
	features := snowFeatures()
	features[2].Masked = true
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features, checks: snowChecks()})
	h.start(t)
	h.f.AskToggle("incus", true)
	if h.env.Dialogs.Showing() {
		t.Error("asked to turn on a masked feature")
	}
	for _, cmd := range h.page.Commands() {
		if strings.Contains(cmd.ID, "incus") {
			t.Errorf("command %q for a masked feature", cmd.ID)
		}
	}
}

func TestFeaturesUpdateRunsOnceAndRechecks(t *testing.T) {
	results := []updex.FeatureUpdate{{Feature: "docker", Results: []updex.TransferUpdate{{Component: "docker", Version: "28.5.2", Downloaded: true, Linked: true}}}}
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), results: results})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 2000)

	if err := tt.Click("Update features"); err != nil {
		t.Fatal(err)
	}
	// The row's button queues nothing more while the update waits.
	h.f.UpdateAll()
	h.ui.settle(t)
	if h.fake.count("update") != 1 {
		t.Fatalf("calls = %v, want one update", h.fake.Calls())
	}
	if got := h.toasts(); len(got) != 1 || got[0] != "info: Features updated." {
		t.Errorf("toasts = %q", got)
	}
	if h.fake.count("check") != 2 {
		t.Errorf("calls = %v, want a check after the update", h.fake.Calls())
	}
}

func TestFeaturesUpdateActivationIncomplete(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
		features: snowFeatures(), checks: snowChecks(),
		updateErr: &updex.ActivationIncompleteError{Message: "sysext refresh failed"},
	})
	h.start(t)
	h.f.UpdateAll()
	h.ui.settle(t)
	if got := h.toasts(); len(got) != 1 || got[0] != "error: Features merged, but activation did not finish. Reboot to finish." {
		t.Errorf("toasts = %q", got)
	}
	if h.fake.count("check") != 2 {
		t.Errorf("calls = %v, want a check after the update", h.fake.Calls())
	}
}

// The outcomes of the service call that are neither a result nor a failed
// update: one toast that says so, a fresh check, no second run, no activity.
func TestFeaturesUpdateWithoutAResult(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		toast string
		state frostui.JobState
	}{
		{"canceled", &updex.NotPermittedError{}, "info: Canceled: Updating features.", frostui.JobCanceled},
		{"service missing", &updex.NotStartedError{Reason: "the updex update service is not available"}, "error: Nothing was updated: ", frostui.JobFailed},
		{"connection lost", &updex.OutcomeUnknownError{Err: errors.New("EOF")}, "error: Snow Manager lost the connection", frostui.JobFailed},
		{"answer unreadable", &updex.OutcomeUnknownError{Unreadable: true, Err: errors.New("features is not a list")}, "error: Snow Manager could not read the answer of the update service and does not know whether the update finished.", frostui.JobFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
				features: snowFeatures(), checks: snowChecks(), updateErr: tc.err,
			})
			activityLog, err := activity.Open("", false)
			if err != nil {
				t.Fatal(err)
			}
			h.env.Activity = activityLog
			h.start(t)
			h.f.UpdateAll()
			h.ui.settle(t)
			if got := h.toasts(); len(got) != 1 || !strings.HasPrefix(got[0], tc.toast) {
				t.Errorf("toasts = %q, want one with %q", got, tc.toast)
			}
			if hist := h.env.Jobs.History(); len(hist) != 1 || hist[0].State != tc.state {
				t.Errorf("job history = %+v, want one job in state %v", hist, tc.state)
			}
			if h.fake.count("update") != 1 || h.fake.count("check") != 2 {
				t.Errorf("calls = %v, want one update and a check after it", h.fake.Calls())
			}
			if got := activityLog.Recent(10); len(got) != 0 {
				t.Errorf("activity = %+v, want none", got)
			}
			if len(h.f.Source().Items()) == 0 {
				t.Error("the update is no longer offered")
			}
		})
	}
}

func TestFeaturesUpdateDryRunDoesNotRecheck(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), true, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	h.f.UpdateAll()
	h.ui.settle(t)
	if got := h.toasts(); len(got) != 1 || got[0] != "info: [DRY-RUN] Preview: features would be updated — no changes made" {
		t.Errorf("toasts = %q", got)
	}
	if h.fake.count("check") != 1 {
		t.Errorf("a dry run checked again: %v", h.fake.Calls())
	}
}

func TestFeaturesCheckGenerationGate(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)

	older := h.f.featureCheck.Begin()
	newer := h.f.featureCheck.Begin()
	// The newer check says docker is current now.
	current := []updex.FeatureCheck{{Feature: "docker", Results: []updex.CheckResult{{Component: "docker", CurrentVersion: "28.5.2", NewestVersion: "28.5.2"}}}}
	h.f.checkFeatureUpdates(newer, current, nil)
	if got := h.f.subtitle("docker"); got != "docker — v28.5.2" {
		t.Fatalf("docker subtitle = %q", got)
	}
	// The older check ends late with its update and publishes nothing.
	h.f.checkFeatureUpdates(older, snowChecks(), nil)
	if got := h.f.subtitle("docker"); got != "docker — v28.5.2" {
		t.Errorf("a stale check replaced the rows: %q", got)
	}
	if n := len(h.f.updatable()); n != 0 {
		t.Errorf("updatable = %d after the stale check", n)
	}
	// A failed check keeps the rows and says it failed.
	failed := h.f.featureCheck.Begin()
	h.f.checkFeatureUpdates(failed, nil, errors.New("offline"))
	if got := h.f.groupDescription(); got != "Could not check Features" {
		t.Errorf("description = %q", got)
	}
	if got := h.f.subtitle("docker"); got != "docker — v28.5.2" {
		t.Errorf("a failed check replaced the rows: %q", got)
	}
}

func TestFeaturesRecheckSaysWhatItLeftOut(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	if !strings.Contains(h.f.subtitle("docker"), "update available") {
		t.Fatalf("docker subtitle = %q", h.f.subtitle("docker"))
	}
	// The next check does not answer for docker: nothing took its update
	// back, so the offer stays.
	h.fake.set(func(u *fakeUpdex) { u.checks = snowChecks()[1:] })
	h.f.Refresh()
	h.ui.settle(t)
	if got := h.f.subtitle("docker"); !strings.Contains(got, "update available") {
		t.Errorf("docker subtitle = %q", got)
	}
	if got := h.f.groupDescription(); got != "1 ready · could not check Features (docker) · checked today at 09:30" {
		t.Errorf("description = %q", got)
	}
	if len(h.f.Source().Jobs()) != 1 || !h.f.rowOffersUpdate(h.f.features[0]) {
		t.Error("docker's update can no longer be run")
	}

	// An answer takes it back; after that there is nothing to keep.
	current := updex.FeatureCheck{Feature: "docker", Results: []updex.CheckResult{{Component: "docker", CurrentVersion: "28.5.2", NewestVersion: "28.5.2"}}}
	for _, checks := range [][]updex.FeatureCheck{{current, snowChecks()[1]}, snowChecks()[1:]} {
		h.fake.set(func(u *fakeUpdex) { u.checks = checks })
		h.f.Refresh()
		h.ui.settle(t)
		if len(h.f.updatable()) != 0 {
			t.Errorf("docker is still offered after %+v", checks)
		}
	}
	if got := h.f.subtitle("docker"); got != "docker — could not check" {
		t.Errorf("docker subtitle = %q", got)
	}
}

// Components answer one by one.
func TestKeepUnanswered(t *testing.T) {
	offer := func(c string) updex.CheckResult {
		return updex.CheckResult{Component: c, CurrentVersion: "1", NewestVersion: "2", UpdateAvailable: true}
	}
	current := func(c string) updex.CheckResult {
		return updex.CheckResult{Component: c, CurrentVersion: "2", NewestVersion: "2"}
	}
	wait := updex.CheckResult{Component: "b", NeedsImage: "needs image >= 9"}
	for _, c := range []struct {
		name             string
		earlier, results []updex.CheckResult
		inactive         []updex.InactiveTransfer
		want             []updex.CheckResult
	}{
		{"one of two answers", []updex.CheckResult{offer("a"), offer("b")}, []updex.CheckResult{current("a")}, nil,
			[]updex.CheckResult{current("a"), offer("b")}},
		{"inactive is an answer", []updex.CheckResult{offer("a"), offer("b")}, []updex.CheckResult{current("a")},
			[]updex.InactiveTransfer{{Component: "b"}}, []updex.CheckResult{current("a")}},
		{"a wait stays", []updex.CheckResult{wait}, []updex.CheckResult{current("a")}, nil,
			[]updex.CheckResult{current("a"), wait}},
		{"but hides no new update", []updex.CheckResult{wait}, []updex.CheckResult{offer("a")}, nil,
			[]updex.CheckResult{offer("a")}},
	} {
		if got := keepUnanswered(c.earlier, c.results, c.inactive); !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// What a partial check did not answer for keeps the time of the last whole one.
func TestFeaturesPartialCheckKeepsTheOlderTime(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	at := h.env.Now().AddDate(0, 0, 1)
	h.env.Now = func() time.Time { return at }
	refresh := func(want string, set func(*fakeUpdex)) {
		t.Helper()
		h.fake.set(set)
		h.f.Refresh()
		h.ui.settle(t)
		srcs := []UpdateSource{ovFake(SourceFlatpak, at), h.f.Source()}
		if got := updateHeader(srcs, at); got != want {
			t.Errorf("header = %q, want %q", got, want)
		}
	}
	refresh("1 ready · could not check Features (docker) · checked yesterday at 09:30", func(u *fakeUpdex) { u.checks = snowChecks()[1:] })
	refresh("1 ready · could not check Features", func(u *fakeUpdex) { u.checkErr = errors.New("offline") })
	refresh("1 ready · could not check Features (docker) · checked yesterday at 09:30", func(u *fakeUpdex) { u.checkErr = nil })
	refresh("1 ready · checked today at 09:30", func(u *fakeUpdex) { u.checks = snowChecks() })
}

// A listing without the component ends its offer, also when the check after it
// fails.
func TestFeaturesListingEndsTheOfferOfAGoneComponent(t *testing.T) {
	for name, change := range map[string]func(*updex.Feature){
		"component gone": func(f *updex.Feature) { f.Transfers = []string{"docker-new"} },
		"feature off":    func(f *updex.Feature) { f.Enabled = false },
	} {
		t.Run(name, func(t *testing.T) {
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
			h.start(t)
			h.fake.set(func(u *fakeUpdex) {
				u.checkErr = errors.New("offline")
				u.features = snowFeatures()
				change(&u.features[0])
			})
			h.f.Refresh()
			h.ui.settle(t)
			if items := h.f.Source().Items(); len(items) != 0 || strings.Contains(h.f.subtitle("docker"), "update") {
				t.Errorf("still offered: %+v, %q", items, h.f.subtitle("docker"))
			}
			if got := h.f.groupDescription(); got != "Could not check Features" {
				t.Errorf("description = %q", got)
			}
		})
	}
}

// updex says that docker is inactive, while no other component can be checked.
func TestFeaturesInactiveAnswerEndsAnOfferWhileOthersFail(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	h.fake.set(func(u *fakeUpdex) {
		u.checks = []updex.FeatureCheck{{Feature: "docker", Inactive: []updex.InactiveTransfer{{Component: "docker"}}}, {Feature: "dev"}}
	})
	h.f.Refresh()
	h.ui.settle(t)
	if items := h.f.Source().Items(); len(items) != 0 {
		t.Errorf("still offered: %+v", items)
	}
	if got := h.f.groupDescription(); !strings.HasPrefix(got, "Could not check Features (dev)") {
		t.Errorf("description = %q", got)
	}
}

func TestFeaturesSourceItemsAndJobs(t *testing.T) {
	features := snowFeatures()
	features[1].Transfers = []string{"dev-a", "dev-b"}
	checks := append(snowChecks(), updex.FeatureCheck{Feature: "dev", Results: []updex.CheckResult{
		{Component: "dev-a", CurrentVersion: "1", NewestVersion: "2", UpdateAvailable: true},
		{Component: "dev-b", CurrentVersion: "1", NewestVersion: "3", UpdateAvailable: true},
	}})
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features, checks: checks})
	h.start(t)
	src := h.f.Source()

	st := src.Status()
	if !st.Available || st.Checking || st.Err != "" || st.CheckedAt.IsZero() {
		t.Errorf("Status = %+v", st)
	}
	if st.Note != "2 of 6 on · one update covers them all" {
		t.Errorf("Note = %q", st.Note)
	}
	items := src.Items()
	if len(items) != 2 {
		t.Fatalf("Items = %+v", items)
	}
	if got := items[0]; got.Key != "docker" || got.Title != "Docker Containers" || got.From != "28.5.1" || got.To != "28.5.2" || got.Action != "Update" {
		t.Errorf("docker item = %+v", got)
	}
	if got := items[1]; got.Key != "dev" || got.From != "" || got.To != "" {
		t.Errorf("dev item = %+v; two components have no single version", got)
	}

	all := src.Jobs()
	some := src.Jobs("dev")
	if len(all) != 1 || len(some) != 1 || all[0].Key != featuresUpdateKey || all[0].Source != string(SourceFeatures) {
		t.Fatalf("Jobs() = %v, Jobs(dev) = %v; want the one update job", all, some)
	}
	h.env.Jobs.Enqueue(all[0])
	if again := src.Jobs(); len(again) != 0 {
		t.Errorf("Jobs while the update waits = %v", again)
	}
	h.ui.settle(t)
	if h.fake.count("update") != 1 {
		t.Errorf("calls = %v", h.fake.Calls())
	}
}

// Each real item names the one job that updates every feature, so its step
// follows that job. A hand-set JobKey on a fake would not see the line go.
func TestFeatureItemsFollowTheirSharedJob(t *testing.T) {
	checks := append(snowChecks(), updex.FeatureCheck{Feature: "dev", Results: []updex.CheckResult{
		{Component: "dev-a", CurrentVersion: "1", NewestVersion: "2", UpdateAvailable: true},
	}})
	hold := make(chan struct{})
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: checks, hold: hold})
	h.start(t)
	src := h.f.Source()
	items := src.Items()
	if len(items) != 2 {
		t.Fatalf("Items = %+v, want two", items)
	}
	for _, it := range items {
		if it.JobKey != featuresUpdateKey {
			t.Errorf("%s: JobKey = %q, want %q", it.Key, it.JobKey, featuresUpdateKey)
		}
	}
	srcs := []UpdateSource{src}
	p := newUpdatesPage(h.env, func() []UpdateSource { return srcs })
	h.env.Jobs.Enqueue(src.Jobs()...)
	p.track(srcs)
	steps := updSteps(p, srcs)
	for _, it := range items {
		if steps[it.Title] != frostui.StepRunning {
			t.Errorf("%s: step %v while the shared job runs, want running", it.Title, steps[it.Title])
		}
	}
	close(hold)
	h.ui.RunUntil(t, func() bool { return !h.env.Jobs.Busy() })
}

// Only a run the classified outcomes call updated changed anything, so only
// it, or a merge whose activation did not finish, writes an activity entry.
func TestFeaturesUpdateRecordsOnlyARealChange(t *testing.T) {
	feature := func(transfers ...updex.TransferUpdate) []updex.FeatureUpdate {
		return []updex.FeatureUpdate{{Feature: "docker", Results: transfers}}
	}
	for _, tc := range []struct {
		name    string
		results []updex.FeatureUpdate
		err     error
		want    int
	}{
		{name: "empty"},
		{name: "all current", results: feature(updex.TransferUpdate{Component: "docker", Installed: true})},
		{name: "held", results: feature(updex.TransferUpdate{Component: "docker", Held: true, NextActionMessage: "held at 1"})},
		{name: "held after a download", results: feature(updex.TransferUpdate{Component: "docker", Downloaded: true, Held: true})},
		{name: "updated", results: feature(updex.TransferUpdate{Component: "docker", Version: "28.5.2", Downloaded: true, Linked: true}), want: 1},
		{name: "activation incomplete", err: &updex.ActivationIncompleteError{Message: "sysext refresh failed"}, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
				features: snowFeatures(), checks: snowChecks(), results: tc.results, updateErr: tc.err,
			})
			log, err := activity.Open("", false)
			if err != nil {
				t.Fatal(err)
			}
			h.env.Activity = log
			h.start(t)
			h.f.UpdateAll()
			h.ui.settle(t)
			if h.fake.count("update") != 1 {
				t.Fatalf("calls = %v, want one update", h.fake.Calls())
			}
			got := log.Recent(10)
			if len(got) != tc.want {
				t.Fatalf("activity = %+v, want %d entries", got, tc.want)
			}
			for _, e := range got {
				if e.Source != string(SourceFeatures) || e.Title != "Updated features" {
					t.Errorf("entry = %+v", e)
				}
			}
		})
	}
}

func TestFeaturesCommands(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	byTitle := map[string]frostui.Command{}
	for _, cmd := range h.page.Commands() {
		byTitle[cmd.Title] = cmd
	}
	for _, want := range []string{"Turn off Docker Containers", "Turn on Incus", "Turn on Tailscale VPN", "Check features for updates", "Update features"} {
		if _, ok := byTitle[want]; !ok {
			t.Errorf("no command %q in %v", want, byTitle)
		}
	}
	if byTitle["Update features"].Disabled {
		t.Error("Update features is off although docker has an update")
	}
	byTitle["Turn on Incus"].Run()
	if !h.env.Dialogs.Showing() || h.fake.count("enable incus") != 0 {
		t.Error("the command did not ask first")
	}
}

func TestFeaturesGroupDisabledLoadsNothing(t *testing.T) {
	cfg := &config.Config{FeaturesPage: config.PageConfig{"features_group": {Enabled: false}}}
	h := newFeaturesHarness(t, cfg, false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	h.f.Refresh()
	h.ui.settle(t)
	if calls := h.fake.Calls(); len(calls) != 0 {
		t.Errorf("a disabled group called %v", calls)
	}
	if h.f.Source().Status().Available || h.f.Summary().Known || len(h.page.Commands()) != 0 {
		t.Error("a disabled group still offers its source, summary or commands")
	}
	if badge, _ := h.page.Badge(); badge != "" {
		t.Errorf("badge = %q", badge)
	}
}

func TestFeaturesUnavailableWithoutUpdex(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{missing: true})
	h.start(t)
	if h.fake.count("list") != 0 {
		t.Error("listed features without updex")
	}
	if h.f.Source().Status().Available {
		t.Error("the source applies without updex")
	}
	tt := ui.NewTester(h.view, 1360, 880)
	if !tt.HasText("Feature Manager Not Available") {
		t.Errorf("page shows %q", tt.Texts())
	}
}

func TestFeaturesListFailure(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{listErr: errors.New("failed to list features: boom")})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 880)
	if !tt.HasText("Error: failed to list features: boom") {
		t.Errorf("page shows %q", tt.Texts())
	}
	if h.fake.count("check") != 0 {
		t.Error("checked without a listing")
	}
	if st := h.f.Source().Status(); st.Err == "" {
		t.Errorf("Status = %+v", st)
	}
	// Trying again lists again.
	h.fake.set(func(u *fakeUpdex) { u.listErr, u.features, u.checks = nil, snowFeatures(), snowChecks() })
	if err := tt.Click("Try again"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	if !h.f.Summary().Known {
		t.Error("the second listing did not load")
	}
}

func TestFeatureLine(t *testing.T) {
	for _, tc := range []struct{ subtitle, line, version string }{
		{"docker — v28.5.1", "Up to date", "28.5.1"},
		{"docker — up to date", "Up to date", ""},
		{"docker — update available for docker (v1 → v2)", "Update available for docker (v1 → v2)", ""},
		{"docker — waiting for a newer OS image (docker: needs image >= 2026.11)", "Waiting for a newer OS image (docker: needs image >= 2026.11)", ""},
		{"Off", "Off", ""},
		{"", "", ""},
	} {
		line, version := featureLine("docker", tc.subtitle)
		if line != tc.line || version != tc.version {
			t.Errorf("featureLine(%q) = %q, %q; want %q, %q", tc.subtitle, line, version, tc.line, tc.version)
		}
	}
}

func TestFeatureVersion(t *testing.T) {
	status := func(running, linked string) updexapi.TransferStatus {
		return updexapi.TransferStatus{RunningVersion: running, LinkedVersion: linked}
	}
	for _, tc := range []struct {
		name     string
		statuses []updexapi.TransferStatus
		want     string
	}{
		{"none", nil, ""},
		{"running", []updexapi.TransferStatus{status("1.2", "1.3"), status("1.2", "1.2")}, "1.2"},
		{"unknown running falls back to linked", []updexapi.TransferStatus{status("unknown", "1.3")}, "1.3"},
		{"not merged falls back to linked", []updexapi.TransferStatus{status("", "1.3"), status("", "1.3")}, "1.3"},
		{"disagreeing", []updexapi.TransferStatus{status("1", "1"), status("2", "2")}, ""},
	} {
		if got := featureVersion(updex.Feature{Name: "x", TransferStatus: tc.statuses}); got != tc.want {
			t.Errorf("%s: featureVersion = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSnapshotFeatures(t *testing.T) {
	checks := append(snowChecks(), updex.FeatureCheck{Feature: "dev", Results: []updex.CheckResult{
		{Component: "dev", CurrentVersion: "2026.10", NewestVersion: "2026.11", UpdateAvailable: true},
	}})
	features := snowFeatures()
	features = append(features, fakeFeature("bitwarden", "Bitwarden password manager desktop application", false, ""))
	for _, dark := range []bool{false, true} {
		h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features, checks: checks})
		softwareGuideHost(t, h.st, "snow")
		h.start(t)
		name := "features-light"
		if dark {
			name = "features-dark"
		}
		tt := ui.NewTesterWith(h.view, 1128, 1240, ui.TesterOptions{Dark: dark})
		snapshot(t, tt, name)
		h.f.AskToggle("incus", true)
		tt.Frame()
		snapshot(t, tt, name+"-dialog")
	}

	// The other states: a feature waiting for a newer OS image, one whose
	// change applies after a reboot, a masked one and one being turned on.
	hold := make(chan struct{})
	defer close(hold)
	states := snowFeatures()
	states[5].Masked = true
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: states, hold: hold, checks: []updex.FeatureCheck{
		{Feature: "docker", Results: []updex.CheckResult{{Component: "docker", CurrentVersion: "28.5.1", NewestVersion: "28.5.2", NeedsImage: "needs image >= 2026.11.20"}}},
		{Feature: "dev", Results: []updex.CheckResult{{Component: "dev", CurrentVersion: "2026.11", NewestVersion: "2026.11", PendingReboot: true}}},
	}})
	h.start(t)
	h.f.toggle("podman", "Podman Containers", true)
	tt := ui.NewTesterWith(h.view, 1128, 1100, ui.TesterOptions{Dark: true})
	if !tt.HasText("Waiting for a newer OS image (docker: needs image >= 2026.11.20)") || !tt.HasText("Changes apply after reboot") {
		t.Errorf("states page shows %q", tt.Texts())
	}
	snapshot(t, tt, "features-states")

	// An image with thirty features, three of them on.
	for _, dark := range []bool{false, true} {
		many := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: manyFeatures(), checks: []updex.FeatureCheck{
			{Feature: "docker", Results: []updex.CheckResult{{Component: "docker", CurrentVersion: "1.0", NewestVersion: "1.1", UpdateAvailable: true}}},
			{Feature: "dev", Results: []updex.CheckResult{{Component: "dev", CurrentVersion: "1.0", NewestVersion: "1.0"}}},
		}})
		many.start(t)
		name := "features-many-light"
		if dark {
			name = "features-many-dark"
		}
		snapshot(t, ui.NewTesterWith(many.view, 1128, 2100, ui.TesterOptions{Dark: dark}), name)
	}
}

// A deadline would end only the connection and free the queue while the work
// goes on as root, so neither job has one.
func TestFeatureJobsHaveNoDeadline(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	toggled, toggleDeadline := false, false
	h.f.enable = func(ctx context.Context, _ string) error {
		toggled = true
		_, toggleDeadline = ctx.Deadline()
		return nil
	}
	h.f.toggle("incus", "Incus", true)
	h.ui.settle(t)
	if !toggled {
		t.Fatal("the toggle ran nothing")
	}
	if toggleDeadline {
		t.Error("the toggle has a deadline")
	}

	updated, updateDeadline := false, false
	h.f.update = func(ctx context.Context) ([]updex.FeatureUpdate, error) {
		updated = true
		_, updateDeadline = ctx.Deadline()
		return nil, nil
	}
	_ = h.f.updateJob().Run(context.Background(), nil)
	if !updated {
		t.Fatal("the update ran nothing")
	}
	if updateDeadline {
		t.Error("the update has a deadline")
	}
}

func TestFeaturesCompletedItemsSurviveFailedRecheck(t *testing.T) {
	updated := updex.FeatureUpdate{Feature: "docker", Results: []updex.TransferUpdate{{Downloaded: true, Linked: true}}}
	mixed := []updex.FeatureUpdate{
		updated,
		{Feature: "dev", Results: []updex.TransferUpdate{{Held: true}}},
		{Feature: "incus", Results: []updex.TransferUpdate{{NeedsImage: "newer image", Downloaded: true}}},
		{Feature: "tailscale", Results: []updex.TransferUpdate{{Error: "download failed", Downloaded: true}}},
		{Feature: "podman", Results: []updex.TransferUpdate{{}}},
	}
	for _, tc := range []struct {
		name    string
		results []updex.FeatureUpdate
		err     error
		dryRun  bool
		want    []string
	}{
		{name: "mixed outcomes", results: mixed, want: []string{"dev", "incus", "tailscale", "podman", "nix"}},
		{name: "failed run", results: mixed, err: errors.New("helper failed"), want: []string{"docker", "dev", "incus", "tailscale", "podman", "nix"}},
		{name: "dry run", results: mixed, dryRun: true, want: []string{"docker", "dev", "incus", "tailscale", "podman", "nix"}},
		{name: "unknown outcome", want: []string{"docker", "dev", "incus", "tailscale", "podman", "nix"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			features := snowFeatures()
			checks := make([]updex.FeatureCheck, 0, len(features))
			for i := range features {
				features[i].Enabled = true
				features[i].Transfers = []string{features[i].Name}
				checks = append(checks, updex.FeatureCheck{
					Feature: features[i].Name, Results: []updex.CheckResult{{Component: features[i].Name, UpdateAvailable: true}},
				})
			}
			h := newFeaturesHarness(t, enabledFeatures(), tc.dryRun, &fakeUpdex{features: features, checks: checks})
			h.start(t)
			old := h.f.featureCheck.Begin()
			h.fake.set(func(u *fakeUpdex) { u.checkErr = errors.New("offline") })
			store := &Store{SourcesOverride: func() []UpdateSource { return []UpdateSource{h.f.Source()} }}
			assertItems := func(want []string) {
				t.Helper()
				got := []string{}
				for _, item := range h.f.Source().Items() {
					got = append(got, item.Key)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("items = %v, want %v", got, want)
				}
				if n, _ := store.UpdateCount(); n != len(want) {
					t.Errorf("update count = %d, want %d", n, len(want))
				}
			}
			h.f.updated(tc.results, tc.err)
			assertItems(tc.want) // before the recheck can publish
			h.ui.settle(t)
			assertItems(tc.want) // the failed recheck keeps the remaining items
			if !tc.dryRun {
				h.f.checkFeatureUpdates(old, checks, nil)
				assertItems(tc.want) // an older check cannot restore retired items
			}
			h.fake.set(func(u *fakeUpdex) { u.checkErr = nil })
			h.f.Refresh()
			h.ui.settle(t)
			assertItems([]string{"docker", "dev", "incus", "tailscale", "podman", "nix"})
		})
	}
}

func TestFeaturesUpdatedSourceOffersNoRepeatJob(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
		features: snowFeatures(), checks: snowChecks(),
		results: []updex.FeatureUpdate{{Feature: "docker", Results: []updex.TransferUpdate{{Linked: true}}}},
	})
	h.start(t)
	h.fake.set(func(u *fakeUpdex) { u.checkErr = errors.New("offline") })
	h.f.UpdateAll()
	h.ui.settle(t)
	if items := h.f.Source().Items(); len(items) != 0 {
		t.Fatalf("completed update still listed: %v", items)
	}
	// Nor does a check that leaves docker out bring it back.
	h.fake.set(func(u *fakeUpdex) { u.checkErr, u.checks = nil, snowChecks()[1:] })
	h.f.Refresh()
	h.ui.settle(t)
	if items := h.f.Source().Items(); len(items) != 0 {
		t.Fatalf("a partial check lists the completed update: %v", items)
	}
	store := &Store{SourcesOverride: func() []UpdateSource { return []UpdateSource{h.f.Source()} }}
	if n, sources := store.UpdateCount(); n != 0 || sources != 0 {
		t.Errorf("count = %d from %d sources, want none", n, sources)
	}
	if jobs := store.EverythingJobs(); len(jobs) != 0 {
		t.Error("Update everything offers the completed feature again")
	}
}

// A feature that a feature rollback holds says so on its tile and its row,
// keeps its version, and is not an update.
func TestFeaturesShowRollbackHolds(t *testing.T) {
	cur := func(c string, mod func(*updexapi.CheckResult)) updexapi.CheckResult {
		r := updexapi.CheckResult{Component: c, CurrentVersion: "28.5.1", NewestVersion: "28.5.1"}
		if mod != nil {
			mod(&r)
		}
		return r
	}
	rejected := func(r *updexapi.CheckResult) { r.RollbackRejected = "28.5.2" }
	heldBy := func(r *updexapi.CheckResult) { r.RollbackHeldBy = "grp: it advances only when grp updates" }
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
		features: []updex.Feature{
			fakeFeature("docker", "Docker Containers", true, "28.5.1"),
			fakeFeature("dev", "Development Tools", true, "28.5.1"),
			fakeFeature("podman", "Podman Containers", true, "28.5.1"),
			fakeFeature("nix", "Nix Package Manager", true, "28.5.1"),
			fakeFeature("incus", "Incus", false, "28.5.1"),
		},
		checks: []updex.FeatureCheck{
			{Feature: "docker", Results: []updex.CheckResult{cur("docker", rejected)}},
			{Feature: "dev", Results: []updex.CheckResult{cur("dev", heldBy)}},
			{Feature: "podman", Results: []updex.CheckResult{cur("p1", rejected), cur("p2", heldBy)}},
			{Feature: "nix", Results: []updex.CheckResult{cur("nix", func(r *updex.CheckResult) { r.RollbackRejected = "28.5.0" })}}, // stale record: ordinary current
			{Feature: "incus", Results: []updex.CheckResult{cur("incus", rejected)}},
		},
	})
	h.start(t)
	tt := ui.NewTester(h.view, 1360, 1600)

	tile := func(name, desc string) string {
		sw := featureSwitches(tt, name+", "+desc)
		if len(sw) == 0 {
			t.Fatalf("no switch for %s: %q", name, tt.Texts())
		}
		return sw[0].Description
	}
	for name, desc := range map[string]string{"docker": "Docker Containers", "dev": "Development Tools", "podman": "Podman Containers"} {
		if got, want := tile(name, desc), "On · 28.5.1 · held"; got != want {
			t.Errorf("%s tile = %q, want %q", name, got, want)
		}
	}
	if got, want := tile("nix", "Nix Package Manager"), "On · 28.5.1"; got != want {
		t.Errorf("current tile = %q, want %q", got, want)
	}
	for _, want := range []string{
		"Held at v28.5.1 by a feature rollback — rejected v28.5.2",
		"Held at v28.5.1 by a feature rollback — held with a related component or feature",
		"Held at v28.5.1 by a feature rollback — p1 rejected v28.5.2, p2 held with a related component or feature",
	} {
		if !tt.HasText(want) {
			t.Errorf("row text %q missing: %q", want, tt.Texts())
		}
	}
	if n := countText(tt, "Up to date"); n != 1 {
		t.Errorf("%d rows say Up to date, want only nix", n)
	}
	// A held feature is no update: no badge count, no update button.
	if tt.HasText("Update features") || tt.HasText("update ready") {
		t.Errorf("a hold is offered as an update: %q", tt.Texts())
	}
	if b, _ := h.page.(interface{ Badge() (string, frostui.Tone) }).Badge(); b != "" {
		t.Errorf("badge = %q, want none", b)
	}
	// An off feature keeps its quiet row and has no tile.
	if n := countText(tt, "Held at v28.5.1 by a feature rollback — rejected v28.5.2"); n != 1 {
		t.Error("the off feature shows a hold")
	}
}
