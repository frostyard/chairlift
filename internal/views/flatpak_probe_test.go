package views

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/chairlift/internal/flatpak"
)

// fpProbeFailure is a probe that could not tell, as a timed-out
// `flatpak --version` reports it.
func fpProbeFailure() error {
	return &flatpak.ProbeError{Message: "Checking for Flatpak timed out after 5s", Err: context.DeadlineExceeded}
}

func fpFailingProbe() *fpFake {
	fake := fpSample()
	fake.probeErr = fpProbeFailure()
	return fake
}

func fpProbes(k *fpFake) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.probes
}

func TestFlatpakProbeFailureIsACheckFailureNotMissing(t *testing.T) {
	fake := fpFailingProbe()
	f, _, p := fpStarted(t, fake, fpConfig(true, true, true), false)

	if f.tool != fpToolFailed {
		t.Fatalf("tool = %v, want failed", f.tool)
	}
	if apps, upd := fake.counts(); apps != 0 || upd != 0 {
		t.Errorf("listed after a failed probe: apps %d, updates %d", apps, upd)
	}
	st := f.AppsStatus()
	if !st.Available || st.Loading || !strings.Contains(st.Err, "could not be checked") || !strings.Contains(st.Err, "timed out") {
		t.Errorf("apps status = %+v", st)
	}
	src := f.Source().Status()
	if !src.Available || src.Checking || !strings.Contains(src.Err, "could not be checked") || src.CheckedAt.IsZero() {
		t.Errorf("source status = %+v", src)
	}
	if jobs := f.Source().Jobs(); len(jobs) != 0 {
		t.Errorf("update jobs without a verified flatpak: %d", len(jobs))
	}
	if msg := f.starterInventoryErr(); !strings.Contains(msg, "could not be checked") {
		t.Errorf("starter message = %q", msg)
	}
	if got := f.starterStateOf("any.app"); got != starterUnknown {
		t.Errorf("starter state = %v, want unknown", got)
	}

	// No automatic retry: idle turns of the loop never probe again.
	before := fpProbes(fake)
	for range 5 {
		p.Settle(10 * time.Millisecond)
	}
	if fpProbes(fake) != before {
		t.Error("the probe was retried automatically")
	}
}

func TestFlatpakProbeRecoversThroughUserRetry(t *testing.T) {
	fake := fpFailingProbe()
	f, _, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	if f.tool != fpToolFailed {
		t.Fatal("setup: probe did not fail")
	}

	// The user retries the Updates page's Check now, then Apps' refresh.
	fake.set(func(k *fpFake) { k.probeErr = nil })
	f.Source().Refresh()
	if !f.Source().Status().Checking {
		t.Fatal("Check now did not start a check")
	}
	p.RunUntil(t, func() bool { return !f.updatesChecking })
	if f.tool != fpToolPresent || f.Source().Status().Err != "" {
		t.Fatalf("after retry: tool %v, source %+v", f.tool, f.Source().Status())
	}
	if n := len(f.Source().Items()); n != 2 {
		t.Fatalf("%d update rows after retry, want 2", n)
	}
	if jobs := f.Source().Jobs(); len(jobs) != 2 {
		t.Errorf("%d update jobs after retry, want 2", len(jobs))
	}

	f.RefreshApps()
	p.RunUntil(t, func() bool { return !f.appsLoading })
	st := f.AppsStatus()
	if st.Err != "" || st.Loading || len(f.Apps()) != 4 {
		t.Fatalf("apps after retry: %+v, %d rows", st, len(f.Apps()))
	}
	if !f.userKnown || !f.systemKnown {
		t.Error("inventories not known after retry")
	}
	if got := f.starterStateOf("any.app"); got != starterInstall {
		t.Errorf("starter state = %v, want install", got)
	}
}

func TestFlatpakTrueNotFoundStaysMissing(t *testing.T) {
	fake := fpSample()
	fake.present = false
	f, _, _ := fpStarted(t, fake, fpConfig(true, true, true), false)
	if f.tool != fpToolMissing || f.toolErr != nil {
		t.Fatalf("tool = %v, err %v", f.tool, f.toolErr)
	}
	if f.AppsStatus().Available || f.Source().Status().Available || f.StarterAvailable() {
		t.Error("a missing flatpak must stay unavailable")
	}
	if f.Source().Status().Err != "" || f.Source().Status().Note != "Flatpak not installed" {
		t.Errorf("source = %+v", f.Source().Status())
	}
}

