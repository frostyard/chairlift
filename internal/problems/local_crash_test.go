package problems

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLocalCrashGroupingAndLegacyDismissals(t *testing.T) {
	const exe = "/tmp/build-%03d/sidecar"
	base := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	var entries []CoredumpEntry
	for i := range 200 {
		entries = append(entries, CoredumpEntry{Time: base.Add(time.Duration(i) * time.Second), UID: 7, Signal: 6, Exe: fmt.Sprintf(exe, i)})
	}
	// The group must include all 200 paths, even when there are more than
	// MaxItems distinct paths on input. /usr paths with the same basename
	// must remain separate and yield the same reports as before.
	entries = append(entries,
		CoredumpEntry{Time: base, UID: 7, Signal: 6, Exe: "/usr/bin/sidecar"},
		CoredumpEntry{Time: base, UID: 7, Signal: 6, Exe: "/usr/libexec/sidecar"},
		CoredumpEntry{Time: base, UID: 7, Signal: 11, Exe: "/tmp/build-000/sidecar"},
		CoredumpEntry{Time: base, UID: 7, Signal: 6, Exe: "/tmp/build-000/editor"},
		CoredumpEntry{Time: base.Add(time.Hour), UID: 8, Signal: 6, Exe: "/tmp/other-user/sidecar"},
	)
	env := fixtureSystem(t).Envelope
	items := CrashItems(entries, 7, env)
	if len(items) != 5 {
		t.Fatalf("got %d cards, want 5", len(items))
	}
	group := items[0]
	if !group.LocalCrashGroup() || Title(group) != "sidecar stopped unexpectedly" || group.CrashSignalText() != "SIGABRT" ||
		group.Count != 200 || len(group.Local.CrashFolders) != 200 || !group.FirstSeen.Equal(base) || !group.LastSeen.Equal(entries[199].Time) {
		t.Fatalf("unexpected grouped card: %s (%s), %d crashes, %d folders, %s to %s", Title(group), group.CrashSignalText(), group.Count, len(group.Local.CrashFolders), group.FirstSeen, group.LastSeen)
	}
	if text := DetailsText(group); !strings.Contains(text, "/tmp/build-000\n") || !strings.Contains(text, "/tmp/build-199\n") {
		t.Fatal("copied details lost the local folders")
	}
	const reportID = "889e817a-56c1-4b94-8794-1f66ddeb0f4b"
	if _, err := BuildPayload(group, reportID, "chairlift/1.2.3"); !errors.Is(err, ErrNotReportable) {
		t.Fatalf("local group offered for reporting: %v", err)
	}
	for _, it := range items[1:] {
		if !strings.HasPrefix(it.Local.ExePath, "/usr/") {
			continue
		}
		before := crashItems([]CoredumpEntry{{Time: base, UID: 7, Signal: 6, Exe: it.Local.ExePath}}, 7, env, false)[0]
		got, err := BuildPayload(it, reportID, "chairlift/1.2.3")
		want, beforeErr := BuildPayload(before, reportID, "chairlift/1.2.3")
		if err != nil || beforeErr != nil || !slices.Equal(got, want) || it.ID != before.ID {
			t.Fatalf("/usr crash ID or report changed: %s, %s; %v, %v", got, want, err, beforeErr)
		}
	}

	path := filepath.Join(t.TempDir(), "seen.json")
	seen := NewSeen(path)
	if err := seen.Dismiss(hashID("crash-", entries[199].Exe, "SIGABRT"), group.LastSeen); err != nil {
		t.Fatal(err)
	}
	visible, hidden := FilterSeen(items, seen)
	group = visible[0]
	if hidden != 0 || len(visible) != 5 || group.Count != 199 || len(group.Local.CrashFolders) != 199 || !group.LastSeen.Equal(entries[198].Time) {
		t.Fatal("the legacy dismissal did not hide just its own path and update the group's count, folders and latest time")
	}
	// A section dismissal records the latest displayed time. Only the legacy
	// path ID covers the newer crash that was already hidden on that card.
	dismissedAt := group.LastSeen
	if err := seen.DismissMany(map[string]time.Time{group.ID: dismissedAt}); err != nil {
		t.Fatal(err)
	}
	seen, err := LoadSeen(path)
	if err != nil {
		t.Fatal(err)
	}
	if !seen.Hidden(items[0]) {
		t.Fatal("group and legacy cutoffs together must hide the whole card")
	}
	if visible, hidden := FilterSeen(items, seen); len(visible) != 4 || hidden != 1 || seen.Len() != 2 {
		t.Fatalf("got %d visible cards, %d hidden cards and %d persisted IDs", len(visible), hidden, seen.Len())
	}

	entries = append(entries,
		CoredumpEntry{Time: dismissedAt.Add(time.Second), UID: 7, Signal: 6, Exe: entries[0].Exe},
		CoredumpEntry{Time: dismissedAt.Add(2 * time.Second), UID: 7, Signal: 6, Exe: "/opt/another/sidecar"},
		CoredumpEntry{Time: dismissedAt, UID: 7, Signal: 6, Exe: "/opt/old/sidecar"},
	)
	visible, _ = FilterSeen(CrashItems(entries, 7, env), seen)
	if got := visible[0]; got.ID != group.ID || got.Count != 3 || !slices.Equal(got.Local.CrashFolders, []string{"/opt/another", "/tmp/build-000"}) {
		t.Fatalf("expected the two paths with newer crashes (not older folders), got %d crashes in %v", got.Count, got.Local.CrashFolders)
	}
}

func TestLocalCrashOtherSignalsUseDistinctTargetsAndReadLegacy(t *testing.T) {
	const exe = "/usr-backup/sidecar"
	at := time.Unix(100, 0)
	entries := []CoredumpEntry{{Time: at, UID: 7, Signal: 9, Exe: exe}, {Time: at, UID: 7, Signal: 15, Exe: exe}}
	items := CrashItems(entries, 7, Envelope{})
	if len(items) != 2 || items[0].CrashSignalText() == items[1].CrashSignalText() || !items[0].LocalCrashGroup() || !items[1].LocalCrashGroup() {
		t.Fatal("different local signals were lumped together as other")
	}
	seen := NewSeen(filepath.Join(t.TempDir(), "seen.json"))
	if err := seen.Dismiss(items[0].ID, at); err != nil {
		t.Fatal(err)
	}
	if !seen.Hidden(items[0]) || seen.Hidden(items[1]) {
		t.Fatal("the first signal's new dismissal affected the second signal")
	}
	if err := seen.Dismiss(hashID("crash-", exe, "other"), at); err != nil {
		t.Fatal(err)
	}
	if !seen.Hidden(items[1]) {
		t.Fatal("the legacy other dismissal was not honored")
	}
}
