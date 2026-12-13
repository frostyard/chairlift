package installcheck

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// mise selects Go from go.mod's go line (mise.toml's
// idiomatic_version_file_enable_tools), and `mise install` records it in
// mise.lock. CI's setup-go reads go.mod directly and the mise steps install
// only the requested non-Go tools, so nothing else notices a Go bump that leaves
// the lock behind (issue #351). These tests read the two files and write
// nothing, so `make verify` leaves the checkout unchanged.

// goLockPlatforms maps each platform mise.lock records for Go to the
// go.dev/dl artifact suffix (GOOS-GOARCH.ext) it must name. The musl
// platforms reuse the glibc tarball: Go's Linux builds are static.
var goLockPlatforms = map[string]string{
	"linux-arm64":      "linux-arm64.tar.gz",
	"linux-arm64-musl": "linux-arm64.tar.gz",
	"linux-x64":        "linux-amd64.tar.gz",
	"linux-x64-musl":   "linux-amd64.tar.gz",
	"macos-arm64":      "darwin-arm64.tar.gz",
	"macos-x64":        "darwin-amd64.tar.gz",
	"windows-x64":      "windows-amd64.zip",
}

// lockTool is one [[tools.<name>]] entry of mise.lock: its scalar keys and
// its [tools.<name>."platforms.<p>"] tables.
type lockTool struct {
	fields    map[string]string
	platforms map[string]map[string]string
}

var (
	lockArrayHeader    = regexp.MustCompile(`^\[\[tools\.([A-Za-z0-9_-]+)\]\]$`)
	lockPlatformHeader = regexp.MustCompile(`^\[tools\.([A-Za-z0-9_-]+)\."platforms\.([A-Za-z0-9_-]+)"\]$`)
	lockKeyValue       = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*=\s*(.+)$`)
	lockString         = regexp.MustCompile(`^"([^"]*)"$`)
	lockStringList     = regexp.MustCompile(`^\[\s*((?:"[^"]*"\s*,?\s*)*)\]$`)
)

// parseMiseLock reads the subset of TOML that `mise lock` writes: array
// tables per tool, one platform table per artifact, and string or
// string-list values. Anything else inside a tool is an error, so a format
// change fails the gate instead of passing it vacuously.
func parseMiseLock(data string) (map[string][]*lockTool, error) {
	tools := map[string][]*lockTool{}
	var cur map[string]string // the table receiving key/value lines
	inTools := false
	sc := bufio.NewScanner(strings.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := lockArrayHeader.FindStringSubmatch(line); m != nil {
			t := &lockTool{fields: map[string]string{}, platforms: map[string]map[string]string{}}
			tools[m[1]] = append(tools[m[1]], t)
			cur, inTools = t.fields, true
			continue
		}
		if m := lockPlatformHeader.FindStringSubmatch(line); m != nil {
			entries := tools[m[1]]
			if len(entries) == 0 {
				return nil, fmt.Errorf("line %d: platform table for %s before its [[tools.%s]] entry", n, m[1], m[1])
			}
			t := entries[len(entries)-1]
			if _, dup := t.platforms[m[2]]; dup {
				return nil, fmt.Errorf("line %d: duplicate platform %s for %s", n, m[2], m[1])
			}
			cur = map[string]string{}
			t.platforms[m[2]] = cur
			inTools = true
			continue
		}
		if strings.HasPrefix(line, "[") {
			if strings.HasPrefix(line, "[tools") || strings.HasPrefix(line, "[[tools") {
				return nil, fmt.Errorf("line %d: unrecognized tools table %q", n, line)
			}
			cur, inTools = nil, false
			continue
		}
		m := lockKeyValue.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d: unrecognized line %q", n, line)
		}
		if !inTools {
			continue // top-level keys such as lockfile_version
		}
		val := strings.TrimSpace(m[2])
		if s := lockString.FindStringSubmatch(val); s != nil {
			cur[m[1]] = s[1]
		} else if l := lockStringList.FindStringSubmatch(val); l != nil {
			items := regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(l[1], -1)
			parts := make([]string, 0, len(items))
			for _, it := range items {
				parts = append(parts, it[1])
			}
			cur[m[1]] = strings.Join(parts, ",")
		} else {
			return nil, fmt.Errorf("line %d: unsupported value %q", n, val)
		}
	}
	return tools, sc.Err()
}

