package pageview

import (
	"slices"
	"strings"
	"testing"
)

func TestOSReleaseDetails(t *testing.T) {
	tests := []struct {
		name, fields string
		wantName     string
		wantBase     string
		wantMoreKeys string
	}{
		{"forky", `ID=snow
NAME="Snow Linux"
PRETTY_NAME="Snow Linux (build 20261229180000)"
ID_LIKE=debian
VERSION_ID=14
VERSION_CODENAME=forky
VERSION="14 (forky)"
SYSEXT_LEVEL=1.0
IMAGE_ID=snow
IMAGE_VERSION=20261229180000`, "Snow Linux", "Based on Debian 14 (forky)", "ID PRETTY_NAME ID_LIKE VERSION_ID VERSION_CODENAME VERSION SYSEXT_LEVEL IMAGE_ID IMAGE_VERSION"},
		{"trixie", `ID=floe
NAME="Floe Linux"
ID_LIKE="debian other"
VERSION_ID=13
VERSION_CODENAME=trixie`, "Floe Linux", "Based on Debian 13 (trixie)", "ID ID_LIKE VERSION_ID VERSION_CODENAME"},
		{"compatibility version", `ID=snowfield
ID_LIKE=debian
VERSION_ID=1.0
VERSION_CODENAME=forky`, "", "Based on Debian (forky)", "ID ID_LIKE VERSION_ID VERSION_CODENAME"},
		{"no codename", "ID=sundog\nID_LIKE=debian\nVERSION_ID=14", "", "Based on Debian 14", "ID ID_LIKE VERSION_ID"},
		{"no release", "ID=base\nID_LIKE=debian", "", "Based on Debian", "ID ID_LIKE"},
		{"no parent", "ID=snow\nVERSION_ID=14\nVERSION_CODENAME=forky", "", "", "ID VERSION_ID VERSION_CODENAME"},
		{"other derivative", `ID=ubuntu
NAME=Ubuntu
PRETTY_NAME="Ubuntu 24.04 LTS"
ID_LIKE=debian
VERSION_ID=24.04
VERSION_CODENAME=noble`, "Ubuntu 24.04 LTS", "", "ID NAME ID_LIKE VERSION_ID VERSION_CODENAME"},
		{"minimal", `NAME=Debian`, "Debian", "", ""},
		{"empty", "", "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := ParseOSRelease(strings.NewReader(tc.fields))
			if err != nil {
				t.Fatal(err)
			}
			details := OSReleaseDetails(entries)
			if details.Name != tc.wantName || details.Base != tc.wantBase {
				t.Errorf("name and base = %q, %q; want %q, %q", details.Name, details.Base, tc.wantName, tc.wantBase)
			}
			var keys []string
			for _, entry := range details.More {
				keys = append(keys, entry.Key)
			}
			if !slices.Equal(keys, strings.Fields(tc.wantMoreKeys)) {
				t.Errorf("More keys = %v, want %s", keys, tc.wantMoreKeys)
			}
			if len(details.Links) != 0 {
				t.Errorf("links not in os-release: %v", details.Links)
			}
		})
	}
}

func TestOSReleaseDetailsOmitsEmptyLinks(t *testing.T) {
	entries, err := ParseOSRelease(strings.NewReader(`
HOME_URL=""
SUPPORT_URL="https://example.test/help"
BUG_REPORT_URL=' '
PRIVACY_POLICY_URL="https://example.test/privacy"
`))
	if err != nil {
		t.Fatal(err)
	}
	details := OSReleaseDetails(entries)
	want := []HelpResource{{Title: "Get help", URL: "https://example.test/help"}}
	if !slices.Equal(details.Links, want) {
		t.Errorf("links = %v, want %v", details.Links, want)
	}
	if len(details.More) != 1 || details.More[0].Key != "PRIVACY_POLICY_URL" || !details.More[0].IsURL {
		t.Errorf("More = %v, want only the privacy link", details.More)
	}
}
