package homebrew

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const tapInfoJSON = `[
  {"name": "homebrew/core", "installed": true, "trusted": true},
  {"name": "multica-ai/tap", "installed": true, "trusted": false, "remote": "https://example.org/multica", "custom_remote": true},
  {"name": "ublue-os/tap", "installed": true, "trusted": false, "remote": "https://github.com/ublue-os/homebrew-tap", "custom_remote": false},
  {"name": "charmbracelet/tap", "installed": true, "trusted": true}
]`

func TestParseUntrustedTaps(t *testing.T) {
	taps, err := parseUntrustedTaps([]byte(tapInfoJSON))
	if err != nil {
		t.Fatalf("parseUntrustedTaps: %v", err)
	}
	yes, no := true, false
	want := []tapTrustInfo{
		{Name: "multica-ai/tap", Remote: json.RawMessage(`"https://example.org/multica"`), Trusted: &no, CustomRemote: &yes},
		{Name: "ublue-os/tap", Remote: json.RawMessage(`"https://github.com/ublue-os/homebrew-tap"`), Trusted: &no, CustomRemote: &no},
	}
	if !reflect.DeepEqual(taps, want) {
		t.Errorf("got %+v, want %+v", taps, want)
	}
}

func TestParseUntrustedTapsMalformed(t *testing.T) {
	if _, err := parseUntrustedTaps([]byte("nope")); err == nil {
		t.Error("want error on malformed JSON")
	}
}

// TestParseUntrustedTapsMissingField covers Homebrew versions older than
// 6, whose `tap-info --installed --json` output has no "trusted" key at all
// (rather than an explicit trusted: true/false). A missing key must not be
// treated as untrusted, since brew trust doesn't even exist on those
// versions and every tap would otherwise be misreported as untrusted.
func TestParseUntrustedTapsMissingField(t *testing.T) {
	const legacyJSON = `[{"name":"legacy/tap","installed":true}]`
	taps, err := parseUntrustedTaps([]byte(legacyJSON))
	if err != nil {
		t.Fatalf("parseUntrustedTaps: %v", err)
	}
	if len(taps) != 0 {
		t.Errorf("got %v, want empty result for tap-info without a trusted field", taps)
	}
}

// writeFile creates a file with parent dirs.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFormulaeGroupedByTap(t *testing.T) {
	cellar := t.TempDir()
	writeFile(t, filepath.Join(cellar, "multica", "0.3.19", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "multica-ai/tap"}}`)
	writeFile(t, filepath.Join(cellar, "jq", "1.7", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "homebrew/core"}}`)
	// keg with no receipt is skipped silently
	if err := os.MkdirAll(filepath.Join(cellar, "broken", "1.0"), 0o755); err != nil {
		t.Fatal(err)
	}

	byTap := installedFormulaeByTap(cellar)
	if got := byTap["multica-ai/tap"]; !reflect.DeepEqual(got, []string{"multica-ai/tap/multica"}) {
		t.Errorf("multica-ai/tap = %v", got)
	}
	if got := byTap["homebrew/core"]; !reflect.DeepEqual(got, []string{"homebrew/core/jq"}) {
		t.Errorf("homebrew/core = %v", got)
	}
}

func TestCasksGroupedByTap(t *testing.T) {
	caskroom := t.TempDir()
	// Homebrew's Cask::Tab.create writes the receipt to
	// <token>/.metadata/INSTALL_RECEIPT.json and records the origin tap in
	// source.tap.
	writeFile(t, filepath.Join(caskroom, "somecask", ".metadata", "INSTALL_RECEIPT.json"),
		`{"loaded_from_api": false, "source": {"tap": "ublue-os/tap", "path": "/x/Casks/somecask.rb"}}`)
	// API-installed cask: the receipt still records homebrew/cask, which
	// ListUntrustedTaps never looks up because tap-info reports it trusted.
	writeFile(t, filepath.Join(caskroom, "codex", ".metadata", "INSTALL_RECEIPT.json"),
		`{"loaded_from_api": true, "source": {"tap": "homebrew/cask"}}`)
	writeFile(t, filepath.Join(caskroom, "multitap", ".metadata", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "fresh-org/tap"}}`)
	// The legacy versioned metadata JSON is ignored even when it names a tap.
	writeFile(t, filepath.Join(caskroom, "multitap", ".metadata", "1.0", "20260101", "Casks", "multitap.json"),
		`{"token": "multitap", "tap": "stale-org/tap"}`)
	writeFile(t, filepath.Join(caskroom, "legacyonly", ".metadata", "1.0", "20260101", "Casks", "legacyonly.json"),
		`{"token": "legacyonly", "tap": "stale-org/tap"}`)
	// A receipt one level too deep (the wrong path) is not read.
	writeFile(t, filepath.Join(caskroom, "deep", ".metadata", "1.0", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "wrong-org/tap"}}`)
	// Receipts without a tap, or malformed JSON, are skipped.
	writeFile(t, filepath.Join(caskroom, "notap", ".metadata", "INSTALL_RECEIPT.json"), `{"source": {}}`)
	writeFile(t, filepath.Join(caskroom, "garbled", ".metadata", "INSTALL_RECEIPT.json"), `{not json`)
	// A cask directory with no receipt and a hidden directory are skipped.
	if err := os.MkdirAll(filepath.Join(caskroom, "broke"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(caskroom, ".hidden", ".metadata", "INSTALL_RECEIPT.json"),
		`{"source": {"tap": "hidden-org/tap"}}`)

	want := map[string][]string{
		"ublue-os/tap":  {"ublue-os/tap/somecask"},
		"homebrew/cask": {"homebrew/cask/codex"},
		"fresh-org/tap": {"fresh-org/tap/multitap"},
	}
	if got := installedCasksByTap(caskroom); !reflect.DeepEqual(got, want) {
		t.Errorf("installedCasksByTap() = %v, want %v", got, want)
	}
}

