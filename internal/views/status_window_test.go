package views_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui"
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
	tt.UseScreenReader()
	tt.Frame()
	tt.Announcements()

	statusSites := map[string]bool{}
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
		if said := tt.Announcements(); len(said) > 0 {
			t.Errorf("a live sample announced %q", said)
		}
		// In the shell, each status group is one Dynamic. MyGo can move
		// focus to a replacement at the same position, so focus alone
		// cannot prove identity. Check how many groups were replaced: none
		// on idle samples, exactly the group whose plain item text changed
		// on the later samples. Page/chart remakes are outside shell.go.
		remade := shellRemakes(tt, since)
		if len(remade) != changedGroups {
			t.Fatalf("got %d shell remakes, want %d status group remakes: %+v", len(remade), changedGroups, remade)
		}
		for _, r := range remade {
			statusSites[r.At] = true
		}
	}
	statusText := func(want string) {
		t.Helper()
		if !statusHasText(tt, want) {
			t.Fatalf("status bar does not show %q", want)
		}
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

	const restart, updates = "next ready", "Restart to finish"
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

	// Env.Changed may remake the rail and page, but must not replace
	// unchanged status items. The live samples identified the status sites.
	since := len(tt.Remakes())
	store.Env.Changed()
	tt.Frame()
	for _, r := range shellRemakes(tt, since) {
		if statusSites[r.At] {
			t.Errorf("unrelated window change remade a status group: %+v", r)
		}
	}
	stillFocused(updates)
	tt.Key(0, ui.KeyEnter)
	if m.Shell.Selected() != navigation.Updates {
		t.Error("the focused Open Updates button did not open Updates")
	}
}

func shellRemakes(tt *ui.Tester, since int) []ui.Remake {
	var remade []ui.Remake
	for _, r := range tt.Remakes()[since:] {
		if r.Remade() && strings.Contains(r.At, "/shell.go:") {
			remade = append(remade, r)
		}
	}
	return remade
}

func statusHasText(tt *ui.Tester, text string) bool {
	// Read the individual text in the named, non-live footer. Other parts
	// of the window can show the same free-space value.
	footer, ok := tt.AccessByRole(ui.RoleGroup, "Status bar")
	if !ok || footer.Offscreen {
		return false
	}
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleText && a.Name == text && !a.Offscreen &&
			footer.Bounds.Contains(a.Bounds.Center()) {
			return true
		}
	}
	return false
}

func TestStatusFreeSpaceRefreshesWhenJobEnds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		want   frostui.JobState
		err    error
		queued bool
	}{
		{name: "success", want: frostui.JobDone},
		{name: "failure", want: frostui.JobFailed, err: errors.New("install failed")},
		{name: "cancellation", want: frostui.JobCanceled},
		{name: "next job starts immediately", want: frostui.JobDone, queued: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := frostuitest.NewLoop()
			store, publish := views.StatusWindowFixture(t, q.Post, func() time.Time { return time.Time{} })
			m := window.NewMain(store.Env, store)
			sample := func(free uint64) {
				publish(sysinfo.Sample{Disk: sysinfo.Disk{Path: "/home", Free: free, Total: 500_000_000_000}})
				q.Flush()
			}
			const before, during, latest = "250 GB free", "40 GB free", "20 GB free"
			sample(250_000_000_000)
			tt := ui.NewTester(m.View, 1360, 880)
			t.Cleanup(tt.Close)
			if !statusHasText(tt, before) {
				t.Fatalf("status bar does not initially show %q", before)
			}

			jobs := store.Env.Jobs
			t.Cleanup(jobs.CancelAll)
			release := make(chan struct{})
			job := &frostui.Job{Title: "Installing an app", Run: func(ctx context.Context, _ *frostui.Progress) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-release:
					return tc.err
				}
			}}
			jobs.Enqueue(job)
			var next *frostui.Job
			if tc.queued {
				next = &frostui.Job{Title: "Installing another app", Run: func(ctx context.Context, _ *frostui.Progress) error {
					<-ctx.Done()
					return ctx.Err()
				}}
				jobs.Enqueue(next)
			}
			tt.Frame()
			for _, reading := range []struct {
				free uint64
				text string
			}{{40_000_000_000, during}, {20_000_000_000, latest}} {
				since := len(tt.Remakes())
				sample(reading.free)
				tt.Frame()
				if !statusHasText(tt, before) || statusHasText(tt, reading.text) {
					t.Errorf("while running, status bar should still show %q instead of %q", before, reading.text)
				}
				if !tt.HasExactText(reading.text) {
					t.Errorf("Overview did not show the live reading %q", reading.text)
				}
				if remade := shellRemakes(tt, since); len(remade) != 0 {
					t.Errorf("a disk sample remade the shell during the job: %+v", remade)
				}
			}

			if tc.want == frostui.JobCanceled {
				jobs.CancelAll()
			} else {
				close(release)
			}
			q.RunUntil(t, func() bool { return job.State.Ended() })
			if job.State != tc.want || jobs.Current() != next {
				t.Fatalf("job state = %v (want %v), current job = %v (want %v)", job.State, tc.want, jobs.Current(), next)
			}
			// No new sample is needed after completion, even if the queue
			// started a new job before the window had a chance to redraw.
			tt.Frame()
			if !statusHasText(tt, latest) || statusHasText(tt, before) {
				t.Errorf("status bar did not switch from %q to %q on completion", before, latest)
			}
			if next != nil {
				jobs.CancelAll()
				q.RunUntil(t, func() bool { return next.State.Ended() })
			}
		})
	}
}
