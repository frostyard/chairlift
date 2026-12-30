package views

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/views/pageview"
)

const allSoftwareSources = "Use Flatpak for apps with a window, Homebrew for command-line tools, and Features for system software."

func softwareGuideHost(t *testing.T, st *Store, image string) {
	t.Helper()
	st.Env.Config.HelpPage = config.PageConfig{navigation.HelpGroup: {Enabled: true}}
	entries, err := pageview.ParseOSRelease(strings.NewReader("ID=debian\nIMAGE_ID=" + image))
	if err != nil {
		t.Fatal(err)
	}
	st.System.facts.osRelease, st.System.facts.osReleaseOK = entries, true
}

func appsWithSoftwareSources(t *testing.T) *appsFixture {
	t.Helper()
	cfg := appsConfig(true, "")
	cfg.ApplicationsPage[groupBrew] = config.GroupConfig{Enabled: true}
	cfg.FeaturesPage = enabledFeatures().FeaturesPage
	fx := newAppsFixture(t, cfg, true)
	st := fx.page.s
	st.Brew.have = brewInstalled
	st.Features.probed, st.Features.loaded = true, true
	st.Features.features = []featureRow{{Name: "docker"}}
	softwareGuideHost(t, st, "snow")
	return fx
}

func TestAppsSoftwareGuideOnEveryTab(t *testing.T) {
	fx := appsWithSoftwareSources(t)
	p := fx.page
	p.bundles, p.search, p.defaults = func() bool { return true }, func() bool { return true }, func() bool { return true }
	p.drawBundles = func() { ui.Text("Bundles content") }
	p.drawSearch = func() { ui.Text("Search Homebrew content") }
	p.drawDefaults = func() { ui.Text("Not installed content") }
	var destination string
	fx.env.SetNavigate(func(page string) { destination = page })
	tt := appsTester(p, false)
	for _, name := range []string{"Installed", "Bundles", "Search Homebrew", "Not installed"} {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		if name != "Installed" && !tt.HasText(name+" content") {
			t.Fatalf("%s tab did not open", name)
		}
		if _, ok := tt.AccessByRole(ui.RoleText, allSoftwareSources+" How this works"); !ok {
			t.Errorf("%s tab does not expose the sentence to assistive technology", name)
		}
		for _, link := range []string{"Features", "How this works"} {
			if _, ok := tt.AccessByRole(ui.RoleLink, link); !ok {
				t.Errorf("%s tab does not expose %q as a link", name, link)
			}
		}
	}

	if err := tt.Focus("Open Bazaar"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	if link, ok := tt.AccessByRole(ui.RoleLink, "Features"); !ok || !link.Focused {
		t.Fatalf("Tab did not focus the Features link: %+v", link)
	}
	tt.Key(0, ui.KeyEnter)
	if destination != navigation.Features {
		t.Errorf("Features link navigated to %q", destination)
	}
	tt.Key(0, ui.KeyTab)
	if link, ok := tt.AccessByRole(ui.RoleLink, "How this works"); !ok || !link.Focused {
		t.Fatalf("Tab did not focus the guide link: %+v", link)
	}
	tt.Key(0, ui.KeyEnter)
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{softwareGuideURL}) {
		t.Errorf("Guide link opened %q", got)
	}
}

func TestAppsSoftwareGuideOnlyNamesUsableSources(t *testing.T) {
	for _, tc := range []struct {
		name, sentence string
		change         func(*Store)
	}{
		{"flatpak missing", "Use Homebrew for command-line tools and Features for system software.", func(st *Store) { st.Flatpak.tool = fpToolMissing }},
		{"brew missing", "Use Flatpak for apps with a window and Features for system software.", func(st *Store) { st.Brew.have = brewMissing }},
		{"another user's brew", "Use Flatpak for apps with a window and Features for system software.", func(st *Store) { st.Brew.have = brewOtherAccount }},
		{"features missing", "Use Flatpak for apps with a window and Homebrew for command-line tools.", func(st *Store) { st.Features.missing = true }},
		{"empty feature list", "Use Flatpak for apps with a window and Homebrew for command-line tools.", func(st *Store) { st.Features.features = nil }},
		{"brew search only", allSoftwareSources, func(st *Store) {
			st.Env.Config.ApplicationsPage[groupBrew] = config.GroupConfig{}
			st.Env.Config.ApplicationsPage[groupBrewSearch] = config.GroupConfig{Enabled: true}
		}},
		{"disabled sources", "", func(st *Store) {
			for _, group := range []string{"flatpak_user_group", "flatpak_system_group", groupBrew, groupBrewSearch, groupBrewBundles} {
				st.Env.Config.ApplicationsPage[group] = config.GroupConfig{}
			}
			st.Env.Config.FeaturesPage[featuresGroup] = config.GroupConfig{}
		}},
		{"pending probes", "", func(st *Store) {
			st.Flatpak.tool, st.Brew.have, st.Features.probed = fpToolUnknown, brewUnknown, false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := appsWithSoftwareSources(t)
			tc.change(fx.page.s)
			softwareGuideHost(t, fx.page.s, "other-image")
			tt := appsTester(fx.page, false)
			var text string
			for _, entry := range tt.AccessAll() {
				if entry.Role == ui.RoleText && strings.HasPrefix(entry.Name, "Use ") {
					text = entry.Name
					break
				}
			}
			if text != tc.sentence {
				t.Errorf("software intro = %q, want %q", text, tc.sentence)
			}
			if _, ok := tt.AccessByRole(ui.RoleLink, "How this works"); ok {
				t.Error("Frostyard's link appeared on another image")
			}
			if _, ok := tt.AccessByRole(ui.RoleLink, "Features"); ok != strings.Contains(tc.sentence, "Features") {
				t.Error("Features link did not match availability")
			}
		})
	}
}

func TestFeaturesSoftwareGuideFollowsImageAndHelpConfig(t *testing.T) {
	fx := appsWithSoftwareSources(t)
	st := fx.page.s
	page := NewFeaturesPage(st)
	tt := ui.NewTester(pageView(fx.env, page), 1024, 768)
	assertLink := func(want bool) {
		t.Helper()
		fx.env.Changed()
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleLink, "How this works"); ok != want {
			t.Fatalf("Features page guide link visible = %v, want %v", ok, want)
		}
	}
	for _, image := range []string{"snow", "snowfield", "sundog", "floe"} {
		softwareGuideHost(t, st, image)
		assertLink(true)
	}
	if err := tt.Click("How this works"); err != nil {
		t.Fatal(err)
	}
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{softwareGuideURL}) {
		t.Errorf("Features guide link opened %q", got)
	}
	fx.env.Config.HelpPage[navigation.HelpGroup] = config.GroupConfig{}
	assertLink(false)
	softwareGuideHost(t, st, "snowclone")
	assertLink(false)
	softwareGuideHost(t, st, "snow")
	st.System.facts.osReleaseOK = false
	assertLink(false)
}
