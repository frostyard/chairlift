package views

import (
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBusyButtonDimsWithoutLosingFocus(t *testing.T) {
	const label = "Check now"
	button := func() ui.Element {
		return ui.Button(label).Style(s.Width(140), s.Height(40), s.Background(s.RGB(0, 0, 0)))
	}
	sample := func(tt *ui.Tester) color.RGBA {
		t.Helper()
		node, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatal("check button is missing")
		}
		// Sample the fill, away from both the label and the focus ring.
		return tt.Image().RGBAAt(int(node.Bounds.X)+16, int(node.Bounds.Center().Y))
	}
	old := ui.NewTester(func() { button().Disabled(true) }, 180, 80)
	dimmed := sample(old)

	busy := ui.NewSignal(false)
	calls := 0
	tt := ui.NewTester(func() {
		BusyButton(button(), busy.Get, func() { calls++; busy.Set(true) })
	}, 180, 80)
	if err := tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	idle := sample(tt)
	if idle == dimmed {
		t.Fatal("the disabled reference should look different from an idle button")
	}
	tt.Key(0, ui.KeyEnter)
	wantBusyButtonFocus(t, tt, label, true)
	// Explicit opacity composites as a layer; MyGo's disabled dimming
	// paints flat. Allow the one-level rounding difference on gray.
	got := sample(tt)
	if delta := int(got.R) - int(dimmed.R); delta < -1 || delta > 1 {
		t.Errorf("busy fill = %v, want disabled fill %v", got, dimmed)
	}
	tt.Key(0, ui.KeyEnter)
	if calls != 1 {
		t.Errorf("activations = %d, want 1", calls)
	}
	busy.Set(false)
	tt.Frame()
	wantBusyButtonFocus(t, tt, label, false)
	if got := sample(tt); got != idle {
		t.Errorf("restored fill = %v, want idle fill %v", got, idle)
	}
}
