package views

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/featurecatalog"
	"github.com/frostyard/chairlift/internal/updex"
)

func TestFeaturesReadImageCatalogue(t *testing.T) {
	const (
		title       = "Debian build tools"
		summary     = "Build a Debian or Ubuntu root filesystem"
		description = "Create a clean Debian or Ubuntu root filesystem for building and testing."
		programs    = "Programs: debootstrap, distro-info, arch-test"
		idLabel     = "Feature ID: debdev"
		disclosure  = title + " details"
		doc         = title + " documentation"
		project     = title + " project website"
		license     = title + " license"
		projectURL  = "https://www.debian.org/"
		docURL      = "https://frostyard.org/docs/sysexts/debdev/"
	)
	image := fakeFeature("debdev", "Debian Development Tools", true, "")
	image.Origin = updex.FeatureOriginImage
	image.Documentation = "https://frostyard.org"
	external := fakeFeature("docker", "Third-party containers", false, "")
	external.Origin = "catalog"
	external.Documentation = "https://example.org/guide"
	other := fakeFeature("other", "Other tool", false, "")
	other.Origin = updex.FeatureOriginImage
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: []updex.Feature{image, external, other}})
	if f := NewFeatures(NewEnv(enabledFeatures(), false, nil)); reflect.ValueOf(f.catalog).Pointer() != reflect.ValueOf(featurecatalog.Read).Pointer() {
		t.Fatal("production must read the fixed image catalogue")
	}
	path := filepath.Join(t.TempDir(), "feature-catalog.json")
	const start = `{"schema_version":1,"features":{
		"catalog-only":{"name":"No row for this","summary":"Unused","description":"Not offered by updex"},
		"docker":{"name":"Wrong Docker name","summary":"Wrong Docker summary","description":"Not this catalog"},
		"debdev":{"name":"` + title + `","summary":"` + summary + `","description":"` + description + `"`
	const beforeProject = `,"links":{
			"documentation":"` + docURL + `","license":"https://www.debian.org/legal/licenses/"`
	write := func(programField, projectField string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(start+programField+beforeProject+projectField+`}}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`,"programs":["debootstrap","distro-info","arch-test"]`, `,"project":"`+projectURL+`"`)
	h.f.catalog = func() map[string]featurecatalog.Entry { return featurecatalog.ReadFile(path) }
	h.start(t)
	tt := ui.NewTester(h.view, 980, 820)
	t.Cleanup(tt.Close)
	featureAccess(t, tt, ui.RoleButton, "Show "+title+" details")
	featureAccess(t, tt, ui.RoleDisclosure, "Third-party containers details")
	featureAccess(t, tt, ui.RoleDisclosure, "Other details")
	if tt.HasText("No row for this") || tt.HasText("Wrong Docker summary") || !tt.HasText("1 of 3 on · "+featuresBlurb) {
		t.Fatalf("catalogue widened or overrode the listing: %q", tt.Texts())
	}
	if a := featureAccess(t, tt, ui.RoleDisclosure, disclosure); a.Expanded || !strings.Contains(a.Description, summary) {
		t.Fatalf("closed disclosure missed its written subline: %+v", a)
	}
	rowBox := featureAccess(t, tt, ui.RoleDisclosure, disclosure).Bounds
	if lineBox, found := tt.Find(summary); !found || lineBox.Y <= rowBox.Y || lineBox.Y+lineBox.H > rowBox.Y+rowBox.H {
		t.Fatalf("written summary is missing from the disclosure row: %q", tt.Texts())
	}
	checkDetails := func(open bool) {
		t.Helper()
		if a := featureAccess(t, tt, ui.RoleDisclosure, disclosure); a.Expanded != open {
			t.Fatalf("expanded = %v; want %v", a.Expanded, open)
		}
		for _, text := range []string{idLabel, description, programs} {
			if tt.HasText(text) != open {
				t.Errorf("wrong visibility of %q (open=%v): %q", text, open, tt.Texts())
			}
		}
		for _, label := range []string{doc, project, license} {
			if _, ok := tt.AccessByRole(ui.RoleLink, label); ok != open {
				t.Errorf("wrong accessibility of link %q (open=%v)", label, open)
			}
		}
	}
	checkDetails(false)
	calls := len(h.fake.Calls())
	if err := tt.Focus(disclosure); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	checkDetails(true)
	if a := featureAccess(t, tt, ui.RoleText, programs); a.Focusable {
		t.Fatalf("programs should be readable without adding a tab stop: %+v", a)
	}
	if !featureAccess(t, tt, ui.RoleDisclosure, disclosure).Focused || len(tt.OpenedURLs()) > 0 {
		t.Fatal("opening details moved focus or opened a URL")
	}
	if tt.HasText("Frostyard website") {
		t.Fatal("generic legacy link was mixed into the written links")
	}
	tt.Key(0, ui.KeyTab)
	if sw := featureAccess(t, tt, ui.RoleSwitch, title); !sw.Checked || !sw.Focused {
		t.Fatalf("Tab should reach the separate, unchanged switch: %+v", sw)
	}
	tt.Key(0, ui.KeyTab)
	if a := featureAccess(t, tt, ui.RoleLink, project); !a.Focused {
		t.Fatalf("Tab should reach the first typed link: %+v", a)
	}
	tt.Key(0, ui.KeyEnter)
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{projectURL}) || len(h.fake.Calls()) != calls || h.env.Dialogs.Showing() {
		t.Fatalf("reading details ran more than the chosen browser action: %q, %v", got, h.fake.Calls())
	}
	h.f.load()
	h.ui.settle(t)
	tt.Frame()
	if a := featureAccess(t, tt, ui.RoleLink, project); !a.Focused {
		t.Fatalf("refresh did not preserve focus on the project link: %+v", a)
	}
	// A malformed list still keeps the row's description and links.
	write(`,"programs":["debootstrap",9]`, `,"project":"`+projectURL+`"`)
	h.f.load()
	h.ui.settle(t)
	tt.Frame()
	featureAccess(t, tt, ui.RoleLink, project)
	if tt.HasText(programs) || tt.HasText("Programs: debootstrap") || !tt.HasText(description) || !tt.HasText(idLabel) {
		t.Fatalf("a bad list should omit only the programs line: %q", tt.Texts())
	}
	// The older image format has written copy but no program list.
	write("", `,"project":"file:///tmp/no-project"`)
	h.f.load()
	h.ui.settle(t)
	tt.Frame()
	if a := featureAccess(t, tt, ui.RoleDisclosure, disclosure); !a.Focused || !a.Expanded {
		t.Fatalf("a disappearing link should return focus to the open disclosure: %+v", a)
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, project); ok {
		t.Fatal("invalid replacement URL exposed a Project website control")
	}
	featureAccess(t, tt, ui.RoleLink, doc)
	featureAccess(t, tt, ui.RoleLink, license)
	if tt.HasText(programs) || !tt.HasText(description) {
		t.Fatalf("older copy should keep the description without programs: %q", tt.Texts())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	h.f.load()
	h.ui.settle(t)
	tt.Frame()
	if a := featureAccess(t, tt, ui.RoleDisclosure, "Debian Development Tools details"); !a.Focused || !a.Expanded {
		t.Fatalf("missing catalogue should restore legacy text without losing focus or expansion: %+v", a)
	}
	featureAccess(t, tt, ui.RoleLink, "Debian Development Tools frostyard website")
	if tt.HasText(description) {
		t.Fatal("stale written copy survived the loss of the file")
	}
}

// Supply the JSON emitted by the Snosi base builder to take reference pictures.
// Ordinary tests use the inline fixture above and never read the host catalogue.
func TestSnapshotSnowWrittenFeatures(t *testing.T) {
	path := os.Getenv("CHAIRLIFT_AUTHORED_FEATURE_CATALOG")
	if path == "" {
		t.Skip("set CHAIRLIFT_AUTHORED_FEATURE_CATALOG to the generated Snosi catalogue")
	}
	catalog := featurecatalog.ReadFile(path)
	features := snowFeatureCatalog(t)
	for i := range features {
		f := &features[i]
		if _, ok := catalog[f.Name]; !ok {
			t.Fatalf("snapshot catalogue is missing %q", f.Name)
		}
		f.Origin = updex.FeatureOriginImage
		f.Enabled = slices.Contains([]string{"docker", "localsend", "tailscale"}, f.Name)
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: features})
			softwareGuideHost(t, h.st, "snow")
			h.f.catalog = func() map[string]featurecatalog.Entry { return catalog }
			h.start(t)
			tt := ui.NewTesterWith(h.view, 1040, 1000, ui.TesterOptions{Dark: theme == "dark"})
			t.Cleanup(tt.Close)
			snapshot(t, tt, "features-written-"+theme)
			for _, id := range []string{"debdev", "docker"} {
				a := featureAccess(t, tt, ui.RoleDisclosure, catalog[id].Name+" details")
				tt.ClickAt(a.Bounds.Center())
				if !tt.HasText(catalog[id].Description) {
					t.Errorf("open %s row did not show the written description", id)
				}
			}
			tt.MoveTo(ui.Point{X: 5, Y: 5})
			snapshot(t, tt, "features-written-"+theme+"-details")
		})
	}
}
