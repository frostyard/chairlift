package views

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/updateattempt"
	"github.com/frostyard/chairlift/internal/updex"
)

func attemptStore(root string) *updateattempt.Store {
	return updateattempt.New(func(name string) string {
		if name == "XDG_STATE_HOME" {
			return root
		}
		return ""
	}, false)
}

func imageWindow(t *testing.T, f *sysFake, root string, dryRun bool) (*Store, *sysPosts) {
	t.Helper()
	env, q := sysEnv(t, sysConfig(sysAllGroups...), dryRun)
	env.UpdateAttempts = attemptStore(root)
	store := NewStore(env)
	f.install(store.System)
	store.System.Start(t.Context())
	q.until(t, "the first load", func() bool { return store.System.loaded && !store.System.checking })
	return store, q
}

func TestSystemImageReceiptChecksPresentState(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		outcome sysupdate.CheckOutcome
		staged  bool
		want    bool
	}{
		{name: "interrupted with no record", want: true},
		{name: "failed record leaves work", outcome: sysupdate.OutcomeFailed, want: true},
		{name: "finished while closed and staged", staged: true},
		{name: "finished while closed and booted", version: "20261230173843"},
		{name: "finished while closed and current", outcome: sysupdate.OutcomeCurrent},
		{name: "finished while closed and held", outcome: sysupdate.OutcomeHeldRollback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			attemptStore(root).Begin(updateattempt.Image, updateattempt.Receipt{Booted: "20261105101952"}) // no reply before exit
			fake := newSysFake()
			fake.bootcScript = true // real Snow may need root for bootc status
			if tc.version != "" {
				fake.files[sysOSReleasePath] = strings.ReplaceAll(sysOSRelease, "20261105101952", tc.version)
			}
			if tc.outcome != "" {
				fake.suStatus.Check = &sysupdate.UpdateCheck{Outcome: tc.outcome, CheckedAt: time.Now().Format(time.RFC3339)}
			}
			if tc.staged {
				fake.suStatus.Staged = &sysupdate.StagedUpdate{Version: "20261230173843"}
			}
			store, q := imageWindow(t, fake, root, false)
			tt := ui.NewTester(pageView(store.Env, store.Page(navigation.Updates)), 1128, 800)
			assertReceiptText(t, tt, imageReceiptNote, tc.want)
			if b, ok := tt.AccessByRole(ui.RoleButton, "Check and download"); !ok || b.Disabled {
				t.Fatalf("Check and download = %+v, %v; want the existing action", b, ok)
			}
			assertReceipt(t, root, updateattempt.Image, tc.want)
			if !tc.want {
				return
			}
			fake.mu.Lock()
			fake.suStatus.Staged = &sysupdate.StagedUpdate{Version: "20261230173843"}
			fake.mu.Unlock()
			store.System.RefreshImageOnFocus()
			q.until(t, "external completion read", func() bool { return !store.System.checking })
			assertReceiptText(t, tt, imageReceiptNote, false)
			assertReceipt(t, root, updateattempt.Image, false)
			if _, calls := fake.counts(); calls != 0 {
				t.Fatalf("readback made %d image requests", calls)
			}
		})
	}
}

func TestSystemImageReceiptRecordsOnlyUnansweredLiveRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		dry  bool
		want bool
	}{
		{name: "lost connection", err: &bootc.StageServiceError{Message: "connection lost", Unconfirmed: true}, want: true},
		{name: "password refused", err: bootc.ErrStageNotPermitted},
		{name: "legacy password canceled", err: &bootc.Error{Message: "canceled", Err: context.Canceled}},
		{name: "dry run", dry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			fake := newSysFake()
			fake.bootcScript, fake.dryRun, fake.stageErr = true, tc.dry, tc.err
			store, q := imageWindow(t, fake, root, tc.dry)
			stage := store.System.bootcStage
			found := make(chan bool, 1)
			store.System.bootcStage = func(ctx context.Context, ch chan<- bootc.ProgressEvent) (bootc.StageResult, error) {
				found <- !attemptStore(root).Read(updateattempt.Image).Started.IsZero()
				return stage(ctx, ch)
			}
			sysRunJobs(t, store.Env, q, store.System.Source().Jobs(imageItemKey))
			if live := <-found; live == tc.dry {
				t.Fatalf("receipt at invocation = %v, dry run = %v", live, tc.dry)
			}
			assertReceipt(t, root, updateattempt.Image, tc.want)
			if tc.dry {
				assertNoReceiptDirectory(t, root)
			}
			if _, calls := fake.counts(); calls != 1 {
				t.Fatalf("got %d invocations, want one", calls)
			}
		})
	}
}

