package views

import (
	"bytes"
	"errors"
	"fmt"
	"image/color"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

// appsBrew is a Homebrew inventory as Brew.Apps would give it.
func appsBrew() []AppEntry {
	formula := func(name, version, update string, pinned bool) AppEntry {
		e := AppEntry{Key: "formula:" + name, Kind: AppFormula, Name: name, ID: name, Version: version, Origin: "homebrew/core", Update: update, Pinned: pinned}
		if update != "" {
			e.Actions = append(e.Actions, ActUpdate)
		}
		if pinned {
			e.Actions = append(e.Actions, ActUnpin)
		} else {
			e.Actions = append(e.Actions, ActPin)
		}
		e.Actions = append(e.Actions, ActUninstall)
		return e
	}
	cask := func(name, id, version string) AppEntry {
		return AppEntry{Key: "cask:" + id, Kind: AppCask, Name: name, ID: id, Version: version, Origin: "homebrew/cask", Actions: []AppAction{ActUninstall}}
	}
	return []AppEntry{
		formula("eza", "0.23.4", "", false),
		formula("fzf", "0.66.0", "", false),
		formula("gh", "2.82.0", "2.83.0", false),
		formula("go", "1.25.3", "", true),
		formula("neovim", "0.11.4", "0.11.5", false),
		cask("Inter", "font-inter", "4.1"),
		cask("JetBrains Mono Nerd Font", "font-jetbrains-mono-nerd-font", "3.4.0"),
	}
}

// appsFixture is an Apps page over a Flatpak domain on fake backends and a
// fake Homebrew inventory; it records the actions the inspector sends.
type appsFixture struct {
	page   *appsPage
	env    *Env
	loop   *frostuitest.Loop
	fake   *fpFake
	brew   []AppEntry
	brewSt AppsStatus
	acts   []string
}

func newAppsFixture(t *testing.T, cfg *config.Config, withBrew bool) *appsFixture {
	t.Helper()
	fake := fpSample()
	fake.system = append(fake.system,
		fpApp("Extension Manager", "com.mattjakeman.ExtensionManager", "0.6.3", "flathub", false),
		fpApp("Resources", "net.nokyan.Resources", "1.8.0", "flathub", false),
	)
	p := frostuitest.NewLoop()
	env := NewEnv(cfg, false, p.Post)
	s := NewStore(env)
	fake.wire(s.Flatpak, false)
	s.Flatpak.Start()
	p.RunUntil(t, func() bool { return !s.Flatpak.appsLoading && !s.Flatpak.updatesChecking })
	fx := &appsFixture{env: env, loop: p, fake: fake}
	if withBrew {
		fx.brew, fx.brewSt = appsBrew(), AppsStatus{Available: true}
	}
	page := newAppsPage(s)
	page.brewApps = func() []AppEntry { return fx.brew }
	page.brewStatus = func() AppsStatus { return fx.brewSt }
	page.actFlatpak = func(key string, a AppAction) { fx.acts = append(fx.acts, "flatpak "+key+" "+appsActionName(a)) }
	page.actBrew = func(key string, a AppAction) { fx.acts = append(fx.acts, "brew "+key+" "+appsActionName(a)) }
	page.bundles = func() bool { return false }
	page.search = func() bool { return false }
	fx.page = page
	return fx
}

func appsActionName(a AppAction) string {
	return [...]string{"update", "open", "pin", "unpin", "uninstall"}[a]
}

// appsConfig enables the Flatpak groups and the software center.
func appsConfig(center bool, appID string) *config.Config {
	cfg := fpConfig(true, true, true)
	cfg.ApplicationsPage["applications_installed_group"] = config.GroupConfig{Enabled: center, AppID: appID}
	return cfg
}

func appsTester(p *appsPage, dark bool) *ui.Tester {
	return ui.NewTesterWith(pageView(p.s.Env, p), 1360, 880, ui.TesterOptions{Dark: dark})
}

// appsShows reports whether tt shows exactly s (HasText matches a part).
func appsShows(tt *ui.Tester, s string) bool { return slices.Contains(tt.Texts(), s) }

func TestAppsTableKeepsSelectionTintWhenFocusMoves(t *testing.T) {
	const width = 800
	page := newAppsPage(nil)
	rows := []AppEntry{{Key: "formula:eza", Kind: AppFormula, Name: "eza", ID: "formula/eza"}}
	query := ui.NewSignal("")
	var want color.RGBA
	tt := ui.NewTester(func() {
		accent := frostui.SoftSelection(frostui.Adapt()).Accent
		want = color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: accent.A}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.TextInput(query).Label("Filter apps")
			page.drawTable(rows)
		})
	}, width, 240)
	if err := tt.Click("eza"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Filter apps"); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("Filter apps") || page.chosen.Peek() != rows[0].Key {
		t.Fatal("expected focus in the filter and the app to stay selected")
	}
	name, ok := tt.Find("eza")
	if !ok {
		t.Fatal("selected row is not visible")
	}
	// Sample the row background beyond the contents of the status cell.
	if got := tt.Image().RGBAAt(width-12, int(name.Y+name.H/2)); got != want {
		t.Errorf("unfocused selected row background = %v, want soft accent %v", got, want)
	}
}

func TestAppsFilterAndSort(t *testing.T) {
	rows := append(appsBrew(), AppEntry{Key: "flatpak:system:org.mozilla.firefox", Kind: AppFlatpakSystem, Name: "Firefox", ID: "org.mozilla.firefox", Version: "144.0"},
		AppEntry{Key: "flatpak:user:org.blender.Blender", Kind: AppFlatpakUser, Name: "Blender", ID: "org.blender.Blender", Version: "4.5.3"})
	names := func(es []AppEntry) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.Name)
		}
		return out
	}
	for _, tc := range []struct {
		filter, query string
		want          []string
	}{
		{appsShowAll, "", []string{"Blender", "eza", "Firefox", "fzf", "gh", "go", "Inter", "JetBrains Mono Nerd Font", "neovim"}},
		{appsShowFlatpak, "", []string{"Blender", "Firefox"}},
		{appsShowHomebrew, "", []string{"eza", "fzf", "gh", "go", "Inter", "JetBrains Mono Nerd Font", "neovim"}},
		{appsShowCasks, "", []string{"Inter", "JetBrains Mono Nerd Font"}},
		{appsShowAll, "MOZILLA", []string{"Firefox"}},
		{appsShowAll, " font-", []string{"Inter", "JetBrains Mono Nerd Font"}},
		{appsShowCasks, "firefox", nil},
	} {
		got := names(appsSort(appsFilter(rows, tc.filter, tc.query), ui.SortOrder{Column: appsColApp}))
		if !slices.Equal(got, tc.want) {
			t.Errorf("filter %q query %q = %v, want %v", tc.filter, tc.query, got, tc.want)
		}
	}

	bySource := names(appsSort(rows, ui.SortOrder{Column: appsColSource}))
	if bySource[0] != "Firefox" || bySource[1] != "Blender" || bySource[len(bySource)-1] != "JetBrains Mono Nerd Font" {
		t.Errorf("by source = %v", bySource)
	}
	byVersionDesc := names(appsSort(rows, ui.SortOrder{Column: appsColVersion, Descending: true}))
	if byVersionDesc[0] != "Firefox" || byVersionDesc[len(byVersionDesc)-1] != "neovim" {
		t.Errorf("by version, descending = %v", byVersionDesc)
	}
	if got := names(appsSort(rows, ui.SortOrder{Column: appsColApp, Descending: true})); got[0] != "neovim" {
		t.Errorf("by name, descending = %v", got)
	}
}

