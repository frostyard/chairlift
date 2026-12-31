package installcheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/frostyard/chairlift/internal/launchmode"
)

func TestMainDesktopEntryKeepsItsIdentityAndSearchTerms(t *testing.T) {
	const path = "data/org.frostyard.ChairLift.desktop"
	entry := strings.Split(readRepoFile(t, path), "\n")
	for _, want := range []string{
		"Name=" + launchmode.DisplayName,
		"Comment=Updates, apps and features for Snow",
		"Icon=org.frostyard.ChairLift",
		"StartupWMClass=org.frostyard.ChairLift",
		"Exec=chairlift-wrapper",
		"NoDisplay=false",
	} {
		if !slices.Contains(entry, want) {
			t.Errorf("%s is missing %q", path, want)
		}
	}
	var keywords []string
	for _, line := range entry {
		if value, ok := strings.CutPrefix(line, "Keywords="); ok {
			keywords = strings.Split(value, ";")
		}
	}
	for _, word := range []string{"chairlift", "snow", "upgrade", "install", "problems", "cleanup", "homebrew", "extensions",
		"help", "uninstall", "remove", "delete", "rollback", "restore"} {
		if !slices.Contains(keywords, word) {
			t.Errorf("%s is missing search keyword %q", path, word)
		}
	}
}

// parseDesktopGroups reads a desktop entry into section -> key -> value.
func parseDesktopGroups(t *testing.T, path string) map[string]map[string]string {
	t.Helper()
	groups := map[string]map[string]string{}
	section := ""
	for i, line := range strings.Split(readRepoFile(t, path), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")
			if groups[section] == nil {
				groups[section] = map[string]string{}
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || section == "" {
			t.Fatalf("%s:%d: malformed desktop entry line %q", path, i+1, line)
		}
		if _, dup := groups[section][key]; dup {
			t.Fatalf("%s:%d: duplicate %s in [%s]", path, i+1, key, section)
		}
		groups[section][key] = value
	}
	return groups
}

func TestMainDesktopEntryKeepsSingleMainWindow(t *testing.T) {
	const path = "data/org.frostyard.ChairLift.desktop"
	entry := parseDesktopGroups(t, path)["Desktop Entry"]
	if entry == nil {
		t.Fatalf("%s has no [Desktop Entry] group", path)
	}
	if got := entry["SingleMainWindow"]; got != "true" {
		t.Errorf("%s SingleMainWindow = %q, want true", path, got)
	}
}

// TestMainDesktopEntryLauncherActions pins the right-click actions on the
// launcher to the window's own launch switches.
func TestMainDesktopEntryLauncherActions(t *testing.T) {
	const path = "data/org.frostyard.ChairLift.desktop"
	groups := parseDesktopGroups(t, path)
	entry := groups["Desktop Entry"]
	if entry == nil {
		t.Fatalf("%s has no [Desktop Entry] group", path)
	}
	raw := entry["Actions"]
	if raw == "" {
		t.Fatalf("%s has no Actions= launcher actions", path)
	}
	if !strings.HasSuffix(raw, ";") {
		t.Errorf("%s Actions=%q must end with a semicolon", path, raw)
	}
	actions := strings.Split(strings.TrimSuffix(raw, ";"), ";")
	want := []struct {
		id       string
		name     string
		check    bool
		features bool
	}{
		{"check-for-updates", "Check for updates", true, false},
		{"features", "Features", false, true},
	}
	if !slices.Equal(actions, []string{want[0].id, want[1].id}) {
		t.Fatalf("%s Actions = %q, want %q", path, actions, []string{want[0].id, want[1].id})
	}
	declared := map[string]bool{}
	for _, w := range want {
		declared[w.id] = true
		group := groups["Desktop Action "+w.id]
		if group == nil {
			t.Errorf("%s has no [Desktop Action %s] group", path, w.id)
			continue
		}
		if group["Name"] != w.name {
			t.Errorf("[Desktop Action %s] Name = %q, want %q", w.id, group["Name"], w.name)
		}
		exec := strings.Fields(group["Exec"])
		if len(exec) != 2 || exec[0] != "chairlift-wrapper" {
			t.Errorf("[Desktop Action %s] Exec = %q, want chairlift-wrapper with one switch", w.id, group["Exec"])
			continue
		}
		o := launchmode.ParseArgs(exec[1:])
		if o.CheckUpdates != w.check || o.Features != w.features || o.DryRun || o.FirstRun {
			t.Errorf("[Desktop Action %s] Exec flag %q parses to %+v, want CheckUpdates=%t Features=%t",
				w.id, exec[1], o, w.check, w.features)
		}
	}
	for name := range groups {
		if id, ok := strings.CutPrefix(name, "Desktop Action "); ok && !declared[id] {
			t.Errorf("%s declares undeclared action group [%s]", path, name)
		}
	}
}

// TestDisplayNameDoesNotSlipBack treats a new use of the old mixed-case name
// in shipped strings as suspect. IDs, About details, CLI help and diagnostics
// are intentional; keep the exceptions local rather than exempt whole files.
func TestDisplayNameDoesNotSlipBack(t *testing.T) {
	const old = "ChairLift"
	allowed := map[string][]string{
		"internal/app/app.go": {"ChairLift first run activated", "ChairLift activated"},
		"internal/config/diagnostic.go": {
			"CONFIGURATION ERROR: %s; all feature groups were disabled; fix the configuration file and restart ChairLift",
		},
		"internal/reporting/cli.go": {
			"problem reporting is off: the report format changed; turn reporting on in ChairLift to agree again",
		},
		"internal/selfreport/selfreport.go":     {"problems: ChairLift's own problem records are off: %v"},
		"internal/updex/service.go":             {"%s: ChairLift cannot read a %s"},       // diagnostic errors
		"internal/window/main.go":               {"ChairLift ", "ChairLift contributors"}, // About details
		"internal/views/actionmsg/actionmsg.go": {old},                                    // namedToast diagnostic
		"internal/problems/hints.go":            {old},                                    // DiagnosticTitle only
	}
	check := func(path string, line int, value string) {
		if !strings.Contains(strings.ReplaceAll(value, launchmode.AppID, ""), old) {
			return
		}
		if slices.Contains(allowed[path], value) || (path == "internal/firstrun/gate.go" &&
			(strings.HasPrefix(value, "Usage: chairlift-first-run ") || strings.HasPrefix(value, " exists) or runs as root.\n\nOptions:\n"))) {
			return
		}
		t.Errorf("%s:%d: use launchmode.DisplayName for on-screen text, not %q", path, line, value)
	}

	root := RepoRoot()
	for _, dir := range []string{"cmd", "internal", "data"} {
		if err := fs.WalkDir(os.DirFS(root), dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "testdata" {
					return fs.SkipDir
				}
				return nil
			}
			switch filepath.Ext(path) {
			case ".go":
				if strings.HasSuffix(path, "_test.go") {
					return nil
				}
				fset := token.NewFileSet()
				file, parseErr := parser.ParseFile(fset, filepath.Join(root, path), nil, 0)
				if parseErr != nil {
					return parseErr
				}
				ast.Inspect(file, func(n ast.Node) bool {
					if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						value, _ := strconv.Unquote(lit.Value) // parser has checked the literal
						check(path, fset.Position(lit.Pos()).Line, value)
					}
					return true
				})
			case ".desktop", ".policy", ".po":
				for i, line := range strings.Split(readRepoFile(t, path), "\n") {
					if !strings.HasPrefix(strings.TrimSpace(line), "#") {
						check(path, i+1, line)
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
