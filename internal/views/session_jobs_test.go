package views

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

func awaitSessionJob(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for the job or inhibitor")
	}
}

func TestSessionJobsKeepOneHoldAcrossUpdates(t *testing.T) {
	loop := frostuitest.NewLoop()
	env := NewEnv(nil, false, loop.Post)
	var acquisitions, held atomic.Int32
	released := make(chan struct{})
	env.SetJobInhibitor(func() func() {
		acquisitions.Add(1)
		held.Add(1)
		return func() { held.Add(-1); close(released) }
	})
	failure := errors.New("download failed")
	env.enqueueSoftwareChange(
		&frostui.Job{Source: string(SourceImage), Run: func(context.Context, *frostui.Progress) error {
			if held.Load() != 1 {
				t.Error("system update started before the inhibitor was held")
			}
			return nil
		}},
		&frostui.Job{Source: string(SourceFlatpak), Run: func(context.Context, *frostui.Progress) error {
			if held.Load() != 1 || acquisitions.Load() != 1 {
				t.Error("app update did not inherit the first job's inhibitor")
			}
			return failure
		}},
	)
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	awaitSessionJob(t, released)
	if history := env.Jobs.History(); len(history) != 2 || history[0].Err != nil || history[1].Err != failure || held.Load() != 0 {
		t.Fatalf("unexpected completion: history=%v, holds=%d", history, held.Load())
	}
}

func TestSessionJobsReleaseOnCancel(t *testing.T) {
	for _, unstoppable := range []bool{false, true} {
		name := "running_job_cancels"
		if unstoppable {
			name = "running_job_finishes"
		}
		t.Run(name, func(t *testing.T) {
			loop := frostuitest.NewLoop()
			env := NewEnv(nil, false, loop.Post)
			started, finish, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
			env.SetJobInhibitor(func() func() { return func() { close(released) } })
			job := &frostui.Job{Unstoppable: unstoppable, Run: func(ctx context.Context, _ *frostui.Progress) error {
				close(started)
				if unstoppable {
					<-finish
					return nil
				}
				<-ctx.Done()
				return ctx.Err()
			}}
			queued := &frostui.Job{Run: func(context.Context, *frostui.Progress) error {
				t.Error("queued job ran after Stop")
				return nil
			}}
			env.enqueueSoftwareChange(job, queued)
			awaitSessionJob(t, started)
			env.Jobs.CancelAll()
			if unstoppable {
				select {
				case <-released:
					t.Error("Stop dropped the inhibitor while the unstoppable job ran")
				default:
				}
				close(finish)
			}
			loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
			awaitSessionJob(t, released)
			want := frostui.JobCanceled
			if unstoppable {
				want = frostui.JobDone
			}
			if job.State != want || queued.State != frostui.JobCanceled {
				t.Fatalf("job states = %v and %v; want %v and canceled", job.State, queued.State, want)
			}
		})
	}
}

func TestSessionJobsSkipDryRunAndUnrelatedWork(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		loop := frostuitest.NewLoop()
		env := NewEnv(nil, dryRun, loop.Post)
		var held atomic.Bool
		env.SetJobInhibitor(func() func() {
			held.Store(true)
			return func() { held.Store(false) }
		})
		env.enqueueSoftwareChange(&frostui.Job{Run: func(context.Context, *frostui.Progress) error {
			if held.Load() == dryRun {
				t.Errorf("updating with dryRun=%v: held=%v", dryRun, held.Load())
			}
			return nil
		}})
		run := func(context.Context, *frostui.Progress) error {
			if held.Load() {
				t.Error("an unrelated job held the inhibitor")
			}
			return nil
		}
		env.Jobs.Enqueue(&frostui.Job{Source: "maintenance", Run: run})
		env.enqueueSoftwareChange(&frostui.Job{Source: string(SourceFirmware), Run: run})
		loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	}
}

func TestSessionJobsNoManagerDoesNotFailWork(t *testing.T) {
	loop := frostuitest.NewLoop()
	env := NewEnv(nil, false, loop.Post)
	env.SetJobInhibitor(func() func() { return nil })
	job := &frostui.Job{}
	env.enqueueSoftwareChange(job)
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	if job.State != frostui.JobDone {
		t.Fatalf("without an inhibitor: job state %v, error %v", job.State, job.Err)
	}
}