func TestFlatpakFailedProbeKeepsKnownRowsButDisablesActions(t *testing.T) {
	fake := fpSample()
	f, _, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	if len(f.Source().Items()) != 2 {
		t.Fatal("setup: no update rows")
	}

	// A later check could not probe.
	fake.set(func(k *fpFake) { k.probeErr = fpProbeFailure(); k.userErr = nil })
	f.RefreshApps()
	f.Source().Refresh()
	p.RunUntil(t, func() bool { return !f.appsLoading && !f.updatesChecking })

	if f.tool != fpToolFailed {
		t.Fatalf("tool = %v", f.tool)
	}
	apps := f.Apps()
	if len(apps) != 4 {
		t.Fatalf("known rows were dropped: %d", len(apps))
	}
	for _, e := range apps {
		if slices.Contains(e.Actions, ActUpdate) || slices.Contains(e.Actions, ActUninstall) {
			t.Errorf("%s offers %v without a verified flatpak", e.Key, e.Actions)
		}
		if !slices.Contains(e.Actions, ActOpen) {
			t.Errorf("%s lost Open", e.Key)
		}
	}
	items := f.Source().Items()
	if len(items) != 2 {
		t.Fatalf("known update rows were dropped: %d", len(items))
	}
	for _, it := range items {
		if !it.Held {
			t.Errorf("%s is not held", it.Key)
		}
	}
	if len(f.Source().Jobs()) != 0 {
		t.Error("jobs offered on a failed probe")
	}
	// Acting does nothing.
	env := f.env
	f.Act("flatpak:system:org.mozilla.firefox", ActUpdate)
	f.Act("flatpak:system:org.mozilla.firefox", ActUninstall)
	f.Source().Update("flatpak:system:org.mozilla.firefox")
	if env.Jobs.Busy() || len(fake.updated) != 0 || len(fake.removed) != 0 {
		t.Error("a mutation ran without a verified flatpak")
	}
	if !f.userKnown && f.starterStateOf("x") == starterInstall {
		t.Error("starter offers install on an unverified inventory")
	}
}

func TestFlatpakStaleProbeFailureDoesNotOverrideLaterSuccess(t *testing.T) {
	f, _, _ := fpStarted(t, fpSample(), fpConfig(true, true, true), false)

	// Two loads begin; the later one's probe succeeded, and the earlier
	// one's failure arrives after it.
	olderUpd := f.flatpakUpdatesRefresh.Begin()
	older := f.toolSeq + 1
	newerApps := f.appsRefresh.Begin()
	newer := f.toolSeq + 2

	f.applyApps(newerApps, fpAppsResult{present: true, seq: newer,
		system: []flatpak.Application{fpApp("Firefox", "org.mozilla.firefox", "145", "flathub", false)}})
	f.applyUpdates(olderUpd, fpUpdatesResult{probeErr: fpProbeFailure(), seq: older})

	if f.tool != fpToolPresent || f.toolErr != nil {
		t.Fatalf("a stale failure overrode a later success: tool %v err %v", f.tool, f.toolErr)
	}
	if f.AppsStatus().Err != "" {
		t.Errorf("apps status shows the stale failure: %q", f.AppsStatus().Err)
	}
	if f.updatesChecking {
		t.Error("stuck Checking")
	}
}

func TestFlatpakOutOfOrderFailureThenSuccessOnSameGate(t *testing.T) {
	f, _, _ := fpStarted(t, fpSample(), fpConfig(true, true, true), false)
	// The older apps load fails after the newer one succeeded: its
	// generation is stale, and it changes nothing.
	older := f.appsRefresh.Begin()
	olderSeq := f.toolSeq + 1
	newer := f.appsRefresh.Begin()
	newerSeq := f.toolSeq + 2
	f.applyApps(newer, fpAppsResult{present: true, seq: newerSeq})
	f.applyApps(older, fpAppsResult{probeErr: fpProbeFailure(), seq: olderSeq})
	if f.tool != fpToolPresent || f.appsLoading {
		t.Fatalf("tool %v loading %v", f.tool, f.appsLoading)
	}
}

