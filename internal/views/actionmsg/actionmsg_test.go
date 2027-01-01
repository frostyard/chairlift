package actionmsg

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/frostyard/chairlift/internal/fwupd"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views/pageview"
)

// TestBundleDump covers both dry-run states for the Brewfile-dump toast text.
func TestBundleDump(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		path         string
		wantContains []string
		wantExact    string
	}{
		{
			name:      "live run reports the saved path",
			dryRun:    false,
			path:      "/home/user/Brewfile",
			wantExact: "Brewfile saved to /home/user/Brewfile",
		},
		{
			name:         "dry-run previews without claiming a save happened",
			dryRun:       true,
			path:         "/home/user/Brewfile",
			wantContains: []string{"[DRY-RUN]", "/home/user/Brewfile", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BundleDump(tt.dryRun, tt.path)

			if tt.wantExact != "" && got != tt.wantExact {
				t.Errorf("BundleDump(%v, %q) = %q, want %q", tt.dryRun, tt.path, got, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("BundleDump(%v, %q) = %q, want it to contain %q", tt.dryRun, tt.path, got, want)
				}
			}
		})
	}
}

func TestBundleInstallDecision(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		wantComplete bool
		wantExact    string
		wantContains []string
	}{
		{
			name:         "live install reports command completion",
			wantComplete: true,
			wantExact:    "Homebrew finished the cli bundle install",
		},
		{
			name:         "dry-run resets the row after a preview",
			dryRun:       true,
			wantComplete: false,
			wantContains: []string{"[DRY-RUN]", "cli", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BundleInstall(tt.dryRun, "cli")
			if got.Complete != tt.wantComplete {
				t.Errorf("BundleInstall(%v, cli).Complete = %v, want %v", tt.dryRun, got.Complete, tt.wantComplete)
			}
			if tt.wantExact != "" && got.Toast != tt.wantExact {
				t.Errorf("BundleInstall(%v, cli).Toast = %q, want %q", tt.dryRun, got.Toast, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got.Toast, want) {
					t.Errorf("BundleInstall(%v, cli).Toast = %q, want it to contain %q", tt.dryRun, got.Toast, want)
				}
			}
		})
	}
}

// TestCleanup covers both dry-run states for the Homebrew/Flatpak cleanup
// toast text. This is the extraction of onBrewCleanupClicked's and
// onFlatpakCleanupClicked's already-correct message selection into a tested,
// pure function — behavior is unchanged, only now exercised headlessly.
func TestCleanup(t *testing.T) {
	tests := []struct {
		name   string
		dryRun bool
		tool   string
		output string
		want   string
	}{
		{
			name:   "live run reports fixed completion message",
			dryRun: false,
			tool:   "Homebrew",
			output: "some brew cleanup output",
			want:   "Homebrew cleanup completed",
		},
		{
			name:   "dry-run passes through the wrapper's mock output",
			dryRun: true,
			tool:   "Homebrew",
			output: "[DRY-RUN] Would execute: brew cleanup",
			want:   "[DRY-RUN] Would execute: brew cleanup",
		},
		{
			name:   "flatpak live run reports fixed completion message",
			dryRun: false,
			tool:   "Flatpak",
			output: "some flatpak output",
			want:   "Flatpak cleanup completed",
		},
		{
			name:   "flatpak dry-run passes through the wrapper's mock output",
			dryRun: true,
			tool:   "Flatpak",
			output: "[DRY-RUN] Would execute: flatpak uninstall --unused -y",
			want:   "[DRY-RUN] Would execute: flatpak uninstall --unused -y",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Cleanup(tt.dryRun, tt.tool, tt.output)
			if got != tt.want {
				t.Errorf("Cleanup(%v, %q, %q) = %q, want %q", tt.dryRun, tt.tool, tt.output, got, tt.want)
			}
		})
	}
}

// TestPackageInstallMessage covers both dry-run states for the Homebrew
// package-install toast text.
func TestPackageInstallMessage(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		pkgName      string
		wantExact    string
		wantContains []string
	}{
		{
			name:      "live run reports the package as installed",
			dryRun:    false,
			pkgName:   "ripgrep",
			wantExact: "ripgrep installed",
		},
		{
			name:         "dry-run previews without claiming an install happened",
			dryRun:       true,
			pkgName:      "ripgrep",
			wantContains: []string{"[DRY-RUN]", "ripgrep", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Install(tt.dryRun, tt.pkgName)

			if tt.wantExact != "" && got != tt.wantExact {
				t.Errorf("Install(%v, %q) = %q, want %q", tt.dryRun, tt.pkgName, got, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("Install(%v, %q) = %q, want it to contain %q", tt.dryRun, tt.pkgName, got, want)
				}
			}
		})
	}
}

