package window

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/frostui"
)

func TestConsoleAnnouncesOpenAndCloseWithoutTakingFocus(t *testing.T) {
	m, tt := newTestMain(t)
	tt.UseScreenReader()
	const check = "Check app, feature and firmware updates (Ctrl R)"
	if err := tt.Focus(check); err != nil {
		t.Fatal(err)
	}
	wantAnnouncements(t, tt)
	m.Env.Console.Add(frostui.LevelInfo, "", "an ordinary console line")
	for _, want := range []string{"Console opened", "Console closed"} {
		tt.Key(ui.Cmd, ui.KeyJ)
		if m.Shell.Console.IsOpen() != (want == "Console opened") {
			t.Fatalf("Ctrl J did not toggle the console for %q", want)
		}
		wantAnnouncements(t, tt, want)
		wantFocused(t, tt, ui.RoleButton, check)
	}

	const toggle = "Console (Ctrl J)"
	if err := tt.Focus(toggle); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	wantAnnouncements(t, tt, "Console opened")
	wantFocused(t, tt, ui.RoleButton, toggle)
	m.Env.Console.Add(frostui.LevelInfo, "", "another ordinary console line")
	m.Env.Changed()
	tt.Frame()
	wantAnnouncements(t, tt)

	clickMain(t, tt, "Close the console")
	wantAnnouncements(t, tt, "Console closed")
	if m.Shell.Console.IsOpen() {
		t.Fatal("the Close button did not close the console")
	}
}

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

// TestConsoleControlsFitTheSmallestWindow pins the console's toolbar in
// ChairLift's main window at its smallest supported width, 1040 DIPs, with
// the sidebar beside the console, at the usual and a larger text size:
// every console control shows whole inside the window, and Pause and
// Close take a click. With one row for the title, filters and buttons,
// Pause started off the window's right edge, with nothing showing.
func TestConsoleControlsFitTheSmallestWindow(t *testing.T) {
	const width, height = 1040, 640
	controls := append(slices.Clone(frostui.LevelNames[:]), "Filter lines", "Pause following",
		"Show the newest line", "Copy the lines shown", "Clear the console", "Close the console")
	for _, scale := range []float32{1, 1.5} {
		t.Run(fmt.Sprintf("text %gx", scale), func(t *testing.T) {
			m, post := newTestMainPost(t)
			tt := ui.NewTesterWith(func() {
				post.bind(ui.Current())
				m.View()
			}, width, height, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
			tt.Frame()
			m.Env.Console.Add(frostui.LevelInfo, "", "console line")
			m.Shell.Console.SetOpen(true)
			tt.Frame()
			tt.Frame()
			for _, name := range controls {
				a, ok := tt.AccessNamed(name)
				switch {
				case !ok:
					t.Errorf("%q is not there", name)
				case a.Bounds.W < 12 || a.Bounds.H < 12:
					t.Errorf("%q does not show: bounds %+v", name, a.Bounds)
				case a.Bounds.X < 0 || a.Bounds.X+a.Bounds.W > width+0.5 ||
					a.Bounds.Y < 0 || a.Bounds.Y+a.Bounds.H > height+0.5:
					t.Errorf("%q is cut by the %dx%d window: bounds %+v", name, width, height, a.Bounds)
				}
			}
			if t.Failed() {
				return
			}
			if err := tt.Click("Pause following"); err != nil {
				t.Fatalf("Pause takes no click: %v", err)
			}
			tt.Frame()
			if a, _ := tt.AccessByRole(ui.RoleToggleButton, "Pause following"); !a.Checked {
				t.Error("a click on Pause did not pause")
			}
			if err := tt.Click("Close the console"); err != nil {
				t.Fatalf("Close takes no click: %v", err)
			}
			tt.Frame()
			if m.Shell.Console.IsOpen() {
				t.Error("a click on Close left the console open")
			}
		})
	}
}
