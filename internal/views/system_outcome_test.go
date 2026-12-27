package views

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/pageview"
)

// Realistic /run/snosi/update-check records of the snosi bootc stager.
const (
	sysRecCurrent1 = "outcome=current\nchecked_at=2026-11-10T10:00:12-05:00\nimage=ghcr.io/frostyard/snow:stable\nrunning_version=20261110101952\nremote_version=20261110101952\n"
	sysRecCurrent2 = "outcome=current\nchecked_at=2026-11-10T12:30:44-05:00\nimage=ghcr.io/frostyard/snow:stable\nrunning_version=20261110101952\nremote_version=20261110101952\n"
	sysRecHeld     = "outcome=held-rollback\nchecked_at=2026-11-10T11:00:57-05:00\nimage=ghcr.io/frostyard/snow:stable\nrunning_version=20261110101952\nremote_version=\n"
	sysRecFailed   = "outcome=failed\nchecked_at=2026-11-10T13:15:00-05:00\nimage=ghcr.io/frostyard/snow:stable\nrunning_version=20261110101952\nremote_version=\n"
	sysRecBadTime  = "outcome=current\nchecked_at=sometime\nimage=ghcr.io/frostyard/snow:stable\nrunning_version=20261110101952\n"
	sysRecFuture   = "outcome=quarantined\nchecked_at=2026-11-10T11:00:57-05:00\nimage=ghcr.io/frostyard/snow:stable\nrunning_version=20261110101952\n"
	sysSemaphore   = "image=ghcr.io/frostyard/snow:stable\ndigest=sha256:e309bce9ac38367c2ba73ad7a6f15ed0087100b2a165e785c6fb095819587837\nstaged_at=2026-11-10T11:30:00-05:00\n"
)

// sysRecord parses a state record as the file reader does; "" is no file.
func sysRecord(text string) *sysupdate.Status {
	if text == "" {
		return &sysupdate.Status{}
	}
	c := sysupdate.ParseUpdateCheck([]byte(text))
	return &sysupdate.Status{Check: &c}
}

// sysClock is the local time of a record's check, with the day where that is
// not the day of sysFixedNow: the records are the next day in Asia.
func sysClock(record string) string {
	at := recordedAt(sysupdate.ParseUpdateCheck([]byte(record)).CheckedAt).Local()
	if at.YearDay() != sysFixedNow.YearDay() {
		return at.Format("on Jan 2 at 15:04")
	}
	return at.Format("15:04")
}

// sysRecordStaged is a record plus the reboot-pending semaphore.
func sysRecordStaged(text string) *sysupdate.Status {
	st := sysRecord(text)
	staged := sysupdate.ParseStagedUpdate([]byte(sysSemaphore))
	st.Staged = &staged
	return st
}

// sysPath is one of the two bootc read paths.
type sysPath struct {
	name string
	// setup makes the fake a bootc host reading that way with record.
	setup func(f *sysFake, record *sysupdate.Status, staged bool)
}

var sysPaths = []sysPath{
	{"readable bootc status", func(f *sysFake, record *sysupdate.Status, staged bool) {
		f.bootcHost, f.bootcScript = true, true
		if staged {
			f.status = sysBootcStatus("2026.11.05", "2026.11.08", "2026.10.29")
		} else {
			f.status = sysBootcStatus("2026.11.05", "", "2026.10.29")
		}
		f.suStatus = *record
	}},
	{"unprivileged file fallback", func(f *sysFake, record *sysupdate.Status, staged bool) {
		f.bootcHost, f.bootcScript = false, true
		if staged {
			*record = *sysRecordStaged(sysRecHeldOrCurrent(record))
		}
		f.suStatus = *record
	}},
}

func sysRecHeldOrCurrent(r *sysupdate.Status) string {
	if r.Check != nil {
		switch r.Check.Outcome {
		case sysupdate.OutcomeHeldRollback:
			return sysRecHeld
		case sysupdate.OutcomeFailed:
			return sysRecFailed
		}
	}
	return sysRecCurrent1
}

type sysToast struct{ title, kind string }

func sysToasts(env *Env) []sysToast {
	var out []sysToast
	for _, t := range env.TakeToasts() {
		out = append(out, sysToast{t.Title, t.Type})
	}
	return out
}

