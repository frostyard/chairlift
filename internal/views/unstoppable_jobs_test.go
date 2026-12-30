package views

import (
	"slices"
	"testing"

	"github.com/frostyard/chairlift/internal/updex"
)

// The Homebrew and Flatpak backends run their commands from their own
// contexts, so a stop cannot end a running Homebrew or Flatpak job. These
// tests hold each kind of job while it runs and check what the window and
// the job card's Stop do: the window stays open (Env.RunningUnstoppable,
// which window.Main.CanClose reads), Stop drops the jobs queued after it,
// and the running job's real result still applies when it ends.

// stopWhileHeld checks the job running now: it is title, it holds the
// window, and Stop (Jobs.CancelAll) drops the jobs queued behind it but
// leaves it running. run drains the test's UI loop until cond holds.
func stopWhileHeld(t *testing.T, env *Env, title string, run func(cond func() bool)) {
	t.Helper()
	job := env.RunningUnstoppable()
	if job == nil {
		t.Fatalf("the window could close while %q runs: current job %+v", title, env.Jobs.Current())
	}
	if job.Title != title {
		t.Fatalf("the job holding the window is %q, want %q", job.Title, title)
	}
	if len(env.Jobs.Queued()) == 0 {
		t.Fatal("no job waits behind the running one")
	}
	env.Jobs.CancelAll()
	run(func() bool { return len(env.Jobs.Queued()) == 0 })
	if env.RunningUnstoppable() != job {
		t.Errorf("after Stop the window no longer waits for %q", title)
	}
}

func TestBrewUpgradeHoldsTheWindowAndKeepsItsResult(t *testing.T) {
	f := newFakeBrew()
	release := make(chan struct{})
	f.holds = map[string]chan struct{}{"upgrade --formula homebrew/core/gh": release}
	h := startBrew(t, f, allBrewGroups...)
	_ = h.toasts()
	// brew outdated no longer lists what was upgraded.
	f.set(func(f *fakeBrew) { f.outdated = f.outdated[1:] })

	h.b.Source().Update("upgrade:formula:homebrew/core/gh")
	h.loop.until(t, "the upgrade to start", func() bool { return f.count("upgrade --formula homebrew/core/gh") == 1 })
	h.b.UpdateMetadata()
	stopWhileHeld(t, h.env, "Upgrading gh", func(cond func() bool) { h.loop.until(t, "the stop", cond) })
	close(release)
	h.jobsDone()

	if slices.Contains(itemKeys(h.b.Source().Items()), "upgrade:formula:homebrew/core/gh") {
		t.Error("a successful upgrade kept its row after Stop")
	}
	if got := h.toasts(); !slices.Contains(got, "success: gh upgraded") {
		t.Errorf("toasts = %q, want the upgrade's success", got)
	}
	if f.count("update") != 0 {
		t.Errorf("the dropped metadata update ran: %v", f.calls)
	}
	if h.b.updates.meta.inUse() {
		t.Error("the dropped metadata update kept its control closed")
	}
}

func TestBrewUninstallHoldsTheWindowAndKeepsItsResult(t *testing.T) {
	f := newFakeBrew()
	release := make(chan struct{})
	f.holds = map[string]chan struct{}{"uninstall homebrew/core/gh": release}
	h := startBrew(t, f, allBrewGroups...)
	_ = h.toasts()

	h.b.Act("formula:homebrew/core/gh", ActUninstall)
	h.confirm("Uninstall")
	h.loop.until(t, "the uninstall to start", func() bool { return f.count("uninstall homebrew/core/gh") == 1 })
	h.b.UpdateMetadata()
	stopWhileHeld(t, h.env, "Uninstalling gh", func(cond func() bool) { h.loop.until(t, "the stop", cond) })
	f.set(func(f *fakeBrew) { f.formulae = f.formulae[:1] })
	close(release)
	h.jobsDone()

	if got := h.toasts(); !slices.Contains(got, "success: gh uninstalled") {
		t.Errorf("toasts = %q, want the uninstall's success", got)
	}
	if f.count("update") != 0 {
		t.Errorf("the dropped metadata update ran: %v", f.calls)
	}
	// A live success reloads the inventory, which no longer lists gh.
	h.idle()
	for _, e := range h.b.Apps() {
		if e.Key == "formula:homebrew/core/gh" {
			t.Errorf("gh is still listed after a live uninstall and Stop: %+v", e)
		}
	}
}

