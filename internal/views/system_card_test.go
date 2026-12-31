package views

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// The system image as the user sees it: what the card says comes from the
// stager's record, and nothing counts as an update.

// sysCard draws Updates with the system image as its only source.
func sysCard(t *testing.T, f *sysFake) (*Store, *overviewPage, *sysPosts, *ui.Tester) {
	t.Helper()
	s, p, q := ovStore(t, sysConfig(sysAllGroups...), false, f)
	return s, p, q, ui.NewTester(pageView(s.Env, s.Page(navigation.Updates)), 1128, 800)
}

// sysCheckButton finds the one button that looks for a newer image.
func sysCheckButton(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if b, ok := tt.AccessByRole(ui.RoleButton, "Check and download"); !ok || b.Disabled {
		t.Errorf("Check and download = %+v, %v; want it there", b, ok)
	}
	for _, text := range tt.Texts() {
		if text == "Stage" || text == "Snow Linux, ready" {
			t.Errorf("the card offers an update nobody reported: %q", text)
		}
	}
}

func sysCounts(t *testing.T, s *Store, p *overviewPage, tt *ui.Tester, want int) {
	t.Helper()
	if n, _ := s.UpdateCount(); n != want {
		t.Errorf("update count = %d, want %d", n, want)
	}
	if n := tallyUpdates(s.Sources()).runnable; n != want {
		t.Errorf("the Overview counts %d, want %d", n, want)
	}
	badge, _ := s.Page(navigation.Updates).Badge()
	if want == 0 && badge != "" {
		t.Errorf("badge = %q", badge)
	}
	b, ok := tt.AccessByRole(ui.RoleButton, "Update everything")
	if !ok || b.Disabled != (want == 0) {
		t.Errorf("Update everything = %+v, %v with %d updates", b, ok, want)
	}
	o := ui.NewTester(ovView(p), 1360, 1500)
	if got := o.HasText("Update everything"); got != (want > 0) {
		t.Errorf("the Overview offers Update everything = %v with %d updates", got, want)
	}
}

func TestSystemCardSaysWhatTheRecordSays(t *testing.T) {
	cases := []struct{ name, record, want string }{
		{"current", sysRecCurrent1, "Up to date · checked " + sysClock(sysRecCurrent1)},
		{"no record", "", "Not checked yet"},
		{"no readable time", sysRecBadTime, "Not checked yet"},
		{"unknown outcome", sysRecFuture, "Not checked yet"},
		{"failed", sysRecFailed, "Last update check failed — Check and download tries again"},
	}
	for _, path := range sysPaths {
		for _, c := range cases {
			t.Run(path.name+"/"+c.name, func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(c.record), false)
				s, p, _, tt := sysCard(t, f)
				if !tt.HasExactText(c.want) {
					t.Errorf("no %q in %q", c.want, tt.Texts())
				}
				if c.name == "no record" {
					o := ui.NewTester(ovView(p), 1360, 1500)
					ovHas(t, o, "Not checked yet")
					ovHasNot(t, o, "Could not check System image")
				}
				if c.name != "current" && tt.HasText("p to date") {
					t.Errorf("up to date without a record of it: %q", tt.Texts())
				}
				sysCheckButton(t, tt)
				sysCounts(t, s, p, tt, 0)
			})
		}
	}
}