func sysSetup(t *testing.T, path sysPath, record string, dry bool) (*Env, *sysPosts, *sysFake, *System) {
	t.Helper()
	env, q := sysEnv(t, sysConfig(sysAllGroups...), dry)
	f := newSysFake()
	path.setup(f, sysRecord(record), false)
	f.dryRun = dry
	return env, q, f, sysStart(t, env, q, f)
}

func sysReload(t *testing.T, q *sysPosts, s *System) {
	t.Helper()
	s.src.Refresh()
	q.until(t, "the reload", func() bool { return !s.checking })
}

// sysAssertNotCurrent checks the Updates summary never says everything is
// up to date while the image source is the only one.
func sysAssertNotCurrent(t *testing.T, env *Env, s *System) {
	t.Helper()
	p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{s.Source()} })
	if got := p.subtitle(p.sources()); strings.Contains(got, "up to date") {
		t.Errorf("summary = %q", got)
	}
}

func TestSystemPreviousCurrentThenBusyStagerProvesNothing(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q, f, s := sysSetup(t, path, sysRecCurrent1, false)
			// The stager found another job holding its lock: exit zero, a
			// line on stdout, no record written.
			f.stageLines = []string{"Another update job is running; nothing to do"}
			src := s.Source()
			sysRunJobs(t, env, q, src.Jobs(imageItemKey))

			if s.runCurrent {
				t.Error("a run that wrote nothing set runCurrent")
			}
			got := sysToasts(env)
			if len(got) != 1 || strings.Contains(got[0].title, "up to date") {
				t.Errorf("toasts = %+v", got)
			}
			if got[0].title != actionmsg.BootcStage(false, false) || got[0].kind == "success" {
				t.Errorf("toast = %+v", got[0])
			}
			note := src.Status().Note
			if !strings.HasPrefix(note, "Not confirmed") || !strings.Contains(note, "last known up to date") {
				t.Errorf("Note = %q", note)
			}
			if strings.Contains(note, "Another update job") {
				t.Errorf("the stager's output became the note: %q", note)
			}
			sysAssertNotCurrent(t, env, s)

			// A later failure is not hidden by the earlier current.
			f.stageErr = errors.New("exit status 1")
			sysRunJobs(t, env, q, src.Jobs(imageItemKey))
			if s.runCurrent || s.unconfirmed {
				t.Errorf("after a failure runCurrent=%v unconfirmed=%v", s.runCurrent, s.unconfirmed)
			}
			if st := src.Status(); !strings.HasPrefix(st.Err, "Update failed") {
				t.Errorf("Err = %q", st.Err)
			}
			if got := sysToasts(env); len(got) != 1 || got[0].kind != "error" {
				t.Errorf("toasts = %+v", got)
			}
		})
	}
}

func TestSystemNoRecordOrBadRecordIsNotEvidence(t *testing.T) {
	for _, path := range sysPaths {
		for name, rec := range map[string]string{"missing": "", "malformed time": sysRecBadTime, "failed and unchanged": sysRecFailed, "unknown outcome": sysRecFuture} {
			t.Run(path.name+"/"+name, func(t *testing.T) {
				env, q, _, s := sysSetup(t, path, rec, false)
				src := s.Source()
				sysRunJobs(t, env, q, src.Jobs(imageItemKey))
				if s.runCurrent {
					t.Error("runCurrent set without evidence")
				}
				if got := sysToasts(env); len(got) != 1 || got[0].title != actionmsg.BootcStage(false, false) {
					t.Errorf("toasts = %+v", got)
				}
				if items := src.Items(); len(items) != 1 || items[0].Held {
					t.Errorf("items = %+v", items)
				}
				if note := src.Status().Note; !strings.HasPrefix(note, "Not confirmed") {
					t.Errorf("Note = %q", note)
				}
				if rec == sysRecBadTime && strings.Contains(src.Status().Note, "last known up to date") {
					t.Errorf("a malformed record became last known: %q", src.Status().Note)
				}
				sysAssertNotCurrent(t, env, s)
			})
		}
	}
}