func TestFeatureReceiptSurvivesRestartUntilTheRequestedVersionsArrive(t *testing.T) {
	root := t.TempDir()
	fake := &fakeUpdex{features: snowFeatures(), checks: snowChecks(), updateErr: &updex.OutcomeUnknownError{Err: context.Canceled}}
	h := newFeaturesHarness(t, enabledFeatures(), false, fake)
	h.env.UpdateAttempts = attemptStore(root)
	h.start(t)
	h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
	h.f.UpdateAll()
	h.ui.RunUntil(t, func() bool {
		return !h.env.Jobs.Busy() && !h.f.loading && !h.f.checking
	})
	assertReceipt(t, root, updateattempt.Features, true)

	open := func() *featuresHarness {
		h := newFeaturesHarness(t, enabledFeatures(), false, fake)
		h.env.UpdateAttempts = attemptStore(root)
		h.start(t)
		h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
		return h
	}
	h = open()
	tt := ui.NewTester(h.view, 1128, 1000)
	assertReceiptText(t, tt, featureReceiptNote, true)
	if _, ok := tt.AccessByRole(ui.RoleButton, "Update features"); !ok {
		t.Fatal("the notice has no retry control")
	}
	// An external run linked the requested version; a still newer offer
	// must remain available without a claim about the old request.
	fake.set(func(f *fakeUpdex) {
		res := &f.checks[0].Results[0]
		res.LinkedVersion, res.NewestVersion = res.NewestVersion, "28.5.3"
	})
	h.f.RefreshUnansweredOnFocus()
	h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
	assertReceiptText(t, tt, featureReceiptNote, false)
	assertReceipt(t, root, updateattempt.Features, false)
	if _, ok := tt.AccessByRole(ui.RoleButton, "Update features"); !ok {
		t.Fatal("reconciling the notice hid a new update")
	}
	// The same evidence at opening should never draw a notice.
	attemptStore(root).Begin(updateattempt.Features, updateattempt.Receipt{
		Targets: []updateattempt.Target{{Feature: "docker", Component: "docker", Version: "28.5.2"}},
	})
	h = open()
	assertReceiptText(t, ui.NewTester(h.view, 1128, 1000), featureReceiptNote, false)
	assertReceipt(t, root, updateattempt.Features, false)
	if n := fake.count("update"); n != 1 {
		t.Fatalf("ran %d updates, want no retry", n)
	}
}

func TestFeatureEnableReceiptFollowsTheExistingRetryControl(t *testing.T) {
	root := t.TempDir()
	attemptStore(root).Begin(updateattempt.Features, updateattempt.Receipt{Enable: "vscode"})
	feat := updex.Feature{Name: "vscode", Description: "Visual Studio Code", Transfers: []string{"vscode"}}
	fake := &fakeUpdex{features: []updex.Feature{feat}}
	h := newFeaturesHarness(t, enabledFeatures(), false, fake)
	h.env.UpdateAttempts = attemptStore(root)
	h.start(t)
	h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
	tt := ui.NewTester(h.view, 1128, 1000)
	assertReceiptText(t, tt, "Snow Manager didn't see the request to turn on Visual Studio Code finish.", true)
	if h.f.notice.switchFor != "vscode" || h.f.notice.update {
		t.Fatal("turning the feature on is the retry when the setting did not survive")
	}
	fake.set(func(f *fakeUpdex) {
		f.features[0].Enabled = true
		f.checks = []updex.FeatureCheck{{Feature: "vscode", Results: []updex.CheckResult{
			{Component: "vscode", NewestVersion: "1", UpdateAvailable: true},
		}}}
	})
	h.f.RefreshUnansweredOnFocus()
	h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
	assertReceiptText(t, tt, featureReceiptNote, true)
	if h.f.notice.switchFor != "" || !h.f.notice.update {
		t.Fatal("Update features is the retry when the setting survived but installation did not")
	}
	fake.set(func(f *fakeUpdex) {
		f.checks[0].Results[0].LinkedVersion = "1"
		f.checks[0].Results[0].UpdateAvailable = false
	})
	h.f.RefreshUnansweredOnFocus()
	h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
	assertReceiptText(t, tt, featureReceiptNote, false)
	assertReceipt(t, root, updateattempt.Features, false)
}