// TestUninstall covers both dry-run states for shared Homebrew/Flatpak
// uninstall toast text.
func TestUninstall(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		appID        string
		wantExact    string
		wantContains []string
	}{
		{
			name:      "live run reports the app as uninstalled",
			dryRun:    false,
			appID:     "org.mozilla.firefox",
			wantExact: "org.mozilla.firefox uninstalled",
		},
		{
			name:         "dry-run previews without claiming an uninstall happened",
			dryRun:       true,
			appID:        "org.mozilla.firefox",
			wantContains: []string{"[DRY-RUN]", "org.mozilla.firefox", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Uninstall(tt.dryRun, tt.appID)

			if tt.wantExact != "" && got != tt.wantExact {
				t.Errorf("Uninstall(%v, %q) = %q, want %q", tt.dryRun, tt.appID, got, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("Uninstall(%v, %q) = %q, want it to contain %q", tt.dryRun, tt.appID, got, want)
				}
			}
		})
	}
}

func TestPin(t *testing.T) {
	tests := []struct {
		name      string
		dryRun    bool
		pin       bool
		wantExact string
	}{
		{
			name:      "live pin",
			pin:       true,
			wantExact: "ripgrep pinned",
		},
		{
			name:      "live unpin",
			wantExact: "ripgrep unpinned",
		},
		{
			name:      "dry-run pin",
			dryRun:    true,
			pin:       true,
			wantExact: "[DRY-RUN] Preview: ripgrep would be pinned — no changes made",
		},
		{
			name:      "dry-run unpin",
			dryRun:    true,
			wantExact: "[DRY-RUN] Preview: ripgrep would be unpinned — no changes made",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Pin(tt.dryRun, "ripgrep", tt.pin); got != tt.wantExact {
				t.Errorf("Pin(%v, %q, %v) = %q, want %q", tt.dryRun, "ripgrep", tt.pin, got, tt.wantExact)
			}
		})
	}
}

// TestUpgrade covers both dry-run states for the per-package Homebrew
// upgrade toast text.
func TestUpgrade(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		pkgName      string
		wantExact    string
		wantContains []string
	}{
		{
			name:      "live run reports the package as upgraded",
			dryRun:    false,
			pkgName:   "ripgrep",
			wantExact: "ripgrep upgraded",
		},
		{
			name:         "dry-run previews without claiming an upgrade happened",
			dryRun:       true,
			pkgName:      "ripgrep",
			wantContains: []string{"[DRY-RUN]", "ripgrep", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Upgrade(tt.dryRun, tt.pkgName)

			if tt.wantExact != "" && got != tt.wantExact {
				t.Errorf("Upgrade(%v, %q) = %q, want %q", tt.dryRun, tt.pkgName, got, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("Upgrade(%v, %q) = %q, want it to contain %q", tt.dryRun, tt.pkgName, got, want)
				}
			}
		})
	}
}

// TestUpdate covers both dry-run states for the per-app Flatpak update toast
// text.
func TestUpdate(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		appID        string
		wantExact    string
		wantContains []string
	}{
		{
			name:      "live run reports the app as updated",
			dryRun:    false,
			appID:     "org.mozilla.firefox",
			wantExact: "org.mozilla.firefox updated",
		},
		{
			name:         "dry-run previews without claiming an update happened",
			dryRun:       true,
			appID:        "org.mozilla.firefox",
			wantContains: []string{"[DRY-RUN]", "org.mozilla.firefox", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Update(tt.dryRun, tt.appID)

			if tt.wantExact != "" && got != tt.wantExact {
				t.Errorf("Update(%v, %q) = %q, want %q", tt.dryRun, tt.appID, got, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("Update(%v, %q) = %q, want it to contain %q", tt.dryRun, tt.appID, got, want)
				}
			}
		})
	}
}

// TestSelfUpdate covers both dry-run states for a package manager
// self-update toast text (e.g. Homebrew's own `brew update`).
func TestSelfUpdate(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		tool         string
		wantExact    string
		wantContains []string
	}{
		{
			name:      "live run reports fixed completion message",
			dryRun:    false,
			tool:      "Homebrew",
			wantExact: "Homebrew updated successfully",
		},
		{
			name:         "dry-run previews without claiming an update happened",
			dryRun:       true,
			tool:         "Homebrew",
			wantContains: []string{"[DRY-RUN]", "Homebrew", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SelfUpdate(tt.dryRun, tt.tool)

			if tt.wantExact != "" && got != tt.wantExact {
				t.Errorf("SelfUpdate(%v, %q) = %q, want %q", tt.dryRun, tt.tool, got, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("SelfUpdate(%v, %q) = %q, want it to contain %q", tt.dryRun, tt.tool, got, want)
				}
			}
		})
	}
}