func TestCasksGroupedByTapMissingCaskroom(t *testing.T) {
	got := installedCasksByTap(filepath.Join(t.TempDir(), "absent"))
	if len(got) != 0 {
		t.Errorf("installedCasksByTap(missing dir) = %v, want empty", got)
	}
}

func TestTrustPackagesThenListUntrustedTaps(t *testing.T) {
	prefix := t.TempDir()
	t.Setenv("TEST_BREW_PREFIX", prefix)
	const tap = "frostyard/tap"
	const receipt = `{"source":{"tap":"frostyard/tap"}}`
	writeFile(t, filepath.Join(prefix, "Cellar", "demo", "1.0", "INSTALL_RECEIPT.json"), receipt)
	for _, token := range []string{"demo", "second"} {
		writeFile(t, filepath.Join(prefix, "Caskroom", token, ".metadata", "INSTALL_RECEIPT.json"), receipt)
	}

	// Only the demo cask starts out trusted. The tap itself stays untrusted
	// even after both per-package trust commands succeed.
	script := fakeBrew(t, `
case "$*" in
  'tap-info --installed --json') echo '[{"name":"frostyard/tap","trusted":false,"remote":"https://github.com/frostyard/homebrew-tap","custom_remote":false}]' ;;
  --prefix) echo "$TEST_BREW_PREFIX" ;;
  'trust --formula frostyard/tap/demo') touch "$TEST_BREW_PREFIX/formula-trusted" ;;
  'trust --cask frostyard/tap/second') touch "$TEST_BREW_PREFIX/cask-trusted" ;;
  'trust --json=v1')
    formulae=''
    casks='"frostyard/tap/demo"'
    if [ -f "$TEST_BREW_PREFIX/formula-trusted" ]; then formulae='"frostyard/tap/demo"'; fi
    if [ -f "$TEST_BREW_PREFIX/cask-trusted" ]; then casks="$casks,\"frostyard/tap/second\""; fi
    case "$TEST_BREW_TRUST_RESPONSE" in
      unsupported) echo 'Error: invalid option: --json=v1' >&2; exit 1 ;;
      missing) echo '{"taps":[],"commands":[]}'; exit 0 ;;
      null) echo '{"formulae":null,"casks":[]}'; exit 0 ;;
      null-entry) echo '{"formulae":[null],"casks":[]}'; exit 0 ;;
      malformed) echo '{"formulae":["frostyard/tap/demo"],"casks":42}'; exit 0 ;;
    esac
    printf '{"taps":[],"formulae":[%s],"casks":[%s],"commands":[]}\n' "$formulae" "$casks"
    if [ "$TEST_BREW_TRUST_RESPONSE" = fail ]; then exit 1; fi
    ;;
  *) echo "Unexpected brew args: $*" >&2; exit 2 ;;
esac`)
	if err := os.Symlink(script, filepath.Join(prefix, "brew")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", prefix+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_BREW_TRUST_RESPONSE", "")

	check := func(want []UntrustedTap) []UntrustedTap {
		t.Helper()
		got, err := ListUntrustedTaps()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("ListUntrustedTaps() = %#v, %v; want %#v, nil", got, err, want)
		}
		return got
	}
	remaining := []UntrustedTap{{Name: tap, Formulae: []string{tap + "/demo"}, Casks: []string{tap + "/second"}}}
	pending := check(remaining)
	if err := TrustPackages(pending[0]); err != nil {
		t.Fatalf("TrustPackages: %v", err)
	}
	check(nil)

	// Without a complete listing, receipts prove installation, not trust.
	for _, response := range []string{"fail", "unsupported", "missing", "null", "null-entry", "malformed"} {
		t.Run(response, func(t *testing.T) {
			t.Setenv("TEST_BREW_TRUST_RESPONSE", response)
			if got, err := ListUntrustedTaps(); err == nil || got != nil {
				t.Fatalf("ListUntrustedTaps() = %#v, %v; want no result and an error", got, err)
			}
		})
	}

	SetDryRun(true)
	t.Cleanup(func() { SetDryRun(false) })
	if got, err := ListUntrustedTaps(); err == nil || got != nil {
		t.Fatalf("dry-run trust listing = %#v, %v; want an unavailable result", got, err)
	}
}

