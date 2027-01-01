package views

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

func TestPreviousSnowOnBothPages(t *testing.T) {
	const (
		current = "20261231100000"
		earlier = "20261230100000"
		at      = "2026-12-31T11:00:00Z"
		goBack  = "You can go back to Snow of December 30"
		unknown = "Snow Manager can't tell yet which earlier Snow is kept."
		empty   = "No previous version" // only a live, confirmed empty slot
		also    = "Snow of December 31 is also installed"
	)
	record := func(running, previous, checkedAt string) []byte {
		return fmt.Appendf(nil, "outcome=current\nchecked_at=%s\nimage=ghcr.io/frostyard/snow:stable\nrunning_version=%s\nrollback_version=%s\n", checkedAt, running, previous)
	}
	bootedAt := time.Date(2026, 12, 31, 10, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, imageVersion string
		record             []byte
		live               *bootc.Status
		want               string
	}{
		{name: "older stager version", imageVersion: current, record: record(current, earlier, at), want: goBack},
		{name: "newer after going back", imageVersion: earlier, record: record(earlier, current, at), want: also},
		{name: "same version is not earlier", imageVersion: current, record: record(current, current, at), want: also},
		{name: "no record", imageVersion: current, want: unknown},
		{name: "empty record", imageVersion: current, record: []byte{}, want: unknown},
		{name: "empty version", imageVersion: current, record: record(current, "", at), want: unknown},
		{name: "version is not a date", imageVersion: current, record: record(current, "20261232100000", at), want: unknown},
		{name: "check predates boot", imageVersion: current, record: record(current, earlier, "2026-12-31T05:29:59-05:00"), want: unknown},
		{name: "unreadable check time", imageVersion: current, record: record(current, earlier, "not-a-time"), want: unknown},
		{name: "different booted version", imageVersion: earlier, record: record(current, earlier, at), want: unknown},
		{name: "unknown booted version", record: record(current, earlier, at), want: unknown},
		{name: "live version wins", imageVersion: current, record: record(current, earlier, at), live: sysBootcStatus(current, "", "20261229090000"), want: "You can go back to Snow of December 29"},
		{name: "live empty slot wins", imageVersion: current, record: record(current, earlier, at), live: sysBootcStatus(current, "", ""), want: empty},
		{name: "live digest only", imageVersion: current, record: record(current, earlier, at), live: &bootc.Status{Status: bootc.StatusInfo{
			Booted: sysDeployment(current, sysDigestBooted, false), Rollback: &bootc.Deployment{Image: &bootc.ImageStatus{ImageDigest: sysDigestRollback}},
		}}, want: unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSysFake()
			f.bootcScript = true // when status needs root, only the stager is available
			f.bootcHost, f.status = tc.live != nil, tc.live
			f.files[sysOSReleasePath] = fmt.Sprintf("NAME=Snow\nIMAGE_VERSION=%s\n", tc.imageVersion)
			f.files[sysProcStatPath] = fmt.Sprintf("cpu 34 0 12 60\nbtime %d\nprocesses 100\n", bootedAt.Unix())
			if tc.record != nil {
				check := sysupdate.ParseUpdateCheck(tc.record)
				f.suStatus.Check = &check
			}
			store, overview, _ := ovStore(t, sysConfig("system_page/bootc_status_group"), false, f)
			maint := newMaintFixture(t, maintConfig(), false)
			maint.info = store.System.Info()
			maint.start()

			for _, page := range []struct {
				name   string
				tester func() *ui.Tester
			}{
				{"Overview", func() *ui.Tester { return ui.NewTester(ovView(overview), 760, 860) }},
				{"Maintenance", maint.tester},
			} {
				t.Run(page.name, func(t *testing.T) {
					tt := page.tester()
					t.Cleanup(tt.Close)
					ovHas(t, tt, tc.want)
					if a, ok := tt.AccessNamed(tc.want); !ok || a.Offscreen {
						t.Errorf("note is not accessible on screen: %+v", a)
					}
					ovHasNot(t, tt, "Rollback", "Not reported", "No earlier Snow", "59d3cc48d3d8")
					for _, other := range []string{goBack, also, unknown, empty} {
						if other != tc.want {
							ovHasNot(t, tt, other)
						}
					}
				})
			}
		})
	}
}

