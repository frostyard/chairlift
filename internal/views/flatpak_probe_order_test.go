package views

import (
	"testing"

	"github.com/frostyard/chairlift/internal/flatpak"
)

// Apps and Updates share one failed probe (order number 1). Updates publishes
// the failure; the user clicks Check now and a new probe (number 2) succeeds
// and publishes; only then does the Apps waiter resume, still holding the
// first probe's failure. The failure keeps its own, lower number, so it must
// not displace the success even though Apps' generation is current.
func TestFlatpakDelayedWaiterOnSharedFailedProbeCannotOverrideRetry(t *testing.T) {
	f, _, _ := fpStarted(t, fpSample(), fpConfig(true, true, true), false)

	base := f.toolSeq // numbers of the setup's own probes
	gate := make(chan struct{})
	entered := make(chan struct{})
	// The shared probe: both callers get its one failure and number 1; the
	// Apps caller resumes only when gate opens.
	shared := func(wait bool) func() (flatpak.ProbeStatus, uint64, error) {
		return func() (flatpak.ProbeStatus, uint64, error) {
			if wait {
				close(entered)
				<-gate
			}
			return flatpak.ProbeFailed, base + 1, fpProbeFailure()
		}
	}

	var appsRes fpAppsResult
	done := make(chan struct{})
	appsGen := f.appsRefresh.Begin()
	go func() {
		appsRes.present, appsRes.seq, appsRes.probeErr = fpProbe(shared(true))
		close(done)
	}()
	<-entered

	updGen := f.flatpakUpdatesRefresh.Begin()
	var updRes fpUpdatesResult
	updRes.present, updRes.seq, updRes.probeErr = fpProbe(shared(false))
	f.applyUpdates(updGen, updRes)
	if f.tool != fpToolFailed {
		t.Fatalf("setup: tool %v", f.tool)
	}

	// Check now: a fresh probe succeeds and publishes.
	updGen = f.flatpakUpdatesRefresh.Begin()
	var retry fpUpdatesResult
	retry.present, retry.seq, retry.probeErr = fpProbe(func() (flatpak.ProbeStatus, uint64, error) {
		return flatpak.ProbePresent, base + 2, nil
	})
	f.applyUpdates(updGen, retry)
	if f.tool != fpToolPresent {
		t.Fatalf("retry not accepted: tool %v", f.tool)
	}

	close(gate)
	<-done
	f.applyApps(appsGen, appsRes)
	if f.tool != fpToolPresent || f.toolErr != nil {
		t.Fatalf("stale shared failure displaced the success: tool %v err %v", f.tool, f.toolErr)
	}
	if f.AppsStatus().Err != "" {
		t.Errorf("apps show the stale failure: %q", f.AppsStatus().Err)
	}
}