func TestSystemFreshCurrentIsPositive(t *testing.T) {
	for _, path := range sysPaths {
		for _, before := range []string{"", sysRecCurrent1, sysRecHeld, sysRecFailed} {
			t.Run(path.name+"/"+before[:min(len(before), 16)], func(t *testing.T) {
				env, q, f, s := sysSetup(t, path, before, false)
				f.stageLines = []string{"Already on the newest image"}
				f.suAfter = sysRecord(sysRecCurrent2)
				src := s.Source()
				sysRunJobs(t, env, q, src.Jobs(imageItemKey))
				if !s.runCurrent {
					t.Error("a fresh current record did not count")
				}
				if got := sysToasts(env); len(got) != 1 || got[0].title != "Already up to date" {
					t.Errorf("toasts = %+v", got)
				}
				if len(src.Items()) != 0 {
					t.Errorf("items = %+v", src.Items())
				}
				if note := src.Status().Note; note != "Already up to date · checked "+sysClock(sysRecCurrent2) {
					t.Errorf("Note = %q", note)
				}
				// It survives a reload while the record is the same...
				sysReload(t, q, s)
				if !s.runCurrent || len(src.Items()) != 0 {
					t.Errorf("after reload runCurrent=%v items=%+v", s.runCurrent, src.Items())
				}
				// ...and a later failed record is not hidden by it.
				f.mu.Lock()
				f.suStatus = *sysRecord(sysRecFailed)
				f.mu.Unlock()
				sysReload(t, q, s)
				if s.runCurrent || len(src.Items()) != 1 {
					t.Errorf("a later failure is hidden: runCurrent=%v items=%+v", s.runCurrent, src.Items())
				}
				if st := src.Status(); st.Err == "" || !strings.Contains(st.Note, "failed") {
					t.Errorf("a later failure is not reported: %+v", st)
				}
			})
		}
	}
}

func TestSystemFreshFailureIsReported(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q, f, s := sysSetup(t, path, sysRecCurrent1, false)
			f.suAfter = sysRecord(sysRecFailed)
			sysRunJobs(t, env, q, s.Source().Jobs(imageItemKey))
			if s.runCurrent {
				t.Error("runCurrent after a failed check")
			}
			src := s.Source()
			st := src.Status()
			if st.Err == "" || !strings.Contains(st.Note, "failed") {
				t.Errorf("failure not surfaced: %+v", st)
			}
			sysReload(t, q, s)
			if st := src.Status(); st.Err == "" || !strings.Contains(st.Note, "failed") {
				t.Errorf("failure lost on reload: %+v", st)
			}
			if items := src.Items(); len(items) != 1 || items[0].Held {
				t.Errorf("items = %+v", items)
			}
			sysAssertNotCurrent(t, env, s)
			if got := sysToasts(env); len(got) != 1 || strings.Contains(got[0].title, "up to date") || !strings.Contains(got[0].title, "failed") {
				t.Errorf("toasts = %+v", got)
			}
		})
	}
}

