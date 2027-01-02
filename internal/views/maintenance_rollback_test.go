package views

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/updateattempt"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

const backButton = "Go back to Snow of December 28"

var (
	runningSnowDigest  = "sha256:" + strings.Repeat("a", 64)
	previousSnowDigest = "sha256:" + strings.Repeat("b", 64)
	waitingSnowDigest  = "sha256:" + strings.Repeat("c", 64)
)

func snowRollbackFile(staged bool) string {
	file := fmt.Sprintf(`read_at=2026-12-30T02:01:10Z
booted_version=20261229070000
booted_digest=%s
previous=present
previous_version=20261228070000
previous_digest=%s
rollback_queued=false
staged_locked=false
`, runningSnowDigest, previousSnowDigest)
	if !staged {
		return file + "staged=none\nstaged_version=\nstaged_digest=\n"
	}
	return file + "staged=present\nstaged_version=20261230070000\nstaged_digest=" + waitingSnowDigest + "\n"
}

func rollbackFixture(t *testing.T, waiting, dryRun bool) (*maintFixture, *System, *atomic.Value) {
	t.Helper()
	cfg := maintConfig()
	cfg.UpdatesPage = config.PageConfig{"bootc_updates_group": {Enabled: true}}
	f := newMaintFixture(t, cfg, dryRun)
	sys := NewSystem(f.env)
	if !dryRun {
		sys.rollbackStore = sysupdate.NewRollbackStore(func(string) string { return "" }, nil)
	}
	f.store.System = sys
	f.m.info = sys.Info
	file := &atomic.Value{}
	file.Store(snowRollbackFile(waiting))
	var record sysupdate.Status
	if waiting {
		record = sysupdate.Status{
			Staged: &sysupdate.StagedUpdate{Version: "20261230070000", Digest: waitingSnowDigest, StagedAt: "2026-12-30T02:01:11Z"},
			Check: &sysupdate.UpdateCheck{
				Outcome: sysupdate.OutcomeStaged, RunningVersion: "20261229070000", RemoteVersion: "20261230070000",
				RollbackVersion: "20261228070000", CheckedAt: "2026-12-30T02:01:12Z",
			},
		}
	}
	sys.systemBackends = systemBackends{
		bootcBooted: func() bool { return false }, bootcStageAvailable: func() bool { return true },
		bootcRollbackAvailable: func() bool { return true },
		bootcStatus:            func(context.Context) (*bootc.Status, error) { return nil, errors.New("needs root") },
		stagerRunning:          func() (bool, error) { return false, nil },
		sysupdateStatus:        func() sysupdate.Status { return record },
		readFile: func(path string) ([]byte, error) {
			switch path {
			case sysupdate.DeploymentsPath:
				if text := file.Load().(string); text != "" {
					return []byte(text), nil
				}
			case "/usr/lib/os-release":
				return []byte("IMAGE_VERSION=20261229070000\n"), nil
			}
			return nil, os.ErrNotExist
		},
	}
	sys.applyFacts(hostFacts{osRelease: []pageview.OSReleaseEntry{{Key: "IMAGE_VERSION", Title: "Image Version", Value: "20261229070000"}}})
	sys.applyDeployments(sys.readDeployments(context.Background()))
	return f, sys, file
}

func TestMaintenanceGoBackNamesThePreviousSnowBeforeUpdateCheck(t *testing.T) {
	f, _, _ := rollbackFixture(t, false, false)
	tt := f.tester()
	defer tt.Close()

	ovHas(t, tt, "Deployments", backButton, pageview.RollbackGuideLabel)
	ovHasNot(t, tt, "bbbbbbbbbbbb")
	ovHasNot(t, tt, "Snow Manager can't tell yet which earlier Snow is kept.", "No previous version")
}

