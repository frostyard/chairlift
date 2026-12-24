package views_test

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui/frostuitest"
)

func TestLiveSamplesRefreshOnlyTheChangedStatusGroup(t *testing.T) {
	q := frostuitest.NewLoop()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	store, publish := views.StatusWindowFixture(t, q.Post, func() time.Time { return now })
	m := window.NewMain(store.Env, store)
	disk := sysinfo.Disk{Path: "/home", Free: 288_000_000_000, Total: 512_000_000_000}
	publish(sysinfo.Sample{Disk: disk})
	q.Flush()
	tt := ui.NewTester(m.View, 1360, 880)
	t.Cleanup(tt.Close)

	sample := func(elapsed time.Duration, free uint64, changedGroups int) {
		t.Helper()
		now = now.Add(elapsed)
		disk.Free = free
		since := len(tt.Remakes())
		publish(sysinfo.Sample{Disk: disk})
		if n := q.Flush(); n != 1 {
			t.Fatalf("sample posted %d times, want 1", n)
		}
		tt.Frame()
		// In the shell, each status group is one Dynamic. MyGo can move
		// focus to a replacement at the same position, so focus alone
		// cannot prove identity. Check how many groups were replaced: none
		// on idle samples, exactly the group whose plain item text changed
		// on the later samples. Page/chart remakes are outside shell.go.
		var remade []ui.Remake
		for _, r := range tt.Remakes()[since:] {
			if r.Remade() && strings.Contains(r.At, "/shell.go:") {
				remade = append(remade, r)
			}
		}
		if len(remade) != changedGroups {
			t.Fatalf("got %d shell remakes, want %d status group remakes: %+v", len(remade), changedGroups, remade)
		}
	}
	statusText := func(want string) {
		t.Helper()
		bar, ok := tt.AccessByRole(ui.RoleStatus, "")
		if !ok {
			t.Fatal("missing status bar")
		}
		for _, a := range tt.AccessAll() {
			if a.Name == want && a.Bounds.Intersect(bar.Bounds).H > 0 {
				return
			}
		}
		t.Fatalf("status bar does not show %q", want)
	}
	focus := func(label string) {
		t.Helper()
		if err := tt.Focus(label); err != nil {
			t.Fatal(err)
		}
	}
	stillFocused := func(label string) {
		t.Helper()
		if a, ok := tt.AccessByRole(ui.RoleButton, label); !ok || !a.Focused {
			t.Fatalf("%q is not the focused status control", label)
		}
	}

	const restart, updates = "Restart to use it", "Open Updates"
	focus(restart)
	for i := range 3 {
		sample(time.Second, 288_000_000_000-uint64(i+1)*4096, 0)
		stillFocused(restart)
	}
	statusText("up 10m")
	statusText("288 GB free")

	// Only the end group changes. The staged image's button stays mounted.
	sample(time.Second, 250_000_000_000, 1)
	statusText("250 GB free")
	stillFocused(restart)

	// Only the start group changes. The end group's button stays mounted.
	focus(updates)
	sample(time.Minute, 250_000_000_000, 1)
	statusText("up 11m")
	stillFocused(updates)
	sample(time.Second, 250_000_000_000, 0)
	stillFocused(updates)
}