// TestBootcStage covers all four (dryRun, staged) combinations for the
// Updates page's bootc stage-button completion toast. Under dry-run,
// bootc.StageUpdate never re-checks or re-stages anything for real (it
// neither connects nor launches the legacy stager), so the toast must read as an unambiguous
// preview regardless of what a live bootc.GetStatus() re-read happens to
// report as staged — the dryRun=true cases must NOT contain either
// non-dry-run completion string verbatim.
func TestBootcStage(t *testing.T) {
	const stagedMsg = "System update ready. Restart to apply."
	const upToDateMsg = "Already up to date"

	tests := []struct {
		name         string
		dryRun       bool
		staged       bool
		wantExact    string
		wantContains []string
	}{
		{
			name:      "live run, staged reports the fixed staged message",
			dryRun:    false,
			staged:    true,
			wantExact: stagedMsg,
		},
		{
			// Changed: a run that staged nothing used to claim "up to
			// date", a false success when the stager exits zero without
			// writing (lock held). Only ImageStage's fresh-current
			// evidence may say that now.
			name:      "live run, not staged claims nothing",
			dryRun:    false,
			staged:    false,
			wantExact: pageview.UnconfirmedImageCheck,
		},
		{
			name:         "dry-run, staged previews without claiming completion",
			dryRun:       true,
			staged:       true,
			wantContains: []string{"no changes made"},
		},
		{
			name:         "dry-run, not staged previews without claiming completion",
			dryRun:       true,
			staged:       false,
			wantContains: []string{"no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BootcStage(tt.dryRun, tt.staged)

			if tt.wantExact != "" && got != tt.wantExact {
				t.Errorf("BootcStage(%v, %v) = %q, want %q", tt.dryRun, tt.staged, got, tt.wantExact)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("BootcStage(%v, %v) = %q, want it to contain %q", tt.dryRun, tt.staged, got, want)
				}
			}
			if tt.dryRun {
				if !strings.Contains(got, "Preview") && !strings.Contains(got, "[DRY-RUN]") {
					t.Errorf("BootcStage(%v, %v) = %q, want it to contain %q or %q", tt.dryRun, tt.staged, got, "Preview", "[DRY-RUN]")
				}
				if strings.Contains(got, stagedMsg) {
					t.Errorf("BootcStage(%v, %v) = %q, must not contain the non-dry-run staged completion string %q", tt.dryRun, tt.staged, got, stagedMsg)
				}
				if strings.Contains(got, upToDateMsg) {
					t.Errorf("BootcStage(%v, %v) = %q, must not contain the non-dry-run up-to-date completion string %q", tt.dryRun, tt.staged, got, upToDateMsg)
				}
			}
		})
	}
}

// TestTapTrust covers both dry-run states for Homebrew tap trust, asserting
// both the UI-mutation gate (MutateUI) and the Toast text. MutateUI is the
// criterion that directly proves the Untrusted Homebrew Taps UI does not
// imply a tap was trusted (row removed, group hidden, refresh triggered)
// after a dry-run click, since homebrew.TrustPackages's underlying `brew
// trust` never actually runs under dry-run.
func TestTapTrust(t *testing.T) {
	tests := []struct {
		name             string
		dryRun           bool
		tapName          string
		wantMutateUI     bool
		wantToast        string
		wantToastContain []string
	}{
		{
			name:         "live run trusts the tap and mutates the UI",
			dryRun:       false,
			tapName:      "some/tap",
			wantMutateUI: true,
			wantToast:    "Trusted some/tap. Its packages can update again.",
		},
		{
			name:             "dry-run previews without mutating the UI",
			dryRun:           true,
			tapName:          "some/tap",
			wantMutateUI:     false,
			wantToastContain: []string{"some/tap", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TapTrust(tt.dryRun, tt.tapName)

			if got.MutateUI != !tt.dryRun {
				t.Errorf("TapTrust(%v, %q).MutateUI = %v, want %v", tt.dryRun, tt.tapName, got.MutateUI, !tt.dryRun)
			}
			if got.MutateUI != tt.wantMutateUI {
				t.Errorf("TapTrust(%v, %q).MutateUI = %v, want %v", tt.dryRun, tt.tapName, got.MutateUI, tt.wantMutateUI)
			}
			if tt.wantToast != "" && got.Toast != tt.wantToast {
				t.Errorf("TapTrust(%v, %q).Toast = %q, want %q", tt.dryRun, tt.tapName, got.Toast, tt.wantToast)
			}
			if tt.dryRun && !strings.Contains(got.Toast, "Preview") && !strings.Contains(got.Toast, "[DRY-RUN]") {
				t.Errorf("TapTrust(%v, %q).Toast = %q, want it to contain %q or %q", tt.dryRun, tt.tapName, got.Toast, "Preview", "[DRY-RUN]")
			}
			for _, want := range tt.wantToastContain {
				if !strings.Contains(got.Toast, want) {
					t.Errorf("TapTrust(%v, %q).Toast = %q, want it to contain %q", tt.dryRun, tt.tapName, got.Toast, want)
				}
			}
		})
	}
}