// goModVersion returns go.mod's toolchain version when it has a toolchain
// line, otherwise its go line: the version go and setup-go select.
func goModVersion(gomod string) (string, error) {
	var goLine, toolchain string
	for _, line := range strings.Split(gomod, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "go" {
			goLine = f[1]
		}
		if len(f) == 2 && f[0] == "toolchain" {
			toolchain = strings.TrimPrefix(f[1], "go")
		}
	}
	if toolchain != "" {
		return toolchain, nil
	}
	if goLine == "" {
		return "", fmt.Errorf("go.mod has no go line")
	}
	return goLine, nil
}

// goLockProblems lists every way mise.lock's Go entry disagrees with the
// declared Go version; an empty result means the lock is in sync.
func goLockProblems(goVersion, lock string) []string {
	tools, err := parseMiseLock(lock)
	if err != nil {
		return []string{"mise.lock: " + err.Error()}
	}
	entries := tools["go"]
	if len(entries) != 1 {
		return []string{fmt.Sprintf("mise.lock has %d [[tools.go]] entries, want 1 for go %s", len(entries), goVersion)}
	}
	t := entries[0]
	var problems []string
	if got := t.fields["version"]; got != goVersion {
		problems = append(problems, fmt.Sprintf("tools.go version = %q, want %q (go.mod)", got, goVersion))
	}
	if got := t.fields["specifiers"]; got != goVersion {
		problems = append(problems, fmt.Sprintf("tools.go specifiers = [%s], want [%q] (go.mod)", got, goVersion))
	}
	if got := t.fields["backend"]; got != "core:go" {
		problems = append(problems, fmt.Sprintf("tools.go backend = %q, want \"core:go\"", got))
	}
	names := make([]string, 0, len(goLockPlatforms))
	for p := range goLockPlatforms {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		art, ok := t.platforms[p]
		if !ok {
			problems = append(problems, fmt.Sprintf("tools.go has no %s artifact", p))
			continue
		}
		wantURL := fmt.Sprintf("https://dl.google.com/go/go%s.%s", goVersion, goLockPlatforms[p])
		if art["url"] != wantURL {
			problems = append(problems, fmt.Sprintf("tools.go %s url = %q, want %q", p, art["url"], wantURL))
		}
		if !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(art["checksum"]) {
			problems = append(problems, fmt.Sprintf("tools.go %s checksum = %q, want sha256:<64 hex>", p, art["checksum"]))
		}
	}
	for p := range t.platforms {
		if _, known := goLockPlatforms[p]; !known {
			problems = append(problems, fmt.Sprintf("tools.go has unexpected platform %s; add it to goLockPlatforms", p))
		}
	}
	return problems
}

// TestMiseLockGoMatchesGoMod is the gate: the committed lock must record the
// go.mod Go version and that version's artifact for every platform. Fix a
// failure with `mise lock` (or `mise install`) after the go.mod bump.
func TestMiseLockGoMatchesGoMod(t *testing.T) {
	root := RepoRoot()
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.ReadFile(filepath.Join(root, "mise.lock"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := goModVersion(string(gomod))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range goLockProblems(want, string(lock)) {
		t.Error(p + " (run: mise lock)")
	}
}

// TestMiseLockKeepsOtherPins checks that the lock still pins golangci-lint,
// Node and pnpm at the mise.toml versions, so the Go check is not satisfied by a
// lock regenerated without them.
func TestMiseLockKeepsOtherPins(t *testing.T) {
	root := RepoRoot()
	toml, err := os.ReadFile(filepath.Join(root, "mise.toml"))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.ReadFile(filepath.Join(root, "mise.lock"))
	if err != nil {
		t.Fatal(err)
	}
	tools, err := parseMiseLock(string(lock))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"golangci-lint", "node", "pnpm"} {
		m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `\s*=\s*"([^"]+)"`).FindSubmatch(toml)
		if m == nil {
			t.Errorf("mise.toml pins no %s", name)
			continue
		}
		entries := tools[name]
		if len(entries) != 1 || entries[0].fields["version"] != string(m[1]) {
			t.Errorf("mise.lock %s entries do not record exactly version %s", name, m[1])
		}
	}
	if regexp.MustCompile(`(?m)^go\s*=`).Match(toml) {
		t.Error("mise.toml pins go; go.mod's go line is the only Go pin")
	}
}

