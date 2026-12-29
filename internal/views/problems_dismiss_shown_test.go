package views

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/problems"
)

func batchProblems(t *testing.T, dryRun bool) (*problemsHarness, []problems.Item, problems.Item) {
	t.Helper()
	h := newProblemsHarness(t, dryRun, allProblemGroups...)
	apps := make([]problems.Item, 200)
	for i := range apps {
		program := "sidecar"
		if i >= 198 {
			program = "editor"
		}
		apps[i] = problems.Item{
			ID: fmt.Sprintf("crash-%016x", i+1), Kind: problems.KindCrash, KnownKind: true,
			LastSeen: problemsTestNow.Add(-time.Hour), Count: 1,
			Local: problems.Local{ExePath: fmt.Sprintf("/build/%d/%s", i, program)},
		}
	}
	system := apps[0]
	system.ID = "1234000000000000"
	h.p.loadSnap = func(_ context.Context, opts problems.Options) problems.Snapshot {
		shown, hidden := problems.FilterSeen(apps, opts.Seen)
		return problems.Snapshot{System: problems.SystemFile{Outcome: problems.SourceOK},
			SystemItems: []problems.Item{system}, AppItems: shown, AppsHidden: hidden}
	}
	h.start()
	return h, apps, system
}

func typeProblemFilter(t *testing.T, h *problemsHarness, text string) {
	t.Helper()
	if err := h.tt.Focus("Filter problems"); err != nil {
		t.Fatal(err)
	}
	h.tt.Type(text)
	h.tt.Frame()
	if !h.tt.Focused("Filter problems") {
		t.Fatal("typing in the filter lost keyboard focus")
	}
}

func TestProblemsDismissShownFilterAndConfirm(t *testing.T) {
	h, apps, system := batchProblems(t, false)
	if !h.tt.HasText("Dismiss 200 shown") {
		t.Fatal("expected a section action for the unfiltered list of 200")
	}
	typeProblemFilter(t, h, "SiDeCaR")
	if h.tt.HasText("editor stopped unexpectedly") || h.tt.HasText("Dismiss 200 shown") {
		t.Fatal("the list and its action must both follow the filter")
	}
	if h.p.Summary().Count != 201 || len(h.p.reportingInput().Items) != 201 {
		t.Fatal("filtering changed the inventory or report candidates")
	}
	const action = "Dismiss 198 shown"
	const dialog = "Dismiss 198 problems in Your apps?"
	const accessible = action + " in Your apps"
	if err := h.tt.Focus(accessible); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyEnter)
	if !h.tt.HasText(dialog) || !h.tt.Focused("Cancel") {
		t.Fatal("the dialog must identify the section and focus Cancel")
	}
	h.tt.Key(0, ui.KeyEnter)
	if h.p.batchBusy || h.p.seen.Len() != 0 || !h.tt.Focused("Filter problems") {
		t.Fatal("cancel changed the store or did not return focus to the filter")
	}
	h.tt.Type(" ")
	if got := h.p.filter.Peek(); got != "SiDeCaR " {
		t.Fatalf("typing after cancellation changed the filter to %q, want SiDeCaR with a trailing space", got)
	}
	if err := h.tt.Focus(accessible); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Key(0, ui.KeyTab)
	h.tt.Key(0, ui.KeyEnter)
	if !h.p.batchBusy {
		t.Fatal("keyboard confirmation did not start a batch")
	}
	h.waitFor("the batch", func() bool { return !h.p.batchBusy })
	if len(h.p.apps) != 2 || h.p.appsHidden != 198 || len(h.p.system) != 1 || h.p.system[0].ID != system.ID {
		t.Fatalf("batch affected the wrong rows: %d apps, %d hidden, %d system", len(h.p.apps), h.p.appsHidden, len(h.p.system))
	}
	if !h.tt.HasText("No problems match") || !h.tt.Focused("Filter problems") {
		t.Fatal("after dismissal the filter should be focused and indicate there are no matching apps")
	}
	if !strings.Contains(strings.Join(h.toasts(), "\n"), "Dismissed 198 in Your apps") {
		t.Fatal("no successful batch result")
	}
	if len(h.p.reportingInput().Items) != 3 {
		t.Fatal("future automatic sends still include dismissed candidates")
	}
	seen, err := problems.LoadSeen(filepath.Join(h.home, "state", "chairlift", "problems-seen.json"))
	if err != nil || seen.Len() != 198 || seen.Hidden(system) {
		t.Fatalf("reloaded store = %d, %v", seen.Len(), err)
	}
	for i, it := range apps {
		if seen.Hidden(it) != (i < 198) {
			t.Fatalf("wrong persisted dismissal for %s", it.ID)
		}
	}

	h.tt.Key(0, ui.KeyEscape) // Clear the field without clicking.
	if h.p.filter.Peek() != "" || !h.tt.HasText("editor stopped unexpectedly") {
		t.Fatal("clearing the filter did not restore the unmatched cards")
	}
	apps[0].LastSeen = apps[0].LastSeen.Add(time.Minute)
	h.p.Reload()
	h.waitFor("the reload", func() bool { return !h.p.loading })
	if len(h.p.apps) != 3 || h.p.apps[0].ID != apps[0].ID || h.p.appsHidden != 197 {
		t.Fatal("the next occurrence did not reappear")
	}
}

