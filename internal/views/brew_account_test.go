package views

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/frostui/frostuitest"
)

// otherAccountStore is a store whose Homebrew belongs to another account: its
// lists would fail as brew's do then. Flatpak has apps when flatpaks.
func otherAccountStore(t *testing.T, flatpaks bool) (*Store, *fakeBrew) {
	t.Helper()
	cfg := fpConfig(flatpaks, flatpaks, flatpaks)
	brew := brewConfig(writeBundles(t), allBrewGroups...)
	maps.Copy(cfg.ApplicationsPage, brew.ApplicationsPage)
	maps.Copy(cfg.UpdatesPage, brew.UpdatesPage)
	for _, group := range []string{"bootc_updates_group", "firmware_updates_group"} {
		cfg.UpdatesPage[group] = config.GroupConfig{}
	}
	cfg.MaintenancePage = config.PageConfig{"maintenance_brew_group": {Enabled: true}, "maintenance_flatpak_group": {}}
	cfg.SystemPage = config.PageConfig{"bootc_status_group": {Enabled: true}}

	f := newFakeBrew()
	f.otherAccount = true
	denied := errors.New("Permission denied @ rb_sysopen - /home/linuxbrew/.linuxbrew/var/homebrew/locks/x.download.lock")
	f.formulaeErr, f.casksErr, f.outdatedErr, f.tapsErr = denied, denied, denied, denied

	loop := frostuitest.NewLoop()
	env := NewEnv(cfg, false, loop.Post)
	st := NewStore(env)
	fpSample().wire(st.Flatpak, false)
	st.Brew = newBrew(env, f.backend())
	st.Maint.brewInstalled = func() bool { return true }
	st.Maint.brewOtherAccount = func() bool { return true }
	st.Flatpak.Start()
	st.Brew.Start()
	st.Maint.Start()
	loop.RunUntil(t, func() bool {
		return st.Brew.have != brewUnknown && st.Brew.bundles.loaded && st.Maint.brew != maintToolUnknown &&
			(!flatpaks || (!st.Flatpak.appsLoading && !st.Flatpak.updatesChecking))
	})
	return st, f
}

// TestOtherAccountsHomebrewIsExplainedAndNotOffered: every page says why
// Homebrew cannot be used, none shows an error or an empty Homebrew, and
// nothing runs a brew command that would fail.
func TestOtherAccountsHomebrewIsExplainedAndNotOffered(t *testing.T) {
	updIcons(t)
	st, f := otherAccountStore(t, true)
	env := st.Env

	tester := func(page string) *ui.Tester {
		t.Helper()
		return ui.NewTester(pageView(env, st.Page(page)), 1360, 1000)
	}
	check := func(what string, tt *ui.Tester, absent ...string) {
		t.Helper()
		if !tt.HasText(brewOtherAccountText) {
			t.Errorf("%s does not say why Homebrew cannot be used: %q", what, tt.Texts())
		}
		for _, no := range append(absent, "Permission denied", "ould not check", "Homebrew packages", "not installed") {
			if tt.HasText(no) {
				t.Errorf("%s shows %q: %q", what, no, tt.Texts())
			}
		}
		snapshot(t, tt, "brew-other-account-"+strings.ToLower(what))
	}

	check("Overview", tester(navigation.Overview))
	check("Updates", tester(navigation.Updates), "Update metadata", "Trust bbrew")

	apps := tester(navigation.Apps)
	check("Installed", apps, "No apps installed")
	if !apps.HasText("Firefox") {
		t.Errorf("the Flatpak apps are gone: %q", apps.Texts())
	}
	if err := apps.Click("Search Homebrew"); err != nil {
		t.Fatal(err)
	}
	check("Search", apps, "Find formulae and casks")
	if _, ok := apps.AccessByRole(ui.RoleButton, "Search"); ok {
		t.Error("the Search Homebrew tab offers a search")
	}
	if err := apps.Click("Bundles"); err != nil {
		t.Fatal(err)
	}
	check("Bundles", apps, "Export to ~/Brewfile")
	if b, ok := apps.AccessByRole(ui.RoleButton, "Install the cli bundle"); !ok || !b.Disabled {
		t.Errorf("the bundle's Install = %+v, %v; want disabled", b, ok)
	}

	maint := tester(navigation.Maintenance)
	check("Maintenance", maint, "Clean everything")
	if _, ok := maint.Find("Clean: Homebrew downloads and old versions"); ok {
		t.Error("Maintenance offers the Homebrew cleanup")
	}

	// Asking anyway, as a stale command might, does nothing.
	b := st.Brew
	b.Search("git")
	b.UpdateMetadata()
	b.UpgradeAll()
	b.ExportBrewfile()
	b.AskBundle(b.bundles.items[0].Path)
	st.Maint.Ask("brew")
	st.Maint.AskEverything()
	b.src.Refresh()
	if env.Dialogs.Showing() || env.Jobs.Busy() {
		t.Error("an action on another account's Homebrew asked or started")
	}
	for _, page := range []string{navigation.Apps, navigation.Updates, navigation.Maintenance} {
		for _, c := range st.Page(page).Commands() {
			if strings.Contains(c.Title, "Homebrew") || strings.Contains(c.Title, "bundle") {
				t.Errorf("%s offers the command %q", page, c.Title)
			}
		}
	}
	if slices.ContainsFunc(st.Sources(), func(s UpdateSource) bool { return s.ID() == SourceBrew }) {
		t.Error("Homebrew counts as an update source")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.calls, []string{"other account"}) {
		t.Errorf("Homebrew was asked for %q, want only whose it is", f.calls)
	}
}