func TestMaintenanceGoBackFitsTheDeploymentsCard(t *testing.T) {
	for _, tc := range []struct {
		name, previous, label string
		scale                 float32
	}{
		{name: "usual text", previous: "20261223070000", label: "Go back to Snow of December 23", scale: 1},
		{name: "large text", previous: "20261223070000", label: "Go back to Snow of December 23", scale: 1.5},
		{name: "large text, two builds that day", previous: "20261229064500", label: "Go back to Snow of December 29 at 06:45", scale: 1.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, sys, file := rollbackFixture(t, false, false)
			file.Store(strings.Replace(snowRollbackFile(false), "20261228070000", tc.previous, 1))
			setRollbackHistory(sys, "forky", tc.previous, "trixie")
			sys.applyDeployments(sys.readDeployments(t.Context()))

			shell := frostui.Shell{Dialogs: f.env.Dialogs}
			var naturalWidth, lineHeight float32
			tt := ui.NewTesterWith(func() {
				frostui.Adapt()
				shell.View(frostui.Frame{Content: func() {
					line := ui.ShapeText(tc.label, s.FontSize(frostui.TextSize(13.5)), 0)
					naturalWidth, lineHeight = line.Width, line.Height
					ui.Dynamic(func() { f.env.Version(); f.page.View(nil) })
				}})
			}, 1280, 800, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			defer tt.Close()
			button, ok := tt.AccessByRole(ui.RoleButton, tc.label)
			heading, found := tt.Find("Deployments")
			bounds := button.Bounds
			if !ok || !found || button.Offscreen || bounds.W < button.UnclippedBounds.W-0.5 ||
				bounds.H < button.UnclippedBounds.H-0.5 || bounds.X != heading.X || bounds.W > heading.W+0.5 {
				t.Fatalf("button does not fit in the Deployments card: %+v, heading at %v", button, heading)
			}
			// If even the overall button is narrower than the unwrapped text,
			// its label must have height for a second line, not an ellipsis.
			if button.Bounds.W < naturalWidth && button.Bounds.H < 2*lineHeight {
				t.Fatalf("button clips its label: %v for text %.1f wide and %.1f high", button.Bounds, naturalWidth, lineHeight)
			}
			ovHasNot(t, tt, "bbbbbbbbbbbb")
			snapshot(t, tt, fmt.Sprintf("go-back-button-%s", tc.name))

			f.click(tt, tc.label)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
			tt.Frame()
			body, bodyOK := tt.Find("You’ll need to restart to start the previous Snow (trixie).\n\n" +
				"Features turned on since then may need to be turned on again. Features removed since then may come back.")
			digest, digestOK := tt.Find("sha256:bbbbbbbbbbbb...")
			if !tt.HasExactText(tc.label+"?") || !bodyOK || !digestOK || digest.Y < body.Y+body.H {
				t.Fatalf("expected the matching question with a digest below its explanation: %q", tt.Texts())
			}
			snapshot(t, tt, fmt.Sprintf("go-back-question-%s", tc.name))
			f.click(tt, "Cancel")
		})
	}
}

func setRollbackHistory(sys *System, runningSuite, version string, suites ...string) {
	readFile := sys.readFile
	sys.readFile = func(path string) ([]byte, error) {
		if path == "/usr/lib/os-release" {
			return []byte("IMAGE_VERSION=20261229070000\nVERSION_CODENAME=" + runningSuite + "\n"), nil
		}
		return readFile(path)
	}
	root := fstest.MapFS{}
	for i, suite := range suites {
		name := fmt.Sprintf("var/lib/snosi-package-history/%010d.20261228T080000Z.snow.%s.%s.packages.txt", i+1, suite, version)
		root[name] = &fstest.MapFile{}
	}
	sys.notesRoot = root
}

func TestMaintenanceGoBackOnlyNamesARecordedSuiteChange(t *testing.T) {
	for _, tc := range []struct {
		name, running, version, want string
		recorded                     []string
	}{
		{name: "to trixie", running: "forky", version: "20261228070000", recorded: []string{"trixie", "trixie"}, want: "trixie"},
		{name: "to forky", running: "trixie", version: "20261228070000", recorded: []string{"forky"}, want: "forky"},
		{name: "same suite", running: "trixie", version: "20261228070000", recorded: []string{"trixie"}},
		{name: "missing previous", running: "forky"},
		{name: "same minute, different build", running: "forky", version: "20261228070001", recorded: []string{"trixie"}},
		{name: "conflicting records", running: "forky", version: "20261228070000", recorded: []string{"trixie", "forky"}},
		{name: "unknown running suite", version: "20261228070000", recorded: []string{"trixie"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, sys, _ := rollbackFixture(t, false, true)
			setRollbackHistory(sys, tc.running, tc.version, tc.recorded...)
			tt := f.tester()
			defer tt.Close()
			f.click(tt, backButton)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
			tt.Frame()

			restart := "You’ll need to restart to start the previous Snow"
			if tc.want != "" {
				restart += " (" + tc.want + ")"
			}
			ovHas(t, tt, restart+".", "Features turned on since then may need to be turned on again.",
				"Features removed since then may come back.", "Dry run: no password is asked and nothing changes.")
			f.click(tt, "Cancel")
		})
	}
}

