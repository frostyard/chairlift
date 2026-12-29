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
	for _, mode := range []string{"card", "shown", "dry-run", "full store", "1001 folders", "changed membership"} {
		t.Run(mode, func(t *testing.T) {
			h := newProblemsHarness(t, mode == "dry-run", allProblemGroups...)
			folders := 200
			if mode == "1001 folders" {
				folders = 1001
			}
			entries := make([]problems.CoredumpEntry, folders)
			for i := range entries {
				entries[i] = problems.CoredumpEntry{Time: problemsTestNow.Add(time.Duration(i-folders) * time.Second), UID: fixtureUID, Signal: 6,
					Exe: fmt.Sprintf("/build/%03d/sidecar", i)}
			}
			h.p.loadSnap = func(_ context.Context, opts problems.Options) problems.Snapshot {
				shown, hidden := problems.FilterSeen(problems.CrashItems(entries, opts.UID, problems.Envelope{}), opts.Seen)
				return problems.Snapshot{System: problems.SystemFile{Outcome: problems.SourceOK}, AppItems: shown, AppsHidden: hidden,
					SystemItems: []problems.Item{{ID: "1234000000000000", Kind: problems.KindCrash, KnownKind: true, Count: 1}}}
			}
			h.start()
			if len(h.p.apps) != 1 || len(h.p.apps[0].Local.CrashFolders) != folders || !h.tt.HasText("Dismiss 1 shown") {
				t.Fatalf("%d crash paths must count as one shown card", folders)
			}
			group := h.p.apps[0]
			wantLen := 1
			const oldestID = "0000000000000000"
			if mode == "full store" {
				wantLen = problems.MaxSeen
				oldest := problemsTestNow.Add(-time.Second / 2) // Newer than the latest crash, not the new dismissal.
				batch := map[string]time.Time{oldestID: oldest}
				for i := 1; i < problems.MaxSeen; i++ {
					batch[fmt.Sprintf("%016x", i)] = oldest.Add(time.Nanosecond)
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
			case "dry-run", "changed membership":
				wantToast := "[DRY-RUN]"
				if mode == "changed membership" {
					wantToast = "shown problems changed"
				}
				if len(h.p.apps) != 1 || h.p.seen.Len() != 0 || !strings.Contains(strings.Join(h.toasts(), "\n"), wantToast) {
					t.Fatal("the dismissal changed state or did not explain why nothing was dismissed")
				}
			default:
				if len(h.p.apps) != 0 || len(h.p.system) != 1 || h.p.appsHidden != 1 || len(h.p.reportingInput().Items) != 1 {
					t.Fatal("the dismissal changed another card or only removed part of the group")
				}
				store := filepath.Join(h.home, "state", "chairlift", "problems-seen.json")
				seen, err := problems.LoadSeen(store)
				if err != nil || seen.Len() != wantLen || !seen.Hidden(group) {
					t.Fatalf("expected the group dismissal in a store of %d IDs on disk, got %d: %v", wantLen, seen.Len(), err)
				}
				if mode == "full store" && (seen.Hidden(problems.Item{ID: oldestID}) || !seen.Hidden(problems.Item{ID: "0000000000000001"})) {
					t.Fatal("the group dismissal did not evict just the oldest existing dismissal")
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
	entries = append(entries, problems.CoredumpEntry{Time: problemsTestNow.Add(time.Minute), UID: fixtureUID, Signal: 6, Exe: entries[1].Exe})
	newer := problems.CrashItems(entries, fixtureUID, problems.Envelope{})
	p := &Problems{loadGen: 3, apps: newer, reportingItems: newer, dismissed: map[string]problemDismissal{}}
	batch := map[string]time.Time{initial[0].ID: problems.DismissAt(initial[0], problemsTestNow)}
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
