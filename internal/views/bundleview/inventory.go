package bundleview

import (
	"regexp"
	"strings"

	"github.com/frostyard/chairlift/internal/homebrew"
)

// Only the simple declarative Brewfiles shipped by Snow (and equivalent
// ones) can be checked without evaluating Ruby. Unsupported syntax stays
// unknown; the explicit Install action still accepts those files as before.
var simplePackage = regexp.MustCompile(`^(brew|cask)\s+(?:"([a-zA-Z0-9_@+./-]+)"|'([a-zA-Z0-9_@+./-]+)')(?:\s*#.*)?$`)

type Inventory struct {
	Formulae, Casks           []homebrew.Package
	FormulaeKnown, CasksKnown bool
}

type Coverage struct {
	Installed, Total int
	Known            bool
}

func (i Inventory) Check(text string) Coverage {
	var c Coverage
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := simplePackage.FindStringSubmatch(line)
		if m == nil {
			return Coverage{}
		}
		pkgs, known := i.Formulae, i.FormulaeKnown
		if m[1] == "cask" {
			pkgs, known = i.Casks, i.CasksKnown
		}
		if !known {
			return Coverage{}
		}
		name := m[2] + m[3]
		c.Total++
		for _, p := range pkgs {
			if name == p.Name || (m[1] == "brew" && p.Tap != "" && name == p.Tap+"/"+p.Name) {
				c.Installed++
				break
			}
		}
	}
	c.Known = c.Total > 0
	return c
}