func TestMaintenanceGoBackRequiresEachSourceAndKeepsTheGuide(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*System, *atomic.Value)
	}{
		{name: "no record", change: func(_ *System, file *atomic.Value) { file.Store("") }},
		{name: "empty previous", change: func(_ *System, file *atomic.Value) {
			file.Store(strings.NewReplacer("previous=present", "previous=none", "previous_version=20261228070000", "previous_version=", previousSnowDigest, "").Replace(snowRollbackFile(false)))
		}},
		{name: "no listening socket", change: func(s *System, _ *atomic.Value) {
			s.bootcRollbackAvailable = func() bool { return false }
		}},
		{name: "snapshot from another running image", change: func(_ *System, file *atomic.Value) {
			file.Store(strings.Replace(snowRollbackFile(false), "booted_version=20261229070000", "booted_version=20261228070000", 1))
		}},
		{name: "slot holds a newer Snow after going back", change: func(_ *System, file *atomic.Value) {
			file.Store(strings.Replace(snowRollbackFile(false), "previous_version=20261228070000", "previous_version=20261230070000", 1))
		}},
		{name: "same build date with a different digest", change: func(_ *System, file *atomic.Value) {
			file.Store(strings.Replace(snowRollbackFile(false), "previous_version=20261228070000", "previous_version=20261229070000", 1))
		}},
		{name: "running build date is invalid", change: func(s *System, file *atomic.Value) {
			const invalid = "20261329070000"
			file.Store(strings.Replace(snowRollbackFile(false), "booted_version=20261229070000", "booted_version="+invalid, 1))
			read := s.readFile
			s.readFile = func(path string) ([]byte, error) {
				if path == "/usr/lib/os-release" {
					return []byte("IMAGE_VERSION=" + invalid + "\n"), nil
				}
				return read(path)
			}
		}},
		{name: "bad target digest", change: func(_ *System, file *atomic.Value) {
			file.Store(strings.Replace(snowRollbackFile(false), previousSnowDigest, "bad", 1))
		}},
		{name: "same digest in two slots", change: func(_ *System, file *atomic.Value) {
			file.Store(strings.Replace(snowRollbackFile(false), previousSnowDigest, runningSnowDigest, 1))
		}},
		{name: "current version unreadable", change: func(s *System, _ *atomic.Value) {
			read := s.readFile
			s.readFile = func(path string) ([]byte, error) {
				if path == "/usr/lib/os-release" {
					return nil, os.ErrPermission
				}
				return read(path)
			}
		}},
		{name: "live boot order contradicts record", change: func(s *System, _ *atomic.Value) {
			s.bootcBooted = func() bool { return true }
			s.bootcStatus = func(context.Context) (*bootc.Status, error) {
				return &bootc.Status{Status: bootc.StatusInfo{
					Booted:         &bootc.Deployment{Image: &bootc.ImageStatus{ImageDigest: runningSnowDigest, Version: "20261229070000"}},
					Rollback:       &bootc.Deployment{Image: &bootc.ImageStatus{ImageDigest: previousSnowDigest, Version: "20261228070000"}},
					RollbackQueued: true,
				}}, nil
			}
		}},
		{name: "newer waiting update contradicts snapshot", change: func(s *System, _ *atomic.Value) {
			s.sysupdateStatus = func() sysupdate.Status {
				return sysupdate.Status{Staged: &sysupdate.StagedUpdate{Digest: waitingSnowDigest, StagedAt: "2026-12-30T02:10:00Z"}}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, sys, file := rollbackFixture(t, false, false)
			tc.change(sys, file)
			sys.applyDeployments(sys.readDeployments(context.Background()))
			tt := f.tester()
			defer tt.Close()
			hasOffer := slices.ContainsFunc(tt.Texts(), func(text string) bool { return strings.HasPrefix(text, "Go back to ") })
			if hasOffer || !tt.HasText(pageview.RollbackGuideLabel) {
				t.Fatalf("should show the guide but not a button: %q", tt.Texts())
			}
		})
	}
}

func TestMaintenanceGoBackReturnsWhenTheUpdaterFinishes(t *testing.T) {
	const available = "You can go back to Snow of December 28"
	f, sys, _ := rollbackFixture(t, false, false)
	sys.windowCtx = t.Context()
	var running atomic.Bool
	sys.stagerRunning = func() (bool, error) { return running.Load(), nil }
	tt := f.tester()
	defer tt.Close()
	overview := offerOverviewUI(t, f)
	defer overview.Close()
	ovHas(t, overview, available)

	running.Store(true) // The lock was taken after the button was drawn.
	f.click(tt, backButton)
	f.loop.RunUntil(t, func() bool { return !f.m.rollback.pending })
	if toasts := f.env.TakeToasts(); len(toasts) != 1 || !strings.Contains(toasts[0].Title, "update") {
		t.Fatalf("expected a message about the running update, got %+v", toasts)
	}
	if f.env.Dialogs.Showing() || f.env.Jobs.Busy() {
		t.Fatal("showed a confirmation or queued a rollback during the update")
	}
	f.loop.RunUntil(t, func() bool { return sys.imageRunning })
	overview.Frame()
	ovHas(t, overview, "Snow Manager can't tell yet which earlier Snow is kept.")
	ovHasNot(t, overview, available)
	tt.Frame()
	if tt.HasText(backButton) {
		t.Fatal("offered rollback during the observed update")
	}
	running.Store(false)
	f.loop.RunUntil(t, func() bool { return !sys.imageRunning })
	overview.Frame()
	ovHas(t, overview, available)
	f.click(tt, backButton)
	f.loop.RunUntil(t, f.env.Dialogs.Showing)
	f.click(tt, "Cancel")
}