// The package manager that writes the candidate web lockfile must be the
// one mise installs for Candidate.
func TestCandidatePackageManagerMatchesMise(t *testing.T) {
	root := RepoRoot()
	toml, err := os.ReadFile(filepath.Join(root, "mise.toml"))
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(?m)^pnpm\s*=\s*"([^"]+)"`).FindSubmatch(toml)
	if pin == nil {
		t.Fatal("mise.toml pins no pnpm")
	}
	data, err := os.ReadFile(filepath.Join(root, "cmd", "chairlift-wails", "_web", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		PackageManager string `json:"packageManager"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	got, _, _ := strings.Cut(manifest.PackageManager, "+")
	if want := "pnpm@" + string(pin[1]); got != want {
		t.Errorf("candidate packageManager = %q, want %q", got, want)
	}
}

// TestGoLockProblemsDetectsStaleLock proves the gate fails a lock left behind
// by a go.mod bump and passes the same lock once it is regenerated.
func TestGoLockProblemsDetectsStaleLock(t *testing.T) {
	lock, err := os.ReadFile(filepath.Join(RepoRoot(), "mise.lock"))
	if err != nil {
		t.Fatal(err)
	}
	tools, err := parseMiseLock(string(lock))
	if err != nil || len(tools["go"]) != 1 {
		t.Fatalf("parse mise.lock: %v", err)
	}
	locked := tools["go"][0].fields["version"]

	if p := goLockProblems(locked, string(lock)); len(p) != 0 {
		t.Fatalf("synchronized lock reported problems: %v", p)
	}

	const bumped = "9.99.1"
	if p := goLockProblems(bumped, string(lock)); len(p) == 0 {
		t.Fatal("stale lock (go.mod bumped, mise.lock not) passed")
	}

	synced := strings.ReplaceAll(string(lock), "go"+locked+".", "go"+bumped+".")
	synced = strings.ReplaceAll(synced, `"`+locked+`"`, `"`+bumped+`"`)
	if p := goLockProblems(bumped, synced); len(p) != 0 {
		t.Fatalf("regenerated lock reported problems: %v", p)
	}

	// Only the URLs left behind: version moved, artifacts did not.
	half := strings.ReplaceAll(string(lock), `"`+locked+`"`, `"`+bumped+`"`)
	if p := goLockProblems(bumped, half); len(p) == 0 {
		t.Fatal("lock with stale artifact URLs passed")
	}

	// A missing platform artifact fails.
	dropped := regexp.MustCompile(`(?s)\[tools\.go\."platforms\.windows-x64"\]\n[^\[]*`).ReplaceAllString(synced, "")
	if p := goLockProblems(bumped, dropped); len(p) == 0 {
		t.Fatal("lock missing the windows-x64 Go artifact passed")
	}
}

func TestGoModVersionPrefersToolchain(t *testing.T) {
	cases := []struct{ gomod, want string }{
		{"module m\n\ngo 1.27.4\n", "1.27.4"},
		{"module m\n\ngo 1.27.0\n\ntoolchain go1.27.4\n", "1.27.4"},
	}
	for _, c := range cases {
		got, err := goModVersion(c.gomod)
		if err != nil || got != c.want {
			t.Errorf("goModVersion(%q) = %q, %v; want %q", c.gomod, got, err, c.want)
		}
	}
	if _, err := goModVersion("module m\n"); err == nil {
		t.Error("go.mod without a go line accepted")
	}
}
