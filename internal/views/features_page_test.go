package views

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/updex"
)

func featureAccess(t *testing.T, tt *ui.Tester, role ui.AccessRole, label string) ui.AccessInfo {
	t.Helper()
	a, ok := tt.AccessByRole(role, label)
	if !ok {
		t.Fatalf("no %v named %q", role, label)
	}
	return a
}

func TestFeatureDisclosureSeparatesReadingFromTurningOn(t *testing.T) {
	feat := fakeFeature("outside", "Outside — A third-party tool", false, "")
	feat.Documentation = "https://example.org/guide"
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: []updex.Feature{feat}})
	h.start(t)
	tt := ui.NewTester(h.view, 800, 650)
	t.Cleanup(tt.Close)
	const (
		title = "Outside details"
		link  = "Outside documentation"
		label = "outside, Outside — A third-party tool"
	)
	calls := h.fake.Calls()
	for range 4 {
		tt.Key(0, ui.KeyTab)
		if a := featureAccess(t, tt, ui.RoleDisclosure, title); a.Focused {
			break
		}
	}
	check := func(expanded bool) {
		t.Helper()
		if a := featureAccess(t, tt, ui.RoleDisclosure, title); !a.Focused || a.Expanded != expanded {
			t.Fatalf("wrong disclosure state (want focused and expanded=%v): %+v", expanded, a)
		}
		if _, ok := tt.AccessByRole(ui.RoleLink, link); ok != expanded || tt.HasText("Feature ID: outside") != expanded {
			t.Errorf("documentation or ID not shown only while open: %q", tt.Texts())
		}
		if sw := featureAccess(t, tt, ui.RoleSwitch, label); sw.Checked || sw.Focused || h.env.Dialogs.Showing() {
			t.Fatalf("reading details touched the switch: %+v", sw)
		}
	}
	check(false)
	tt.Key(0, ui.KeyEnter)
	check(true)
	// A fresh listing may even insert a preceding row and change the On now
	// strip. Neither should close the details or move focus to another row.
	h.fake.set(func(u *fakeUpdex) { u.features = append([]updex.Feature{{Name: "new", Enabled: true}}, feat) })
	h.f.load()
	h.ui.settle(t)
	tt.Frame()
	check(true)
	tt.Key(0, ui.KeyTab)
	if sw := featureAccess(t, tt, ui.RoleSwitch, label); !sw.Focused {
		t.Fatalf("Tab should reach the separate switch: %+v", sw)
	}
	tt.Key(0, ui.KeyTab)
	if a := featureAccess(t, tt, ui.RoleLink, link); !a.Focused {
		t.Fatalf("Tab should reach the revealed link: %+v", a)
	}
	if len(tt.OpenedURLs()) != 0 {
		t.Fatal("opening the row opened its documentation without being asked")
	}
	tt.Key(0, ui.KeyEnter)
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{feat.Documentation}) {
		t.Errorf("opened URLs = %q", got)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Key(0, ui.KeySpace)
	check(false)
	for _, call := range h.fake.Calls()[len(calls):] {
		if call != "list" && call != "check" {
			t.Errorf("reading details requested %q", call)
		}
	}
}

func TestFeatureChipRevealsItsOwnRowWithoutChangingState(t *testing.T) {
	features := manyFeatures()
	last := &features[len(features)-1]
	last.Enabled = true
	last.Documentation = "https://code.visualstudio.com"
	// There is one On now chip, for a row outside the viewport.
	for i := range 3 {
		features[i].Enabled = false
	}
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features})
	h.start(t)
	for _, keyboard := range []bool{false, true} {
		tt := ui.NewTester(h.view, 800, 540)
		const (
			chip = "Show Vscode details"
			row  = "Vscode details"
		)
		if p := featureAccess(t, tt, ui.RoleDisclosure, row); !p.Offscreen {
			t.Fatalf("test needs an initially offscreen row: %+v", p)
		}
		if keyboard {
			if err := tt.Focus(chip); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeySpace)
		} else {
			tt.ClickAt(featureAccess(t, tt, ui.RoleButton, chip).Bounds.Center())
		}
		if a := featureAccess(t, tt, ui.RoleDisclosure, row); !a.Focused || !a.Expanded || a.Offscreen {
			t.Fatalf("chip (keyboard=%v) did not reveal and focus its row: %+v", keyboard, a)
		}
		if sw := featureAccess(t, tt, ui.RoleSwitch, "vscode, Vscode feature"); !sw.Checked || sw.Focused || h.env.Dialogs.Showing() || h.env.Jobs.Busy() {
			t.Fatalf("chip (keyboard=%v) touched a real control: %+v, %v", keyboard, sw, h.fake.Calls())
		}
		tt.Key(0, ui.KeySpace) // Close before running again on the same page state.
		tt.Close()
	}
	if h.fake.count("disable vscode") != 0 || h.fake.count("update") != 0 {
		t.Fatal(h.fake.Calls())
	}
}