func TestAppsNaturalCompare(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"1.9", "1.10", -1},
		{"2.82.0", "2.82.0", 0},
		{"0.66.0", "0.6.1", 1},
		{"gh", "GIMP", -1},
		{"v1.02", "v1.2", 0},
		{"", "1", -1},
		{"1.0", "1.0-beta", -1},
	} {
		if got := appsNaturalCompare(tc.a, tc.b); got != tc.want {
			t.Errorf("appsNaturalCompare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAppsHelpers(t *testing.T) {
	for in, want := range map[string]string{"io.github.kolunmi.Bazaar": "Bazaar", "org.gnome.Software": "Software", "org.kde.discover": "Discover", "plain": "plain"} {
		if got := appsCenterName(in); got != want {
			t.Errorf("appsCenterName(%q) = %q, want %q", in, got, want)
		}
	}
	both := AppsStatus{Available: true}
	entries := append(appsBrew(), AppEntry{Kind: AppFlatpakUser})
	if got := appsSubtitle(entries, both, both); got != "8 installed: 1 Flatpak app and 7 Homebrew packages" {
		t.Errorf("subtitle = %q", got)
	}
	if got := appsSubtitle(entries[7:], both, AppsStatus{}); got != "1 Flatpak app installed" {
		t.Errorf("subtitle = %q", got)
	}
	failed := AppsStatus{Available: true, Err: "list failed"}
	if got := appsSubtitle(entries, both, failed); got != "1 Flatpak app installed" {
		t.Errorf("subtitle with incomplete Homebrew rows = %q", got)
	}
	if got := appsSubtitle(entries, failed, both); got != "7 Homebrew packages installed" {
		t.Errorf("subtitle with incomplete Flatpak rows = %q", got)
	}
	if got := appsSubtitle(nil, AppsStatus{Available: true, Loading: true}, AppsStatus{}); got != "Looking for installed apps…" {
		t.Errorf("subtitle = %q", got)
	}
}

func TestAppsPageShowsEveryKindAndTheChosenApp(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(true, ""), true)
	tt := appsTester(fx.page, false)
	for _, want := range []string{
		"Apps", "13 installed: 6 Flatpak apps and 7 Homebrew packages", "All", "Flatpak", "Homebrew", "Casks",
		"App", "Source", "Version", "Bazaar", "io.github.kolunmi.Bazaar", "Formula", "Cask", "Flatpak (you)",
		"Update", "Pinned", "Pick an app", "Open Bazaar",
	} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
	if appsShows(tt, "Bundles") || appsShows(tt, "Search Homebrew") || appsShows(tt, "Installed") {
		t.Error("tabs show while Homebrew offers neither bundles nor search")
	}

	// Choosing a Flatpak row fills the inspector; its buttons go to Flatpak.
	if err := tt.Click("org.mozilla.firefox"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Update to 144.0.2", "Open", "Uninstall", "flathub", "Update to"} {
		if !tt.HasText(want) {
			t.Errorf("inspector misses %q: %q", want, tt.Texts())
		}
	}
	for _, label := range []string{"Update to 144.0.2", "Open", "Uninstall"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	// A formula goes to Homebrew.
	if err := tt.Click("go"); err != nil {
		t.Fatal(err)
	}
	if !appsShows(tt, "Unpin version") || appsShows(tt, "Open") {
		t.Errorf("formula inspector = %q", tt.Texts())
	}
	if err := tt.Click("Unpin version"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"flatpak flatpak:system:org.mozilla.firefox update",
		"flatpak flatpak:system:org.mozilla.firefox open",
		"flatpak flatpak:system:org.mozilla.firefox uninstall",
		"brew formula:go unpin",
	}
	if !slices.Equal(fx.acts, want) {
		t.Errorf("acts = %q, want %q", fx.acts, want)
	}
}

func TestAppsPageFiltersAndSorts(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), true)
	tt := appsTester(fx.page, false)
	if err := tt.Click("Casks"); err != nil {
		t.Fatal(err)
	}
	if !appsShows(tt, "Inter") || appsShows(tt, "Firefox") || appsShows(tt, "eza") {
		t.Errorf("Casks shows %q", tt.Texts())
	}
	if err := tt.Click("All"); err != nil {
		t.Fatal(err)
	}
	fx.page.query.Set("blend")
	tt.Frame()
	if !appsShows(tt, "Blender") || appsShows(tt, "Firefox") {
		t.Errorf("filter shows %q", tt.Texts())
	}
	fx.page.query.Set("zzz")
	tt.Frame()
	if !tt.HasText("No apps match") {
		t.Error("no empty state for a filter that matches nothing")
	}
	fx.page.query.Set("")
	tt.Frame()

	// The header sorts.
	if err := tt.Click("Version"); err != nil {
		t.Fatal(err)
	}
	if sort := fx.page.sort.Peek(); sort.Column != appsColVersion || sort.Descending {
		t.Errorf("sort = %+v", sort)
	}
	if err := tt.Click("Version"); err != nil {
		t.Fatal(err)
	}
	if sort := fx.page.sort.Peek(); !sort.Descending {
		t.Errorf("a second click did not reverse: %+v", sort)
	}
}

func TestAppsPageWithFlatpakOnly(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), false)
	tt := appsTester(fx.page, false)
	if !tt.HasText("6 Flatpak apps installed") {
		t.Errorf("subtitle missing: %q", tt.Texts())
	}
	// One kind needs no kind filter, and the center's group is off.
	if appsShows(tt, "Casks") || appsShows(tt, "Homebrew") || appsShows(tt, "All") || appsShows(tt, "Open Bazaar") {
		t.Errorf("unexpected controls: %q", tt.Texts())
	}
	cmds := fx.page.Commands()
	var ids []string
	for _, c := range cmds {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{"apps-refresh", "apps-show-flatpak"}) {
		t.Errorf("commands = %v", ids)
	}
}

