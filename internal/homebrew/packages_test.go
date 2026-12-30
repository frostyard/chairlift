package homebrew

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// installedInfoJSON is a trimmed `brew info --installed --json=v2` document
// carrying every field parsePackagesJSON reads: an installed formula with two
// installed versions, a formula that is known to brew but not installed, and
// two casks. Both namespaces are present in the same document because brew
// always emits both keys, and each parse direction must ignore the other.
const installedInfoJSON = `{
  "formulae": [
    {
      "name": "ripgrep",
      "versions": {"stable": "14.1.1"},
      "installed": [
        {"version": "14.1.0", "installed_on_request": true},
        {"version": "13.0.0", "installed_on_request": false}
      ],
      "pinned": true,
      "outdated": true
    },
    {
      "name": "not-installed",
      "versions": {"stable": "1.0.0"},
      "installed": [],
      "pinned": false,
      "outdated": false
    },
    {
      "name": "jq",
      "versions": {"stable": "1.7.1"},
      "installed": [{"version": "1.7.1", "installed_on_request": false}],
      "pinned": false,
      "outdated": false
    }
  ],
  "casks": [
    {"token": "firefox", "version": "142.0", "installed": "141.0", "outdated": true},
    {"token": "obsidian", "version": "1.8.10", "installed": "1.8.10", "outdated": false}
  ]
}`