func TestFeatureChipDisappearingDuringRefreshKeepsFocusOnItsFeature(t *testing.T) {
	for _, name := range []string{"incus", "Check for updates"} {
		t.Run(name, func(t *testing.T) {
			const chip = "Show incus details"
			features := []updex.Feature{{Name: "incus", Enabled: true}, {Name: "dev", Enabled: true}}
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features})
			h.start(t)
			tt := ui.NewTester(h.view, 1000, 750)
			t.Cleanup(tt.Close)
			if err := tt.Focus(chip); err != nil {
				t.Fatal(err)
			}
			if name != "incus" {
				if err := tt.Focus(name); err != nil {
					t.Fatal(err)
				}
			}
			h.fake.set(func(u *fakeUpdex) { u.features = []updex.Feature{{Name: "incus"}, {Name: "dev", Enabled: true}} })
			h.f.load()
			h.ui.settle(t)
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleButton, chip); ok {
				t.Fatal("incus still has a chip")
			}
			if sw := featureAccess(t, tt, ui.RoleSwitch, "incus"); sw.Focused != (name == "incus") || sw.Checked {
				t.Fatalf("wrong switch after the chip was removed: %+v", sw)
			}
			if name != "incus" {
				wantBusyButtonFocus(t, tt, name, false)
			}
		})
	}
}

func TestFeatureWithoutVersionKeepsItsSwitch(t *testing.T) {
	feature := updex.Feature{
		Name: "incus", Enabled: true,
		Transfers: []string{"incus"}, TransferStatus: []updex.TransferStatus{{Component: "incus"}},
	}
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: []updex.Feature{feature}})
	h.start(t)
	tt := ui.NewTester(h.view, 1000, 750)
	t.Cleanup(tt.Close)
	const chip = "Show incus details"
	if err := tt.Focus(chip); err != nil {
		t.Fatal(err)
	}
	// The first check omitted the feature. This one explicitly returned an
	// empty version check for it, so the chip goes away but not the switch.
	h.fake.set(func(u *fakeUpdex) { u.checks = []updex.FeatureCheck{{Feature: "incus"}} })
	h.f.Refresh()
	h.ui.settle(t)
	tt.Frame()
	if got := h.f.Summary(); got != (FeatureSummary{Known: true, On: 0, Total: 1}) {
		t.Errorf("summary = %+v, want 0 of 1 on", got)
	}
	if !tt.HasText("No features from the list below are on.") || tt.HasText("Turn one on there.") {
		t.Errorf("empty On now message = %q", tt.Texts())
	}
	const message = "No version for this Snow was found."
	if row := featureAccess(t, tt, ui.RoleDisclosure, "incus details"); row.Description != message || !tt.HasText(message) {
		t.Errorf("want %q visible and spoken, got description %q, texts %v", message, row.Description, tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, chip); ok {
		t.Error("the feature still has an On now chip")
	}
	if sw := featureAccess(t, tt, ui.RoleSwitch, "incus"); !sw.Checked || !sw.Focused {
		t.Fatalf("the setting should still be on and the switch focused: %+v", sw)
	}
	if got := h.fake.Calls(); !slices.Equal(got, []string{"list", "check", "list", "check"}) {
		t.Fatalf("unexpected automatic action: %v", got)
	}
	tt.Key(0, ui.KeySpace)
	if !tt.HasText("Turn off incus?") {
		t.Fatalf("the switch did not ask to turn off incus: %v", tt.Texts())
	}
	feature.Enabled = false
	h.fake.set(func(u *fakeUpdex) { u.features = []updex.Feature{feature} })
	if err := tt.Click("Turn off"); err != nil {
		t.Fatal(err)
	}
	h.ui.settle(t)
	tt.Frame()
	if sw := featureAccess(t, tt, ui.RoleSwitch, "incus"); sw.Checked || h.fake.count("disable incus") != 1 || tt.HasText(message) {
		t.Errorf("turn-off did not clear the setting and status: %+v; calls %v", sw, h.fake.Calls())
	}
}