// TestMaintenanceScript covers both dry-run states for configured custom
// maintenance scripts, asserting both the execution gate (Execute) and the
// Toast text. Execute is the criterion that directly proves no
// state-changing path runs in dry-run for custom scripts, which have no
// wrapper package of their own to gate this the way homebrew/flatpak/bootc/
// updex do.
func TestMaintenanceScript(t *testing.T) {
	tests := []struct {
		name         string
		dryRun       bool
		title        string
		wantExecute  bool
		wantToast    string
		wantContains []string
	}{
		{
			name:        "live run executes and reports completion",
			dryRun:      false,
			title:       "Clear tmp",
			wantExecute: true,
			wantToast:   "Clear tmp completed",
		},
		{
			name:         "dry-run never executes and previews instead",
			dryRun:       true,
			title:        "Clear tmp",
			wantExecute:  false,
			wantContains: []string{"[DRY-RUN]", "Clear tmp", "no changes made"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MaintenanceScript(tt.dryRun, tt.title)

			if got.Execute != !tt.dryRun {
				t.Errorf("MaintenanceScript(%v, %q).Execute = %v, want %v", tt.dryRun, tt.title, got.Execute, !tt.dryRun)
			}
			if got.Execute != tt.wantExecute {
				t.Errorf("MaintenanceScript(%v, %q).Execute = %v, want %v", tt.dryRun, tt.title, got.Execute, tt.wantExecute)
			}
			if tt.wantToast != "" && got.Toast != tt.wantToast {
				t.Errorf("MaintenanceScript(%v, %q).Toast = %q, want %q", tt.dryRun, tt.title, got.Toast, tt.wantToast)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(got.Toast, want) {
					t.Errorf("MaintenanceScript(%v, %q).Toast = %q, want it to contain %q", tt.dryRun, tt.title, got.Toast, want)
				}
			}
		})
	}
}