// TestOtherAccountsHomebrewWithoutFlatpak: with nothing else to list, the
// Apps and Updates pages do not claim that nothing is installed or applies.
func TestOtherAccountsHomebrewWithoutFlatpak(t *testing.T) {
	updIcons(t)
	st, _ := otherAccountStore(t, false)
	for page, absent := range map[string][]string{
		navigation.Apps:    {"No apps installed", "Snow Manager lists no apps here", "Filter apps"},
		navigation.Updates: {"No update source applies here", "Up to date"},
	} {
		tt := ui.NewTester(pageView(st.Env, st.Page(page)), 1360, 900)
		if !tt.HasText(brewOtherAccountText) {
			t.Errorf("%s does not say why Homebrew cannot be used: %q", page, tt.Texts())
		}
		for _, no := range absent {
			if tt.HasText(no) {
				t.Errorf("%s shows %q: %q", page, no, tt.Texts())
			}
		}
	}
}

// TestOwnHomebrewShowsNoNotice: an account that can use Homebrew, and a
// computer without it, get no word about other accounts.
func TestOwnHomebrewShowsNoNotice(t *testing.T) {
	for _, installed := range []bool{true, false} {
		f := newFakeBrew()
		f.installed = installed
		h := startBrew(t, f, allBrewGroups...)
		if h.b.notice() != "" || h.b.UpdatesNotice() != "" || h.b.AppsStatus().Notice != "" {
			t.Errorf("installed %v: a notice shows", installed)
		}
		if !installed && f.count("other account") != 0 {
			t.Error("asked whose Homebrew it is where none is installed")
		}
	}
}