func TestFeaturesShowWhatTheCatalogActuallySays(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: []updex.Feature{
		fakeFeature("docker", "Docker Containers", false, ""),
		fakeFeature("debdev", "Debian Development Tools", false, ""),
		fakeFeature("other", "  ", false, ""),
	}})
	h.start(t)
	tt := ui.NewTester(h.view, 800, 650)
	t.Cleanup(tt.Close)
	for _, title := range []string{"Docker", "Debian Development Tools", "other"} {
		featureAccess(t, tt, ui.RoleDisclosure, title+" details")
	}
	title, foundTitle := tt.Find("Docker")
	sub, foundSub := tt.Find("Containers")
	if !foundTitle || !foundSub || title.Y >= sub.Y {
		t.Fatalf("catalog's short line is not below its product name: %q", tt.Texts())
	}
	for _, want := range []string{"debdev", "No features from the list below are on. Turn one on there."} {
		if !tt.HasText(want) {
			t.Errorf("fallback %q missing: %q", want, tt.Texts())
		}
	}
	if tt.HasText("Feature ID: docker") {
		t.Error("drawn an ID in a row that has a short line and is still closed")
	}
}

func TestFeatureDisclosureExposesCatalogTextAndUpdateStatus(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
		features: []updex.Feature{
			fakeFeature("docker", "Docker Containers", true, "28.5.1"),
			fakeFeature("dev", "Development Tools", true, "2026.10"),
			fakeFeature("tailscale", "Tailscale VPN", true, "1.9"),
		},
		checks: []updex.FeatureCheck{
			{Feature: "docker", Results: []updex.CheckResult{
				{Component: "docker", CurrentVersion: "28.5.1", NeedsImage: "needs image >= 2026.11.20"},
			}},
			{Feature: "dev", Results: []updex.CheckResult{
				{Component: "dev", CurrentVersion: "2026.10", PendingReboot: true},
			}},
			// The check did not answer for Tailscale's transfer.
		},
	})
	h.start(t)
	tt := ui.NewTester(h.view, 1000, 750)
	t.Cleanup(tt.Close)
	for _, tc := range []struct {
		title, description string
	}{
		{"Docker", "Containers\nWaiting for a newer OS image (docker: needs image >= 2026.11.20)"},
		{"Development Tools", "dev\nChanges apply after reboot"},
		{"Tailscale", "VPN\nCould not check"},
	} {
		label := tc.title + " details"
		for _, expanded := range []bool{false, true} {
			if expanded {
				if err := tt.Focus(label); err != nil {
					t.Fatal(err)
				}
				tt.Key(0, ui.KeyEnter)
			}
			a := featureAccess(t, tt, ui.RoleDisclosure, label)
			if a.Description != tc.description || a.Expanded != expanded {
				t.Errorf("%s, expanded=%v: description = %q (want %q), expanded state = %v",
					tc.title, expanded, a.Description, tc.description, a.Expanded)
			}
		}
	}
}

func TestFeaturesShowRestartGuidanceOnlyWhenNeeded(t *testing.T) {
	const guidance = "To restart, open the system menu at the top right of your screen, then open the power menu and choose Restart."
	for _, tc := range []struct {
		name   string
		checks []updex.CheckResult
		want   bool
	}{
		{"waiting for an image is not a pending reboot", []updex.CheckResult{{Component: "dev", NeedsImage: "needs image >= 2026.11.20"}}, false},
		{"pending reboot", []updex.CheckResult{{Component: "dev", PendingReboot: true}}, true},
		{"pending reboot beside an update", []updex.CheckResult{
			{Component: "dev", PendingReboot: true},
			{Component: "tools", UpdateAvailable: true, NewestVersion: "2026.11"},
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := fakeFeature("dev", "Development Tools", true, "2026.10")
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
				features: []updex.Feature{d},
				checks:   []updex.FeatureCheck{{Feature: "dev", Results: tc.checks}},
			})
			h.start(t)
			tt := ui.NewTester(h.view, 1000, 750)
			t.Cleanup(tt.Close)
			if shown := tt.HasText(guidance); shown != tc.want {
				t.Fatalf("restart guidance shown = %t, want %t: %q", shown, tc.want, tt.Texts())
			}
			if !tc.want {
				return
			}
			for range 10 {
				tt.Key(0, ui.KeyTab)
				if a := featureAccess(t, tt, ui.RoleText, guidance); a.Focused && !a.Offscreen {
					return
				}
			}
			t.Fatal("Tab never reached the visible restart instruction")
		})
	}
}

func TestFeatureDocumentationAcceptsOnlyUsableHTTPS(t *testing.T) {
	for _, raw := range []string{"", "file:///tmp/docs", "javascript:alert(1)", "https://", "https://:443", "https://name:secret@example.org", "//example.org", "http://example.org", "https://frostyard.org:abc"} {
		if url, label := featureLink(raw); url != "" || label != "" {
			t.Errorf("accepted %q as a documentation link", raw)
		}
	}
	const home = "https://frostyard.org"
	for _, tc := range []struct{ url, want string }{
		{home, "Frostyard website"}, {home + "/", "Frostyard website"},
		{home + "/docs", "Documentation"}, {home + "/?guide=1", "Documentation"},
		{home + "/#guide", "Documentation"}, {home + ".example.org", "Documentation"},
	} {
		if url, label := featureLink(tc.url); url != tc.url || label != tc.want {
			t.Errorf("for %q got %q, %q; want %q", tc.url, url, label, tc.want)
		}
	}
}