func TestAppsHomebrewErrorIsPlainAndRetryable(t *testing.T) {
	const detail = "Error: raw-formulae-line-one\nError: raw-formulae-line-two"
	var logs bytes.Buffer
	previousLog := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLog) })

	f := newFakeBrew()
	f.formulae, f.casks = nil, nil
	f.formulaeErr = errors.New(detail)
	h := startBrew(t, f, "brew_group")
	for _, group := range []string{"flatpak_user_group", "flatpak_system_group", "applications_installed_group"} {
		h.env.Config.ApplicationsPage[group] = config.GroupConfig{Enabled: false}
	}
	st := NewStore(h.env)
	st.Brew = h.b
	tt := appsTester(newAppsPage(st), false)

	const plain = "Snow Manager could not load the Homebrew packages."
	if !tt.HasText(plain) {
		t.Errorf("missing plain error %q in %q", plain, tt.Texts())
	}
	for _, invalid := range []string{"0 Homebrew packages", "No apps installed"} {
		if tt.HasText(invalid) {
			t.Errorf("failed inventory shows %q: %q", invalid, tt.Texts())
		}
	}
	for _, raw := range []string{"raw-formulae-line-one", "raw-formulae-line-two"} {
		if tt.HasText(raw) {
			t.Errorf("raw Homebrew output %q is on the Apps page: %q", raw, tt.Texts())
		}
		if !strings.Contains(logs.String(), raw) {
			t.Errorf("raw Homebrew output %q is absent from the log: %q", raw, logs.String())
		}
	}

	before := f.count("formulae")
	f.set(func(f *fakeBrew) { f.formulaeErr = nil })
	if err := tt.Click("Try again"); err != nil {
		t.Fatal(err)
	}
	h.idle()
	if got := f.count("formulae"); got != before+1 {
		t.Errorf("formulae calls = %d, want %d after Try again", got, before+1)
	}
	tt.Frame()
	if tt.HasText(plain) || tt.HasText("Try again") {
		t.Errorf("a successful retry kept the error row: %q", tt.Texts())
	}
	if !tt.HasText("0 Homebrew packages installed") || !tt.HasText("No apps installed") {
		t.Errorf("successful empty inventory missing its count or empty state: %q", tt.Texts())
	}
}

func TestAppsHomebrewRetryKeepsKeyboardFocusWithoutRows(t *testing.T) {
	f := newFakeBrew()
	f.formulae, f.casks = nil, nil
	f.formulaeErr = errors.New("list failed")
	h := startBrew(t, f, "brew_group")
	for _, group := range []string{"flatpak_user_group", "flatpak_system_group"} {
		h.env.Config.ApplicationsPage[group] = config.GroupConfig{Enabled: true}
	}
	h.env.Config.ApplicationsPage["applications_installed_group"] = config.GroupConfig{Enabled: false}
	h.env.Config.FirstRunPage = config.PageConfig{"first_run_apps_group": {Enabled: false}}
	h.env.Config.UpdatesPage["flatpak_updates_group"] = config.GroupConfig{Enabled: false}
	st := NewStore(h.env)
	st.Brew = h.b
	(&fpFake{present: true}).wire(st.Flatpak, false)
	st.Flatpak.defaults.loadCore = func() ([]firstrun.App, error) { return defaultCoreList, nil }
	st.Flatpak.Start()
	tt := appsTester(newAppsPage(st), false)
	if appsShows(tt, "Not installed") {
		t.Fatal("Not installed shows before the Flatpak load")
	}
	if !tt.HasText("Loading Flatpak apps…") {
		t.Fatalf("missing Flatpak loading row: %q", tt.Texts())
	}

	hold := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(hold) }) }
	t.Cleanup(release)
	f.set(func(f *fakeBrew) { f.holds = map[string]chan struct{}{"formulae": hold} })
	if err := tt.Focus("Try again"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if tt.HasText("Loading Homebrew packages…") {
		t.Errorf("the loading line moved the retry button: %q", tt.Texts())
	}
	wantBusyButtonFocus(t, tt, "Try again", true)

	// Publish the Flatpak inventory and defaults offer during the Homebrew retry.
	h.loop.until(t, "Flatpak load and defaults offer", func() bool {
		return !st.Flatpak.AppsStatus().Loading && st.Flatpak.DefaultAppsAvailable()
	})
	tt.Frame()
	if tt.HasText("Loading Flatpak apps…") {
		t.Errorf("Flatpak finished but its loading row remains: %q", tt.Texts())
	}
	if !appsShows(tt, "Not installed") {
		t.Fatalf("Flatpak finished without the Not installed tab: %q", tt.Texts())
	}
	wantBusyButtonFocus(t, tt, "Try again", true)

	release()
	h.idle()
	tt.Frame()
	wantBusyButtonFocus(t, tt, "Try again", false)
}

func TestAppsHomebrewSuccessfulRetryFocus(t *testing.T) {
	for _, tc := range []struct {
		name, moveTo, want string
	}{
		{"focus stays on retry", "", "Refresh installed apps"},
		{"focus moved during retry", "Filter apps", "Filter apps"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBrew()
			f.formulaeErr = errors.New("list failed")
			h := startBrew(t, f, "brew_group")
			st := NewStore(h.env)
			st.Brew = h.b
			tt := appsTester(newAppsPage(st), false)

			hold := make(chan struct{})
			release := sync.OnceFunc(func() { close(hold) })
			t.Cleanup(release)
			f.set(func(f *fakeBrew) {
				f.formulaeErr = nil
				f.holds = map[string]chan struct{}{"formulae": hold}
			})
			if err := tt.Focus("Try again"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			wantBusyButtonFocus(t, tt, "Try again", true)
			if tc.moveTo != "" {
				if err := tt.Focus(tc.moveTo); err != nil {
					t.Fatal(err)
				}
			}
			release()
			h.idle()
			tt.Frame()
			if tt.HasText("Try again") || !tt.Focused(tc.want) {
				t.Errorf("successful retry: want focus on %q and no retry button; text = %q", tc.want, tt.Texts())
			}
		})
	}
}

func TestAppsHomebrewTrustErrorKeepsItsText(t *testing.T) {
	f := newFakeBrew()
	f.formulaeErr = &homebrew.UntrustedTapError{Message: "Error: formula comes from an untrusted tap"}
	f.casksErr = &homebrew.UntrustedTapError{Message: "Error: cask comes from an untrusted tap"}
	h := startBrew(t, f, "brew_group")
	st := NewStore(h.env)
	st.Brew = h.b
	tt := appsTester(newAppsPage(st), false)

	const trust = "Homebrew: Could not list formulae: Error: formula comes from an untrusted tap; Could not list casks: Error: cask comes from an untrusted tap"
	if !tt.HasText(trust) {
		t.Errorf("trust text changed: %q", tt.Texts())
	}
	if tt.HasText(appsBrewErrorMessage) || tt.HasText("Try again") {
		t.Errorf("trust refusal gained the generic error or retry: %q", tt.Texts())
	}
}