// updex's service goes on with an update after its client left, so a stop must
// not end the call: the fake, like the real client, returns when its context
// ends.
func TestFeaturesUpdateHoldsTheWindowAndKeepsItsResult(t *testing.T) {
	release := make(chan struct{})
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{
		features: snowFeatures(), checks: snowChecks(), hold: release,
		results: []updex.FeatureUpdate{{Feature: "docker", Results: []updex.TransferUpdate{{Component: "docker", Downloaded: true, Linked: true}}}},
	})
	h.start(t)
	_ = h.toasts()

	h.f.UpdateAll()
	h.ui.RunUntil(t, func() bool { return h.fake.count("update") == 1 })
	h.f.toggle("incus", "Incus", true)
	stopWhileHeld(t, h.env, "Updating features", func(cond func() bool) { h.ui.RunUntil(t, cond) })
	h.ui.settle(t)
	if h.env.RunningUnstoppable() == nil {
		t.Error("Stop ended the update")
	}
	close(release)
	h.ui.RunUntil(t, func() bool { return !h.env.Jobs.Busy() })
	h.ui.settle(t)

	if got := h.toasts(); !slices.Contains(got, "info: Features updated.") {
		t.Errorf("toasts = %q, want the update's own result", got)
	}
	if h.fake.count("update") != 1 || h.fake.count("enable incus") != 0 {
		t.Errorf("calls = %v, want one update and no dropped job", h.fake.Calls())
	}
}

// The same holds for turning a feature on or off.
func TestFeatureToggleHoldsTheWindowAndKeepsItsResult(t *testing.T) {
	release := make(chan struct{})
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks(), hold: release})
	h.start(t)
	_ = h.toasts()

	h.f.toggle("incus", "Incus", true)
	h.ui.RunUntil(t, func() bool { return h.fake.count("enable incus") == 1 })
	h.f.UpdateAll()
	stopWhileHeld(t, h.env, "Turning on Incus", func(cond func() bool) { h.ui.RunUntil(t, cond) })
	h.ui.settle(t)
	if h.env.RunningUnstoppable() == nil {
		t.Error("Stop ended the change")
	}
	close(release)
	h.ui.RunUntil(t, func() bool { return !h.env.Jobs.Busy() })
	h.ui.settle(t)

	if got := h.toasts(); !slices.Contains(got, "info: Incus is still off. Another setting may be keeping it off.") {
		t.Errorf("toasts = %q, want the change's own result", got)
	}
	if h.fake.count("enable incus") != 1 || h.fake.count("update") != 0 {
		t.Errorf("calls = %v, want one change and no dropped job", h.fake.Calls())
	}
}

// fpMutations returns what the fake updated and removed so far.
func fpMutations(k *fpFake) (updated, removed []string) {
	k.set(func(k *fpFake) { updated, removed = slices.Clone(k.updated), slices.Clone(k.removed) })
	return updated, removed
}

const (
	fpFirefoxKey = "flatpak:system:org.mozilla.firefox"
	fpBazaarKey  = "flatpak:system:io.github.kolunmi.Bazaar"
)

