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
	for _, word := range []string{"chairlift", "snow", "upgrade", "install", "problems", "cleanup", "homebrew", "extensions"} {
		if !slices.Contains(keywords, word) {
			t.Errorf("%s is missing search keyword %q", path, word)
		}
	}
}

// TestDisplayNameDoesNotSlipBack treats a new use of the old mixed-case name
// in shipped strings as suspect. IDs, About details, CLI help and diagnostics
// are intentional; keep the exceptions local rather than exempt whole files.
func TestDisplayNameDoesNotSlipBack(t *testing.T) {
	const old = "ChairLift"
	allowed := map[string][]string{
		"internal/app/app.go":     {"ChairLift first run activated", "ChairLift activated"},
		"internal/bootc/stage.go": {old}, // Error(), not DisplayMessage()
		"internal/config/diagnostic.go": {
			"CONFIGURATION ERROR: %s; all feature groups were disabled; fix the configuration file and restart ChairLift",
		},
		"internal/reporting/cli.go": {
			"problem reporting is off: the report format changed; turn reporting on in ChairLift to agree again",
		},
		"internal/selfreport/selfreport.go":     {"problems: ChairLift's own problem records are off: %v"},
		"internal/updex/service.go":             {old, "%s: ChairLift cannot read a %s"},  // diagnostic errors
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