func TestAppsHomebrewTrustHintNeedsRepair(t *testing.T) {
	for _, tc := range []struct {
		name    string
		groups  []string
		prepare func(*fakeBrew)
	}{
		{"no packages to trust", []string{groupBrew, groupBrewTrust}, func(f *fakeBrew) { f.taps = nil }},
		{"trust check failed", []string{groupBrew, groupBrewTrust}, func(f *fakeBrew) { f.tapsErr = errors.New("trust unknown") }},
		{"trust group off", []string{groupBrew}, nil},
		{"inventory group off", []string{groupBrewTrust}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBrew()
			if tc.prepare != nil {
				tc.prepare(f)
			}
			h := startBrew(t, f, tc.groups...)
			st := NewStore(h.env)
			st.Brew = h.b
			tt := appsTester(st.Page(navigation.Apps).(*appsPage), false)
			t.Cleanup(tt.Close)
			if tt.HasText("Homebrew skips some installed packages") || tt.HasText("Homebrew warning on Updates") {
				t.Fatalf("unexpected Homebrew trust hint in %q", tt.Texts())
			}
		})
	}
}

func TestAppsHomebrewInventoryReloadsAfterLiveTrust(t *testing.T) {
	const (
		tap       = "valkyrie00/bbrew"
		formula   = "bbrew"
		cask      = "font-inter"
		trustCall = "trust " + tap + " " + tap + "/" + formula + " " + tap + "/" + cask
	)
	for _, tc := range []struct {
		name, answer  string
		err           error
		dry, repaired bool
	}{
		{name: "live", answer: "Trust", repaired: true},
		{name: "failed", answer: "Trust", err: errors.New("trust failed")},
		{name: "preview", answer: "Trust", dry: true},
		{name: "cancelled", answer: "Cancel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeBrew()
			f.taps[0].Casks = []string{tap + "/" + cask}
			f.dry, f.errs[trustCall] = tc.dry, tc.err
			// Homebrew lists the cask but hides the formula until trusted.
			f.formulaeHook = func() ([]homebrew.Package, error) {
				if tc.repaired && f.count(trustCall) == 1 {
					return f.formulae, nil
				}
				return f.formulae[1:], nil
			}
			h := startBrew(t, f, groupBrew, groupBrewTrust)
			st := NewStore(h.env)
			st.Brew = h.b
			apps := appsTester(st.Page(navigation.Apps).(*appsPage), false)
			t.Cleanup(apps.Close)
			updates := ui.NewTester(h.view(h.b.Source().Extra), 1000, 400)
			t.Cleanup(updates.Close)
			if !appsShows(apps, cask) || appsShows(apps, formula) {
				t.Fatalf("want only the cask visible before trust, got %q", apps.Texts())
			}
			// Use the existing confirmation on Updates, never an Apps action.
			if err := updates.Click("Trust 2 packages"); err != nil {
				t.Fatal(err)
			}
			if f.count(trustCall) != 0 {
				t.Fatal("trusted packages before confirmation")
			}
			h.confirm(tc.answer)
			h.jobsDone()
			h.idle()
			if calls := f.count(trustCall); (tc.answer == "Trust" && calls != 1) || (tc.answer == "Cancel" && calls != 0) {
				t.Errorf("got %d trust calls after %s", calls, tc.answer)
			}
			apps.Frame()
			wantLoads := 1
			if tc.repaired {
				wantLoads++
			}
			if formulae, casks := f.count("formulae"), f.count("casks"); formulae != wantLoads || casks != wantLoads {
				t.Errorf("inventory loads: formulae = %d, casks = %d, want %d each", formulae, casks, wantLoads)
			}
			if got := appsShows(apps, formula); got != tc.repaired || !appsShows(apps, cask) {
				t.Errorf("want formula visible = %v and cask visible, got %q", tc.repaired, apps.Texts())
			}
			if _, hint := apps.AccessByRole(ui.RoleLink, "Homebrew warning on Updates"); hint == tc.repaired {
				t.Errorf("hint visible = %v after %s", hint, tc.name)
			}
		})
	}
}

func TestAppsPageLoadingErrorsAndEmpty(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(true, ""), true)
	fx.page.flatpakStatus = func() AppsStatus { return AppsStatus{Available: true, Loading: true} }
	fx.page.flatpakApps = func() []AppEntry { return nil }
	fx.brewSt = AppsStatus{Available: true, Err: "brew list failed"}
	fx.brew = nil
	tt := appsTester(fx.page, false)
	for _, want := range []string{"Loading Flatpak apps…", appsBrewErrorMessage, "Try again", "Looking for installed apps…"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %q", want, tt.Texts())
		}
	}
	if appsShows(tt, "No apps installed") {
		t.Error("empty state while Flatpak loads")
	}
	fx.page.flatpakStatus = func() AppsStatus { return AppsStatus{Available: true} }
	fx.env.Changed()
	tt.Frame()
	if !tt.HasText("0 Flatpak apps installed") || tt.HasText("0 Homebrew packages") || appsShows(tt, "No apps installed") {
		t.Errorf("only Flatpak is known empty: %q", tt.Texts())
	}
	fx.brewSt = AppsStatus{Available: true}
	fx.env.Changed()
	tt.Frame()
	if !tt.HasText("No apps installed") || !tt.HasText("Find apps to install with Bazaar.") {
		t.Errorf("no empty state: %q", tt.Texts())
	}
}

func TestAppsPageTabs(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), true)
	drawn := ""
	fx.page.bundles = func() bool { return true }
	fx.page.search = func() bool { return true }
	fx.page.drawBundles = func() { drawn = "bundles"; ui.Text("the bundles") }
	fx.page.drawSearch = func() { drawn = "search"; ui.Text("the search") }
	tt := appsTester(fx.page, false)
	for _, want := range []string{"Installed", "Bundles", "Search Homebrew"} {
		if !tt.HasText(want) {
			t.Errorf("missing tab %q", want)
		}
	}
	if err := tt.Click("Bundles"); err != nil {
		t.Fatal(err)
	}
	if drawn != "bundles" || !appsShows(tt, "the bundles") || appsShows(tt, "Firefox") {
		t.Errorf("Bundles tab = %q", tt.Texts())
	}
	if err := tt.Click("Search Homebrew"); err != nil {
		t.Fatal(err)
	}
	if drawn != "search" || !tt.HasText("the search") {
		t.Errorf("Search Homebrew tab = %q", tt.Texts())
	}

	// Without Flatpak or Homebrew lists, Installed goes and the first
	// remaining tab shows alone, without a tab bar.
	fx.page.flatpakStatus = func() AppsStatus { return AppsStatus{} }
	fx.brewSt = AppsStatus{}
	fx.page.search = func() bool { return false }
	fx.page.tab = appsTabInstalled
	fx.env.Changed()
	tt.Frame()
	if appsShows(tt, "Installed") || appsShows(tt, "Search Homebrew") || !appsShows(tt, "the bundles") {
		t.Errorf("bundles alone = %q", tt.Texts())
	}
}

