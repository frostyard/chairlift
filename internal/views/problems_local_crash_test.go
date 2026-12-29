package views

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/problems"
)

func TestProblemsDismissLocalCrashGroup(t *testing.T) {
	for _, mode := range []string{"card", "shown", "dry-run", "full store", "changed membership"} {
		t.Run(mode, func(t *testing.T) {
			h := newProblemsHarness(t, mode == "dry-run", allProblemGroups...)
			entries := make([]problems.CoredumpEntry, 200)
			for i := range entries {
				entries[i] = problems.CoredumpEntry{Time: problemsTestNow.Add(time.Duration(i-200) * time.Second), UID: fixtureUID, Signal: 6,
					Exe: fmt.Sprintf("/build/%03d/sidecar", i)}
			}
			h.p.loadSnap = func(_ context.Context, opts problems.Options) problems.Snapshot {
				shown, hidden := problems.FilterSeen(problems.CrashItems(entries, opts.UID, problems.Envelope{}), opts.Seen)
				return problems.Snapshot{System: problems.SystemFile{Outcome: problems.SourceOK}, AppItems: shown, AppsHidden: hidden,
					SystemItems: []problems.Item{{ID: "1234000000000000", Kind: problems.KindCrash, KnownKind: true, Count: 1}}}
			}
			h.start()
			if len(h.p.apps) != 1 || !h.tt.HasText("Dismiss 1 shown") {
				t.Fatal("200 crash paths must count as one shown card")
			}
			if mode == "full store" {
				batch := map[string]time.Time{}
				for i := range problems.MaxSeen - 199 {
					batch[fmt.Sprintf("%016x", i)] = problemsTestNow
				}
				if err := h.p.seen.DismissMany(batch); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "shown" || mode == "changed membership" {
				// A folder match selects the card, not just one member.
				typeProblemFilter(t, h, "/build/007")
				h.click("Dismiss 1 shown in Your apps")
				if mode == "changed membership" {
					// The same card, with the same newest crash and count.
					entries[0].Exe = "/new/folder/sidecar"
					h.p.apps = problems.CrashItems(entries, fixtureUID, problems.Envelope{})
				}
				h.click("Dismiss 1 shown")
			} else {
				h.click("sidecar stopped unexpectedly")
				const folders = "Program folders (on this computer)"
				if _, ok := h.tt.AccessByRole(ui.RoleTextField, folders); !ok {
					t.Fatal("expanded card does not expose its folders as text")
				}
				h.click("Dismiss group")
			}
			h.waitFor("the dismissal", func() bool { return !h.p.batchBusy && len(h.p.dismissing) == 0 })
			switch mode {
			case "dry-run", "full store", "changed membership":
				wantLen, wantToast := 0, "[DRY-RUN]"
				switch mode {
				case "full store":
					wantLen, wantToast = problems.MaxSeen-199, "without forgetting earlier dismissals"
				case "changed membership":
					wantToast = "shown problems changed"
				}
				if len(h.p.apps) != 1 || h.p.seen.Len() != wantLen || !strings.Contains(strings.Join(h.toasts(), "\n"), wantToast) {
					t.Fatal("the dismissal changed state or did not explain why nothing was dismissed")
				}
			default:
				if len(h.p.apps) != 0 || len(h.p.system) != 1 || h.p.appsHidden != 1 || len(h.p.reportingInput().Items) != 1 {
					t.Fatal("the dismissal changed another card or only removed part of the group")
				}
				store := filepath.Join(h.home, "state", "chairlift", "problems-seen.json")
				seen, err := problems.LoadSeen(store)
				if err != nil || seen.Len() != 200 || !seen.Hidden(problems.CrashItems(entries, fixtureUID, problems.Envelope{})[0]) {
					t.Fatalf("expected all 200 member dismissals on disk, got %d: %v", seen.Len(), err)
				}
			}
		})
	}
}

func TestProblemsLocalCrashGroupSurvivesOverlappingDismissal(t *testing.T) {
	base := problemsTestNow.Add(-time.Hour)
	entries := []problems.CoredumpEntry{
		{Time: base, UID: fixtureUID, Signal: 6, Exe: "/build/old/sidecar"},
		{Time: base, UID: fixtureUID, Signal: 6, Exe: "/build/recurring/sidecar"},
	}
	initial := problems.CrashItems(entries, fixtureUID, problems.Envelope{})
	entries = append(entries, problems.CoredumpEntry{Time: base.Add(time.Minute), UID: fixtureUID, Signal: 6, Exe: entries[1].Exe})
	newer := problems.CrashItems(entries, fixtureUID, problems.Envelope{})
	p := &Problems{loadGen: 3, apps: newer, reportingItems: newer, dismissed: map[string]problemDismissal{}}
	batch := map[string]time.Time{}
	for id, at := range initial[0].DismissalTargets() {
		batch[id] = at
	}
	p.hideDismissals(batch)
	stale, hidden := p.withoutLiveDismissals(initial, 3)
	if len(stale) != 0 || hidden != 1 {
		t.Fatal("a stale load could resurrect a dismissed group")
	}
	for _, items := range [][]problems.Item{p.apps, p.reportingItems} {
		if len(items) != 1 || items[0].Count != 2 || strings.Join(items[0].Local.CrashFolders, ",") != "/build/recurring" {
			t.Fatal("the overlapping new occurrence was lost or an old folder was retained")
		}
	}
}