func TestFeatureEnableReceiptRetiredByTurningOffTheSameFeature(t *testing.T) {
	root := t.TempDir()
	fake := &fakeUpdex{
		features: []updex.Feature{
			{Name: "vscode", Description: "Visual Studio Code", Transfers: []string{"vscode"}},
			{Name: "docker", Description: "Docker", Enabled: true},
		},
		checks: []updex.FeatureCheck{{Feature: "vscode", Results: []updex.CheckResult{
			{Component: "vscode", NewestVersion: "1", UpdateAvailable: true},
		}}},
	}
	open := func() *featuresHarness {
		h := newFeaturesHarness(t, enabledFeatures(), false, fake)
		h.env.UpdateAttempts = attemptStore(root)
		h.start(t)
		h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
		return h
	}
	h := open()
	tt := ui.NewTester(h.view, 1128, 1000)
	atInvocation := make(chan updateattempt.Receipt, 1)
	h.f.enable = func(context.Context, string) error {
		atInvocation <- attemptStore(root).Read(updateattempt.Features)
		fake.set(func(f *fakeUpdex) { f.features[0].Enabled = true })
		return &updex.OutcomeUnknownError{Err: context.Canceled}
	}
	h.f.AskToggle("vscode", true)
	tt.Frame()
	if err := tt.Click("Turn on"); err != nil {
		t.Fatal(err)
	}
	h.ui.RunUntil(t, func() bool {
		return !h.env.Jobs.Busy() && attemptStore(root).Read(updateattempt.Features).Enable == "vscode"
	})
	receipt := <-atInvocation
	if receipt.Started.IsZero() || receipt.Enable != "vscode" {
		t.Fatalf("receipt at invocation = %+v, want a Visual Studio Code enable", receipt)
	}
	h.ui.RunUntil(t, func() bool {
		row, ok := h.f.row("vscode")
		return ok && row.On && !h.f.loading && !h.f.checking
	})
	assertReceipt(t, root, updateattempt.Features, true)
	assertReceiptText(t, tt, featureReceiptNote, true)

	turnOff := func(index int, name string) {
		t.Helper()
		h.f.AskToggle(name, false)
		fake.set(func(f *fakeUpdex) { f.features[index].Enabled = false })
		tt.Frame()
		if err := tt.Click("Turn off"); err != nil {
			t.Fatal(err)
		}
		h.ui.RunUntil(t, func() bool {
			row, ok := h.f.row(name)
			return !h.env.Jobs.Busy() && ok && !row.On && !h.f.loading && !h.f.checking && fake.count("disable "+name) == 1
		})
	}
	turnOff(1, "docker")
	assertReceipt(t, root, updateattempt.Features, true)
	turnOff(0, "vscode")
	assertReceipt(t, root, updateattempt.Features, false)
	assertReceiptText(t, tt, featureReceiptNote, false)
	h = open()
	assertReceiptText(t, ui.NewTester(h.view, 1128, 1000),
		"Snow Manager didn't see the request to turn on Visual Studio Code finish.", false)
}

func TestFeatureReceiptRefusalAndDryRunLeaveNoReceipt(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		root := t.TempDir()
		fake := &fakeUpdex{features: snowFeatures(), checks: snowChecks(), updateErr: &updex.NotPermittedError{}, toggleErr: &updex.NotPermittedError{}}
		h := newFeaturesHarness(t, enabledFeatures(), dryRun, fake)
		h.env.UpdateAttempts = attemptStore(root)
		h.start(t)
		h.ui.RunUntil(t, func() bool { return !h.f.loading && !h.f.checking })
		h.f.UpdateAll()
		h.f.toggle("incus", "Incus", true)
		h.ui.RunUntil(t, func() bool {
			return !h.env.Jobs.Busy() && !h.f.loading && !h.f.checking
		})
		assertReceipt(t, root, updateattempt.Features, false)
		if dryRun {
			assertNoReceiptDirectory(t, root)
		}
		if fake.count("enable incus") != 1 || fake.count("update") != 1 {
			t.Fatalf("want one invocation of each worker, got %v", fake.Calls())
		}
	}
}

func assertReceipt(t *testing.T, root string, kind updateattempt.Kind, want bool) {
	t.Helper()
	if got := !attemptStore(root).Read(kind).Started.IsZero(); got != want {
		t.Fatalf("%s receipt exists: %v, want %v", kind, got, want)
	}
}

func assertNoReceiptDirectory(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, "chairlift")); !os.IsNotExist(err) {
		t.Fatalf("rehearsal touched state: stat returned %v", err)
	}
}

func assertReceiptText(t *testing.T, tt *ui.Tester, note string, want bool) {
	t.Helper()
	tt.Frame()
	if got := slices.Contains(tt.Texts(), note); got != want {
		t.Fatalf("notice %q visible: %v, want %v; texts: %v", note, got, want, tt.Texts())
	}
}