// Snow's timer dispatcher leaves a presence marker when the connection was
// metered and it put off the last scheduled OS update. The Updates page's
// system image line says so unless a more specific result takes precedence.
// The marker does not change the check control.
func TestSystemCardSaysWhenScheduledUpdateWasPutOff(t *testing.T) {
	t.Run("queued Go back wins", func(t *testing.T) {
		f := newSysFake()
		sysPaths[0].setup(f, sysRecord(sysRecCurrent1), false)
		f.status.Status.RollbackQueued = true
		f.suStatus.Deferred = true
		s, _, _, tt := sysCard(t, f)
		defer tt.Close()
		st := s.System.Source().Status()
		if !st.RollbackQueued || !st.Deferred || st.Note != snowRollbackDone {
			t.Fatalf("status = %+v, want the queued Go back note despite the marker", st)
		}
		ovHas(t, tt, snowRollbackDone)
		ovHasNot(t, tt, pageview.DeferredUpdateNote)
	})
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			t.Run("no check", func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(""), false)
				f.suStatus = sysupdate.Status{Deferred: true}
				s, p, _, tt := sysCard(t, f)
				defer tt.Close()
				if got := s.System.Source().Status().Note; got != pageview.DeferredUpdateNote {
					t.Errorf("Note = %q, want %q", got, pageview.DeferredUpdateNote)
				}
				if !tt.HasExactText(pageview.DeferredUpdateNote) {
					t.Errorf("deferred note missing from Updates: %q", tt.Texts())
				}
				sysCheckButton(t, tt)
				sysCounts(t, s, p, tt, 0)
			})
			t.Run("old current check", func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(sysRecCurrent1), false)
				f.suStatus.Deferred = true
				s, p, _, tt := sysCard(t, f)
				defer tt.Close()
				got := s.System.Source().Status().Note
				if got != pageview.DeferredUpdateNote {
					t.Errorf("Note = %q, want %q", got, pageview.DeferredUpdateNote)
				}
				if strings.Contains(got, "Up to date") {
					t.Errorf("an old current check still claimed up to date: %q", got)
				}
				if tt.HasText("Everything is up to date") {
					t.Errorf("the page header still claimed everything is up to date: %q", tt.Texts())
				}
				if !tt.HasExactText(pageview.DeferredUpdateNote) {
					t.Errorf("deferred note missing from Updates: %q", tt.Texts())
				}
				sysCheckButton(t, tt)
				sysCounts(t, s, p, tt, 0)
			})
			t.Run("failed check", func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(sysRecFailed), false)
				if path.name == sysPaths[0].name {
					f.suStatus = *sysRecord(sysRecFailed)
				}
				f.suStatus.Deferred = true
				s, _, _, tt := sysCard(t, f)
				defer tt.Close()
				st := s.System.Source().Status()
				if st.Note != pageview.DeferredUpdateNote {
					t.Errorf("Note = %q, want %q", st.Note, pageview.DeferredUpdateNote)
				}
				if st.Err != "The last update check failed" {
					t.Errorf("Err = %q, want the failed check still reported", st.Err)
				}
				if !tt.HasExactText("The last update check failed") {
					t.Errorf("failed check not reported on Updates: %q", tt.Texts())
				}
				sysCheckButton(t, tt)
			})
			t.Run("held rollback explanation wins", func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(sysRecHeld), false)
				f.suStatus.Deferred = true
				s, _, _, tt := sysCard(t, f)
				defer tt.Close()
				got := s.System.Source().Status().Note
				if !strings.HasPrefix(got, "Held") || !strings.Contains(got, "matches another deployment") {
					t.Errorf("Note = %q, want the held-rollback explanation", got)
				}
				if strings.Contains(got, "metered") {
					t.Errorf("Note = %q, the deferral marker replaced the held explanation", got)
				}
				if !tt.HasExactText(got) {
					t.Errorf("held explanation missing from Updates: %q", tt.Texts())
				}
				src := s.System.Source()
				if items := src.Items(); len(items) != 1 || !items[0].Held {
					t.Errorf("items = %+v, want one held item", items)
				}
				if updatesDefault(src) != 0 || tallyUpdates(s.Sources()).runnable != 0 {
					t.Error("a held image counts for Update everything")
				}
			})
			t.Run("staged update wins", func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(sysRecCurrent1), true)
				f.suStatus.Deferred = true
				s, p, _, tt := sysCard(t, f)
				defer tt.Close()
				st := s.System.Source().Status()
				if !st.Restart {
					t.Error("staged update is not a restart")
				}
				if strings.Contains(st.Note, "metered") || !strings.Contains(st.Note, "restart") {
					t.Errorf("Note = %q, want the staged restart text", st.Note)
				}
				sysCheckButton(t, tt)
				sysCounts(t, s, p, tt, 0)
			})
			t.Run("unconfirmed run wins", func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(sysRecCurrent1), false)
				f.suStatus.Deferred = true
				// The stager leaves the previous check unchanged, as when another job holds the lock.
				env, q, _, s := sysSetupWithFake(t, f)
				src := s.Source()
				sysRunJobs(t, env, q, src.Jobs(imageItemKey))
				st := src.Status()
				want := "Not confirmed — the last run left no result; last known up to date (checked " + sysClock(sysRecCurrent1) + ")"
				if !st.Deferred || st.Note != want {
					t.Fatalf("note = %q, marker = %t; want %q with marker present", st.Note, st.Deferred, want)
				}
			})
			t.Run("manual check does not clear the marker", func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(sysRecCurrent1), false)
				f.suStatus.Deferred = true
				f.suAfter = sysRecord(sysRecCurrent2)
				f.suAfter.Deferred = true
				env, q, _, s := sysSetupWithFake(t, f)
				src := s.Source()
				sysRunJobs(t, env, q, src.Jobs(imageItemKey))
				if got := src.Status().Note; got != pageview.DeferredUpdateNote {
					t.Errorf("Note after a manual check = %q, want %q", got, pageview.DeferredUpdateNote)
				}
				if len(src.Jobs(imageItemKey)) == 0 {
					t.Error("manual check is no longer offered")
				}
			})
		})
	}
}

