package views

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysupdate"
)

const notesDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func whatsNewRoot(t *testing.T, mode string) fstest.MapFS {
	t.Helper()
	file := func(name string) *fstest.MapFile {
		data, err := os.ReadFile("../whatsnew/testdata/" + name) //nolint:gosec // Test fixtures only.
		if err != nil {
			t.Fatal(err)
		}
		return &fstest.MapFile{Data: data}
	}
	running, next := file("running.packages.txt"), file("waiting.packages.txt")
	root := fstest.MapFS{
		"usr/lib/os-release":                      {Data: []byte("IMAGE_ID=snow\nVERSION_CODENAME=trixie\n")},
		"usr/share/frostyard/snow.packages.txt":   running,
		"usr/share/frostyard/snow.whats-new.json": file("running.json"),
	}
	switch mode {
	case "waiting":
		name := "staged-packages." + strings.Replace(notesDigest, ":", "-", 1)
		dir := "run/snosi/" + name + "/"
		root["run/snosi/staged-packages"] = &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte(name)}
		root[dir+"identity"] = &fstest.MapFile{Data: []byte("digest=" + notesDigest + "\n")}
		root[dir+"whats-new.json"], root[dir+"packages.txt"] = file("waiting.json"), next
	case "after restart", "after rollback":
		const dir = "var/lib/snosi-package-history/"
		root[dir+"0000000001.20261224T180000Z.snow.trixie.20261224101000.packages.txt"] = running
		root[dir+"0000000002.20261229T180000Z.snow.trixie.20261229081000.packages.txt"] = next
		if mode == "after rollback" {
			root[dir+"0000000003.20261230T180000Z.snow.trixie.20261224101000.packages.txt"] = running
		} else {
			root["usr/share/frostyard/snow.whats-new.json"] = file("waiting.json")
			root["usr/share/frostyard/snow.packages.txt"] = next
		}
	case "older":
		delete(root, "usr/share/frostyard/snow.whats-new.json")
	}
	return root
}

// WhatsNewWindowFixture supplies local Snosi files and status without using
// the test host's image, root, window server, system services or network.
func WhatsNewWindowFixture(t *testing.T, mode string) *Store {
	t.Helper()
	ovIcons(t)
	cfg := sysConfig("updates_page/bootc_updates_group", "applications_page/applications_installed_group",
		"features_page/features_group", "problems_page/problems_system_group", "maintenance_page/maintenance_cleanup_group")
	env, _ := sysEnv(t, cfg, false)
	env.Now = func() time.Time {
		day := 29
		if mode == "after rollback" {
			day = 30
		}
		return time.Date(2026, 12, day, 18, 0, 0, 0, time.UTC)
	}
	store := NewStore(env)
	root := whatsNewRoot(t, mode)
	sys := store.System
	sys.LoadImageNotes(root)
	sys.packageHistory = sys.runningNotes.ReadHistory(root)
	sys.bootcBooted = func() bool { return false }
	sys.bootcStageAvailable = func() bool { return true }
	status := sysupdate.Status{}
	if mode == "waiting" {
		staged := sysupdate.ParseStagedUpdate([]byte("digest=" + notesDigest + "\n"))
		check := sysupdate.ParseUpdateCheck([]byte("outcome=staged\nchecked_at=2026-12-29T18:00:00Z\nstaged_locked=false\nrollback_queued=false\n"))
		status = sysupdate.Status{Staged: &staged, Check: &check}
	}
	sys.sysupdateStatus = func() sysupdate.Status { return status }
	sys.applyDeployments(sys.readDeployments(t.Context()))
	return store
}

func TestWhatsNewDoesNotPublishDisabledDeployments(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failClosed bool
	}{
		{name: "bootc groups disabled"},
		{name: "invalid configuration disables all groups", failClosed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ovIcons(t)
			cfg := sysConfig("system_page/system_info_group", "updates_page/flatpak_updates_group")
			if tc.failClosed {
				cfg = sysConfig()
			}
			env, q := sysEnv(t, cfg, false)
			if tc.failClosed {
				env.ConfigErr = &config.LoadError{Kind: config.KindParseType, Path: "/etc/chairlift/config.yml"}
			}
			store := NewStore(env)
			sys := store.System
			f := ovBootc("2026.12.29")
			f.status.Status.Staged.Image.ImageDigest = notesDigest
			if tc.failClosed {
				// Also exercise the stager-record path used with root-only bootc status.
				f.bootcHost = false
				f.suStatus.Staged = &sysupdate.StagedUpdate{Digest: notesDigest}
			}
			f.install(sys)
			sys.LoadImageNotes(whatsNewRoot(t, "waiting"))
			sys.Start(t.Context())

			notes := ui.NewTester(pageView(env, store.Page(navigation.WhatsNew)), 1360, 880)
			t.Cleanup(notes.Close)
			q.until(t, "host facts and waiting notes", func() bool {
				notes.Frame()
				return sys.loaded && notes.HasExactText("After the next restart")
			})
			ovHas(t, notes, "On this computer", "All 7 package changes")
			if info := sys.Info(); info.Kind != "" || info.Staged.Present || info.Booted.Present || info.Rollback.Present {
				t.Errorf("private notes published shared deployments: %+v", info)
			}
			if sys.depsLoaded || sys.DeploymentsLoading() || sys.Source() != nil {
				t.Error("shared deployments or the system image source loaded with both groups disabled")
			}
			if header := env.pageHeader(store.Sources()); strings.Contains(header, "Restart to finish") {
				t.Errorf("shared updates header says %q", header)
			}
			f.mu.Lock()
			lockReads := f.lockReads
			f.mu.Unlock()
			if lockReads != 0 {
				t.Errorf("staging lock read %d times with both groups disabled", lockReads)
			}
		})
	}
}

func TestWhatsNewOnlyUsesApplicableStage(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		live, locked, queued bool
		missing, want        bool
	}{
		{name: "live", live: true, want: true},
		{name: "live empty despite old semaphore", live: true, missing: true},
		{name: "live locked", live: true, locked: true},
		{name: "live rollback queued", live: true, queued: true},
		{name: "fallback", want: true},
		{name: "fallback no semaphore", missing: true},
		{name: "fallback locked", locked: true},
		{name: "fallback rollback queued", queued: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := WhatsNewWindowFixture(t, "waiting")
			sys := store.System
			record := sys.sysupdateStatus()
			sys.bootcBooted = func() bool { return tc.live }
			if tc.live {
				var staged *bootc.Deployment
				if !tc.missing {
					staged = &bootc.Deployment{Image: &bootc.ImageStatus{ImageDigest: notesDigest}, DownloadOnly: tc.locked}
				}
				sys.bootcStatus = func(context.Context) (*bootc.Status, error) {
					return &bootc.Status{Status: bootc.StatusInfo{Staged: staged, RollbackQueued: tc.queued}}, nil
				}
			} else {
				record.Check.StagedLocked, record.Check.RollbackQueued = tc.locked, tc.queued
				if tc.missing {
					record.Staged = nil
				}
			}
			sys.sysupdateStatus = func() sysupdate.Status { return record }
			got := sys.readDeployments(t.Context()).waitingNotes
			if (len(got.Notes) == 9) != tc.want || (got.Packages != nil) != tc.want {
				t.Fatalf("waiting content = %+v, want content %v", got, tc.want)
			}
		})
	}
}