func TestAppsSearchPointsGraphicalAppsToBazaar(t *testing.T) {
	for _, tc := range []struct {
		name    string
		brew    brewPresence
		missing bool
	}{
		{name: "installed", brew: brewInstalled},
		{name: "missing", brew: brewInstalled, missing: true},
		{name: "another account's Homebrew", brew: brewOtherAccount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := appsConfig(true, "")
			cfg.ApplicationsPage[groupBrewSearch] = config.GroupConfig{Enabled: true}
			fx := newAppsFixture(t, cfg, false)
			fx.page.search = fx.page.s.Brew.SearchShown
			fx.page.bundles = func() bool { return false }
			fx.page.s.Brew.have = tc.brew
			if tc.missing {
				fx.fake.set(func(k *fpFake) {
					k.system = slices.DeleteFunc(k.system, func(a flatpak.Application) bool { return a.ApplicationID == appsDefaultCenter })
					k.user = slices.DeleteFunc(k.user, func(a flatpak.Application) bool { return a.ApplicationID == appsDefaultCenter })
				})
				f := fx.page.s.Flatpak
				f.lookupCenter = func(string) (bool, error) { return false, nil }
				f.RefreshApps()
				fx.loop.RunUntil(t, func() bool { return !f.appsLoading })
			}
			tt := appsTester(fx.page, false)
			if err := tt.Click("Search Homebrew"); err != nil {
				t.Fatal(err)
			}
			wantText := "Type a name and press Enter to search Homebrew's formulae and casks."
			if tc.brew == brewOtherAccount {
				wantText = brewOtherAccountText
			}
			if !tt.HasText(wantText) {
				t.Errorf("the Search Homebrew tab is missing %q: %q", wantText, tt.Texts())
			}
			wantLink := !tc.missing
			const sentence = "Looking for an app with a window? Open Bazaar."
			if _, shown := tt.AccessByRole(ui.RoleText, sentence); shown != wantLink {
				t.Fatalf("Bazaar pointer shown = %v, want %v: %q", shown, wantLink, tt.Texts())
			}
			if _, ok := tt.AccessByRole(ui.RoleLink, "Bazaar"); ok != wantLink {
				t.Fatalf("Bazaar link shown = %v, want %v", ok, wantLink)
			}
			if tc.missing {
				return
			}
			if err := tt.Click("Bazaar"); err != nil {
				t.Fatal(err)
			}
			fx.loop.RunUntil(t, func() bool { return len(fx.fake.launches()) == 1 })
			if got := fx.fake.launches(); !slices.Equal(got, []string{appsDefaultCenter}) {
				t.Errorf("launched = %v, want Bazaar", got)
			}
		})
	}
}

func TestAppsPageSoftwareCenter(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(true, "org.gnome.Software"), false)
	tt := appsTester(fx.page, false)
	if err := tt.Click("Open Software"); err != nil {
		t.Fatal(err)
	}
	// The launch runs on a goroutine.
	fx.loop.RunUntil(t, func() bool { return len(fx.fake.launches()) == 1 })
	if got := fx.fake.launches(); !slices.Equal(got, []string{"org.gnome.Software"}) {
		t.Errorf("launched = %v", got)
	}
	var cmd *frostui.Command
	for _, c := range fx.page.Commands() {
		if c.ID == "apps-open-center" {
			cmd = &c
		}
	}
	if cmd == nil || cmd.Title != "Open Software" {
		t.Fatalf("commands = %+v", fx.page.Commands())
	}
	cmd.Run()
	fx.loop.RunUntil(t, func() bool { return len(fx.fake.launches()) == 2 })
	fx.loop.Settle(10 * time.Millisecond)
	if toasts := fx.env.TakeToasts(); len(toasts) != 0 {
		t.Errorf("toasts after two launches: %+v", toasts)
	}

	// The center alone: no group lists apps.
	cfg := fpConfig(false, false, false)
	cfg.ApplicationsPage["applications_installed_group"] = config.GroupConfig{Enabled: true}
	alone := newAppsFixture(t, cfg, false)
	tt = appsTester(alone.page, false)
	if !appsShows(tt, "Open Bazaar") || !appsShows(tt, "Find and install apps with Bazaar.") || appsShows(tt, "Installed") {
		t.Errorf("center alone = %q", tt.Texts())
	}
}

func TestAppsShowCommandsFilterAndNavigate(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), true)
	var went string
	fx.env.SetNavigate(func(page string) { went = page })
	fx.page.filter, fx.page.tab = appsShowCasks, appsTabSearch
	fx.page.query.Set("x")
	for _, c := range fx.page.Commands() {
		if c.ID == "apps-show-homebrew" {
			c.Run()
		}
	}
	if went != navigation.Apps || fx.page.filter != appsShowHomebrew || fx.page.query.Peek() != "" || fx.page.tab != appsTabInstalled {
		t.Errorf("went %q, filter %q, query %q, tab %q", went, fx.page.filter, fx.page.query.Peek(), fx.page.tab)
	}
	if label, _ := fx.page.Badge(); label != "" {
		t.Errorf("badge = %q", label)
	}
}

func TestAppsPageBusyRowDisablesChanges(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), false)
	fx.page.flatpakApps = func() []AppEntry {
		return []AppEntry{{Key: "flatpak:system:org.a.B", Kind: AppFlatpakSystem, Name: "B", ID: "org.a.B", Busy: true, Actions: []AppAction{ActOpen, ActUninstall}}}
	}
	tt := appsTester(fx.page, false)
	if err := tt.Click("org.a.B"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Working…") {
		t.Errorf("busy row shows no work: %q", tt.Texts())
	}
	_ = tt.Click("Uninstall")
	_ = tt.Click("Open")
	if !slices.Equal(fx.acts, []string{"flatpak flatpak:system:org.a.B open"}) {
		t.Errorf("acts = %q", fx.acts)
	}
}