// Only a saved setting is recorded. A live attempt always initiates a read,
// and no reply on its own produces an on or off result.
func TestFeatureToggle(t *testing.T) {
	for _, tt := range []struct {
		name   string
		dryRun bool
		enable bool
		err    error
		want   FeatureToggleDecision
	}{
		{"on", false, true, nil, FeatureToggleDecision{Record: true, Recheck: true}},
		{"off", false, false, nil, FeatureToggleDecision{Record: true, Recheck: true}},
		{"dry run on", true, true, nil, FeatureToggleDecision{Toast: "[DRY-RUN] Preview: would turn on Docker — no changes made"}},
		{"dry run off", true, false, nil, FeatureToggleDecision{Toast: "[DRY-RUN] Preview: would turn off Docker — no changes made"}},
		{"failed", false, false, &updex.Error{Message: "The setting could not be saved."}, FeatureToggleDecision{
			Persistent: true, Recheck: true, Toast: "Could not finish turning Docker off. See the console for details.",
			ToastLog: "The setting could not be saved.",
		}},
		{"no permission", false, false, &updex.NotPermittedError{}, FeatureToggleDecision{
			Recheck: true, Toast: "Permission to turn off Docker wasn't given. Nothing changed.",
		}},
		{"not started", false, false, &updex.NotStartedError{Reason: "busy", Err: errors.New("detail for the log")}, FeatureToggleDecision{
			Persistent: true, Recheck: true, Toast: "Could not start turning Docker off. Nothing changed. See the console for details.",
			ToastLog: "busy (detail for the log)",
		}},
		{"connection lost", false, false, &updex.OutcomeUnknownError{Err: errors.New("EOF")}, FeatureToggleDecision{
			Persistent: true, Recheck: true, Toast: "We don't know if Docker was turned off. Checking its current setting.",
			ToastLog: "lost the connection to the updex service: EOF",
		}},
		{"unreadable answer", false, true, &updex.OutcomeUnknownError{Err: errors.New("bad"), Unreadable: true}, FeatureToggleDecision{
			Persistent: true, Recheck: true, Toast: "We don't know if Docker was turned on. Checking its current setting.",
			ToastLog: "cannot read the answer of the updex service: bad",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := FeatureToggle(tt.dryRun, tt.enable, "Docker", tt.err); got != tt.want {
				t.Errorf("= %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// FeatureToggleResult reports an off feature that is still merged, and
// promises the restart stops it only when no component has a link for the
// next boot.
func TestFeatureToggleResultOffButStillRunning(t *testing.T) {
	for _, tt := range []struct {
		name    string
		on      bool
		feature updex.Feature
		want    string
	}{
		{
			name: "off, still running, no link",
			feature: updex.Feature{Name: "docker", Transfers: []string{"docker"}, TransferStatus: []updex.TransferStatus{
				{Component: "docker", RunningVersion: "28.5.1"},
			}},
			want: "Docker is off. No files were removed. It keeps running until the restart.",
		},
		{
			name: "off, still running, still linked",
			feature: updex.Feature{Name: "docker", Transfers: []string{"docker"}, TransferStatus: []updex.TransferStatus{
				{Component: "docker", RunningVersion: "28.5.1", LinkedVersion: "28.5.1"},
			}},
			want: "Docker is off. No files were removed. It keeps running.",
		},
		{
			name: "off, still running, link unreadable",
			feature: updex.Feature{Name: "docker", Transfers: []string{"docker"}, TransferStatus: []updex.TransferStatus{
				{Component: "docker", RunningVersion: "28.5.1", Error: "failed to inspect sysext link: denied"},
			}},
			want: "Docker is off. No files were removed. It keeps running.",
		},
		{
			name:    "off, not running",
			feature: updex.Feature{Name: "docker", Transfers: []string{"docker"}},
			want:    "Docker is off. No files were removed.",
		},
		{
			name: "masked, still running, no link",
			feature: updex.Feature{Name: "docker", Masked: true, Transfers: []string{"docker"}, TransferStatus: []updex.TransferStatus{
				{Component: "docker", RunningVersion: "28.5.1"},
			}},
			want: "This computer's settings keep Docker off. It keeps running until the restart.",
		},
		{
			name: "still off, still running, no link",
			on:   true,
			feature: updex.Feature{Name: "docker", Transfers: []string{"docker"}, TransferStatus: []updex.TransferStatus{
				{Component: "docker", RunningVersion: "28.5.1"},
			}},
			want: "Docker is still off. Another setting may be keeping it off. It keeps running until the restart.",
		},
		{
			name: "on",
			on:   true,
			feature: updex.Feature{Name: "docker", Enabled: true, Transfers: []string{"docker"}, TransferStatus: []updex.TransferStatus{
				{Component: "docker", RunningVersion: "28.5.1", LinkedVersion: "28.5.1"},
			}},
			want: "Docker is on. If it adds an app and the app doesn't appear in search, sign out and back in.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := FeatureToggleResult(tt.on, "Docker", &tt.feature); got != tt.want {
				t.Errorf("FeatureToggleResult = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestFeatureUpdate is the decision table of FeatureUpdate: one row per rule,
// with exact strings.
func TestFeatureUpdate(t *testing.T) {
	transfer := func(mods ...func(*updex.TransferUpdate)) updex.TransferUpdate {
		u := updex.TransferUpdate{Component: "comp"}
		for _, m := range mods {
			m(&u)
		}
		return u
	}
	updated := func(name string) updex.FeatureUpdate {
		return updex.FeatureUpdate{Feature: name, Results: []updex.TransferUpdate{
			transfer(func(u *updex.TransferUpdate) { u.Downloaded = true; u.Linked = true; u.Installed = true }),
		}}
	}
	// pending is updated, but the new version does not run before a restart.
	pending := func(name string) updex.FeatureUpdate {
		f := updated(name)
		f.Results[0].NextActionMessage = "Reboot required to activate changes"
		return f
	}
	current := func(name string) updex.FeatureUpdate {
		return updex.FeatureUpdate{Feature: name, Results: []updex.TransferUpdate{
			transfer(func(u *updex.TransferUpdate) { u.Installed = true }),
		}}
	}
	waiting := func(name, comp, image string) updex.FeatureUpdate {
		return updex.FeatureUpdate{Feature: name, Results: []updex.TransferUpdate{
			transfer(func(u *updex.TransferUpdate) { u.Component = comp; u.NeedsImage = image }),
		}}
	}
	held := func(name, msg string) updex.FeatureUpdate {
		return updex.FeatureUpdate{Feature: name, Results: []updex.TransferUpdate{
			transfer(func(u *updex.TransferUpdate) { u.Held = true; u.NextActionMessage = msg }),
		}}
	}
	failed := func(name, msg string) updex.FeatureUpdate {
		return updex.FeatureUpdate{Feature: name, Results: []updex.TransferUpdate{
			transfer(func(u *updex.TransferUpdate) { u.Error = msg }),
		}}
	}
	activation := &updex.ActivationIncompleteError{Message: "sysext refresh failed: merged"}
	wrapped := &updex.Error{Message: "command failed (exit 1): boom"}

	tests := []struct {
		name           string
		dryRun         bool
		results        []updex.FeatureUpdate
		err            error
		wantToast      string
		wantPersistent bool
		// wantRecheck is the expected FeatureUpdateDecision.Recheck: false for
		// the dry-run rows, true for every row that ran the update.
		wantRecheck bool
	}{
		{
			name:        "dry-run previews and is not persistent",
			dryRun:      true,
			wantToast:   "[DRY-RUN] Preview: features would be updated — no changes made",
			wantRecheck: false,
		},
		{
			name:        "dry-run ignores results and error",
			dryRun:      true,
			results:     []updex.FeatureUpdate{failed("f", "boom")},
			err:         wrapped,
			wantToast:   "[DRY-RUN] Preview: features would be updated — no changes made",
			wantRecheck: false,
		},
		{
			name:           "activation incomplete without results",
			err:            activation,
			wantToast:      "Features merged, but activation did not finish. Reboot to finish.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "activation incomplete with empty results",
			results:        []updex.FeatureUpdate{},
			err:            fmt.Errorf("wrapped: %w", activation),
			wantToast:      "Features merged, but activation did not finish. Reboot to finish.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "other error without results",
			err:            wrapped,
			wantToast:      "Update failed: command failed (exit 1): boom",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:        "a dismissed password question is canceled, not failed",
			err:         fmt.Errorf("wrapped: %w", &updex.NotPermittedError{}),
			wantToast:   "Canceled: Updating features. Administrator permission was not given, so nothing changed.",
			wantRecheck: true,
		},
		{
			name:           "no update ran",
			err:            &updex.NotStartedError{Reason: "the updex update service is not available", Err: errors.New("no such file")},
			wantToast:      "Nothing was updated: the updex update service is not available.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "a lost connection claims neither success nor failure",
			err:            &updex.OutcomeUnknownError{Err: errors.New("EOF")},
			wantToast:      "Snow Manager lost the connection to the update service and does not know whether the update finished. It checks the features again now.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "nil results and nil error do not claim success",
			wantToast:      "Snow Manager could not read the answer of the update service and does not know whether the update finished. It checks the features again now.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "an unreadable answer claims neither success nor failure",
			err:            &updex.OutcomeUnknownError{Unreadable: true, Err: errors.New("boom")},
			wantToast:      "Snow Manager could not read the answer of the update service and does not know whether the update finished. It checks the features again now.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "wrapped unreadable answer with empty results",
			results:        []updex.FeatureUpdate{},
			err:            fmt.Errorf("wrapped: %w", &updex.OutcomeUnknownError{Unreadable: true, Err: errors.New("x")}),
			wantToast:      "Snow Manager could not read the answer of the update service and does not know whether the update finished. It checks the features again now.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:        "empty results report no features",
			results:     []updex.FeatureUpdate{},
			wantToast:   "No enabled features to update.",
			wantRecheck: true,
		},
		{
			name:        "all updated and running",
			results:     []updex.FeatureUpdate{updated("a"), updated("b")},
			wantToast:   "Features updated.",
			wantRecheck: true,
		},
		{
			name:        "updated and current",
			results:     []updex.FeatureUpdate{updated("a"), current("b")},
			wantToast:   "Features updated.",
			wantRecheck: true,
		},
		{
			name:        "one pending restart",
			results:     []updex.FeatureUpdate{updated("a"), pending("b"), current("c")},
			wantToast:   "Features updated. Changes apply after reboot.",
			wantRecheck: true,
		},
		{
			name:        "only current",
			results:     []updex.FeatureUpdate{current("a"), current("b")},
			wantToast:   "Features are already up to date.",
			wantRecheck: true,
		},
		{
			name:           "waiting for image only",
			results:        []updex.FeatureUpdate{waiting("c", "app", "needs image >= 5"), current("a")},
			wantToast:      "Waiting for a newer OS image: c (app: needs image >= 5).",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "held only",
			results:        []updex.FeatureUpdate{held("e", "held at 1 by a rollback of 2")},
			wantToast:      "Held by a rollback: e (held at 1 by a rollback of 2).",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "failed features keep updex's explanation",
			results:        []updex.FeatureUpdate{failed("f", "download failed"), failed("g", "no space")},
			err:            wrapped,
			wantToast:      "Failed: f (download failed); g (no space). Update failed: command failed (exit 1): boom",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name: "every sentence in order",
			results: []updex.FeatureUpdate{
				updated("a"), pending("b"),
				waiting("c", "app", "needs image >= 5"), waiting("d", "lib", "needs image >= 6"),
				held("e", "held"),
				failed("f", "x"), failed("g", "y"),
				current("h"),
			},
			err: wrapped,
			wantToast: "Updated: a, b. " +
				"Waiting for a newer OS image: c (app: needs image >= 5); d (lib: needs image >= 6). " +
				"Held by a rollback: e (held). " +
				"Failed: f (x); g (y). " +
				"A restart may finish activation. " +
				"Update failed: command failed (exit 1): boom",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "updated and waiting with nil error",
			results:        []updex.FeatureUpdate{updated("a"), waiting("c", "app", "needs image >= 5")},
			wantToast:      "Updated: a. Waiting for a newer OS image: c (app: needs image >= 5).",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "pending restart and waiting with nil error",
			results:        []updex.FeatureUpdate{pending("a"), waiting("c", "app", "needs image >= 5")},
			wantToast:      "Updated: a. Waiting for a newer OS image: c (app: needs image >= 5). Changes apply after reboot.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "updated with activation incomplete drops the reboot sentence",
			results:        []updex.FeatureUpdate{pending("a")},
			err:            activation,
			wantToast:      "Updated: a. Extensions merged, but activation did not finish. Reboot to finish.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "failed with activation incomplete",
			results:        []updex.FeatureUpdate{updated("a"), failed("f", "x")},
			err:            fmt.Errorf("joined: %w", activation),
			wantToast:      "Updated: a. Failed: f (x). Extensions merged, but activation did not finish. Reboot to finish.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "pending restart and a failed feature with nil error",
			results:        []updex.FeatureUpdate{pending("a"), failed("f", "x")},
			wantToast:      "Updated: a. Failed: f (x). A restart may finish activation.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "pending restart and an error with no failed feature",
			results:        []updex.FeatureUpdate{pending("a")},
			err:            wrapped,
			wantToast:      "Updated: a. A restart may finish activation. Update failed: command failed (exit 1): boom",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:    "a failed component does not hide that the activation did not finish",
			results: []updex.FeatureUpdate{pending("a"), failed("f", "the disk is full")},
			err:     &updex.Error{Message: "One or more components could not be updated, and the activation of the others did not finish."},
			wantToast: "Updated: a. Failed: f (the disk is full). A restart may finish activation. " +
				"Update failed: One or more components could not be updated, and the activation of the others did not finish.",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "other error with no failed feature appends the error",
			results:        []updex.FeatureUpdate{updated("a")},
			err:            wrapped,
			wantToast:      "Updated: a. Update failed: command failed (exit 1): boom",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "other error with only current features",
			results:        []updex.FeatureUpdate{current("a")},
			err:            wrapped,
			wantToast:      "Update failed: command failed (exit 1): boom",
			wantPersistent: true,
			wantRecheck:    true,
		},
		{
			name:           "activation incomplete with only current features",
			results:        []updex.FeatureUpdate{current("a")},
			err:            activation,
			wantToast:      "Extensions merged, but activation did not finish. Reboot to finish.",
			wantPersistent: true,
			wantRecheck:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FeatureUpdate(tt.dryRun, tt.results, tt.err)
			if got.Toast != tt.wantToast {
				t.Errorf("Toast = %q, want %q", got.Toast, tt.wantToast)
			}
			if strings.HasPrefix(tt.wantToast, "Snow Manager ") {
				wantLog := "ChairLift " + strings.TrimPrefix(tt.wantToast, "Snow Manager ")
				if got.ToastLog != wantLog {
					t.Errorf("ToastLog = %q, want %q", got.ToastLog, wantLog)
				}
			}
			if got.Persistent != tt.wantPersistent {
				t.Errorf("Persistent = %v, want %v", got.Persistent, tt.wantPersistent)
			}
			if got.Recheck != tt.wantRecheck {
				t.Errorf("Recheck = %v, want %v", got.Recheck, tt.wantRecheck)
			}
		})
	}
}

// TestFirmwareInstall covers every row of the decision table, including the
// four live results with and without a readable update list.
func TestFirmwareInstall(t *testing.T) {
	const name = "ThinkPad Embedded Controller"
	listErr := errors.New("fwupdmgr command failed: no daemon")

	tests := []struct {
		name          string
		dryRun        bool
		installErr    error
		report        fwupd.InstallReport
		needsReboot   bool
		needsShutdown bool
		want          FirmwareInstallDecision
	}{
		{
			name:       "install error restores the button",
			installErr: errors.New("device not found"),
			want: FirmwareInstallDecision{
				Toast:          "Firmware install failed: device not found",
				IsError:        true,
				RestoreControl: true,
			},
		},
		{
			name:   "dry-run previews without claiming an install",
			dryRun: true,
			report: fwupd.InstallReport{Result: fwupd.InstallNotApplied},
			want: FirmwareInstallDecision{
				Toast:          "[DRY-RUN] Preview: firmware for ThinkPad Embedded Controller would be installed — no changes made",
				RestoreControl: true,
			},
		},
		{
			name:        "flashed install that needs a restart",
			report:      fwupd.InstallReport{Result: fwupd.InstallFlashed},
			needsReboot: true,
			want: FirmwareInstallDecision{
				Toast:       "Firmware for ThinkPad Embedded Controller installed. Restart to finish.",
				PublishList: true,
			},
		},
		{
			name:          "flashed install that needs a shutdown",
			report:        fwupd.InstallReport{Result: fwupd.InstallFlashed},
			needsShutdown: true,
			want: FirmwareInstallDecision{
				Toast:       "Firmware for ThinkPad Embedded Controller installed. Shut down to finish.",
				PublishList: true,
			},
		},
		{
			name:   "flashed install that needs nothing afterwards",
			report: fwupd.InstallReport{Result: fwupd.InstallFlashed},
			want: FirmwareInstallDecision{
				Toast:       "Firmware for ThinkPad Embedded Controller installed",
				PublishList: true,
			},
		},
		{
			name:   "flashed install whose list could not be read",
			report: fwupd.InstallReport{Result: fwupd.InstallFlashed, ListErr: listErr},
			want: FirmwareInstallDecision{
				Toast:          "Firmware for ThinkPad Embedded Controller installed",
				CompletedLabel: "Installed",
			},
		},
		{
			name:   "staged install that waits for a restart",
			report: fwupd.InstallReport{Result: fwupd.InstallStaged},
			want: FirmwareInstallDecision{
				Toast:       "Firmware for ThinkPad Embedded Controller is ready. Restart the computer to finish.",
				PublishList: true,
			},
		},
		{
			name:   "staged install whose list could not be read",
			report: fwupd.InstallReport{Result: fwupd.InstallStaged, ListErr: listErr},
			want: FirmwareInstallDecision{
				Toast:          "Firmware for ThinkPad Embedded Controller is ready. Restart the computer to finish.",
				CompletedLabel: "Restart required",
			},
		},
		{
			name: "install fwupd did not apply keeps the device listed",
			report: fwupd.InstallReport{
				Result: fwupd.InstallNotApplied,
				Reason: "Needs attention: System is on battery",
			},
			want: FirmwareInstallDecision{
				Toast:       "Firmware for ThinkPad Embedded Controller was not installed: Needs attention: System is on battery",
				IsError:     true,
				PublishList: true,
			},
		},
		{
			name: "not-applied install whose list could not be read",
			report: fwupd.InstallReport{
				Result:  fwupd.InstallNotApplied,
				Reason:  "fwupd did not install the update",
				ListErr: listErr,
			},
			want: FirmwareInstallDecision{
				Toast:          "Firmware for ThinkPad Embedded Controller was not installed: fwupd did not install the update",
				IsError:        true,
				RestoreControl: true,
			},
		},
		{
			name: "unverified outcome is not a success claim",
			report: fwupd.InstallReport{
				Result: fwupd.InstallUnverified,
				Reason: "fwupdmgr does not show the device now; it can be restarting",
			},
			want: FirmwareInstallDecision{
				Toast:       "fwupdmgr finished for ThinkPad Embedded Controller, but Snow Manager could not check the result: fwupdmgr does not show the device now; it can be restarting",
				ToastLog:    "fwupdmgr finished for ThinkPad Embedded Controller, but ChairLift could not check the result: fwupdmgr does not show the device now; it can be restarting",
				IsError:     true,
				PublishList: true,
			},
		},
		{
			name: "unverified outcome with an unreadable list restores the button",
			report: fwupd.InstallReport{
				Result:  fwupd.InstallUnverified,
				Reason:  "fwupdmgr command failed: no daemon",
				ListErr: listErr,
			},
			want: FirmwareInstallDecision{
				Toast:          "fwupdmgr finished for ThinkPad Embedded Controller, but Snow Manager could not check the result: fwupdmgr command failed: no daemon",
				ToastLog:       "fwupdmgr finished for ThinkPad Embedded Controller, but ChairLift could not check the result: fwupdmgr command failed: no daemon",
				IsError:        true,
				RestoreControl: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FirmwareInstall(tt.dryRun, tt.installErr, tt.report, name, tt.needsReboot, tt.needsShutdown)
			if got != tt.want {
				t.Fatalf("FirmwareInstall() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// TestProblemDismiss proves the Problems page's Dismiss decision: under
// dry-run nothing is written or hidden and the toast is a preview; live,
// the dismissal is written and the row hides after the write (ADR-0009).
func TestProblemDismiss(t *testing.T) {
	tests := []struct {
		name   string
		dryRun bool
		want   ProblemDismissDecision
	}{
		{"dry run", true, ProblemDismissDecision{
			Persist: false,
			Hide:    false,
			Toast:   "[DRY-RUN] Preview: dismiss A system service failed — no changes made",
			Log:     "[DRY-RUN] would dismiss problem 27d5ac0722e592bf",
		}},
		{"live", false, ProblemDismissDecision{
			Persist: true,
			Hide:    true,
			Toast:   "Dismissed: A system service failed",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ProblemDismiss(tt.dryRun, "27d5ac0722e592bf", "A system service failed")
			if got != tt.want {
				t.Fatalf("ProblemDismiss = %+v, want %+v", got, tt.want)
			}
			if got.Hide && !got.Persist {
				t.Fatal("a decision hides a row it does not write")
			}
			if tt.dryRun && (!strings.HasPrefix(got.Toast, "[DRY-RUN] Preview:") || !strings.HasSuffix(got.Toast, "— no changes made")) {
				t.Errorf("dry-run toast %q breaks the [DRY-RUN] convention", got.Toast)
			}
		})
	}
	if got := ProblemDismissFailed("A system service failed", errors.New("read-only file system")); got != "Could not dismiss A system service failed: read-only file system" {
		t.Errorf("ProblemDismissFailed = %q", got)
	}
	if got := ProblemDetailsCopied("gnome-shell stopped unexpectedly"); got != "Copied the details of gnome-shell stopped unexpectedly" {
		t.Errorf("ProblemDetailsCopied = %q", got)
	}
}

// TestStageDecisionForImage proves the toast and "treat as current" come from one
// decision, and that only a fresh current record can say "up to date".
func TestStageDecisionForImage(t *testing.T) {
	tests := []struct {
		name        string
		e           ImageStageEvidence
		wantCurrent bool
		wantSuccess bool
		wantToast   string
	}{
		{"nothing proven", ImageStageEvidence{}, false, false, pageview.UnconfirmedImageCheck},
		{"fresh current", ImageStageEvidence{FreshCurrent: true}, true, false, currentStageToast},
		{"fresh failed", ImageStageEvidence{FreshFailed: true}, false, false, pageview.FailedImageCheck},
		{"held", ImageStageEvidence{Held: true}, false, false, pageview.HeldRollbackSubtitle("")},
		{"staged over held", ImageStageEvidence{Staged: true, Held: true}, false, true, readyStageToast},
		{"staged over current", ImageStageEvidence{Staged: true, FreshCurrent: true}, false, true, readyStageToast},
		{"held over current", ImageStageEvidence{Held: true, FreshCurrent: true}, false, false, pageview.HeldRollbackSubtitle("")},
		{"dry run over everything", ImageStageEvidence{DryRun: true, Staged: true, FreshCurrent: true}, false, false, BootcStage(true, false)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ImageStage(tt.e)
			if got.Current != tt.wantCurrent || got.Success != tt.wantSuccess || got.Toast != tt.wantToast {
				t.Errorf("ImageStage(%+v) = %+v", tt.e, got)
			}
		})
	}
	for _, msg := range []string{pageview.HeldRollbackSubtitle(""), pageview.UnconfirmedImageCheck} {
		if strings.Contains(msg, "up to date") || strings.Contains(strings.ToLower(msg), "roll") && msg == pageview.UnconfirmedImageCheck {
			t.Errorf("%q claims too much", msg)
		}
	}
}