// sysSetupWithFake starts a System around an already prepared fake.
func sysSetupWithFake(t *testing.T, f *sysFake) (*Env, *sysPosts, *sysFake, *System) {
	t.Helper()
	env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
	return env, q, f, sysStart(t, env, q, f)
}

// TestSnapshotUpdatesSystemDeferred draws the Updates page with and without
// the deferral marker into $CHAIRLIFT_SNAPSHOT_DIR.
func TestSnapshotUpdatesSystemDeferred(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deferred bool
	}{
		{"updates-system-without-marker", false},
		{"updates-system-with-marker", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSysFake()
			sysPaths[1].setup(f, sysRecord(sysRecCurrent1), false)
			f.suStatus.Deferred = tc.deferred
			_, _, _, tt := sysCard(t, f)
			defer tt.Close()
			snapshot(t, tt, tc.name)
		})
	}
}

func TestSystemCardDownloadedImageWaitsForARestart(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			f := newSysFake()
			path.setup(f, sysRecord(sysRecCurrent1), true)
			s, p, _, tt := sysCard(t, f)
			ovHas(t, tt, "Restart to finish")
			ovHas(t, ui.NewTester(ovView(p), 1360, 1500), "Restart to finish")
			sysCheckButton(t, tt)
			sysCounts(t, s, p, tt, 0)
		})
	}
}

func TestSystemCardIsNotCountedBesideAnUpdate(t *testing.T) {
	f := newSysFake()
	sysPaths[0].setup(f, sysRecord(""), false)
	s, p, _, _ := sysCard(t, f)
	ovAddReady(s)
	tt := ui.NewTester(pageView(s.Env, s.Page(navigation.Updates)), 1128, 800)
	sysCounts(t, s, p, tt, 1)
	if badge, _ := s.Page(navigation.Updates).Badge(); badge != "1" {
		t.Errorf("badge = %q, want 1", badge)
	}
	sysCheckButton(t, tt)
}

func TestSystemCardRunThatFindsNothing(t *testing.T) {
	for _, path := range sysPaths {
		for name, before := range map[string]string{"no record": "", "current": sysRecCurrent1, "failed": sysRecFailed, "held": sysRecHeld} {
			t.Run(path.name+"/"+name, func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(before), false)
				f.suAfter = sysRecord(sysRecCurrent2)
				s, p, q, tt := sysCard(t, f)
				if err := tt.Click("Check and download"); err != nil {
					t.Fatal(err)
				}
				q.until(t, "the run", func() bool { return !s.Env.Jobs.Busy() })
				tt.Frame()
				if want := "Already up to date · checked " + sysClock(sysRecCurrent2); !tt.HasExactText(want) {
					t.Errorf("no %q in %q", want, tt.Texts())
				}
				said := tt.Texts()
				toasts := sysToasts(s.Env)
				if len(toasts) != 1 || toasts[0].title != "Already up to date" {
					t.Errorf("toasts = %+v", toasts)
				}
				for _, text := range said {
					if low := strings.ToLower(text); strings.Contains(low, "staged") || strings.Contains(low, "restart") {
						t.Errorf("a run that found nothing says %q", text)
					}
				}
				sysCheckButton(t, tt)
				sysCounts(t, s, p, tt, 0)
			})
		}
	}
}

// "Update everything" looks for an image after an earlier current record where
// `bootc status` is readable, and not where only the stager's files are.
func TestSystemLookAfterAnEarlierCurrentRecord(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			f := newSysFake()
			path.setup(f, sysRecord(sysRecCurrent1), false)
			s, _, _, _ := sysCard(t, f)
			want := 0
			if path.name == sysPaths[0].name {
				want = 1
			}
			if jobs := s.System.Source().Jobs(); len(jobs) != want {
				t.Errorf("Update everything runs %d image jobs, want %d", len(jobs), want)
			}
		})
	}
}