func TestMaintenanceGoBackCancelReturnsKeyboardFocus(t *testing.T) {
	for _, method := range []string{"Escape", "Cancel button"} {
		t.Run(method, func(t *testing.T) {
			f, _, _ := rollbackFixture(t, false, false)
			tt := f.tester()
			defer tt.Close()
			for range 20 {
				tt.Key(0, ui.KeyTab)
				if tt.Focused(backButton) {
					break
				}
			}
			wantBusyButtonFocus(t, tt, backButton, false)
			tt.Key(0, ui.KeyEnter)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
			tt.Frame()
			// Redraw the page while the dialog has focus.
			f.env.Changed()
			tt.Frame()
			if method == "Escape" {
				tt.Key(0, ui.KeyEscape)
			} else {
				f.click(tt, "Cancel")
			}
			if f.env.Dialogs.Showing() || f.env.Jobs.Busy() {
				t.Fatal("cancel must close the dialog without queuing a job")
			}
			wantBusyButtonFocus(t, tt, backButton, false)
			tt.Key(0, ui.KeyTab)
			f.env.Changed()
			tt.Frame()
			if !tt.Focused(pageview.RollbackGuideLabel) {
				t.Fatal("a later redraw must not take focus back from the guide")
			}
		})
	}
}

func TestMaintenanceGoBackWarnsThenSendsOneCallAndHidesOldStage(t *testing.T) {
	f, sys, _ := rollbackFixture(t, true, false)
	root := t.TempDir()
	f.env.UpdateAttempts = attemptStore(root)
	finish := f.env.UpdateAttempts.Begin(updateattempt.Image, updateattempt.Receipt{Booted: "20261229070000"})
	finish(true, false) // The previous update request lost its reply.
	tt := f.tester()
	defer tt.Close()
	called := make(chan [2]string, 2)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	f.m.rollback.run = func(ctx context.Context, target, staged string) (bootc.RollbackResult, error) {
		called <- [2]string{target, staged}
		select {
		case <-release:
			return bootc.RollbackResult{Changed: true}, nil
		case <-ctx.Done():
			return bootc.RollbackResult{}, ctx.Err()
		}
	}
	ovHas(t, tt, "You can go back to Snow of December 28")
	if !sys.Source().Status().Restart {
		t.Fatal("fixture did not start with a waiting update")
	}
	f.click(tt, backButton)
	f.m.askRollback(f.m.currentRollback()) // Same activation before the first probe returns.
	f.loop.RunUntil(t, f.env.Dialogs.Showing)
	tt.Frame()
	if !tt.HasExactText(backButton+"?") || !tt.HasExactText("An administrator password is needed.") ||
		!tt.HasExactText("sha256:bbbbbbbbbbbb...") ||
		!tt.HasText("You’ll need to restart to start the previous Snow. The system update waiting to install will be lost.") || len(called) != 0 {
		t.Fatalf("wrong confirmation or service called before consent: %q", tt.Texts())
	}
	f.click(tt, "Go back")
	f.loop.RunUntil(t, func() bool { return len(called) != 0 })
	if got := <-called; got != [2]string{previousSnowDigest, waitingSnowDigest} {
		t.Fatalf("call selected %v", got)
	}
	f.m.askRollback(f.m.currentRollback()) // While authorization or command runs.
	f.env.Jobs.Enqueue(&frostui.Job{Title: "Must be dropped"})
	stopWhileHeld(t, f.env, snowRollbackJobTitle, func(cond func() bool) { f.loop.RunUntil(t, cond) })
	unblock()
	f.settle()
	f.loop.RunUntil(t, func() bool { return !sys.checking })
	f.m.askRollback(f.m.currentRollback())
	tt.Frame()
	if len(called) != 0 || f.env.Dialogs.Showing() || tt.HasText(backButton) || !tt.HasText(snowRollbackDone) {
		t.Fatalf("rollback offered again or missing result: %q", tt.Texts())
	}
	ovHas(t, tt, pageview.RollbackGuideLabel)
	ovHasNot(t, tt, "You can go back to")
	if sys.Source().Status().Restart || sys.Info().Staged.Present || sys.deps.outcome == string(sysupdate.OutcomeStaged) {
		t.Fatalf("old stage survived a confirmed discard and readback: %+v", sys.deps)
	}
	assertReceipt(t, root, updateattempt.Image, true)
}

func rollbackStoreAt(root, bootID string) *sysupdate.RollbackStore {
	return sysupdate.NewRollbackStore(func(string) string { return root }, func(string) ([]byte, error) {
		return []byte(bootID + "\n"), nil
	})
}

const rollbackTestBoot = "13579bdf-0246-acea-1357-02468ace9bdf"