func TestAppsSoftwareCenterUsesKnownInventory(t *testing.T) {
	tests := []struct {
		name, id, label, desktopID                               string
		desktopErr, probeErr, flatpakErr, flatpakInstalled, want bool
	}{
		{name: "missing Bazaar", label: "Open Bazaar"},
		{name: "missing configured manager", id: "org.kde.discover.desktop", label: "Open Discover"},
		{name: "native Discover", id: "org.kde.discover.desktop", label: "Open Discover", desktopID: "org.kde.discover.desktop", want: true},
		{name: "installed Bazaar without visible entry", label: "Open Bazaar", flatpakInstalled: true, want: true},
		{name: "unknown desktop inventory", label: "Open Bazaar", desktopErr: true, want: true},
		{name: "failed Flatpak check", label: "Open Bazaar", probeErr: true, want: true},
		{name: "unknown Flatpak inventory", label: "Open Bazaar", flatpakErr: true, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newAppsFixture(t, appsConfig(true, tc.id), false)
			tt := appsTester(fx.page, false)
			if !appsShows(tt, tc.label) {
				t.Fatalf("%s not shown before inventory is known", tc.label)
			}
			fx.page.s.Flatpak.lookupCenter = func(id string) (bool, error) {
				if tc.desktopErr {
					return false, errors.New("cannot resolve desktop entry")
				}
				want := tc.id
				if want == "" {
					want = appsDefaultCenter
				}
				if id != want {
					t.Errorf("lookup of %q, want configured center %q", id, tc.id)
				}
				return tc.desktopID != "", nil
			}
			fx.fake.set(func(k *fpFake) {
				k.system = slices.DeleteFunc(k.system, func(a flatpak.Application) bool { return a.ApplicationID == appsDefaultCenter })
				k.user = slices.DeleteFunc(k.user, func(a flatpak.Application) bool { return a.ApplicationID == appsDefaultCenter })
				if tc.probeErr {
					k.probeErr = errors.New("cannot check whether Flatpak is present")
				}
				if tc.flatpakErr {
					k.systemErr = errors.New("cannot read Flatpak inventory")
				}
				if tc.flatpakInstalled {
					k.user = append(k.user, fpApp("Bazaar", appsDefaultCenter, "1", "flathub", true))
				}
			})
			f := fx.page.s.Flatpak
			f.RefreshApps()
			fx.loop.RunUntil(t, func() bool { return !f.appsLoading })
			tt.Frame()
			if got := appsShows(tt, tc.label); got != tc.want {
				t.Fatalf("launcher shown = %t, want %t", got, tc.want)
			}
			commands := fx.page.Commands()
			if got := slices.ContainsFunc(commands, func(c frostui.Command) bool { return c.ID == "apps-open-center" }); got != tc.want {
				t.Errorf("palette entry shown = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestSnapshotApps draws the page as the mockup shows it, in light and
// dark, for a person to compare; it also checks that the page fits.
func TestSnapshotApps(t *testing.T) {
	t.Setenv("FROSTUI_ICON_THEME", "Adwaita")
	frostui.SetIcons(frostui.NewIcons(nil))
	defer frostui.SetIcons(nil)
	for _, dark := range []bool{false, true} {
		fx := appsWithSoftwareSources(t)
		fx.page.bundles = func() bool { return true }
		fx.page.search = func() bool { return true }
		fx.page.chosen.Set("flatpak:system:org.mozilla.firefox")
		var shell frostui.Shell
		shell.Brand = frostui.Brand{Name: "Snow Manager"}
		shell.Select(navigation.Apps)
		nav := []frostui.NavSection{{Title: "System", Items: []frostui.NavItem{
			{ID: navigation.Overview, Title: "Overview", Icon: "view-grid"},
			{ID: navigation.Updates, Title: "Updates", Icon: "software-update-available", Badge: "4"},
			{ID: navigation.Apps, Title: "Apps", Icon: "package-x-generic"},
			{ID: navigation.Features, Title: "Features", Icon: "application-x-addon"},
		}}}
		tt := ui.NewTesterWith(func() {
			shell.View(frostui.Frame{
				Nav:     func() []frostui.NavSection { return nav },
				Content: func() { ui.Dynamic(func() { fx.env.Version(); fx.page.View(nil) }) },
			})
		}, 1440, 920, ui.TesterOptions{Dark: dark})
		if !tt.HasText("Update to 144.0.2") {
			t.Errorf("the chosen app is not in the inspector: %q", tt.Texts())
		}
		// Thirteen rows fit the window: the last one is built.
		if !appsShows(tt, "neovim") {
			t.Error("the table is too short for its rows")
		}
		name := "apps-light"
		if dark {
			name = "apps-dark"
		}
		snapshot(t, tt, name)

		// A job on Firefox, Homebrew failing, Flatpak loading again.
		apps := fx.page.flatpakApps
		fx.page.flatpakApps = func() []AppEntry {
			es := apps()
			for i := range es {
				es[i].Busy = es[i].ID == "org.mozilla.firefox"
			}
			return es
		}
		fx.brewSt = AppsStatus{Available: true, Err: "brew list --versions: exit status 1"}
		fx.brew = nil
		fx.env.Changed()
		tt.Frame()
		if !tt.HasText("Working…") || !tt.HasText(appsBrewErrorMessage) {
			t.Errorf("states = %q", tt.Texts())
		}
		snapshot(t, tt, name+"-states")
	}
}

func TestAppsSearchCommandOpensSearchHomebrew(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), true)
	fx.page.search = func() bool { return true }
	fx.page.drawSearch = func() { ui.Text("the search") }
	requested := false
	fx.page.searchRequest = func() bool { r := requested; requested = false; return r }
	tt := appsTester(fx.page, false)
	if appsShows(tt, "the search") {
		t.Fatal("Search Homebrew shows before the command ran")
	}
	requested = true
	fx.env.Changed()
	tt.Frame()
	if !appsShows(tt, "the search") {
		t.Errorf("the search command did not open Search Homebrew: %q", tt.Texts())
	}
}

func TestAppsRefreshKeepsKeyboardFocus(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), false)
	f := fx.page.s.Flatpak
	var mu sync.Mutex
	calls := 0
	list := f.listApps
	f.listApps = func(user bool) ([]flatpak.Application, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return list(user)
	}
	const label = "Refresh installed apps"
	tt := appsTester(fx.page, false)
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	wantBusyButtonFocus(t, tt, label, true)
	tt.Key(0, ui.KeyEnter)
	fx.loop.RunUntil(t, func() bool { return !f.appsLoading })
	tt.Frame()
	wantBusyButtonFocus(t, tt, label, false)
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Errorf("inventory reads = %d, want one for each installation", calls)
	}
}

// TestAppsTableKeepsItsScrollAcrossARefresh scrolls a long table, then
// moves the Env revision, which makes the page anew: the table shows the
// same rows where they were, not its top.
func TestAppsTableKeepsItsScrollAcrossARefresh(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(true, ""), true)
	fx.brew = nil
	for i := 1; i <= 60; i++ {
		name := fmt.Sprintf("mock-app-%02d", i)
		fx.brew = append(fx.brew, AppEntry{Key: "formula:" + name, Kind: AppFormula, Name: name, ID: name, Version: "1.0", Origin: "homebrew/core"})
	}
	tt := appsTester(fx.page, false)
	tt.Frame()
	first, ok := tt.Find("mock-app-01")
	if !ok {
		t.Fatalf("no mock-app-01 in %q", tt.Texts())
	}
	tt.Scroll(ui.Point{X: first.X + 20, Y: first.Y}, 0, 12*appsScopedRowHeight)
	tt.Frame()
	if _, ok := tt.Find("mock-app-01"); ok {
		t.Fatal("the table did not scroll")
	}
	want, ok := tt.Find("mock-app-15")
	if !ok {
		t.Fatalf("no mock-app-15 after the scroll in %q", tt.Texts())
	}

	fx.env.Changed()
	tt.Frame()
	got, ok := tt.Find("mock-app-15")
	switch {
	case !ok:
		t.Fatalf("the refresh scrolled mock-app-15 away: %q", tt.Texts())
	case got.Y != want.Y:
		t.Errorf("the refresh moved mock-app-15 from y %v to %v", want.Y, got.Y)
	}
	if _, ok := tt.Find("mock-app-01"); ok {
		t.Error("the refresh put the table back at its top")
	}
}