func TestSystemHeldRollbackIsAHeldItem(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q, f, s := sysSetup(t, path, sysRecHeld, false)
			src := s.Source()
			items := src.Items()
			if len(items) != 1 || !items[0].Held || items[0].HeldWhy != pageview.HeldRollbackWhy {
				t.Fatalf("items = %+v, want one held item", items)
			}
			if updatesDefault(src) != 0 {
				t.Error("a held image counts for Update everything")
			}
			if jobs := src.Jobs(); len(jobs) != 0 {
				t.Errorf("Update everything would stage: %+v", jobs)
			}
			note := src.Status().Note
			if !strings.HasPrefix(note, "Held") || !strings.Contains(note, "last known check") || !strings.Contains(note, "matches another deployment") {
				t.Errorf("Note = %q", note)
			}
			for _, bad := range []string{"up to date", "rolled back", "rollback", "downgrad", "you "} {
				if strings.Contains(strings.ToLower(note), bad) {
					t.Errorf("Note %q implies %q", note, bad)
				}
			}
			// The explicit Check and download path stays.
			if !ui.NewTester(src.Extra, 1000, 200).HasText("Check and download") {
				t.Error("no Check and download button on a held image")
			}
			if jobs := src.Jobs(imageItemKey); len(jobs) != 1 {
				t.Fatalf("explicit stage jobs = %d", len(jobs))
			}

			// The check time is the recorded one, not the reload's.
			wantAt := sysupdate.ParseUpdateCheck([]byte(sysRecHeld)).CheckedAt
			sysHeldAt := func(when string) {
				t.Helper()
				want, _ := time.Parse(time.RFC3339, wantAt)
				if got := src.Status().CheckedAt; !got.Equal(want) {
					t.Errorf("%s: CheckedAt = %v, want recorded %v", when, got, want)
				}
			}
			sysHeldAt("load")
			// The hold is known across a reload...
			env.Now = func() time.Time { return time.Date(2026, 11, 10, 20, 0, 0, 0, time.UTC) }
			sysReload(t, q, s)
			if items := src.Items(); len(items) != 1 || !items[0].Held {
				t.Errorf("after reload: %+v", items)
			}
			sysHeldAt("reload")
			// ...and after a Stage that writes nothing.
			sysRunJobs(t, env, q, src.Jobs(imageItemKey))
			if s.runCurrent {
				t.Error("held host treated as current")
			}
			if items := src.Items(); len(items) != 1 || !items[0].Held {
				t.Errorf("after Stage: %+v", items)
			}
			sysHeldAt("Stage")
			got := sysToasts(env)
			if len(got) != 1 || strings.Contains(got[0].title, "up to date") || got[0].kind == "success" ||
				!strings.Contains(got[0].title, "neither which way the version moved nor who started it") {
				t.Errorf("toasts = %+v", got)
			}
			// A fresh held record is still a hold.
			f.mu.Lock()
			f.suStatus = *sysRecord(strings.Replace(sysRecHeld, "11:00:57", "14:00:57", 1))
			f.mu.Unlock()
			sysReload(t, q, s)
			if items := src.Items(); len(items) != 1 || !items[0].Held {
				t.Errorf("after a newer hold: %+v", items)
			}
		})
	}
}

func TestSystemStagedBeatsHold(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
			f := newSysFake()
			path.setup(f, sysRecord(sysRecHeld), true)
			s := sysStart(t, env, q, f)
			src := s.Source()
			if items := src.Items(); len(items) != 0 {
				t.Errorf("a staged image shows %+v", items)
			}
			if !s.Info().Staged.Present {
				t.Error("staged deployment hidden by the hold")
			}
			if note := src.Status().Note; !strings.Contains(note, "Staged") || strings.Contains(note, "Held") {
				t.Errorf("Note = %q", note)
			}
		})
	}
}

func TestSystemStageOverHoldStagesAndRecords(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q, f, s := sysSetup(t, path, sysRecHeld, false)
			f.after = sysBootcStatus("2026.11.05", "2026.11.08", "2026.10.29")
			f.suAfter = sysRecordStaged(sysRecHeld)
			sysRunJobs(t, env, q, s.Source().Jobs(imageItemKey))
			if got := sysToasts(env); len(got) != 1 || got[0].title != actionmsg.BootcStage(false, true) || got[0].kind != "success" {
				t.Errorf("toasts = %+v", got)
			}
			if items := s.Source().Items(); len(items) != 0 {
				t.Errorf("items = %+v", items)
			}
		})
	}
}

func TestSystemDryRunKeepsTheHold(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q, f, s := sysSetup(t, path, sysRecHeld, true)
			f.suAfter = sysRecord(sysRecCurrent2) // a dry run writes nothing
			sysRunJobs(t, env, q, s.Source().Jobs(imageItemKey))
			if s.runCurrent || s.unconfirmed {
				t.Errorf("dry run set runCurrent=%v unconfirmed=%v", s.runCurrent, s.unconfirmed)
			}
			if got := sysToasts(env); len(got) != 1 || got[0].title != actionmsg.BootcStage(true, false) {
				t.Errorf("toasts = %+v", got)
			}
			if items := s.Source().Items(); len(items) != 1 || !items[0].Held {
				t.Errorf("items = %+v", items)
			}
		})
	}
}

func TestSystemUnknownOutcomeIsNotAHold(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			_, _, _, s := sysSetup(t, path, sysRecFuture, false)
			items := s.Source().Items()
			if len(items) != 1 || items[0].Held {
				t.Errorf("an unknown outcome gives %+v", items)
			}
			if note := s.Source().Status().Note; strings.Contains(note, "Held") || strings.Contains(note, "up to date") {
				t.Errorf("Note = %q", note)
			}
		})
	}
}