func TestMaintenanceGoBackRemembersConfirmedReturnAcrossReopen(t *testing.T) {
	const available = "You can go back to Snow of December 28"
	const unknown = "Snow Manager can't tell yet which earlier Snow is kept."
	for _, tc := range []struct {
		name    string
		waiting bool
		changed bool
	}{
		{name: "discarded waiting update", waiting: true, changed: true},
		{name: "already selected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			f, sys, _ := rollbackFixture(t, tc.waiting, false)
			sys.rollbackStore = rollbackStoreAt(root, rollbackTestBoot)
			f.m.rollback.run = func(context.Context, string, string) (bootc.RollbackResult, error) {
				return bootc.RollbackResult{Changed: tc.changed}, nil
			}
			tt := f.tester()
			defer tt.Close()
			overview := offerOverviewUI(t, f)
			defer overview.Close()
			ovHas(t, overview, available)
			ovHasNot(t, overview, unknown)
			f.click(tt, backButton)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
			f.click(tt, "Go back")
			f.settle()
			f.loop.RunUntil(t, func() bool { return !sys.checking })
			overview.Frame()
			ovHas(t, overview, "Running now", "20261229070000", "Ready for restart", "20261228070000")
			ovHasNot(t, overview, available, unknown)

			// Reopen with no in-memory result and exactly the same root-owned
			// snapshots; neither file learns about RollBack on root-only bootc.
			reopened, next, _ := rollbackFixture(t, tc.waiting, false)
			next.rollbackStore = rollbackStoreAt(root, rollbackTestBoot)
			if tc.waiting {
				reopened.env.UpdateAttempts = attemptStore(root)
				reopened.env.UpdateAttempts.Begin(updateattempt.Image, updateattempt.Receipt{Booted: "20261229070000"})(true, false)
			}
			next.windowCtx = t.Context()
			next.observeImage(t.Context())
			reopened.loop.RunUntil(t, func() bool { return !next.checking })
			maint := reopened.tester()
			defer maint.Close()
			ovHas(t, maint, snowRollbackDone, pageview.RollbackGuideLabel, "Ready for restart", "20261228070000")
			ovHasNot(t, maint, backButton, "You can go back to", "20261230070000")
			reopenedOverview := offerOverviewUI(t, reopened)
			defer reopenedOverview.Close()
			ovHas(t, reopenedOverview, "Running now", "20261229070000", "Ready for restart", "20261228070000")
			ovHasNot(t, reopenedOverview, available, unknown)
			features := &ovSource{id: SourceFeatures, title: "Features", st: SourceStatus{Available: true, Err: "features check failed"}}
			updates := newUpdatesPage(reopened.env, func() []UpdateSource { return []UpdateSource{next.Source(), features} })
			updatesUI := ui.NewTester(pageView(reopened.env, updates), 1360, 900)
			defer updatesUI.Close()
			ovHas(t, updatesUI, snowRollbackDone, "Restart to finish · could not check Features")
			ovHasNot(t, updatesUI, "Update 20261230070000 ready — restart to apply", "could not check System image", "not checked yet: System image")
			if next.Source().Status().Restart || next.Info().Staged.Present {
				t.Fatal("a reopened app reported an update waiting to apply")
			}
			if tc.waiting {
				assertReceipt(t, root, updateattempt.Image, true)
			}

			// An explicit check failure still shows even when the return is queued.
			record := next.sysupdateStatus
			next.sysupdateStatus = func() sysupdate.Status { return *sysRecord(sysRecFailed) }
			next.loadDeployments()
			reopened.loop.RunUntil(t, func() bool { return !next.checking })
			updatesUI.Frame()
			ovHas(t, updatesUI, "could not check System image, Features", "Update check failed. It didn't prepare an update.")
			next.sysupdateStatus = record

			// A newer complete observation can see an external undo on this boot.
			future := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
			file := strings.Replace(snowRollbackFile(false), "2026-12-30T02:01:10Z", future.Format(time.RFC3339), 1)
			read := next.readFile
			next.readFile = func(path string) ([]byte, error) {
				if path == sysupdate.DeploymentsPath {
					return []byte(file), nil
				}
				return read(path)
			}
			next.loadDeployments()
			reopened.loop.RunUntil(t, func() bool { return !next.checking })
			maint.Frame()
			reopenedOverview.Frame()
			ovHas(t, maint, "nothing yet")
			ovHas(t, reopenedOverview, "Ready for restart: nothing yet")
			ovHasNot(t, maint, snowRollbackDone)
			next.readFile = read

			// A different kernel boot ID makes the same local file irrelevant.
			next.rollbackStore = rollbackStoreAt(root, "23579bdf-0246-acea-1357-02468ace9bdf")
			next.loadDeployments()
			reopened.loop.RunUntil(t, func() bool { return !next.checking })
			maint.Frame()
			ovHas(t, maint, backButton)
			ovHasNot(t, maint, snowRollbackDone)
			if got := next.Source().Status().Restart; got != tc.waiting {
				t.Fatalf("on another boot, update restart = %v, want %v", got, tc.waiting)
			}
		})
	}
}

