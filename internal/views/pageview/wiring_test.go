package pageview

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// viewDomains maps each domain of internal/views to its files. Every
// non-test Go file of the package must belong to one domain, so a new file
// cannot escape the checks below.
var viewDomains = map[string][]string{
	"shared":      {"env.go", "source.go", "store.go", "themed.go", "install_progress.go", "focus.go", "session_jobs.go", "software_guide.go", "update_guidance.go", "update_receipts.go"},
	"apps":        {"apps.go", "flatpak.go", "flatpak_defaults.go", "flatpak_presentation.go", "brew.go", "brew_apps.go", "brew_bundles.go", "brew_fonts.go", "brew_lodge.go", "brew_shell_setup.go", "brew_search.go", "brew_source.go"},
	"updates":     {"updates.go", "update_header.go", "firmware.go", "flatpak_auto_update.go"},
	"whats-new":   {"whatsnew.go"},
	"overview":    {"overview.go", "system.go", "system_watch.go", "snow_rollback_state.go", "live.go"},
	"features":    {"features.go", "features_page.go", "phone_link.go", "update_start.go"},
	"problems":    {"problems.go", "problems_dismiss_shown.go", "problems_reporting.go", "problems_view.go", "problems_watch.go"},
	"maintenance": {"maintenance.go", "maintenance_view.go", "maintenance_rollback.go"},
}

// TestPageBuildersUsePurePresentations checks that the views draw their
// text and decisions from the pure helpers (ADR-0009), and that retired
// presentation logic does not come back inline.
func TestPageBuildersUsePurePresentations(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate wiring_test.go")
	}
	viewsDir := filepath.Clean(filepath.Join(filepath.Dir(filename), ".."))

	owned := map[string]bool{}
	for _, files := range viewDomains {
		for _, f := range files {
			owned[f] = true
		}
	}
	entries, err := os.ReadDir(viewsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if !owned[name] {
			t.Errorf("internal/views/%s belongs to no domain of the wiring test", name)
		}
	}

	read := func(domain string) string {
		var b strings.Builder
		for _, f := range viewDomains[domain] {
			data, err := os.ReadFile(filepath.Join(viewsDir, f))
			if err != nil {
				t.Fatalf("read %s: %v", f, err)
			}
			b.Write(data)
		}
		return b.String()
	}

	tests := []struct {
		domain   string
		required []string
		retired  []string
	}{
		{
			domain: "apps",
			required: []string{
				"pageview.BrewBundle(",
				"pageview.SearchResult(",
				"pageview.UntrustedTap(",
				"pageview.FlatpakUpdate(",
				"pageview.FlatpakName(",
				"pageview.FlatpakActionName(",
				"flatpakstatus.ReconcileUpdates(",
				"bundleview.Present(",
				"trustmsg.UpgradeMessage(",
				"actionmsg.TapTrust(",
				"actionmsg.BundleInstall(",
				"actionmsg.Install(",
			},
			retired: []string{
				`fmt.Sprintf("%s — %s", bundle.Description, bundle.Path)`,
				`fmt.Sprintf("%s → %s", update.ApplicationID, update.NewVersion)`,
				`"pkexec"`,
			},
		},
		{
			domain: "updates",
			required: []string{
				"pageview.FirmwareUpdate(",
				"pageview.FirmwareBlockedUpdate(",
				"pageview.FirmwareUpdatesSubtitle(",
				"pageview.FirmwareInstallConfirmation(",
				"pageview.LastChecked(",
				"actionmsg.FirmwareInstall(",
			},
			retired: []string{`"pkexec"`},
		},
		{
			domain:   "maintenance",
			required: []string{"pageview.MaintenanceCommand(", "pageview.GoBackConfirmation(", "actionmsg.MaintenanceScript(", "actionmsg.Cleanup("},
			retired: []string{
				`exec.CommandContext(ctx, "pkexec", script)`,
				"exec.CommandContext(ctx, script)",
			},
		},
		{
			domain: "features",
			required: []string{
				"pageview.Feature(",
				"featurestatus.Summarize(",
				"actionmsg.FeatureToggle(",
				"actionmsg.FeatureUpdate(",
			},
			retired: []string{`fmt.Sprintf("%d features available", len(features))`},
		},
		{
			domain: "problems",
			required: []string{
				"pageview.ProblemDetails(",
				"pageview.ProblemsSystemStatus(",
				"pageview.ProblemsAppsStatus(",
				"pageview.FilterProblems(",
				"pageview.DismissShownLabel(",
				"pageview.ReportingDescription(",
				"pageview.ReportingWhat(",
				"pageview.ReportingCountRow(",
				"pageview.SentRows(",
				"pageview.ReportOffered(",
				"pageview.ReportSummary(",
				"actionmsg.ProblemDismiss(",
				"actionmsg.ProblemsDismissShown(",
				"actionmsg.Report(",
				"actionmsg.ReportingConsent(",
				"problems.DetailsText(",
				"problems.BuiltMarker(",
			},
			retired: []string{
				`"No system check results yet"`,
				"problems.Title(",
				"problems.Hint(",
				"exec.Command",
				// The phase-1 promise that nothing is ever sent must not come
				// back: reporting is opt-in now.
				"pageview.ProblemsReporting(",
				"ChairLift does not send anything",
			},
		},
		{
			domain: "overview",
			required: []string{
				"pageview.ParseOSRelease(",
				"pageview.OSReleaseDetails(",
				"pageview.ShortDigest(",
				"pageview.GoBackLabel(",
			},
			retired: []string{"cases.Title(", "digest[:19]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.domain, func(t *testing.T) {
			text := read(tt.domain)
			for _, fragment := range tt.required {
				if !strings.Contains(text, fragment) {
					t.Errorf("%s does not use %q", tt.domain, fragment)
				}
			}
			for _, fragment := range tt.retired {
				if strings.Contains(text, fragment) {
					t.Errorf("%s still owns presentation logic %q", tt.domain, fragment)
				}
			}
		})
	}
}