// offerOverviewUI draws Overview from the same store state a Maintenance
// fixture holds.
func offerOverviewUI(t *testing.T, f *maintFixture) *ui.Tester {
	t.Helper()
	store := NewStore(f.env)
	store.System = f.store.System
	store.Maint = f.m
	return ui.NewTester(pageView(f.env, store.Page(navigation.Overview)), 1360, 900)
}

// TestOverviewNamesTheSnowMaintenanceOffers is the Snow case where only the
// deployment snapshot names the earlier Snow: Maintenance offers its button
// and Overview names the same Snow instead of saying it cannot tell.
func TestOverviewNamesTheSnowMaintenanceOffers(t *testing.T) {
	const (
		goBack  = "You can go back to Snow of December 28"
		unknown = "Snow Manager can't tell yet which earlier Snow is kept."
	)
	f, sys, _ := rollbackFixture(t, false, false)
	if sys.Info().Rollback.Present || !sys.Info().RollbackUnknown {
		t.Fatalf("fixture should have no earlier Snow from the update check: %+v", sys.Info())
	}
	overview := offerOverviewUI(t, f)
	defer overview.Close()
	maint := f.tester()
	defer maint.Close()

	ovHas(t, overview, goBack)
	ovHasNot(t, overview, unknown)
	ovHas(t, maint, backButton)
	ovHasNot(t, maint, goBack, unknown)
}

