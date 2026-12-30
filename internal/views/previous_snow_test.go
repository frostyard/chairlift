package views

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/sysupdate"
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