func TestMaintenanceGoBackWriteFailureKeepsConfirmedResult(t *testing.T) {
	f, sys, _ := rollbackFixture(t, true, false)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "chairlift"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sys.rollbackStore = rollbackStoreAt(root, rollbackTestBoot)
	f.m.rollback.run = func(context.Context, string, string) (bootc.RollbackResult, error) {
		return bootc.RollbackResult{Changed: true}, nil
	}
	tt := f.tester()
	defer tt.Close()
	f.click(tt, backButton)
	f.loop.RunUntil(t, f.env.Dialogs.Showing)
	f.click(tt, "Go back")
	f.settle()
	f.loop.RunUntil(t, func() bool { return !sys.checking })
	tt.Frame()
	ovHas(t, tt, snowRollbackDone)
	ovHasNot(t, tt, backButton)
	if sys.Source().Status().Restart || sys.Info().Staged.Present {
		t.Fatal("write failure brought back the discarded stage")
	}
}

func TestGoBackReplyKeepsBothPagesInAgreement(t *testing.T) {
	const (
		offerNote = "You can go back to Snow of December 28"
		checkNote = "You can go back to Snow of December 27"
		unknown   = "Snow Manager can't tell yet which earlier Snow is kept."
	)
	for _, tc := range []struct {
		name, message string
		dryRun        bool
		outcome       error
		calls         int32
		stillOffered  bool
		competingDate bool
	}{
		{name: "rehearsal", dryRun: true, message: "Dry run: Snow stays as it is.", stillOffered: true},
		{name: "password canceled", calls: 1, outcome: bootc.ErrRollbackDenied,
			message: "Administrator permission was not given; nothing was changed.", stillOffered: true},
		{name: "password window unavailable", calls: 1, outcome: bootc.ErrRollbackNoPassword,
			message: "An administrator password window could not open; nothing was changed.", stillOffered: true},
		{name: "busy reply", calls: 1, outcome: bootc.ErrRollbackBusy,
			message: "A system update or another image change is running. Try again when it finishes.", stillOffered: true},
		{name: "result unknown", calls: 1, outcome: bootc.ErrRollbackUnknown, message: snowRollbackUnknown},
		{name: "state changed", calls: 1, outcome: bootc.ErrRollbackStateChange, competingDate: true,
			message: "The selected Snow or waiting update could not be checked; this request changed nothing."},
		{name: "service unavailable", calls: 1, outcome: bootc.ErrRollbackUnavailable, competingDate: true,
			message: "The service for going back is unavailable; nothing was changed."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, sys, _ := rollbackFixture(t, false, tc.dryRun)
			if tc.competingDate {
				addCompetingRollbackDate(t, sys)
			}
			root := t.TempDir()
			sys.rollbackStore = rollbackStoreAt(root, rollbackTestBoot)
			tt := f.tester()
			defer tt.Close()
			overview := offerOverviewUI(t, f)
			defer overview.Close()
			ovHas(t, overview, offerNote)
			ovHasNot(t, overview, checkNote, unknown)
			var calls atomic.Int32
			got := make(chan [2]string, 1)
			f.m.rollback.run = func(_ context.Context, target, staged string) (bootc.RollbackResult, error) {
				calls.Add(1)
				got <- [2]string{target, staged}
				return bootc.RollbackResult{}, tc.outcome
			}
			f.click(tt, backButton)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
			if tt.HasText("The system update waiting to install will be lost.") {
				t.Fatal("no update was waiting")
			}
			f.click(tt, "Cancel")
			if f.env.Jobs.Busy() || calls.Load() != 0 {
				t.Fatal("the first confirmation was canceled")
			}
			f.click(tt, backButton)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
			f.click(tt, "Go back")
			f.settle()
			f.loop.RunUntil(t, func() bool { return !sys.checking })
			tt.Frame()
			if calls.Load() != tc.calls || tt.HasText(backButton) != tc.stillOffered {
				t.Fatalf("calls=%d, page=%q", calls.Load(), tt.Texts())
			}
			overview.Frame()
			switch {
			case tc.stillOffered:
				ovHas(t, overview, offerNote)
				ovHasNot(t, overview, checkNote, unknown)
			case tc.competingDate:
				ovHas(t, overview, checkNote)
				ovHas(t, tt, checkNote)
				ovHasNot(t, overview, offerNote)
				ovHasNot(t, tt, offerNote)
			default:
				ovHas(t, overview, unknown)
				ovHas(t, tt, unknown)
				ovHasNot(t, overview, offerNote)
			}
			if tc.calls > 0 {
				if req := <-got; req != [2]string{previousSnowDigest, ""} {
					t.Fatalf("request = %v", req)
				}
			}
			if tc.outcome == bootc.ErrRollbackUnknown {
				if jobs := f.env.Jobs.History(); len(jobs) != 1 || jobs[0].State != frostui.JobCanceled || !tt.HasText(snowRollbackUnknown) {
					t.Fatalf("unknown reported as a mutation outcome: %+v, page=%q", jobs, tt.Texts())
				}
			}
			if _, err := os.Stat(filepath.Join(root, "chairlift")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("no confirmed rollback, but the state directory was touched: %v", err)
			}
			if toasts := f.env.TakeToasts(); len(toasts) != 1 || toasts[0].Title != tc.message || toasts[0].Type != "info" {
				t.Fatalf("toasts=%+v want neutral message %q", toasts, tc.message)
			}
		})
	}
}