func TestParsePackagesJSONReadsInstalledFormulae(t *testing.T) {
	got, err := parsePackagesJSON(installedInfoJSON, true)
	if err != nil {
		t.Fatalf("parsePackagesJSON returned error: %v", err)
	}

	want := []Package{
		{Kind: Formula, Name: "ripgrep", Version: "14.1.0", InstalledOnRequest: true, Pinned: true, Outdated: true},
		{Kind: Formula, Name: "jq", Version: "1.7.1", InstalledOnRequest: false, Pinned: false, Outdated: false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsePackagesJSON(formulae) = %+v, want %+v", got, want)
	}
}

// A formula brew reports without any installed entry must be dropped rather
// than surfaced as an installed package with an empty version.
func TestParsePackagesJSONSkipsFormulaeWithNoInstalledEntry(t *testing.T) {
	got, err := parsePackagesJSON(installedInfoJSON, true)
	if err != nil {
		t.Fatalf("parsePackagesJSON returned error: %v", err)
	}

	for _, pkg := range got {
		if pkg.Name == "not-installed" {
			t.Fatalf("parsePackagesJSON returned uninstalled formula %q: %+v", pkg.Name, got)
		}
	}
}

func TestParsePackagesJSONReadsInstalledCasks(t *testing.T) {
	got, err := parsePackagesJSON(installedInfoJSON, false)
	if err != nil {
		t.Fatalf("parsePackagesJSON returned error: %v", err)
	}

	// Casks carry their name in "token" and their installed version in
	// "installed"; brew reports no pin or on-request state for them.
	want := []Package{
		{Kind: Cask, Name: "firefox", Version: "141.0", Latest: "142.0", Outdated: true},
		{Kind: Cask, Name: "obsidian", Version: "1.8.10", Latest: "1.8.10"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsePackagesJSON(casks) = %+v, want %+v", got, want)
	}
}

// Each parse direction must read only its own namespace, so a document
// containing both never leaks casks into the formula listing or vice versa.
func TestParsePackagesJSONIgnoresTheOtherNamespace(t *testing.T) {
	formulae, err := parsePackagesJSON(installedInfoJSON, true)
	if err != nil {
		t.Fatalf("parsePackagesJSON(formulae) returned error: %v", err)
	}
	casks, err := parsePackagesJSON(installedInfoJSON, false)
	if err != nil {
		t.Fatalf("parsePackagesJSON(casks) returned error: %v", err)
	}

	for _, pkg := range formulae {
		if pkg.Name == "firefox" || pkg.Name == "obsidian" {
			t.Errorf("formula listing contains cask %q", pkg.Name)
		}
	}
	for _, pkg := range casks {
		if pkg.Name == "ripgrep" || pkg.Name == "jq" {
			t.Errorf("cask listing contains formula %q", pkg.Name)
		}
	}
}

func TestParsePackagesJSONEmptyDocumentReturnsNoPackages(t *testing.T) {
	for _, tc := range []struct {
		name      string
		isFormula bool
	}{
		{name: "formulae", isFormula: true},
		{name: "casks", isFormula: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePackagesJSON(`{"formulae": [], "casks": []}`, tc.isFormula)
			if err != nil {
				t.Fatalf("parsePackagesJSON returned error: %v", err)
			}
			if len(got) != 0 {
				t.Errorf("parsePackagesJSON = %+v, want no packages", got)
			}
		})
	}
}

// Unparseable brew output must fail closed with a homebrew.Error rather than
// returning a partially populated listing, so callers can keep their last
// known good rows instead of rendering an invented empty inventory.
func TestParsePackagesJSONMalformedOutputReturnsError(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
	}{
		{name: "truncated object", data: `{"formulae": [`},
		{name: "not json", data: "Error: brew is not installed"},
		{name: "empty output", data: ""},
		{name: "wrong shape", data: `{"formulae": {"name": "ripgrep"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePackagesJSON(tc.data, true)
			if err == nil {
				t.Fatalf("parsePackagesJSON(%q) succeeded with %+v, want error", tc.data, got)
			}
			if got != nil {
				t.Errorf("parsePackagesJSON(%q) returned packages %+v alongside error, want nil", tc.data, got)
			}

			var brewErr *Error
			if !errors.As(err, &brewErr) {
				t.Fatalf("parsePackagesJSON(%q) error is %T, want *homebrew.Error", tc.data, err)
			}
			if brewErr.Message == "" {
				t.Error("homebrew.Error carries an empty message")
			}
		})
	}
}

func TestParseOutdatedKeepsTheVersionAnUpgradeBrings(t *testing.T) {
	out := `{"formulae":[{"name":"gh","installed_versions":["2.82.0"],"current_version":"2.83.1","pinned":false},
{"name":"go","installed_versions":["1.25.3","1.25.4"],"current_version":"1.26.0","pinned":true}],
"casks":[{"name":"firefox","installed_versions":["141.0"],"current_version":"142.0"}]}`
	got, err := parseOutdated(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []Package{
		{Name: "gh", Version: "2.82.0", Latest: "2.83.1", Outdated: true},
		{Name: "go", Version: "1.25.3, 1.25.4", Latest: "1.26.0", Outdated: true, Pinned: true},
		{Name: "firefox", Version: "141.0", Latest: "142.0", Outdated: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d packages, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Name != w.Name || g.Version != w.Version || g.Latest != w.Latest || g.Pinned != w.Pinned || !g.Outdated {
			t.Errorf("package %d = %+v, want %+v", i, g, w)
		}
	}
	if _, err := parseOutdated("not json"); err == nil {
		t.Error("bad JSON gave no error")
	}
}

func TestTapFormulaInventoryAndUpdatesKeepTheSameShortName(t *testing.T) {
	installed, err := parsePackagesJSON(`{"formulae":[{"name":"nsl","full_name":"frostyard/tap/nsl","tap":"frostyard/tap","installed":[{"version":"1"}]}]}`, true)
	if err != nil {
		t.Fatal(err)
	}
	outdated, err := parseOutdated(`{"formulae":[{"name":"frostyard/tap/nsl","installed_versions":["1"],"current_version":"2"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(installed) != 1 || len(outdated) != 1 {
		t.Fatalf("want one row from each listing, got %+v and %+v", installed, outdated)
	}
	for _, p := range []Package{installed[0], outdated[0]} {
		if p.Kind != Formula || p.Tap != "frostyard/tap" || p.Name != "nsl" || p.QualifiedName() != "frostyard/tap/nsl" {
			t.Errorf("incorrect identity: %+v", p)
		}
	}
}

func TestListOutdatedIdentifiesBareCaskTokensOnlyFromEvidence(t *testing.T) {
	const outdated = `{"casks":[{"name":"tool","installed_versions":["1,12"],"current_version":"2,24"}]}`
	const cask = `{"token":"tool","installed":"1,12","version":"2,24","outdated":true`
	for _, tt := range []struct {
		name, info, tap string
	}{
		{"tap cask", cask + `,"tap":"team/tap","full_token":"team/tap/tool"}`, "team/tap"},
		{"official cask", cask + `,"tap":"homebrew/cask","full_token":"tool"}`, CoreCaskTap},
		{"unknown source", cask + `,"full_token":"tool"}`, ""},
		{"conflicting source fields", cask + `,"tap":"team/tap","full_token":"elsewhere/tap/tool"}`, ""},
		{"ambiguous source", cask + `,"tap":"team/tap"},` + cask + `,"tap":"elsewhere/tap"}`, ""},
		{"one source unknown", cask + `,"tap":"team/tap"},` + cask + `}`, ""},
		{"other installed version", strings.Replace(cask, "1,12", "0,10", 1) + `,"tap":"team/tap"}`, ""},
		{"other current version", strings.Replace(cask, "2,24", "3,36", 1) + `,"tap":"team/tap"}`, ""},
		{"not outdated in info", strings.Replace(cask, "true", "false", 1) + `,"tap":"team/tap"}`, ""},
		{"lookup failure", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(args ...string) (string, error) {
				switch strings.Join(args, " ") {
				case "outdated --json=v2":
					return outdated, nil
				case "info --installed --json=v2 --cask":
					if tt.info == "" {
						return "", errors.New("cannot read installed casks")
					}
					return `{"casks":[` + tt.info + `]}`, nil
				default:
					t.Fatalf("unexpected command %v", args)
					return "", nil
				}
			}
			got, err := listOutdatedWith(run)
			if err != nil || len(got) != 1 {
				t.Fatalf("lost the Updates row: got %+v, error %v", got, err)
			}
			if p := got[0]; p.Kind != Cask || p.Name != "tool" || p.Tap != tt.tap || p.Latest != "2,24" {
				t.Errorf("got %+v, want cask tool from %q going to 2,24", p, tt.tap)
			}
		})
	}
}

func TestListOutdatedKeepsCustomRemoteTapName(t *testing.T) {
	// For a tap cloned from a custom origin, e.g. https://brew.example.org/tools.git,
	// Homebrew uses the remote in package trust, but its package JSON still
	// names the local tap. The package listing must not try to read trust or
	// interpret that tap name as a trust grant for the remote.
	const tap = "example/own-tools"
	run := func(args ...string) (string, error) {
		if !slices.Equal(args, []string{"outdated", "--json=v2"}) {
			return "", fmt.Errorf("unexpected command %v", args)
		}
		return `{"formulae":[{"name":"example/own-tools/tool","installed_versions":["1"],"current_version":"2"}]}`, nil
	}
	updates, err := listOutdatedWith(run)
	if err != nil || len(updates) != 1 {
		t.Fatalf("Updates = %+v, error %v", updates, err)
	}
	installed, err := parsePackagesJSON(`{"formulae":[{"name":"tool","tap":"example/own-tools","full_name":"example/own-tools/tool","installed":[{"version":"1"}]}]}`, true)
	if err != nil || len(installed) != 1 {
		t.Fatalf("installed = %+v, error %v", installed, err)
	}
	for _, p := range []Package{updates[0], installed[0]} {
		if p.Kind != Formula || p.Tap != tap || p.Name != "tool" {
			t.Errorf("custom-remote package identity lost: %+v", p)
		}
	}
}

func TestListOutdatedDoesNotGuessTheSourceOfABareFormula(t *testing.T) {
	run := func(args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "outdated --json=v2":
			return `{"formulae":[{"name":"core-tool","installed_versions":["1"],"current_version":"2"},{"name":"tap-tool","installed_versions":["1"],"current_version":"2"},{"name":"local-tool","installed_versions":["1"],"current_version":"2"}]}`, nil
		case "info --installed --json=v2 --formula":
			return `{"formulae":[{"name":"core-tool","tap":"homebrew/core","outdated":true,"installed":[{"version":"1"}]},{"name":"tap-tool","tap":"team/tap","outdated":true,"installed":[{"version":"1"}]},{"name":"local-tool","outdated":true,"installed":[{"version":"1"}]}]}`, nil
		default:
			t.Fatalf("unexpected command %v", args)
			return "", nil
		}
	}
	got, err := listOutdatedWith(run)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %+v, error %v", got, err)
	}
	if got[0].Tap != CoreTap || got[1].Tap != "" || got[2].Tap != "" {
		t.Errorf("assigned sources without evidence: %+v", got)
	}
}

func TestUpgradePassesKindAndQualifiedName(t *testing.T) {
	for _, kind := range []PackageKind{Formula, Cask} {
		t.Run(string(kind), func(t *testing.T) {
			var got []string
			run := func(args ...string) (string, error) { got = args; return "", nil }
			err := upgradeWith(run, Package{Kind: kind, Tap: "team/tap", Name: "tool"})
			if want := []string{"upgrade", "--" + string(kind), "team/tap/tool"}; err != nil || !slices.Equal(got, want) {
				t.Errorf("upgrade command = %v, error %v, want %v", got, err, want)
			}
		})
	}
}