func TestProblemsDismissShownKeepsFocusWhenWriteFinishesBeforeLayout(t *testing.T) {
	h, _, _ := batchProblems(t, false)
	h.tt.Close()
	h.tt = ui.NewTester(func() {
		pageView(h.env, h.page)()
		ui.OnFrame(func(ui.Frame) bool {
			if !h.p.batchBusy {
				return true
			}
			// Apply the write result before the first layout after closing
			// the dialog, as a fast write on the desktop can do.
			select {
			case fn := <-h.posts:
				fn()
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for the dismiss write")
			}
			return false
		})
	}, 1360, 900)
	t.Cleanup(h.tt.Close)

	typeProblemFilter(t, h, "sidecar")
	if err := h.tt.Focus("Dismiss 198 shown in Your apps"); err != nil {
		t.Fatal(err)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Key(0, ui.KeyTab)
	h.tt.Key(0, ui.KeyEnter)
	if h.p.batchBusy || len(h.p.apps) != 2 {
		t.Fatal("the keyboard-confirmed batch did not finish before layout")
	}
	h.tt.Type(" more")
	if got := h.p.filter.Peek(); got != "sidecar more" {
		t.Fatalf("typing after confirmation changed the filter to %q, want sidecar more", got)
	}
}

func TestProblemsDismissShownDryRunIsSectionOnly(t *testing.T) {
	h, _, _ := batchProblems(t, true)
	h.click("Dismiss 200 shown in Your apps")
	if !h.tt.HasText("Dismiss 200 problems in Your apps?") {
		t.Fatal("unfiltered action counted a different section")
	}
	h.click("Dismiss 200 shown")
	if !h.tt.Focused("Filter problems") {
		t.Fatal("the dry-run confirmation did not return focus to the filter")
	}
	if len(h.p.apps) != 200 || len(h.p.system) != 1 || h.p.seen.Len() != 0 || h.p.batchBusy {
		t.Fatal("dry run changed the lists or store")
	}
	if _, err := os.Stat(filepath.Join(h.home, "state", "chairlift", "problems-seen.json")); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote a file: %v", err)
	}
	if got := strings.Join(h.toasts(), "\n"); !strings.Contains(got, "[DRY-RUN] Would dismiss 200 shown in Your apps") {
		t.Fatalf("unexpected dry-run message: %s", got)
	}
}

func TestProblemsDismissShownRejectsChangedOrAmbiguousRows(t *testing.T) {
	h, _, _ := batchProblems(t, false)
	h.click("Dismiss 200 shown in Your apps")
	// A new snapshot with as many rows, but the first one is different.
	h.p.apps = append([]problems.Item(nil), h.p.apps...)
	h.p.apps[0].LastSeen = problemsTestNow
	h.env.Changed()
	h.click("Dismiss 200 shown")
	if h.p.batchBusy || h.p.seen.Len() != 0 || !strings.Contains(strings.Join(h.toasts(), "\n"), "shown problems changed") {
		t.Fatal("a changed snapshot did not invalidate the confirmation")
	}

	// A repeated ID spans a matching row and a row hidden by the filter.
	h.p.apps[199].ID = h.p.apps[0].ID
	h.env.Changed()
	typeProblemFilter(t, h, "sidecar")
	h.click("Dismiss 198 shown in Your apps")
	h.click("Dismiss 198 shown")
	if h.p.batchBusy || h.p.seen.Len() != 0 || !strings.Contains(strings.Join(h.toasts(), "\n"), "shared with a row outside") {
		t.Fatal("a nonmatching row sharing a dismissed ID was not protected")
	}
}

func TestProblemsDismissShownFailedWriteKeepsRows(t *testing.T) {
	h, _, _ := batchProblems(t, false)
	h.p.seen = problems.NewSeen("")
	h.click("Dismiss 200 shown in Your apps")
	h.click("Dismiss 200 shown")
	h.waitFor("the failed write", func() bool { return !h.p.batchBusy })
	if h.p.Summary().Count != 201 || h.p.seen.Len() != 0 || h.p.appsHidden != 0 || len(h.p.reportingInput().Items) != 201 {
		t.Fatal("the failed write changed the lists, report candidates, or store")
	}
	if !strings.Contains(strings.Join(h.toasts(), "\n"), "Could not dismiss") || !h.tt.HasText("Dismiss 200 shown") {
		t.Fatal("the action should report failure and allow a retry")
	}
}