func TestMaintenanceGoBackPasswordRefusalReturnsKeyboardFocus(t *testing.T) {
	for _, focusFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("window focus first=%v", focusFirst), func(t *testing.T) {
			f, _, _ := rollbackFixture(t, false, false)
			tt := f.tester()
			defer tt.Close()
			started, refuse := make(chan struct{}), make(chan struct{})
			finish := sync.OnceFunc(func() { close(refuse) })
			defer finish()
			f.m.rollback.run = func(context.Context, string, string) (bootc.RollbackResult, error) {
				close(started)
				<-refuse
				return bootc.RollbackResult{}, bootc.ErrRollbackDenied
			}
			f.click(tt, backButton)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
			f.click(tt, "Go back")
			f.loop.RunUntil(t, func() bool {
				select {
				case <-started:
					return true
				default:
					return false
				}
			})
			tt.SetFocused(false) // The administrator prompt owns window focus.
			f.env.Changed()
			tt.Frame()
			if focusFirst {
				tt.SetFocused(true)
			}
			finish()
			f.settle()
			tt.Frame()
			if !focusFirst {
				tt.SetFocused(true)
			}
			wantBusyButtonFocus(t, tt, backButton, false)
			tt.Key(0, ui.KeySpace)
			f.loop.RunUntil(t, f.env.Dialogs.Showing)
		})
	}
}

func TestMaintenanceGoBackRechecksConsentAfterTheDialog(t *testing.T) {
	f, sys, file := rollbackFixture(t, false, false)
	tt := f.tester()
	defer tt.Close()
	var calls atomic.Int32
	f.m.rollback.run = func(context.Context, string, string) (bootc.RollbackResult, error) {
		calls.Add(1)
		return bootc.RollbackResult{Changed: true}, nil
	}
	f.click(tt, backButton)
	f.loop.RunUntil(t, f.env.Dialogs.Showing)
	file.Store(snowRollbackFile(true)) // New pending update that wasn't in the confirmation.
	f.click(tt, "Go back")
	f.settle()
	f.loop.RunUntil(t, func() bool { return !sys.checking })
	if calls.Load() != 0 {
		t.Fatal("asked for administrator permission after the waiting update changed")
	}
}

func TestRollbackReceiptDoesNotHideANewStage(t *testing.T) {
	_, sys, _ := rollbackFixture(t, true, false)
	old := sys.deps.record
	root := t.TempDir()
	if err := rollbackStoreAt(root, rollbackTestBoot).Save(sysupdate.ConfirmedRollback{Discarded: &old}); err != nil {
		t.Fatal(err)
	}
	sys.rollbackStore = rollbackStoreAt(root, rollbackTestBoot)
	sys.applyDeployments(sys.readDeploymentsAfterRollback(t.Context()))
	if sys.Info().Staged.Present {
		t.Fatal("unchanged staged evidence stayed visible")
	}
	fresh := *old.Staged
	fresh.StagedAt = "2026-12-30T03:12:59Z" // The same digest can be staged again.
	sys.sysupdateStatus = func() sysupdate.Status { return sysupdate.Status{Check: old.Check, Staged: &fresh} }
	sys.applyDeployments(sys.readDeploymentsAfterRollback(t.Context()))
	if !sys.Info().Staged.Present {
		t.Fatal("discard receipt hid a newly staged update")
	}
}

func TestMaintenanceGoBackWarnsAboutTheDownloadWithoutSayingItIsReady(t *testing.T) {
	f, sys, _ := rollbackFixture(t, true, false)
	sys.bootcBooted = func() bool { return true }
	sys.bootcStatus = func(context.Context) (*bootc.Status, error) {
		staged := sysDeployment("20261230070000", waitingSnowDigest, false)
		staged.DownloadOnly = true
		return &bootc.Status{Status: bootc.StatusInfo{
			Booted:   sysDeployment("20261229070000", runningSnowDigest, false),
			Rollback: sysDeployment("20261228070000", previousSnowDigest, false),
			Staged:   staged,
		}}, nil
	}
	sys.applyDeployments(sys.readDeployments(t.Context()))
	called := make(chan [2]string, 1)
	f.m.rollback.run = func(_ context.Context, target, staged string) (bootc.RollbackResult, error) {
		called <- [2]string{target, staged}
		return bootc.RollbackResult{Changed: true}, nil
	}
	tt := f.tester()
	defer tt.Close()
	f.click(tt, backButton)
	f.loop.RunUntil(t, f.env.Dialogs.Showing)
	tt.Frame()
	ovHas(t, tt, "The downloaded system update will be lost.")
	ovHasNot(t, tt, "waiting to install will be lost")
	f.click(tt, "Go back")
	f.loop.RunUntil(t, func() bool { return !f.m.rollback.pending })
	select {
	case got := <-called:
		if got != [2]string{previousSnowDigest, waitingSnowDigest} {
			t.Errorf("rollback called with %v, want exact confirmed digests", got)
		}
	default:
		t.Fatal("confirmed rollback was not sent")
	}
}