// TestOtherAccountsHomebrewIsNeverUpToDate: with every other source current,
// the Overview, the Updates page and Check now say that Homebrew was not
// checked, with the system card on or off, and with no other source at all.
// They say that the rest was checked only when all of it was.
func TestOtherAccountsHomebrewIsNeverUpToDate(t *testing.T) {
	updIcons(t)
	st, _ := otherAccountStore(t, true)
	flatpak := ovFake(SourceFlatpak, time.Now())
	firmware := func(st SourceStatus) UpdateSource {
		st.Available = true
		return &ovSource{id: SourceFirmware, title: "Firmware", st: st}
	}
	for _, tc := range []struct {
		name string
		hero bool
		srcs []UpdateSource
		// want is what Check now says, up to the time when rest.
		want string
		rest bool
	}{
		{"system card", true, []UpdateSource{flatpak}, "Homebrew not checked", true},
		{"no system card", false, []UpdateSource{flatpak}, "Homebrew not checked", true},
		{"only Homebrew", true, nil, "Homebrew not checked", false},
		{"another source failed", true, []UpdateSource{flatpak, firmware(SourceStatus{Err: "offline"})},
			"Could not check Firmware · Homebrew not checked", false},
		{"another source answered in part", true, []UpdateSource{flatpak, firmware(SourceStatus{CheckedAt: time.Now(), Unanswered: []string{"dock"}})},
			"Could not check Firmware (dock) · Homebrew not checked", false},
		{"another source not checked yet", true, []UpdateSource{flatpak, firmware(SourceStatus{Unknown: true, NotChecked: true})},
			"Not checked yet: Firmware · Homebrew not checked", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st.SourcesOverride = func() []UpdateSource { return tc.srcs }
			st.Env.Config.SystemPage["bootc_status_group"] = config.GroupConfig{Enabled: tc.hero}
			for _, page := range []string{navigation.Overview, navigation.Updates} {
				tt := ui.NewTester(pageView(st.Env, st.Page(page)), 1360, 1000)
				if !tt.HasText("Homebrew not checked") || !tt.HasText(brewOtherAccountText) {
					t.Errorf("%s does not say that Homebrew was not checked, and why: %q", page, tt.Texts())
				}
				// Without the system card the Overview has only the short figure.
				rest := tc.rest && (tc.hero || page == navigation.Updates)
				if got := tt.HasText("the rest checked"); got != rest {
					t.Errorf("%s says that the rest was checked: %v, want %v: %q", page, got, rest, tt.Texts())
				}
				for _, text := range tt.Texts() {
					// A source's own card may say that the source is current.
					if strings.HasPrefix(text, "Everything is up to date") || text == "up to date" || strings.Contains(text, "No update source") {
						t.Errorf("%s says %q", page, text)
					}
				}
			}
			var said []string
			st.Env.SetAnnouncer(func(text string) { said = append(said, text) })
			st.CheckAll()
			if len(said) == 0 {
				t.Fatal("Check now says nothing")
			}
			got, _, rest := strings.Cut(said[len(said)-1], " · the rest checked ")
			if got != tc.want || rest != tc.rest {
				t.Errorf("Check now says %q, want %q, with the rest checked: %v", said, tc.want, tc.rest)
			}
		})
	}
}

// TestNoHomebrewSearchBeforeItsAccountIsKnown: while ChairLift still asks
// whose Homebrew it is, Search Homebrew offers no search, whose results could be
// installed. Then it searches, or says why it cannot.
func TestNoHomebrewSearchBeforeItsAccountIsKnown(t *testing.T) {
	updIcons(t)
	for _, other := range []bool{true, false} {
		f := newFakeBrew()
		f.otherAccount = other
		f.search["lazygit"] = []homebrew.SearchResult{{Name: "lazygit", Kind: homebrew.Formula}}
		probe := make(chan struct{})
		f.holds = map[string]chan struct{}{"other account": probe}
		h := &brewHarness{t: t, f: f, loop: newUILoop(), dir: writeBundles(t)}
		h.env = NewEnv(brewConfig(h.dir, allBrewGroups...), false, h.loop.post)
		h.b = newBrew(h.env, f.backend())
		h.b.Start()

		tt := ui.NewTester(h.view(func() { h.b.DrawSearch(nil) }), 1000, 600)
		ovHas(t, tt, "Looking for Homebrew…")
		h.b.Search("lazygit")
		if n, ok := tt.AccessByRole(ui.RoleButton, "Search"); !ok || !n.Disabled {
			t.Error("a search is offered before the check ended")
		}
		if h.b.search.loading != 0 {
			t.Error("a search started before the check ended")
		}

		close(probe)
		h.idle()
		if n := f.count("search lazygit"); n != 0 {
			t.Errorf("brew searched %d times before the check ended", n)
		}
		tt = ui.NewTester(h.view(func() { h.b.DrawSearch(nil) }), 1000, 600)
		if _, ok := tt.AccessByRole(ui.RoleButton, "Search"); ok == other {
			t.Errorf("another account's %v: a search is offered: %v", other, ok)
		}
		if tt.HasText(brewOtherAccountText) != other {
			t.Errorf("another account's %v: the tab says %q", other, tt.Texts())
		}
	}
}