// This fixture copies only the ID, Description and Documentation from the
// 30 Snow feature definitions at snosi 4bba53f0. Neither the number on nor
// their selection in this test is a claim about the image's defaults.
func snowFeatureCatalog(t *testing.T) []updex.Feature {
	t.Helper()
	data, err := os.ReadFile("testdata/snow-features.tsv")
	if err != nil {
		t.Fatal(err)
	}
	var catalog []updex.Feature
	var home int
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			t.Fatalf("expected id, description, and link in %q", line)
		}
		f := fakeFeature(parts[0], parts[1], false, "")
		f.Documentation = parts[2]
		catalog = append(catalog, f)
		if f.Documentation == "https://frostyard.org" {
			home++
			if _, label := featureLink(f.Documentation); label != "Frostyard website" {
				t.Errorf("%s links to the home page but says %q", f.Name, label)
			}
		}
	}
	if len(catalog) != 30 || home != 10 {
		t.Fatalf("fixture has %d rows and %d home links; want 30 and 10", len(catalog), home)
	}
	return catalog
}

func TestSnapshotSnowFeaturesChips(t *testing.T) {
	for _, tc := range []struct {
		name         string
		dark, stress bool
		width, scale float32
	}{
		{"light", false, false, 1040, 1},
		{"dark", true, false, 1040, 1},
		{"large-text", false, true, 730, 1.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			features := snowFeatureCatalog(t)
			var expected []string
			for i, f := range features {
				if tc.stress && i < 12 || !tc.stress && slices.Contains([]string{"docker", "localsend", "tailscale"}, f.Name) {
					features[i].Enabled = true
					title, _ := featureRowText(featureRow{Name: f.Name, Description: f.Description})
					expected = append(expected, "Show "+title+" details")
				}
			}
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features})
			softwareGuideHost(t, h.st, "snow")
			h.start(t)
			tt := ui.NewTesterWith(h.view, tc.width, 1000, ui.TesterOptions{Dark: tc.dark, Preferences: ui.Preferences{TextScale: tc.scale}})
			t.Cleanup(tt.Close)
			var got []string
			var top, bottom float32
			for _, a := range tt.AccessAll() {
				if a.Role != ui.RoleButton || !strings.HasPrefix(a.Name, "Show ") || !strings.HasSuffix(a.Name, " details") {
					continue
				}
				if len(got) == 0 {
					top = a.Bounds.Y
				}
				got = append(got, a.Name)
				bottom = max(bottom, a.Bounds.Y+a.Bounds.H)
				if a.Offscreen || a.Bounds.W != a.UnclippedBounds.W || a.Bounds.H != a.UnclippedBounds.H || a.Bounds.X+a.Bounds.W > tc.width-20 {
					t.Errorf("chip is clipped: %+v", a)
				}
				if !tc.stress && a.Bounds.Y != top {
					t.Errorf("%s is not on the same line as the first chip", a.Name)
				}
			}
			if !slices.Equal(got, expected) {
				t.Fatalf("On now = %q; want %q", got, expected)
			}
			if !tc.stress {
				heading := featureAccess(t, tt, ui.RoleHeading, "On now")
				if height := bottom - heading.Bounds.Y; height > 52 || height < 32 {
					t.Errorf("heading and chip strip are %.0f px high; want a compact strip", height)
				}
			} else if bottom-top < 2*44 {
				t.Errorf("12 chips should wrap over several lines at %.2fx text; height %.0f", tc.scale, bottom-top)
			}
			for _, text := range tt.Texts() {
				if strings.HasSuffix(text, "more in the list below") || strings.HasPrefix(text, "On ·") {
					t.Errorf("retired tile copy %q", text)
				}
			}
			if !tc.stress {
				// Open the Debian row and jump to Docker from its chip.
				// Both rows remain open and the Docker switch stays on.
				a := featureAccess(t, tt, ui.RoleDisclosure, "Debian Development Tools details")
				tt.ClickAt(a.Bounds.Center())
				featureAccess(t, tt, ui.RoleLink, "Debian Development Tools frostyard website")
				a = featureAccess(t, tt, ui.RoleButton, "Show Docker details")
				tt.ClickAt(a.Bounds.Center())
				tt.MoveTo(ui.Point{X: 5, Y: 5})
				featureAccess(t, tt, ui.RoleLink, "Docker frostyard website")
			}
			snapshot(t, tt, "features-"+tc.name)
		})
	}
}