func TestAppsUserScopeHasOwnVisibleLineInNarrowTable(t *testing.T) {
	const id = "org.example.ACalculatorWithAnUnusuallyLongID"
	for _, width := range []float32{552, 690} { // the table, before the rest of the window chrome
		p := newAppsPage(nil)
		rows := []AppEntry{{Key: id, ID: id, Name: "Calculator", Kind: AppFlatpakUser}}
		tt := ui.NewTester(func() { p.drawTable(rows) }, width, 240)
		idBox, hasID := tt.Find(id)
		scopeBox, hasScope := tt.Find("Installed for you only")
		if !appsShows(tt, id) || !appsShows(tt, "Installed for you only") || !hasID || !hasScope || scopeBox.Y < idBox.Y+idBox.H || scopeBox.W < 100 || scopeBox.H < 11 {
			t.Errorf("table width %v: app ID and scope must have separate visible lines: ID=%+v; scope=%+v; %q", width, idBox, scopeBox, tt.Texts())
		}
	}
}

func TestAppsConfirmationReturnsKeyboardFocus(t *testing.T) {
	for _, tc := range []struct {
		name, tab, chosen, button, neighbor string
		next, destructive                   bool
	}{
		{"bundle install", appsTabBundles, "", "Install the fonts bundle", "Install the cli bundle", false, false},
		{"Lodge install", appsTabBundles, "", "Install Lodge", "Install the cli bundle", true, false},
		{"search install", appsTabSearch, "", "Install docker (cask)", "Install docker (formula)", false, false},
		{"Homebrew uninstall", appsTabInstalled, "formula:gh", "Uninstall", "Pin this version", false, true},
		{"Homebrew cask uninstall", appsTabInstalled, "cask:font-inter", "Uninstall", "", false, true},
		{"Flatpak uninstall", appsTabInstalled, "flatpak:system:org.mozilla.firefox", "Uninstall", "Open", false, true},
		{"Homebrew pin", appsTabInstalled, "formula:gh", "Pin this version", "Uninstall", true, false},
		{"Homebrew unpin", appsTabInstalled, "formula:go", "Unpin version", "Uninstall", true, false},
		{"Brewfile export", appsTabBundles, "", "Export to ~/Brewfile", "Install Lodge", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var st *Store
			var jobsDone, refresh, tryAnotherAction func()
			if tc.name == "Flatpak uninstall" {
				fp, env, loop := fpStarted(t, fpSample(), fpConfig(true, true, true), true)
				st = NewStore(env)
				st.Flatpak = fp
				jobsDone = func() { loop.RunUntil(t, func() bool { return !env.Jobs.Busy() }) }
				refresh = func() {
					fp.RefreshApps()
					loop.RunUntil(t, func() bool { return !fp.appsLoading })
				}
				tryAnotherAction = func() {
					fp.Act(tc.chosen, ActUninstall)
					fp.Source().Update(tc.chosen)
				}
			} else {
				fake := newFakeBrew()
				fake.dry = true
				fake.search["docker"] = []homebrew.SearchResult{{Name: "docker", Kind: homebrew.Formula}, {Name: "docker", Kind: homebrew.Cask}}
				h := startBrew(t, fake, allBrewGroups...)
				st = NewStore(h.env)
				st.Brew = h.b
				jobsDone = h.jobsDone
				refresh = func() { h.b.RefreshApps(); h.idle() }
				tryAnotherAction = func() {
					h.b.Act(tc.chosen, ActUninstall)
					h.b.Act(tc.chosen, ActPin)
					h.b.Act(tc.chosen, ActUnpin)
					h.b.Act(tc.chosen, ActUpdate)
				}
				if tc.tab == appsTabSearch {
					h.b.Search("docker")
					h.idle()
				}
			}
			env := st.Env
			p := newAppsPage(st)
			p.tab = tc.tab
			p.chosen.Set(tc.chosen)
			tt := appsTester(p, false)
			for range 20 {
				tt.Key(0, ui.KeyTab)
				if tt.Focused(tc.button) {
					break
				}
			}
			wantBusyButtonFocus(t, tt, tc.button, false)
			for _, cancel := range []func(){
				func() { tt.Key(0, ui.KeyEscape) },
				func() {
					if err := tt.Click("Cancel"); err != nil {
						t.Fatal(err)
					}
				},
			} {
				tt.Key(0, ui.KeyEnter)
				if !env.Dialogs.Showing() {
					t.Fatal("Enter did not open the confirmation")
				}
				// The window can rebuild the page while the modal has focus.
				env.Changed()
				tt.Frame()
				if tc.name == "Lodge install" && (env.Jobs.Busy() || appsShows(tt, "Installing…")) {
					t.Errorf("Lodge shows work before confirmation: %q", tt.Texts())
				}
				if tc.tab == appsTabInstalled {
					wantNoWork := func() {
						if appsShows(tt, "Working…") || appsShows(tt, "Working") {
							t.Errorf("installed row shows work before confirmation: %q", tt.Texts())
						}
					}
					wantNoWork()
					refresh()
					tt.Frame()
					wantNoWork()
					tryAnotherAction()
				}
				cancel()
				if env.Dialogs.Showing() || env.Jobs.Busy() {
					t.Fatal("cancel must close the dialog without queuing a job")
				}
				wantBusyButtonFocus(t, tt, tc.button, false)
				if tc.name == "Homebrew pin" {
					// Update uses Disabled, unlike the other confirmation buttons.
					// Cancel must undim it too, not just return focus to Pin.
					const update = "Update to newer"
					if got, ok := tt.AccessByRole(ui.RoleButton, update); !ok || got.Disabled || got.Busy {
						t.Fatalf("%q must be enabled after Cancel, found=%v: %+v", update, ok, got)
					}
				}
				if tc.neighbor == "" {
					continue
				}
				away, back := ui.Shift, ui.Modifiers(0)
				if tc.next {
					away, back = back, away
				}
				tt.Key(away, ui.KeyTab)
				wantBusyButtonFocus(t, tt, tc.neighbor, false)
				env.Changed()
				tt.Frame()
				wantBusyButtonFocus(t, tt, tc.neighbor, false)
				tt.Key(back, ui.KeyTab)
				wantBusyButtonFocus(t, tt, tc.button, false)
			}
			tt.Key(0, ui.KeyEnter)
			if tc.tab == appsTabInstalled {
				refresh()
				tt.Frame()
			}
			if tc.destructive {
				tt.Key(0, ui.KeyTab) // Destructive confirmations start on Cancel.
			}
			tt.Key(0, ui.KeyEnter)
			if env.Dialogs.Showing() || !env.Jobs.Busy() {
				t.Fatal("confirming must close the dialog and start a job")
			}
			wantBusyButtonFocus(t, tt, tc.button, true)
			if tc.tab == appsTabInstalled && (!appsShows(tt, "Working…") || !appsShows(tt, "Working")) {
				t.Errorf("confirmed mutation shows no work: %q", tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			if env.Dialogs.Showing() {
				t.Fatal("the busy button must not reopen the dialog")
			}
			jobsDone()
			tt.Frame()
			wantBusyButtonFocus(t, tt, tc.button, false)
		})
	}
}

func TestPaletteBrewfileCancelDoesNotFocusAppsButton(t *testing.T) {
	h := startBrew(t, newFakeBrew(), allBrewGroups...)
	st := NewStore(h.env)
	st.Brew = h.b
	p := newAppsPage(st)
	p.tab = appsTabBundles
	tt := appsTester(p, false)
	const export = "Export to ~/Brewfile"
	h.b.ExportBrewfile() // The command palette has no originating Apps button.
	h.env.Changed()      // As Main.Commands does after running a command.
	tt.Frame()
	if !h.env.Dialogs.Showing() {
		t.Fatal("the palette action did not open the confirmation")
	}
	tt.Key(0, ui.KeyEscape)
	if h.env.Dialogs.Showing() || h.env.Jobs.Busy() {
		t.Fatal("Escape must close the dialog without queuing a job")
	}
	if got, ok := tt.AccessByRole(ui.RoleButton, export); !ok || got.Focused || got.Busy || got.Disabled {
		t.Fatalf("%q must be enabled but not focused after Escape, found=%v: %+v", export, ok, got)
	}
}

func TestAppsShowsFlatpakPresentationInRowAndInspector(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), true)
	f := fx.page.s.Flatpak
	root := t.TempDir()
	t.Setenv("FLATPAK_SYSTEM_DIR", root)
	t.Setenv("LC_ALL", "C")
	t.Setenv("LANGUAGE", "")
	putFlatpakAsset(t, root, presentationDir+presentationID+".desktop", []byte("[Desktop Entry]\nName=Aardvark Paint\n"))
	putFlatpakAsset(t, root, presentationPNG, presentationPNGData(t, 128, presentationColor))
	fx.fake.set(func(fake *fpFake) {
		fake.system = append(fake.system, fpApp(presentationID, presentationID, "1.0", "flathub", false))
	})
	f.appPresentation = loadFlatpakPresentation
	f.RefreshApps()
	fx.loop.RunUntil(t, func() bool { return f.systemPresentation[fpKey(false, presentationID, "stable")].icon != nil })
	rows := appsSort(f.Apps(), ui.SortOrder{Column: appsColApp})
	if len(rows) == 0 || rows[0].ID != presentationID || rows[0].Name != "Aardvark Paint" {
		t.Fatalf("the desktop name did not sort first: %+v", rows)
	}
	for _, q := range []string{"aardvark", presentationID} {
		matched := appsFilter(rows, appsShowAll, q)
		if len(matched) != 1 || matched[0].ID != presentationID {
			t.Errorf("filter %q matched %+v", q, matched)
		}
	}

	tt := appsTester(fx.page, false)
	t.Cleanup(tt.Close)
	if !appsShows(tt, "Aardvark Paint") || !strings.Contains(strings.Join(tt.Texts(), "\n"), "\nF\nFirefox\n") || !strings.Contains(strings.Join(tt.Texts(), "\n"), "\nG\ngh\n") {
		t.Fatalf("desktop name or fallback Flatpak/Homebrew letters missing: %q", tt.Texts())
	}
	if err := tt.Click(presentationID); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), "Aardvark Paint"); n != 2 {
		t.Errorf("desktop name appears %d times; want row and inspector", n)
	}
	// The fixture is a solid, otherwise unused color. Both the row icon
	// and the larger inspector icon must paint it in their own areas.
	img := tt.Image()
	var left, right int
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			if c := color.RGBAModel.Convert(img.At(x, y)); c == presentationColor {
				if x < img.Bounds().Dx()/2 {
					left++
				} else {
					right++
				}
			}
		}
	}
	if left < 600 || right < 2000 {
		t.Errorf("icon color pixels: row %d, inspector %d", left, right)
	}
	if err := tt.Click("org.mozilla.firefox"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), "\nF\nFirefox\n"); n != 2 {
		t.Errorf("Firefox fallback letters should be in row and inspector, got %d: %q", n, tt.Texts())
	}
}

