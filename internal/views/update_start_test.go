package views_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui/frostuitest"
)

const updatingSpoken = "Updating features"

// updateHarness is the main window, as a screen reader hears it, on the
// Features page with one update to install.
type updateHarness struct {
	*views.UpdateWindow
	t  *testing.T
	q  *frostuitest.Loop
	tt *ui.Tester
}

func newUpdateHarness(t *testing.T) *updateHarness {
	t.Helper()
	q := frostuitest.NewLoop()
	settle := func() { q.Settle(60 * time.Millisecond) }
	w := views.UpdateWindowFixture(t, q.Post, settle)
	h := &updateHarness{UpdateWindow: w, t: t, q: q}
	h.sample(250_000_000_000)
	m := window.NewMain(w.Store.Env, w.Store)
	h.tt = ui.NewTester(m.View, 1360, 880)
	t.Cleanup(h.tt.Close)
	m.Navigate(navigation.Features)
	h.frame()
	h.tt.UseScreenReader()
	h.frame()
	h.tt.Announcements()
	return h
}

func (h *updateHarness) sample(free uint64) {
	h.Publish(sysinfo.Sample{Disk: sysinfo.Disk{Path: "/home", Free: free, Total: 500_000_000_000}})
	h.q.Flush()
}

func (h *updateHarness) frame() {
	h.q.Settle(60 * time.Millisecond)
	h.tt.Frame()
}

func (h *updateHarness) click() {
	h.t.Helper()
	if err := h.tt.Focus("Update features"); err != nil {
		h.t.Fatal(err)
	}
	h.tt.Announcements()
	h.tt.Key(0, ui.KeyEnter)
	h.q.RunUntil(h.t, h.Updating)
	h.frame()
}

func (h *updateHarness) elapse() {
	h.Elapse()
	h.frame()
}

func (h *updateHarness) window(active bool) {
	h.tt.SetWindowActive(active)
	h.frame()
}

// statusMoves changes what the status bar shows by itself.
func (h *updateHarness) statusMoves() {
	h.Pass(4 * time.Minute)
	h.Store.Env.Changed()
	h.sample(40_000_000_000)
	h.frame()
}

func (h *updateHarness) want(when string, want ...string) {
	h.t.Helper()
	if got := h.tt.Announcements(); !slices.Equal(got, want) {
		h.t.Errorf("%s: spoken = %q, want %q", when, got, want)
	}
}

func TestUpdateStartIsSpokenAfterThePasswordDialog(t *testing.T) {
	h := newUpdateHarness(t)
	h.click()
	h.window(false) // The password dialog has the keyboard.
	h.elapse()
	h.statusMoves()
	h.want("while the password dialog is up")
	h.window(true)
	h.want("as the dialog closes, before the service could refuse")
	h.elapse()
	h.want("after the password dialog", updatingSpoken)

	h.statusMoves()
	h.window(false) // The user looks at another window.
	h.window(true)
	h.elapse()
	h.want("later in the same update")

	h.Finish(nil)
	h.q.RunUntil(t, func() bool { return !h.Store.Env.Jobs.Busy() })
	h.frame()
	got := h.tt.Announcements()
	if len(got) == 0 || !strings.HasPrefix(got[0], "Features updated.") {
		t.Errorf("at the end: spoken = %q, want the result first", got)
	}
}

func TestUpdateStartIsSpokenWithoutAPasswordDialog(t *testing.T) {
	h := newUpdateHarness(t)
	h.click()
	h.want("at the click")
	h.elapse()
	h.want("once the update runs", updatingSpoken)
	h.elapse()
	h.want("later")

	// The password dialog came late after all.
	h.window(false)
	h.window(true)
	h.elapse()
	h.want("after a late password dialog", updatingSpoken)
}

func TestCanceledPasswordSpeaksNoStart(t *testing.T) {
	h := newUpdateHarness(t)
	h.click()
	h.window(false)
	h.window(true)
	h.Finish(&updex.NotPermittedError{})
	h.q.RunUntil(t, func() bool { return !h.Store.Env.Jobs.Busy() })
	h.frame()
	h.elapse()
	got := h.tt.Announcements()
	if slices.Contains(got, updatingSpoken) || len(got) == 0 || !strings.HasPrefix(got[0], "Canceled: Updating features.") {
		t.Errorf("spoken = %q, want the cancellation and no start", got)
	}
}

// The running job still shows in the status bar, and a click opens the
// console, though a screen reader finds the job only in the rail's card.
func TestStatusBarShowsTheRunningJobSilently(t *testing.T) {
	h := newUpdateHarness(t)
	h.click()
	texts := h.tt.Texts()
	if bar := texts[slices.Index(texts, "Restart to use it"):]; !slices.Contains(bar, updatingSpoken) {
		t.Errorf("the status bar does not show the running job: %q", bar)
	}
	if statusHasText(h.tt, updatingSpoken) || statusHasText(h.tt, "Show the console") {
		t.Error("the status bar's accessible text has the running job")
	}
	next, ok := h.tt.AccessByRole(ui.RoleButton, "Open Updates")
	if !ok {
		t.Fatal("no Open Updates in the status bar")
	}
	at := next.Bounds.Center()
	at.X = next.Bounds.X - 40
	h.tt.ClickAt(at)
	h.frame()
	h.want("after a click on the job", "Console opened")
}
