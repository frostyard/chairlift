package views

import (
	"testing"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/fwupd"
	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/problems"
	"github.com/frostyard/chairlift/internal/sysinfo"
)

// PageLinkFixture makes each conditional page link show without running a backend.
func PageLinkFixture(t *testing.T, scenario string) *Store {
	t.Helper()
	mode := "waiting"
	if scenario == "unchecked image" {
		mode = "unchecked image"
	}
	st := WhatsNewWindowFixture(t, mode)
	st.Env.Config.SystemPage["bootc_status_group"] = config.GroupConfig{Enabled: true}
	st.Env.Config.UpdatesPage["firmware_updates_group"] = config.GroupConfig{Enabled: true}
	st.Env.Config.UpdatesPage[groupBrewTrust] = config.GroupConfig{Enabled: true}
	st.Env.Config.ApplicationsPage[groupBrew] = config.GroupConfig{Enabled: true}
	st.Live.latest.Disk = sysinfo.Disk{Path: "/home", Free: 250_000_000_000, Total: 500_000_000_000}
	st.Problems.loaded, st.Problems.outcome = true, problems.SourceOK
	st.Features.probed, st.Features.loaded = true, true
	st.Features.features = []featureRow{{Name: "docker"}}
	st.Firmware.probed, st.Firmware.found = true, true
	st.Firmware.publish([]fwupd.Update{{DeviceID: "demo", DeviceName: "Demo device", CurrentVersion: "1", NewVersion: "2", Installable: scenario != "held", Reason: "On battery"}})
	st.Brew.have = brewInstalled
	if scenario == "taps" {
		const tap = "example/tap"
		st.Brew.updates.tapsKnown = true
		st.Brew.updates.taps = []homebrew.UntrustedTap{{Name: tap, Formulae: []string{tap + "/demo"}}}
		st.Brew.updates.dismissed[tap] = true
		// Keep the trust banners below another source, as they are on a
		// system with several updates. The test checks they are in view.
		st.SourcesOverride = func() []UpdateSource {
			return []UpdateSource{st.System.Source(), st.Brew.Source()}
		}
	}
	if scenario == "no stage" {
		st.System.applyDeployments(deployments{})
	}
	return st
}