func TestAppsRefreshDoesNotWaitForFlatpakPresentation(t *testing.T) {
	loop := frostuitest.NewLoop()
	st := NewStore(NewEnv(fpConfig(false, true, false), false, loop.Post))
	f := st.Flatpak
	fake := fpSample()
	fake.system = []flatpak.Application{fpApp("Paint", presentationID, "1.0", "flathub", false)}
	fake.wire(f, false)
	key := fpKey(false, presentationID, "stable")
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	f.appPresentation = func(bool, []flatpak.Application) map[string]fpPresentation {
		<-hold
		return map[string]fpPresentation{key: {name: "Stale Paint"}}
	}
	f.RefreshApps()
	loop.RunUntil(t, func() bool { return !f.AppsStatus().Loading })
	tt := appsTester(newAppsPage(st), false)
	t.Cleanup(tt.Close)
	if !appsShows(tt, "Paint") || !strings.Contains(strings.Join(tt.Texts(), "\n"), "\nP\nPaint\n") {
		t.Fatalf("rows should show their letter tiles while presentation waits: %q", tt.Texts())
	}
	const refresh = "Refresh installed apps"
	if btn, ok := tt.AccessByRole(ui.RoleButton, refresh); !ok || btn.Disabled || btn.Busy {
		t.Fatalf("refresh should be ready while presentation waits: found=%v, %+v", ok, btn)
	}
	f.appPresentation = func(bool, []flatpak.Application) map[string]fpPresentation {
		return map[string]fpPresentation{key: {name: "New Paint"}}
	}
	if err := tt.Click(refresh); err != nil {
		t.Fatal(err)
	}
	loop.RunUntil(t, func() bool { return f.systemPresentation[key].name == "New Paint" })
	ran := loop.Ran()
	release()
	loop.RunUntil(t, func() bool { return loop.Ran() > ran })
	if name := f.systemPresentation[key].name; name != "New Paint" {
		t.Fatalf("stale Flatpak presentation replaced the current name with %q", name)
	}
}
