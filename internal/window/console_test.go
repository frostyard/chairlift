package window

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/frostui"
)

// consoleLineShown reports whether the console line reading text shows in
// the main window.
func consoleLineShown(tt *ui.Tester, text string) bool {
	a, ok := tt.AccessNamed(text)
	return ok && a.Bounds.H > 0
}

// TestConsolePausesWithOneLine pins the console's pause in ChairLift's
// main window: with one line in the console, the user pauses following,
// and that line stays in view through about 100 more; resuming shows the
// newest line again. Without a pause, the list follows the newest line from
// the first, so the user could not stop it before a burst of output.
func TestConsolePausesWithOneLine(t *testing.T) {
	m, tt := newTestMain(t)
	tt.Frame()
	con := m.Env.Console
	con.Clear()
	m.Shell.Console.SetOpen(true)
	con.Add(frostui.LevelInfo, "", "console line 000")
	tt.Frame()
	if !consoleLineShown(tt, "console line 000") {
		t.Fatalf("the console's one line does not show: %q", tt.Texts())
	}
	pause, ok := tt.AccessByRole(ui.RoleToggleButton, "Pause following")
	if !ok {
		t.Fatalf("the console has no \"Pause following\" toggle: %q", tt.Texts())
	}
	if pause.Checked {
		t.Fatal("the console starts paused")
	}
	if err := tt.Click("Pause following"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a, _ := tt.AccessByRole(ui.RoleToggleButton, "Pause following"); !a.Checked {
		t.Fatal("the pause toggle does not show pressed")
	}
	if !slices.Contains(tt.Announcements(), "Following paused") {
		t.Errorf("pausing was not announced: %q", tt.Announcements())
	}
	for i := 1; i <= 100; i++ {
		con.Add(frostui.LevelInfo, "", fmt.Sprintf("console line %03d", i))
		tt.Frame()
	}
	if !consoleLineShown(tt, "console line 000") {
		t.Error("paused, the first line left the view as 100 more came")
	}
	if consoleLineShown(tt, "console line 100") {
		t.Error("paused, the console still followed to the newest line")
	}
	if err := tt.Click("Pause following"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !consoleLineShown(tt, "console line 100") {
		t.Error("resumed, the newest line does not show")
	}
}