func TestSystemStageProgressHidesResultTags(t *testing.T) {
	s, _, q, _ := sysCard(t, ovBootc(""))
	const text = "Update staged; it will apply at the next reboot."
	release := make(chan struct{})
	t.Cleanup(func() {
		close(release)
		q.until(t, "the stage to finish", func() bool { return !s.Env.Jobs.Busy() })
	})
	s.System.bootcStage = func(_ context.Context, ch chan<- bootc.ProgressEvent) (bootc.StageResult, error) {
		defer close(ch)
		ch <- bootc.ProgressEvent{Type: bootc.EventMessage, Message: text + " [snosi-result=new] [snosi-result=unlocked]"}
		<-release
		return bootc.StageResult{}, nil
	}
	job := s.System.stageJob()
	s.Env.Jobs.Enqueue(job)
	q.until(t, "the stager's progress line", func() bool { return strings.HasPrefix(job.Status, text) })
	if job.Status != text {
		t.Errorf("progress = %q, want %q", job.Status, text)
	}
}

func TestSystemLookCountsInTheStageTime(t *testing.T) {
	f := newSysFake()
	sysPaths[0].setup(f, sysRecord(""), false)
	f.suAfter = sysRecord(sysRecCurrent2)
	s, _, q, _ := sysCard(t, f)
	src := s.System.Source()
	p := newUpdatesPage(s.Env, s.Sources)
	job := src.Jobs()[0]
	s.Env.Jobs.Enqueue(job)
	p.track(s.Sources())
	if st, _, running := p.stage(src, job.Started.Add(time.Minute)); !running || st.Note != "1m 00s" {
		t.Errorf("running = %v, stage time = %q, want 1m 00s", running, st.Note)
	}
	q.until(t, "the run", func() bool { return !s.Env.Jobs.Busy() })
	p.track(s.Sources())
	job.Ended = job.Started.Add(time.Minute)
	if st, _, running := p.stage(src, job.Ended.Add(time.Hour)); running || st.Note != "1m 00s" {
		t.Errorf("after the run: running = %v, stage time = %q, want 1m 00s", running, st.Note)
	}
}

// The look is a step of the drawn run while its job waits and while it runs.
// After it the step is gone. The run card and its time stay when the look
// found out nothing, as the look is still offered then.
func TestSystemLookIsAStepOnlyWhilePending(t *testing.T) {
	cases := []struct {
		name  string
		after *sysupdate.Status
		err   error
		stays bool
	}{
		{"error", nil, errors.New("registry unreachable"), true},
		{"no record", nil, nil, true},
		{"failed record", sysRecord(sysRecFailed), nil, true},
		{"current", sysRecord(sysRecCurrent2), nil, false},
	}
	for _, path := range sysPaths {
		for _, c := range cases {
			t.Run(path.name+"/"+c.name, func(t *testing.T) {
				f := newSysFake()
				path.setup(f, sysRecord(""), false)
				f.suAfter, f.stageErr = c.after, c.err
				s, _, q, tt := sysCard(t, f)
				wantStep := func(want string) {
					t.Helper()
					tt.Frame()
					for _, state := range []string{"ready", "queued", "running", "done", "failed", "held", "skipped"} {
						if _, ok := tt.AccessByRole(ui.RoleListItem, imageCheckLabel+", "+state); ok != (state == want) {
							t.Errorf("step %q drawn = %v, want the state %q", state, ok, want)
						}
					}
				}
				wantStep("")
				if tt.HasExactText("Update run") {
					t.Error("a run card before any run")
				}

				first, look := make(chan struct{}), make(chan struct{})
				s.Env.Jobs.Enqueue(&frostui.Job{Source: "test", Key: "first", Title: "First",
					Run: func(context.Context, *frostui.Progress) error { <-first; return nil }})
				job := s.System.Source().Jobs()[0]
				run := job.Run
				job.Run = func(ctx context.Context, p *frostui.Progress) error { <-look; return run(ctx, p) }
				s.Env.Jobs.Enqueue(job)
				wantStep("queued")
				close(first)
				q.until(t, "the look to start", func() bool { return job.State == frostui.JobRunning })
				wantStep("running")
				close(look)
				q.until(t, "the run", func() bool { return !s.Env.Jobs.Busy() })
				job.Ended = job.Started.Add(time.Minute)
				s.Env.Changed()
				wantStep("")
				if got := tt.HasExactText("Update run"); got != c.stays {
					t.Errorf("run card after the run = %v, want %v", got, c.stays)
				}
				if got := tt.HasExactText("1m 00s"); got != c.stays {
					t.Errorf("time of the run drawn = %v, want %v: %q", got, c.stays, tt.Texts())
				}
			})
		}
	}
}