func TestFlatpakUpdateHoldsTheWindowAndKeepsItsResult(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	release := make(chan struct{})
	fake.set(func(k *fpFake) {
		k.mutationHold = release
		k.systemUpd = k.systemUpd[1:] // the server no longer offers Firefox
	})

	f.Source().Update(fpFirefoxKey)
	p.RunUntil(t, func() bool { u, _ := fpMutations(fake); return len(u) == 1 })
	f.Source().Update(fpBazaarKey)
	stopWhileHeld(t, env, "Updating Firefox", func(cond func() bool) { p.RunUntil(t, cond) })
	close(release)
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() })

	if u, _ := fpMutations(fake); !slices.Equal(u, []string{"system:org.mozilla.firefox//stable"}) {
		t.Errorf("updated = %v, want only Firefox: the dropped update ran", u)
	}
	if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, []string{fpBazaarKey}) {
		t.Errorf("rows = %v, want Bazaar's only", got)
	}
	if toasts := fpToasts(env); !slices.Equal(toasts, []string{"org.mozilla.firefox updated"}) {
		t.Errorf("toasts = %q", toasts)
	}
	p.RunUntil(t, func() bool { return !f.updatesChecking && !f.appsLoading })
}

func TestFlatpakUninstallHoldsTheWindowAndKeepsItsResult(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	release := make(chan struct{})
	fake.set(func(k *fpFake) { k.mutationHold = release })

	f.Act(fpFirefoxKey, ActUninstall)
	fpConfirm(t, env, "Uninstall")
	p.RunUntil(t, func() bool { _, r := fpMutations(fake); return len(r) == 1 })
	f.Source().Update(fpBazaarKey)
	stopWhileHeld(t, env, "Uninstalling Firefox", func(cond func() bool) { p.RunUntil(t, cond) })
	close(release)
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() })

	u, r := fpMutations(fake)
	if len(u) != 0 {
		t.Errorf("the dropped update ran: %v", u)
	}
	if !slices.Equal(r, []string{"system:org.mozilla.firefox//stable"}) {
		t.Errorf("removed = %v", r)
	}
	if slices.Contains(fpItemKeys(f.Source().Items()), fpFirefoxKey) {
		t.Error("the uninstalled app still offers an update after Stop")
	}
	if toasts := fpToasts(env); !slices.Equal(toasts, []string{"org.mozilla.firefox uninstalled"}) {
		t.Errorf("toasts = %q", toasts)
	}
	p.RunUntil(t, func() bool { return !f.updatesChecking && !f.appsLoading })
}

func TestMaintenanceToolCleanupsHoldTheWindowAndKeepTheirResult(t *testing.T) {
	for _, tc := range []struct {
		key, title string
	}{
		{"brew", "Cleaning up Homebrew"},
		{"flatpak", "Removing unused Flatpak runtimes"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			fx := newMaintFixture(t, maintConfig(), false)
			release := make(chan struct{})
			held := func() (string, error) { fx.fake.record(tc.key); <-release; return "", nil }
			if tc.key == "brew" {
				fx.m.brewCleanup = held
			} else {
				fx.m.flatpakCleanup = held
			}
			fx.start()
			cl, ok := fx.m.find(tc.key)
			if !ok {
				t.Fatalf("no %s cleanup", tc.key)
			}
			script, ok := fx.m.find("script:1")
			if !ok {
				t.Fatal("no unprivileged script")
			}
			fx.env.Jobs.Enqueue(fx.m.job(cl), fx.m.job(script))
			fx.loop.RunUntil(t, func() bool { _, order := fx.fake.ran(); return len(order) == 1 })
			stopWhileHeld(t, fx.env, tc.title, func(cond func() bool) { fx.loop.RunUntil(t, cond) })
			close(release)
			fx.settle()

			if _, order := fx.fake.ran(); !slices.Equal(order, []string{tc.key}) {
				t.Errorf("ran %v, want only %s: the dropped script ran", order, tc.key)
			}
			if got := fx.m.Result(tc.key).Outcome; got != cleanupDone {
				t.Errorf("%s outcome = %v after Stop, want done", tc.key, got)
			}
		})
	}
}
