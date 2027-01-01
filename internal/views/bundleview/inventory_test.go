package bundleview

import (
	"testing"

	"github.com/frostyard/chairlift/internal/homebrew"
)

func TestBundleInventory(t *testing.T) {
	inv := Inventory{FormulaeKnown: true, CasksKnown: false, Formulae: []homebrew.Package{{Name: "bat", Tap: "homebrew/core"}, {Name: "eza", Tap: "another/tap"}}}
	for _, tc := range []struct {
		name, text string
		want       Coverage
	}{
		{"installed", "# Summary\nbrew 'bat'", Coverage{Installed: 1, Total: 1, Known: true}},
		{"partial", "brew 'bat'\nbrew \"elsewhere/tap/eza\"", Coverage{Installed: 1, Total: 2, Known: true}},
		{"missing", "brew 'fd'", Coverage{Total: 1, Known: true}},
		{"unsupported", "brew 'bat'\nsystem('false')", Coverage{}},
		{"unknown casks", "brew 'bat'\ncask 'unanswerable'", Coverage{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := inv.Check(tc.text); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