func TestFlatpakDisabledGroupsDoNotProbe(t *testing.T) {
	fake := fpFailingProbe()
	f, _, _ := fpStarted(t, fake, fpConfig(false, false, false), false)
	f.RefreshApps()
	f.loadApps()
	f.loadUpdates()
	f.finishUpdate("k", "a", "a", "", nil)
	if n := fpProbes(fake); n != 0 {
		t.Errorf("probed %d times with every group off", n)
	}
	if f.appsLoading || f.updatesChecking {
		t.Error("a disabled group is Checking")
	}

	// Only updates on: the apps group is never probed for.
	fake = fpSample()
	f, _, _ = fpStarted(t, fake, fpConfig(false, false, true), false)
	if apps, _ := fake.counts(); apps != 0 {
		t.Errorf("listed apps with the apps groups off: %d", apps)
	}
	f.loadApps()
	if f.appsLoading {
		t.Error("loadApps ran with its groups off")
	}
}

func TestFlatpakFailedProbeNeverStaysChecking(t *testing.T) {
	fake := fpFailingProbe()
	f, _, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	for range 3 {
		f.RefreshApps()
		f.Source().Refresh()
		p.RunUntil(t, func() bool { return !f.appsLoading && !f.updatesChecking })
	}
	if f.AppsStatus().Loading || f.Source().Status().Checking {
		t.Error("stuck Checking after failed probes")
	}
	if err := f.toolErr; err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("toolErr = %v", err)
	}
}

func TestFlatpakReversedWorkerOrderSuccessAfterFailureWins(t *testing.T) {
	f, _, _ := fpStarted(t, fpSample(), fpConfig(true, true, true), false)
	// Apps was asked first, but Updates' probe actually ran first, failed
	// and published; Apps' probe then succeeded.
	appsGen := f.appsRefresh.Begin()
	updGen := f.flatpakUpdatesRefresh.Begin()
	updSeq := f.toolSeq + 1
	appsSeq := f.toolSeq + 2

	f.applyUpdates(updGen, fpUpdatesResult{probeErr: fpProbeFailure(), seq: updSeq})
	if f.tool != fpToolFailed {
		t.Fatalf("tool %v after failed probe", f.tool)
	}
	f.applyApps(appsGen, fpAppsResult{present: true, seq: appsSeq,
		system: []flatpak.Application{fpApp("Firefox", "org.mozilla.firefox", "145", "flathub", false)}})
	if f.tool != fpToolPresent || f.toolErr != nil {
		t.Fatalf("a later successful probe was discarded: tool %v err %v", f.tool, f.toolErr)
	}
	if f.AppsStatus().Err != "" {
		t.Errorf("apps still report the failed check: %q", f.AppsStatus().Err)
	}
}

// The user's way out of a failed check is the shipped refresh control on the
// Apps page, clicked headlessly: no restart, one new probe.
func TestAppsRefreshButtonRecoversFromFailedProbe(t *testing.T) {
	fx := newAppsFixture(t, appsConfig(false, ""), false)
	fp := fx.page.s.Flatpak
	fx.fake.set(func(k *fpFake) { k.probeErr = fpProbeFailure() })
	fp.RefreshApps()
	fx.loop.RunUntil(t, func() bool { return !fp.appsLoading })
	if fp.tool != fpToolFailed {
		t.Fatalf("setup: tool = %v, want failed", fp.tool)
	}

	tt := appsTester(fx.page, false)
	tt.Frame()
	fx.fake.set(func(k *fpFake) { k.probeErr = nil })
	before := fpProbes(fx.fake)
	if err := tt.Click("Refresh installed apps"); err != nil {
		t.Fatal(err)
	}
	fx.loop.RunUntil(t, func() bool { return !fp.appsLoading })
	if fp.tool != fpToolPresent || fp.toolErr != nil {
		t.Fatalf("after clicking refresh: tool %v err %v", fp.tool, fp.toolErr)
	}
	if n := fpProbes(fx.fake) - before; n != 1 {
		t.Errorf("%d probes for one click, want 1", n)
	}
	if len(fp.Apps()) == 0 || fp.AppsStatus().Err != "" {
		t.Errorf("apps after retry: %d rows, %+v", len(fp.Apps()), fp.AppsStatus())
	}
}
