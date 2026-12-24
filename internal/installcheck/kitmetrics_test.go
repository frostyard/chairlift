package installcheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The views draw in the kit's metrics and text styles (frostui ADR-0011,
// docs/design/frostui.md): a literal corner radius misses the brand's
// nearly square corners, a literal font size misses the desktop's text
// size (frostui.TextSize), the brand separates with hairlines, never
// shadows, and the main action is on the brand gradient
// (frostui.PrimaryButton, or frostui.LabeledButton with primary), not on
// MyGo's flat accent (ui.PrimaryButton).

// kitMetricProblems parses one Go file and reports, one line each, every
// .Radius or .FontSize call whose value is a number literal, every
// FontSize field (a frostui.KeyValuesStyle, which the kit scales to the
// text size itself) whose value calls frostui.TextSize and so scales
// twice, every .Shadow call, and every call of MyGo's ui.PrimaryButton,
// under any import name of github.com/egoist/mygo/ui.
func kitMetricProblems(name string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return nil, err
	}
	var problems []string
	report := func(at token.Pos, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: %s", fset.Position(at), fmt.Sprintf(format, args...)))
	}
	uiNames, uiDot := myGoUINames(file)
	const flatPrimary = "ui.PrimaryButton: the main action is on the brand gradient (frostui.PrimaryButton, or frostui.LabeledButton with primary)"
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && uiDot && id.Name == "PrimaryButton" {
				report(n.Pos(), flatPrimary)
				return true
			}
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "PrimaryButton":
				if pkg, ok := sel.X.(*ast.Ident); ok && uiNames[pkg.Name] {
					report(n.Pos(), flatPrimary)
				}
			case "Shadow":
				report(n.Pos(), "a shadow: the brand separates with a hairline (Border)")
			case "Radius", "FontSize":
				for _, arg := range n.Args {
					if isNumberLiteral(arg) {
						report(arg.Pos(), "%s with a number: use the kit's metric or text style (frostui.RadiusCard, RadiusChip, the theme's Radius, frostui.TextSize)", sel.Sel.Name)
					}
				}
			}
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok && key.Name == "FontSize" && callsTextSize(n.Value) {
				report(n.Value.Pos(), "FontSize field scaled with frostui.TextSize: give the usual size, the kit scales it")
			}
		}
		return true
	})
	return problems, nil
}

// myGoUINames returns the names under which file imports MyGo's ui
// package (github.com/egoist/mygo/ui): "ui", or the import's alias. dot
// is true for a dot import, whose names need no qualifier.
func myGoUINames(file *ast.File) (names map[string]bool, dot bool) {
	names = map[string]bool{}
	for _, imp := range file.Imports {
		if path, err := strconv.Unquote(imp.Path.Value); err != nil || path != "github.com/egoist/mygo/ui" {
			continue
		}
		switch {
		case imp.Name == nil:
			names["ui"] = true
		case imp.Name.Name == ".":
			dot = true
		case imp.Name.Name != "_":
			names[imp.Name.Name] = true
		}
	}
	return names, dot
}

// isNumberLiteral reports whether e is a number literal, signed or in
// parentheses.
// callsTextSize reports whether e calls a function named TextSize, as
// frostui.TextSize(13).
func callsTextSize(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		return fn.Sel.Name == "TextSize"
	case *ast.Ident:
		return fn.Name == "TextSize"
	}
	return false
}

func isNumberLiteral(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Kind == token.INT || e.Kind == token.FLOAT
	case *ast.UnaryExpr:
		return (e.Op == token.SUB || e.Op == token.ADD) && isNumberLiteral(e.X)
	case *ast.ParenExpr:
		return isNumberLiteral(e.X)
	}
	return false
}

// TestViewsDrawInKitMetrics scans every non-test Go file under internal/
// for a literal radius, a literal font size, a shadow and MyGo's flat
// primary button.
func TestViewsDrawInKitMetrics(t *testing.T) {
	root := RepoRoot()
	scanned, ui := 0, 0
	for _, p := range goFilesUnder(t, filepath.Join(root, "internal")) {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		problems, err := kitMetricProblems(filepath.ToSlash(rel), src)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		for _, problem := range problems {
			t.Error(problem)
		}
		scanned++
		if strings.Contains(string(src), "github.com/frostyard/frostui") {
			ui++
		}
	}
	t.Logf("scanned %d files, %d of them draw with frostui", scanned, ui)
	if ui < 10 {
		t.Fatalf("saw %d files that draw with frostui, too few for the scan to be working", ui)
	}
}

// TestKitMetricFixtures proves kitMetricProblems can fail: each fixture
// that breaks the rule is reported, and the kit's metrics pass.
func TestKitMetricFixtures(t *testing.T) {
	const myGoUI = "import \"github.com/egoist/mygo/ui\"\n\n"
	fixtures := []struct {
		name, body string
		problems   int
		// imports replaces the fixture's import of MyGo's ui package.
		imports string
	}{
		{"literal radius", "\tui.Box(c).Radius(16)\n", 1, ""},
		{"literal float radius", "\tui.Box(c).Radius(2.5)\n", 1, ""},
		{"literal font size", "\tui.Text(c, s).FontSize(13)\n", 1, ""},
		{"signed literal in parentheses", "\tui.Text(c, s).FontSize((-1))\n", 1, ""},
		{"style field at the usual size", "\tfrostui.KeyValues(c, rows, frostui.KeyValuesStyle{KeyWidth: 72, FontSize: 12.5})\n", 0, ""},
		{"shadow", "\tui.Column(c).Shadow(0, 8, 28, 0, color)\n", 1, ""},
		{"MyGo's primary button", "\tui.PrimaryButton(c, \"Install\").Disabled(busy)\n", 1, ""},
		{"kit's primary buttons", "\tfrostui.PrimaryButton(c, \"Install\")\n\tfrostui.LabeledButton(c, \"edit-find\", \"Search\", true)\n", 0, ""},
		{"MyGo's primary button under an alias", "\twidgets.PrimaryButton(c, \"Install\")\n", 1, "import widgets \"github.com/egoist/mygo/ui\"\n\n"},
		{"MyGo's primary button by a dot import", "\tPrimaryButton(c, \"Install\")\n", 1, "import . \"github.com/egoist/mygo/ui\"\n\n"},
		{"another package named ui", "\tui.PrimaryButton(c, \"Install\")\n", 0, "import ui \"example.com/other/ui\"\n\n"},
		{"two in one chain", "\tui.Box(c).Radius(10).Child(ui.Text(c, s).FontSize(11))\n", 2, ""},
		{"kit metrics", "\tui.Box(c).Radius(frostui.RadiusChip).Radius(t.Radius)\n\tui.Text(c, s).FontSize(frostui.TextSize(c, 13))\n", 0, ""},
		{"derived from a constant", "\tfrostui.Icon(c, n).FontSize(heroLogo * 9 / 16)\n", 0, ""},
		{"style field scaled twice", "\t_ = frostui.KeyValuesStyle{KeyWidth: 72, FontSize: frostui.TextSize(12.5)}\n", 1, ""},
	}
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			imports := fx.imports
			if imports == "" {
				imports = myGoUI
			}
			problems, err := kitMetricProblems("fixture.go", []byte("package p\n\n"+imports+"func f() {\n"+fx.body+"}\n"))
			if err != nil {
				t.Fatal(err)
			}
			if len(problems) != fx.problems {
				t.Errorf("got %d problems, want %d: %q", len(problems), fx.problems, problems)
			}
		})
	}
}