func TestSystemImageAppearsOnceInPaletteCommands(t *testing.T) {
	s, overview, _ := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc(""))
	commands := append(overview.Commands(), s.Page(navigation.Updates).Commands()...)
	const title = "Check and download the system image"
	matches := 0
	for _, cmd := range commands {
		if cmd.Title == title {
			matches++
			if cmd.Disabled || cmd.Run == nil {
				t.Errorf("%q is not runnable: %+v", title, cmd)
			}
		}
	}
	if matches != 1 {
		t.Errorf("%q is offered %d times, want one", title, matches)
	}
}

// A look started from the palette on the Overview ends before Updates is drawn:
// its run card is there all the same, and stays after Check now.
func TestSystemLookFromTheOverviewKeepsTheRunCard(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			f := newSysFake()
			path.setup(f, sysRecord(""), false)
			f.stageErr = errors.New("registry unreachable")
			s, p, q := ovStore(t, sysConfig(sysAllGroups...), false, f)
			for _, cmd := range p.Commands() {
				if cmd.ID == "stage-system-image" {
					cmd.Run()
				}
			}
			if !s.Env.Jobs.Busy() {
				t.Fatal("the command started nothing")
			}
			q.until(t, "the run", func() bool { return !s.Env.Jobs.Busy() })
			tt := ui.NewTester(pageView(s.Env, s.Page(navigation.Updates)), 1128, 800)
			if !tt.HasExactText("Update run") {
				t.Errorf("no run card: %q", tt.Texts())
			}
			if err := tt.Click("Check now"); err != nil {
				t.Fatal(err)
			}
			q.until(t, "the check", func() bool { return !updatesChecking(s.Sources()) })
			tt.Frame()
			if !tt.HasExactText("Update run") {
				t.Errorf("no run card after Check now: %q", tt.Texts())
			}
		})
	}
}

func TestSystemCardFollowsAnUpdateStartedOutsideTheWindow(t *testing.T) {
	f := newSysFake()
	f.bootcScript = true // Snow, where bootc status itself needs root.
	f.stagerActive = true
	s, p, q, tt := sysCard(t, f)
	ovHas(t, tt, "An update is running")
	ovHasNot(t, tt, "Not checked yet", "Restart to finish")
	ovHas(t, ui.NewTester(ovView(p), 1360, 1500), "An update is running")
	button, ok := tt.AccessByRole(ui.RoleButton, imageCheckLabel)
	if !ok || !button.Busy {
		t.Fatalf("the check and download button is not busy: %+v", button)
	}
	if err := tt.Click(imageCheckLabel); err != nil {
		t.Fatal(err)
	}
	src := s.System.Source()
	if s.Env.Jobs.Busy() || len(src.Jobs(imageItemKey)) != 0 || len(s.EverythingJobs()) != 0 {
		t.Fatal("another image update could be queued while the stager is running")
	}

	f.mu.Lock()
	f.stagerActive = false
	f.suStatus = *sysRecordStaged(sysRecCurrent1)
	f.mu.Unlock()

	q.until(t, "staging to finish without pressing Check now", func() bool {
		return s.System.Info().Staged.Present && !src.Status().Running
	})
	tt.Frame()
	ovHas(t, tt, "Restart to finish")
	ovHasNot(t, tt, "An update is running", "Not checked yet")
	ovHas(t, ui.NewTester(ovView(p), 1360, 1500), "Restart to finish")
	if checks, stages := f.counts(); checks != 0 || stages != 0 || len(s.Env.Activity.Recent(1)) != 0 {
		t.Fatalf("observing the stager called bootc status %d times, staged %d times, or recorded activity", checks, stages)
	}
}

func TestCheckNowReadsSystemImageStatusWithoutStaging(t *testing.T) {
	for _, page := range []string{navigation.Overview, navigation.Updates} {
		t.Run(page, func(t *testing.T) {
			f := newSysFake()
			sysPaths[0].setup(f, sysRecord(""), false)
			s, _, q := ovStore(t, sysConfig(sysAllGroups...), false, f)
			tt := ui.NewTester(pageView(s.Env, s.Page(page)), 1360, 880)
			t.Cleanup(tt.Close)
			reads, _ := f.counts()
			if err := tt.Focus("Check now"); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, ui.KeyEnter)
			if !s.System.checking || s.Env.Jobs.Busy() {
				t.Fatal("Check now should read status without starting a job")
			}
			q.until(t, "status read to finish", func() bool { return !s.System.checking })
			if n, stages := f.counts(); n != reads+1 || stages != 0 {
				t.Fatalf("Check now read status %d times and staged %d times", n-reads, stages)
			}
			if !s.System.Source().Status().NotChecked {
				t.Fatal("re-reading status should not make an unchecked image checked")
			}
		})
	}
}
