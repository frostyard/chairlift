package views

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
)

// Forky Snow metadata as it will look with the separate image link fix.
const ovForkyRelease = `PRETTY_NAME="Snow Linux (build 20261229180000)"
NAME="Snow Linux"
VERSION_CODENAME=forky
ID=snow
VERSION_ID=14
VERSION="14 (forky)"
IMAGE_ID=snow
HOME_URL="https://frostyard.org/snow/"
DOCUMENTATION_URL="https://frostyard.org/docs/"
SUPPORT_URL="https://frostyard.org/docs/"
BUG_REPORT_URL="https://github.com/frostyard/snosi/issues"
ID_LIKE=debian
SYSEXT_LEVEL=1.0
IMAGE_VERSION=20261229180000
`

func TestOverviewSystemDetails(t *testing.T) {
	f := ovBootc("")
	f.files[sysOSReleasePath] = ovForkyRelease
	s, p, _ := ovStore(t, sysConfig("system_page/system_info_group"), false, f)
	tt := ui.NewTester(ovView(p), 1360, 1200)
	ovHas(t, tt, "System details", "Snow Linux", "Based on Debian 14 (forky)", "More")
	ovHasNot(t, tt, "Id Like", "Version Id", "Version", "Version Codename", "Sysext Level", "Home Url", "Documentation Url", "Support Url", "Bug Report Url")
	links := []struct{ label, url string }{
		{"Website", "https://frostyard.org/snow/"},
		{"Documentation", "https://frostyard.org/docs/"},
		{"Get help", "https://frostyard.org/docs/"},
		{"Report a bug", "https://github.com/frostyard/snosi/issues"},
	}
	var wantURLs []string
	for _, link := range links {
		if node, ok := tt.AccessNamed(link.label); !ok || node.Role != ui.RoleLink || !node.Focusable || node.Description != link.url {
			t.Errorf("%q: want a focusable link with destination %q in its description, got %+v", link.label, link.url, node)
		}
		if err := tt.Click(link.label); err != nil {
			t.Fatal(err)
		}
		wantURLs = append(wantURLs, link.url)
	}
	if got := tt.OpenedURLs(); !slices.Equal(got, wantURLs) {
		t.Errorf("links opened %v, want %v", got, wantURLs)
	}
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	ovHas(t, tt, "Id Like", "debian", "Version Id", "Version Codename", "Sysext Level", "Image Version")
	s.Env.Changed()
	tt.Frame()
	ovHas(t, tt, "Version Id", "Based on Debian 14 (forky)")
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	ovHasNot(t, tt, "Version Id", "Sysext Level")
}

func TestSnapshotOverviewSystemDetails(t *testing.T) {
	if os.Getenv("CHAIRLIFT_SNAPSHOT_DIR") == "" {
		t.Skip("CHAIRLIFT_SNAPSHOT_DIR is not set")
	}
	var every []string
	for _, item := range navigation.Items() {
		for _, group := range item.Groups {
			every = append(every, item.ConfigPage+"/"+group)
		}
	}
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		t.Run(theme.name, func(t *testing.T) {
			f := ovBootc("")
			f.files[sysOSReleasePath] = ovForkyRelease
			f.status.Status.Booted.Image.Image.Image = "ghcr.io/frostyard/snow:forky"
			f.status.Status.Rollback.Image.Image.Image = "ghcr.io/frostyard/snow:forky"
			s, p, _ := ovStore(t, sysConfig(every...), false, f)
			ovFillLive(s.Live)
			ovActivity(t, s.Env)
			tt := ui.NewTesterWith(ovShell(s, p), 1360, 1140, ui.TesterOptions{Dark: theme.dark})
			for _, text := range []string{"Based on Debian 14 (forky)", "Website", "Documentation", "Get help", "Report a bug", "More"} {
				if bounds, ok := tt.Find(text); !ok || bounds.H == 0 {
					t.Errorf("%q is not visible in the snapshot", text)
				}
			}
			snapshot(t, tt, "system-details-"+theme.name)
		})
	}
}