func TestReadyForRestartShowsTheNextSnowOnBothPages(t *testing.T) {
	const (
		running  = "20261229070000"
		previous = "20261228070000"
		waiting  = "20261230070000"
	)
	for _, tc := range []struct {
		name, previousVersion, want string
		queued, staged, locked      bool
	}{
		{name: "no restart pending", previousVersion: previous, want: "nothing yet"},
		{name: "ordinary stage", previousVersion: previous, staged: true, want: waiting},
		{name: "queued return", previousVersion: previous, queued: true, want: previous},
		{name: "unknown previous version even with digest", queued: true, want: "unknown version"},
		{name: "queued return and download only", previousVersion: previous, queued: true, staged: true, locked: true, want: previous},
		{name: "applicable stage supersedes return", previousVersion: previous, queued: true, staged: true, want: waiting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, live := range []bool{true, false} {
				label := "snow snapshot"
				if live {
					label = "live bootc"
				}
				t.Run(label, func(t *testing.T) {
					// Include stale stage evidence while testing the queued cases.
					f, sys, file := rollbackFixture(t, tc.staged || tc.queued, false)
					if tc.queued {
						check := *sys.deps.record.Check
						stage := *sys.deps.record.Staged
						check.CheckedAt, stage.StagedAt = "2026-12-30T02:01:00Z", "2026-12-30T02:01:00Z"
						sys.sysupdateStatus = func() sysupdate.Status { return sysupdate.Status{Check: &check, Staged: &stage} }
					}
					file.Store(strings.NewReplacer("previous_version="+previous, "previous_version="+tc.previousVersion,
						"rollback_queued=false", fmt.Sprintf("rollback_queued=%t", tc.queued),
						"staged_locked=false", fmt.Sprintf("staged_locked=%t", tc.locked)).Replace(snowRollbackFile(tc.staged)))
					if live {
						sys.bootcBooted = func() bool { return true }
						sys.bootcStatus = func(context.Context) (*bootc.Status, error) {
							status := bootc.StatusInfo{
								Booted:         sysDeployment(running, runningSnowDigest, false),
								Rollback:       sysDeployment(tc.previousVersion, previousSnowDigest, false),
								RollbackQueued: tc.queued,
							}
							if tc.staged {
								status.Staged = sysDeployment(waiting, waitingSnowDigest, false)
								status.Staged.DownloadOnly = tc.locked
							}
							return &bootc.Status{Status: status}, nil
						}
					}
					sys.applyDeployments(sys.readDeploymentsAfterRollback(t.Context()))
					maint := f.tester()
					defer maint.Close()
					overview := offerOverviewUI(t, f)
					defer overview.Close()
					ovHas(t, maint, "Ready for restart", tc.want)
					ovHas(t, overview, "Ready for restart: "+tc.want)
					if tc.queued && (!tc.staged || tc.locked) {
						ovHas(t, maint, snowRollbackDone)
						ovHasNot(t, maint, waiting, "nothing yet", "You can go back to")
						ovHasNot(t, overview, "You can go back to", waiting)
						if got := sys.Source().Status(); got.Restart || !got.RollbackQueued {
							t.Fatalf("queued return presented as an update: %+v", got)
						}
					}
				})
			}
		})
	}
}

func TestQueuedSnapshotDoesNotHideNewerStageEvidence(t *testing.T) {
	f, sys, file := rollbackFixture(t, false, false)
	file.Store(strings.Replace(snowRollbackFile(false), "rollback_queued=false", "rollback_queued=true", 1))
	// The snapshot writer can fail independently of the later successful stage.
	sys.sysupdateStatus = func() sysupdate.Status {
		return sysupdate.Status{Check: &sysupdate.UpdateCheck{
			Outcome: sysupdate.OutcomeStaged, RemoteVersion: "20261230070000", CheckedAt: "2026-12-30T02:03:00Z",
		}}
	}
	sys.applyDeployments(sys.readDeploymentsAfterRollback(t.Context()))
	maint := f.tester()
	defer maint.Close()
	overview := offerOverviewUI(t, f)
	defer overview.Close()
	ovHas(t, maint, "Ready for restart", "20261230070000")
	ovHas(t, overview, "Ready for restart: 20261230070000")
	ovHasNot(t, maint, snowRollbackDone)
}