func TestSystemNativeTreatsHeldRollbackAsUnknown(t *testing.T) {
	env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
	f := newSysFake()
	f.nativeHost, f.nativeScript = true, true
	f.suStatus = *sysRecord(sysRecHeld)
	s := sysStart(t, env, q, f)
	items := s.Source().Items()
	if len(items) != 1 || items[0].Held {
		t.Errorf("native items = %+v", items)
	}
}

func TestSystemFailedRecordDoesNotMaskStagedOrErrors(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name+"/staged", func(t *testing.T) {
			env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
			f := newSysFake()
			path.setup(f, sysRecord(sysRecFailed), true)
			s := sysStart(t, env, q, f)
			if st := s.Source().Status(); st.Err != "" || !strings.Contains(st.Note, "Staged") {
				t.Errorf("status = %+v", st)
			}
		})
		t.Run(path.name+"/command error", func(t *testing.T) {
			env, q, f, s := sysSetup(t, path, sysRecFailed, false)
			f.stageErr = errors.New("exit status 1")
			sysRunJobs(t, env, q, s.Source().Jobs(imageItemKey))
			if st := s.Source().Status(); !strings.HasPrefix(st.Err, "Update failed") {
				t.Errorf("Err = %q", st.Err)
			}
		})
	}
}

// A malformed current record replacing the old one after a busy run is no
// affirmative evidence: the item stays and the summary is not current.
func TestSystemMalformedCurrentAfterBusyRunStaysUnconfirmed(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q, f, s := sysSetup(t, path, sysRecCurrent1, false)
			f.stageLines = []string{"Another update job is running; nothing to do"}
			src := s.Source()
			sysRunJobs(t, env, q, src.Jobs(imageItemKey))
			sysToasts(env)

			f.suStatus = *sysRecord(sysRecBadTime)
			sysReload(t, q, s)
			if items := src.Items(); len(items) != 1 || items[0].Held {
				t.Errorf("items = %+v", items)
			}
			if note := src.Status().Note; strings.Contains(note, "up to date") && !strings.HasPrefix(note, "Not confirmed") {
				t.Errorf("Note = %q", note)
			}
			sysAssertNotCurrent(t, env, s)

			// Control: a valid current record is positive again.
			f.suStatus = *sysRecord(sysRecCurrent2)
			sysReload(t, q, s)
			// (an earlier record does not stop the look on a readable bootc status.)
			if items := src.Items(); len(items) != 0 && path.name != sysPaths[0].name {
				t.Errorf("fresh current items = %+v", items)
			}
		})
	}
}

// A valid update-staged semaphore the bootc snapshot did not observe is
// staged evidence: it wins over a held-rollback record, in the source and
// in the completion decision.
func TestSystemSemaphoreStagedBeatsHoldOnBootc(t *testing.T) {
	for _, path := range sysPaths {
		t.Run(path.name, func(t *testing.T) {
			env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
			f := newSysFake()
			// The readable path's bootc snapshot has an empty staged slot.
			path.setup(f, sysRecordStaged(sysRecHeld), false)
			f.suStatus = *sysRecordStaged(sysRecHeld)
			s := sysStart(t, env, q, f)
			src := s.Source()

			if !s.deps.staged.Present || s.deps.held() {
				t.Fatalf("staged = %+v, held = %v", s.deps.staged, s.deps.held())
			}
			for _, it := range src.Items() {
				if it.Held {
					t.Errorf("a staged image shows as held: %+v", it)
				}
			}
			if strings.HasPrefix(src.Status().Note, "Held") {
				t.Errorf("Note = %q", src.Status().Note)
			}
			if jobs := src.Jobs(); len(jobs) != 0 {
				t.Errorf("Update everything would stage again: %+v", jobs)
			}

			sysRunJobs(t, env, q, src.Jobs(imageItemKey))
			if s.unconfirmed || s.runCurrent {
				t.Errorf("unconfirmed = %v, runCurrent = %v", s.unconfirmed, s.runCurrent)
			}
			for _, tt := range sysToasts(env) {
				if strings.Contains(strings.ToLower(tt.title), "nothing was staged") || strings.Contains(tt.title, "up to date") {
					t.Errorf("toast = %+v", tt)
				}
			}
		})
	}
}