func TestPackageTrustFollowsCurrentCustomRemote(t *testing.T) {
	prefix := t.TempDir()
	t.Setenv("TEST_BREW_PREFIX", prefix)
	const tap = "example/tools"
	const qualified = tap + "/demo"
	const receipt = `{"source":{"tap":"example/tools"}}`
	writeFile(t, filepath.Join(prefix, "Cellar", "demo", "1.0", "INSTALL_RECEIPT.json"), receipt)
	writeFile(t, filepath.Join(prefix, "Caskroom", "demo", ".metadata", "INSTALL_RECEIPT.json"), receipt)

	// The tap's own trusted flag stays false. The listing includes a stale
	// tap/name entry for the same formula to catch any name-based fallback.
	script := fakeBrew(t, `
case "$*" in
  'tap-info --installed --json') printf '%s\n' "$TEST_BREW_TAP_INFO" ;;
  --prefix) echo "$TEST_BREW_PREFIX" ;;
  'trust --json=v1') printf '%s\n' "$TEST_BREW_TRUST" ;;
  *) echo "Unexpected brew args: $*" >&2; exit 2 ;;
esac`)
	if err := os.Symlink(script, filepath.Join(prefix, "brew")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", prefix+string(os.PathListSeparator)+os.Getenv("PATH"))
	yes, no := true, false
	const old = "https://git.example.org/Owner/tools.git"
	const entry = "https://git.example.org/owner/tools.git/demo"
	for _, tc := range []struct {
		name           string
		remote         string
		entry          string
		custom         *bool
		formulaTrusted bool
	}{
		{"current remote", `"` + old + `"`, entry, &yes, true},
		{"changed repository, same tap name", `"https://git.example.org/owner/other.git"`, entry, &yes, false},
		{"changed host", `"https://another.example.org/owner/tools.git"`, entry, &yes, false},
		{"self-hosted suffix differs", `"https://git.example.org/Owner/tools"`, entry, &yes, false},
		{"same GitHub repository over SSH", `"git@github.com:example/different-tools.git"`, "https://github.com/example/different-tools/demo", &yes, true},
		{"same Codeberg repository with trailing slash", `"https://codeberg.org/example/tools.git/"`, "https://codeberg.org/example/tools/demo", &yes, true},
		{"name cannot substitute for remote", `"` + old + `"`, qualified, &yes, false},
		{"ambiguous remote", `"` + tap + `"`, qualified, &yes, false},
		{"malformed URL", `"https://"`, "https:///demo", &yes, false},
		{"explicit null remote", `null`, entry, &yes, true},
		{"missing remote", "", entry, &yes, false},
		{"empty remote", `""`, entry, &yes, false},
		{"non-string remote", `false`, entry, &yes, false},
		{"missing custom flag", `"` + old + `"`, entry, nil, false},
		{"default remote still accepts name", `"https://github.com/example/homebrew-tools"`, qualified, &no, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, err := json.Marshal([]tapTrustInfo{{Name: tap, Remote: json.RawMessage(tc.remote), Trusted: &no, CustomRemote: tc.custom}})
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("TEST_BREW_TAP_INFO", string(info))
			listing, err := json.Marshal(map[string][]string{
				"formulae": {tc.entry, qualified},
				"casks":    {tc.entry + "-other"}, // not demo, even if this address matches
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("TEST_BREW_TRUST", string(listing))
			want := []UntrustedTap{{Name: tap, Formulae: []string{}, Casks: []string{qualified}}}
			if !tc.formulaTrusted {
				want[0].Formulae = []string{qualified}
			}
			if got, err := ListUntrustedTaps(); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("ListUntrustedTaps() = %#v, %v; want %#v, nil", got, err, want)
			}
		})
	}

	// With both kinds trusted at the current address, a fresh check has no
	// warning, with no dependency on an in-memory result from TrustPackages.
	t.Setenv("TEST_BREW_TAP_INFO", `[{"name":"example/tools","remote":"`+old+`","trusted":false,"custom_remote":true}]`)
	t.Setenv("TEST_BREW_TRUST", `{"formulae":["`+entry+`"],"casks":["`+entry+`"]}`)
	if got, err := ListUntrustedTaps(); err != nil || len(got) != 0 {
		t.Fatalf("ListUntrustedTaps() = %#v, %v; want no warnings", got, err)
	}
}

func TestUntrustedTapMessageDetection(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"Error: Refusing to load formula opencode from untrusted tap anomalyco/tap.", true},
		{"Warning: The following taps are not trusted:\n  multica-ai/tap", true},
		{"Error: No such formula", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isUntrustedTapMessage(c.in); got != c.want {
			t.Errorf("isUntrustedTapMessage(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestTrustPackagesDryRun(t *testing.T) {
	SetDryRun(true)
	defer SetDryRun(false)
	err := TrustPackages(UntrustedTap{
		Name:     "multica-ai/tap",
		Formulae: []string{"multica-ai/tap/multica"},
	})
	if err != nil {
		t.Fatalf("dry-run TrustPackages: %v", err)
	}
}