// TestPreviousSnowFollowsTheGoBackOffer withdraws the Overview name whenever
// the offer is withdrawn, as a stale snapshot, a contradicting newer record
// or a failed refresh does.
func TestPreviousSnowFollowsTheGoBackOffer(t *testing.T) {
	const (
		goBack  = "You can go back to Snow of December 28"
		unknown = "Snow Manager can't tell yet which earlier Snow is kept."
	)
	for _, tc := range []struct {
		name   string
		change func(*System, *atomic.Value)
	}{
		{name: "stale snapshot", change: func(_ *System, file *atomic.Value) {
			file.Store(strings.Replace(snowRollbackFile(false), "previous_version=20261228070000", "previous_version=20261230070000", 1))
		}},
		{name: "contradicting newer record", change: func(s *System, _ *atomic.Value) {
			s.sysupdateStatus = func() sysupdate.Status {
				return sysupdate.Status{Check: &sysupdate.UpdateCheck{
					Outcome: sysupdate.OutcomeCurrent, CheckedAt: "2026-12-30T03:00:00Z",
					RunningVersion: "20261229070000", RollbackQueued: true,
				}}
			}
		}},
		{name: "failed refresh", change: func(s *System, _ *atomic.Value) {
			s.bootcBooted = func() bool { return true }
			s.bootcStatus = func(context.Context) (*bootc.Status, error) {
				return nil, errors.New("bootc status timed out")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, sys, file := rollbackFixture(t, false, false)
			overview := offerOverviewUI(t, f)
			defer overview.Close()
			ovHas(t, overview, goBack)

			tc.change(sys, file)
			sys.applyDeployments(sys.readDeployments(context.Background()))
			f.env.Changed()
			overview.Frame()
			ovHas(t, overview, unknown)
			ovHasNot(t, overview, goBack)
		})
	}
}

// TestPreviousSnowAgreesWithTheGoBackOffer never shows the update check's
// date on one page while the Go back button names another.
func TestPreviousSnowAgreesWithTheGoBackOffer(t *testing.T) {
	const goBack = "You can go back to Snow of December 28"
	f, sys, _ := rollbackFixture(t, false, false)
	addCompetingRollbackDate(t, sys)
	overview := offerOverviewUI(t, f)
	defer overview.Close()
	maint := f.tester()
	defer maint.Close()

	for _, page := range []struct {
		name string
		tt   *ui.Tester
	}{{"Overview", overview}, {"Maintenance", maint}} {
		t.Run(page.name, func(t *testing.T) {
			ovHas(t, page.tt, goBack)
			ovHasNot(t, page.tt, "December 27")
		})
	}
	ovHas(t, maint, backButton)
}

func addCompetingRollbackDate(t *testing.T, sys *System) {
	t.Helper()
	sys.sysupdateStatus = func() sysupdate.Status {
		return sysupdate.Status{Check: &sysupdate.UpdateCheck{
			Outcome: sysupdate.OutcomeCurrent, CheckedAt: "2026-12-30T01:00:00Z",
			Image: "ghcr.io/frostyard/snow:stable", RunningVersion: "20261229070000",
			RollbackVersion: "20261227070000",
		}}
	}
	sys.applyDeployments(sys.readDeployments(context.Background()))
	if got := sys.Info().Rollback.Version; got != "20261227070000" {
		t.Fatalf("fixture should have an update check naming December 27, got %q", got)
	}
}

func TestPreviousSnowFollowsMaintenanceWhileAnImageJobRuns(t *testing.T) {
	const (
		offerNote = "You can go back to Snow of December 28"
		checkNote = "You can go back to Snow of December 27"
	)
	f, sys, _ := rollbackFixture(t, false, false)
	addCompetingRollbackDate(t, sys)
	overview := offerOverviewUI(t, f)
	defer overview.Close()
	maint := f.tester()
	defer maint.Close()
	ovHas(t, overview, offerNote)
	ovHas(t, maint, backButton)

	release := make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	f.env.Jobs.Enqueue(&frostui.Job{
		Source: string(SourceImage), Key: imageItemKey, Title: "System image update",
		Run: func(ctx context.Context, _ *frostui.Progress) error {
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	f.loop.RunUntil(t, func() bool {
		job := f.env.Jobs.Find(string(SourceImage), imageItemKey)
		return job != nil && job.State == frostui.JobRunning
	})
	overview.Frame()
	maint.Frame()
	ovHas(t, overview, checkNote)
	ovHas(t, maint, checkNote)
	ovHasNot(t, overview, offerNote)
	ovHasNot(t, maint, backButton, offerNote)

	finish()
	f.settle()
	overview.Frame()
	maint.Frame()
	ovHas(t, overview, offerNote)
	ovHas(t, maint, backButton)
	ovHasNot(t, overview, checkNote)
	ovHasNot(t, maint, checkNote)
}

func TestSnapshotOverviewGoBackOffer(t *testing.T) {
	if os.Getenv("CHAIRLIFT_SNAPSHOT_DIR") == "" {
		t.Skip("CHAIRLIFT_SNAPSHOT_DIR is not set")
	}
	ovIcons(t)
	f, sys, _ := rollbackFixture(t, false, false)
	entries, err := pageview.ParseOSRelease(strings.NewReader("NAME=\"Snow Linux\"\nVERSION_ID=\"14\"\nIMAGE_VERSION=20261229070000\n"))
	if err != nil {
		t.Fatal(err)
	}
	sys.applyFacts(hostFacts{
		osRelease: entries, osReleaseOK: true,
		hostname: "frosty-x1", kernel: "6.17.7-amd64", model: "ThinkPad X1 Carbon Gen 12",
		uptime: 3 * time.Hour, uptimeOK: true,
	})
	store := NewStore(f.env)
	store.System = sys
	store.SourcesOverride = func() []UpdateSource { return []UpdateSource{sys.Source()} }
	ovFillLive(store.Live)
	ovActivity(t, f.env)
	tt := ui.NewTesterWith(ovShell(store, store.Page(navigation.Overview)), 1360, 1140, ui.TesterOptions{})
	defer tt.Close()
	ovHas(t, tt, "Overview", "Deployments", "You can go back to Snow of December 28")
	ovHasNot(t, tt, "Snow Manager can't tell yet which earlier Snow is kept.")
	snapshot(t, tt, "overview-go-back-offer")
}
