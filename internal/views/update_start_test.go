package views_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui/frostuitest"
)

// updateHarness is the main window, as the test screen reader hears it, with
// a features update that has just started.
type updateHarness struct {
	*views.UpdateWindow
	t  *testing.T
	q  *frostuitest.Loop
	tt *ui.Tester
}

func startUpdate(t *testing.T) *updateHarness {
	t.Helper()
	q := frostuitest.NewLoop()
	w := views.UpdateWindowFixture(t, q.Post, func() { q.Settle(60 * time.Millisecond) })
	h := &updateHarness{UpdateWindow: w, t: t, q: q}
	m := window.NewMain(w.Store.Env, w.Store)
	h.tt = ui.NewTester(m.View, 1360, 880)
	t.Cleanup(h.tt.Close)
	m.Navigate(navigation.Features)
	h.frame()
	h.tt.UseScreenReader()
	if err := h.tt.Focus("Update features"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	h.tt.Announcements()
	h.tt.Key(0, ui.KeyEnter)
	q.RunUntil(t, h.Updating)
	h.frame()
	return h
}

func (h *updateHarness) frame() {
	h.q.Settle(60 * time.Millisecond)
	h.tt.Frame()
}

func (h *updateHarness) pass(d time.Duration) {
	h.Elapse(d)
	h.frame()
}

func (h *updateHarness) windowActive(active bool) {
	h.tt.SetWindowActive(active)
	h.frame()
}

// finish ends the update and returns what was spoken since the last look.
func (h *updateHarness) finish(err error) []string {
	h.Finish(err)
	h.q.RunUntil(h.t, func() bool { return !h.Store.Env.Jobs.Busy() })
	h.frame()
	h.pass(time.Second)
	return h.tt.Announcements()
}

// wantStarts checks how often the start was spoken since the last look. The
// status bar and the job's card speak their own changes, which may come first.
func (h *updateHarness) wantStarts(when string, want int) {
	h.t.Helper()
	spoken := h.tt.Announcements()
	if got := starts(spoken); got != want {
		h.t.Errorf("%s: the start was spoken %d times, want %d: %q", when, got, want, spoken)
	}
}

func starts(spoken []string) int {
	n := 0
	for _, text := range spoken {
		if text == "Updating features" {
			n++
		}
	}
	return n
}

func hasPrefix(spoken []string, prefix string) bool {
	return slices.ContainsFunc(spoken, func(text string) bool { return strings.HasPrefix(text, prefix) })
}

func TestUpdateStartIsSpokenAfterThePasswordDialog(t *testing.T) {
	h := startUpdate(t)
	h.windowActive(false) // The password dialog has the keyboard.
	h.pass(time.Minute)
	h.wantStarts("while the password dialog is open", 0)
	h.windowActive(true)
	h.pass(999 * time.Millisecond)
	h.wantStarts("less than a second after it closed", 0)
	h.pass(time.Millisecond)
	h.wantStarts("a second after it closed", 1)
	h.pass(time.Minute)
	h.wantStarts("later in the same update", 0)
	if got := h.finish(nil); starts(got) != 0 || !hasPrefix(got, "Features updated.") {
		t.Errorf("at the end: spoken = %q, want the result and no start", got)
	}
}

func TestUpdateStartIsSpokenWithoutAPasswordDialog(t *testing.T) {
	h := startUpdate(t)
	h.pass(999 * time.Millisecond)
	h.wantStarts("less than a second after the start", 0)
	h.pass(time.Millisecond)
	h.wantStarts("a second after the start", 1)
}

// The window cannot tell which return follows the password dialog.
func TestUpdateStartIsSpokenAfterEachReturn(t *testing.T) {
	h := startUpdate(t)
	for range 2 {
		h.windowActive(false)
		h.pass(time.Second)
		h.wantStarts("while the window is inactive", 0)
		h.windowActive(true)
		h.pass(time.Second)
		h.wantStarts("after the return", 1)
	}
}

func TestCanceledPasswordSpeaksNoStart(t *testing.T) {
	h := startUpdate(t)
	h.windowActive(false)
	h.windowActive(true)
	if got := h.finish(&updex.NotPermittedError{}); starts(got) != 0 || !hasPrefix(got, "Canceled: Updating features.") {
		t.Errorf("spoken = %q, want the cancellation and no start", got)
	}
}
