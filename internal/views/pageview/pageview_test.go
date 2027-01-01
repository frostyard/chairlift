package pageview

import (
	"bufio"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestApplicationRowsCoverEveryPresentation(t *testing.T) {
	tests := []struct {
		name string
		got  Row
		want Row
	}{
		{
			name: "bundle without description",
			got:  BrewBundle("Workstation", "", "/bundles/Workstation.Brewfile"),
			want: Row{Title: "Workstation", Subtitle: "/bundles/Workstation.Brewfile"},
		},
		{
			name: "bundle with description",
			got:  BrewBundle("Workstation", "Developer tools", "/bundles/Workstation.Brewfile"),
			want: Row{Title: "Workstation", Subtitle: "Developer tools — /bundles/Workstation.Brewfile"},
		},
		{
			name: "typed search result",
			got:  SearchResult("firefox", "Cask"),
			want: Row{Title: "firefox", Subtitle: "Cask"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("presentation = %#v, want %#v", tt.got, tt.want)
			}
		})
	}
}

func TestUpdateRowsCoverEveryPresentation(t *testing.T) {
	tapTests := []struct {
		name     string
		formulae []string
		casks    []string
		want     Row
	}{
		{
			name:     "qualified and unqualified packages",
			formulae: []string{"vendor/tools/demo", "plain"},
			casks:    []string{"vendor/apps/gui"},
			want: Row{
				Title:    "vendor/tap",
				Subtitle: "3 installed: demo, plain, gui",
			},
		},
		{
			name: "no packages",
			want: Row{Title: "vendor/tap", Subtitle: "0 installed: "},
		},
	}
	for _, tt := range tapTests {
		t.Run("untrusted tap/"+tt.name, func(t *testing.T) {
			got := UntrustedTap("vendor/tap", tt.formulae, tt.casks)
			if got != tt.want {
				t.Fatalf("UntrustedTap() = %#v, want %#v", got, tt.want)
			}
		})
	}

	updateTests := []struct {
		name         string
		version      string
		installation string
		want         Row
	}{
		{
			name: "system update without version",
			want: Row{Title: "Firefox", Subtitle: "org.mozilla.firefox"},
		},
		{
			name:    "system update with version",
			version: "129.0",
			want:    Row{Title: "Firefox", Subtitle: "org.mozilla.firefox → 129.0"},
		},
		{
			name:         "user update without version",
			installation: "user",
			want:         Row{Title: "Firefox", Subtitle: "org.mozilla.firefox (user)"},
		},
		{
			name:         "user update with version",
			version:      "129.0",
			installation: "user",
			want:         Row{Title: "Firefox", Subtitle: "org.mozilla.firefox → 129.0 (user)"},
		},
	}
	for _, tt := range updateTests {
		t.Run("Flatpak/"+tt.name, func(t *testing.T) {
			got := FlatpakUpdate("Firefox", "org.mozilla.firefox", tt.version, tt.installation)
			if got != tt.want {
				t.Fatalf("FlatpakUpdate() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestFlatpakActionName(t *testing.T) {
	app := func(name, id, branch, installation string) FlatpakApp {
		return FlatpakApp{Name: name, ApplicationID: id, Branch: branch, Installation: installation}
	}
	stableUser := app("Calculator", "org.example.Calculator", "stable", "user")
	stableSystem := app("Calculator", "org.example.Calculator", "stable", "system")
	betaUser := app("Calculator", "org.example.Calculator", "beta", "user")

	tests := []struct {
		name   string
		target FlatpakApp
		others []FlatpakApp
		want   string
	}{
		{
			name:   "single copy",
			target: stableUser,
			others: []FlatpakApp{stableUser},
			want:   "Calculator",
		},
		{
			name:   "unrelated app",
			target: stableUser,
			others: []FlatpakApp{stableUser, app("Calendar", "org.example.Calendar", "stable", "user")},
			want:   "Calculator",
		},
		{
			name:   "missing name",
			target: app(" ", "org.example.Calculator", "stable", "user"),
			want:   "org.example.Calculator",
		},
		{
			name:   "user of two scopes",
			target: stableUser,
			others: []FlatpakApp{stableUser, stableSystem},
			want:   "Calculator (your account)",
		},
		{
			name:   "system of two scopes",
			target: stableSystem,
			others: []FlatpakApp{stableUser, stableSystem},
			want:   "Calculator (system installation)",
		},
		{
			name:   "stable of two branches",
			target: stableUser,
			others: []FlatpakApp{stableUser, betaUser},
			want:   "Calculator (stable)",
		},
		{
			name:   "beta of two branches",
			target: betaUser,
			others: []FlatpakApp{stableUser, betaUser},
			want:   "Calculator (beta)",
		},
		{
			name:   "missing name with two branches",
			target: app("", "org.example.Calculator", "beta", "user"),
			others: []FlatpakApp{stableUser, app("", "org.example.Calculator", "beta", "user")},
			want:   "org.example.Calculator (beta)",
		},
		{
			name:   "first of two apps with one name",
			target: app("Calculator", "org.example.One", "stable", "user"),
			others: []FlatpakApp{
				app("Calculator", "org.example.One", "stable", "user"),
				app("Calculator", "org.example.Two", "stable", "user"),
			},
			want: "Calculator (org.example.One)",
		},
		{
			name:   "second of two apps with one name",
			target: app("Calculator", "org.example.Two", "stable", "user"),
			others: []FlatpakApp{
				app("Calculator", "org.example.One", "stable", "user"),
				app("Calculator", "org.example.Two", "stable", "user"),
			},
			want: "Calculator (org.example.Two)",
		},
		{
			name:   "branch distinguishes apps with one name",
			target: app("Calculator", "org.example.One", "beta", "user"),
			others: []FlatpakApp{
				app("Calculator", "org.example.One", "beta", "user"),
				app("Calculator", "org.example.Two", "stable", "user"),
			},
			want: "Calculator (beta)",
		},
		{
			name:   "combination distinguishes three copies",
			target: stableUser,
			others: []FlatpakApp{stableUser, betaUser, stableSystem},
			want:   "Calculator (stable, your account)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FlatpakActionName(tt.target, tt.others); got != tt.want {
				t.Errorf("FlatpakActionName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBootcUpdateSubtitlesCoverEveryState(t *testing.T) {
	tests := []struct {
		name    string
		staged  bool
		version string
		want    string
	}{
		{
			name: "not staged",
			want: "Check for and download the latest system image",
		},
		{
			name:   "staged without version",
			staged: true,
			want:   "Update ready — restart to apply",
		},
		{
			name:    "staged with version",
			staged:  true,
			version: "42.1",
			want:    "Update 42.1 ready — restart to apply",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BootcUpdateSubtitle(tt.staged, tt.version); got != tt.want {
				t.Fatalf("BootcUpdateSubtitle(%v, %q) = %q, want %q", tt.staged, tt.version, got, tt.want)
			}
		})
	}

	resultTests := []struct {
		name        string
		staged      bool
		version     string
		lastMessage string
		want        string
	}{
		{
			name:   "staged with version",
			staged: true, version: "42.1", lastMessage: "ignored",
			want: "Update 42.1 ready — restart to apply",
		},
		{
			name:   "staged without version",
			staged: true, lastMessage: "ignored",
			want: "Update ready — restart to apply",
		},
		{
			name:        "current with script message",
			lastMessage: "No update available",
			want:        "No update available",
		},
		{
			name: "current without script message",
			want: "System is up to date",
		},
	}
	for _, tt := range resultTests {
		t.Run("stage result/"+tt.name, func(t *testing.T) {
			got := BootcStageResultSubtitle(tt.staged, tt.version, tt.lastMessage)
			if got != tt.want {
				t.Fatalf(
					"BootcStageResultSubtitle(%v, %q, %q) = %q, want %q",
					tt.staged,
					tt.version,
					tt.lastMessage,
					got,
					tt.want,
				)
			}
		})
	}
}

func TestSysupdateSubtitlesCoverEveryOutcome(t *testing.T) {
	// The expected checked-time rendering is derived through the same
	// time.Parse/Local path the formatter uses, so the assertion is
	// timezone-independent without weakening to a substring match.
	checkedAt := "2026-08-10T20:08:01-06:00"
	parsed, err := time.Parse(time.RFC3339, checkedAt)
	if err != nil {
		t.Fatal(err)
	}
	checkedClock := parsed.Local().Format("15:04")
	now := parsed.Add(time.Second)

	tests := []struct {
		name                        string
		outcome, version, checkedAt string
		deferred                    bool
		want                        string
	}{
		{
			name:    "staged with version",
			outcome: "staged", version: "20260810200801",
			want: "Update 20260810200801 ready — restart to apply",
		},
		{
			name:    "staged without version",
			outcome: "staged",
			want:    "Update ready — restart to apply",
		},
		{
			name:    "current with check time",
			outcome: "current", checkedAt: checkedAt,
			want: "Up to date · checked " + checkedClock,
		},
		{
			name:    "current with unparseable check time",
			outcome: "current", checkedAt: "not-a-time",
			want: "Not checked yet",
		},
		{
			name:    "failed",
			outcome: "failed", checkedAt: checkedAt,
			want: "Update check failed. It didn't prepare an update.",
		},
		{
			name: "idle fresh boot",
			want: "Not checked yet",
		},
		{
			name:     "deferred with no check",
			deferred: true, want: DeferredUpdateNote,
		},
		{
			name:    "deferred beside an old current check does not claim up to date",
			outcome: "current", checkedAt: checkedAt,
			deferred: true, want: DeferredUpdateNote,
		},
		{
			name:    "deferred beside a failed check says only the scheduled decision",
			outcome: "failed", checkedAt: checkedAt,
			deferred: true, want: DeferredUpdateNote,
		},
		{
			name:    "held rollback wins over the deferral marker",
			outcome: "held-rollback", checkedAt: checkedAt,
			deferred: true,
			want:     "At the last check (" + checkedClock + "), the published update matched another installed version. This check didn't prepare an update for restart.",
		},
		{
			name:    "staged wins over the deferral marker",
			outcome: "staged", version: "20260810200801",
			deferred: true, want: "Update 20260810200801 ready — restart to apply",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SysupdateUpdateSubtitle(tt.outcome, tt.version, tt.checkedAt, tt.deferred, now)
			if got != tt.want {
				t.Fatalf("SysupdateUpdateSubtitle(%q, %q, %q, %v) = %q, want %q",
					tt.outcome, tt.version, tt.checkedAt, tt.deferred, got, tt.want)
			}
		})
	}

	// A record from another day says so.
	later := SysupdateUpdateSubtitle("current", "", checkedAt, false, now.Add(24*time.Hour))
	if want := "Up to date · checked yesterday at " + checkedClock; later != want {
		t.Errorf("a day later = %q, want %q", later, want)
	}
}

func TestFeatureRow(t *testing.T) {
	if got, want := Feature("gaming", "Gaming support"), (Row{Title: "Gaming support", Subtitle: "gaming"}); got != want {
		t.Fatalf("Feature() = %#v, want %#v", got, want)
	}
}

func TestHelpResourcesOmitEmptyChat(t *testing.T) {
	got := HelpResources("website", "issues", "")
	want := []HelpResource{
		{Title: "Website", URL: "website"},
		{Title: "Report Issues", URL: "issues"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HelpResources() with no chat = %#v, want %#v", got, want)
	}
}

func TestHelpResourcesPreserveConfiguredOrder(t *testing.T) {
	got := HelpResources("https://example.test", "", "https://chat.example.test")
	want := []HelpResource{
		{Title: "Website", URL: "https://example.test"},
		{Title: "Community Discussions", URL: "https://chat.example.test"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HelpResources() = %#v, want %#v", got, want)
	}

	all := HelpResources("website", "issues", "chat")
	if len(all) != 3 || all[1] != (HelpResource{Title: "Report Issues", URL: "issues"}) {
		t.Fatalf("HelpResources(all configured) = %#v, want all three resources in display order", all)
	}
	if none := HelpResources("", "", ""); len(none) != 0 {
		t.Fatalf("HelpResources(empty) = %#v, want no resources", none)
	}
}

func TestMaintenanceCommandsPreservePrivilegeBoundary(t *testing.T) {
	tests := []struct {
		name string
		sudo bool
		want Command
	}{
		{
			name: "unprivileged",
			want: Command{Name: "/usr/bin/cleanup"},
		},
		{
			name: "privileged",
			sudo: true,
			want: Command{Name: "pkexec", Args: []string{"/usr/bin/cleanup"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MaintenanceCommand("/usr/bin/cleanup", tt.sudo)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("MaintenanceCommand() = %#v, want %#v", got, tt.want)
			}
			if got.Privileged() != tt.sudo {
				t.Errorf("Privileged() = %v, want %v", got.Privileged(), tt.sudo)
			}
		})
	}
}

func TestSystemOSReleaseParsing(t *testing.T) {
	input := strings.NewReader(`
# comment
NAME="Snow Linux"
VERSION_ID='42'
HOME_URL=https://snow.example.test
BROKEN

`)
	got, err := ParseOSRelease(input)
	if err != nil {
		t.Fatalf("ParseOSRelease() error = %v", err)
	}
	want := []OSReleaseEntry{
		{Key: "NAME", Title: "Name", Value: "Snow Linux"},
		{Key: "VERSION_ID", Title: "Version Id", Value: "42"},
		{Key: "HOME_URL", Title: "Home Url", Value: "https://snow.example.test", IsURL: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseOSRelease() = %#v, want %#v", got, want)
	}

	tooLong := strings.NewReader(strings.Repeat("x", bufio.MaxScanTokenSize+1))
	if _, err := ParseOSRelease(tooLong); err == nil {
		t.Fatal("ParseOSRelease() error = nil for an overlong input line")
	}
}

func TestSystemDigestShortening(t *testing.T) {
	tests := []struct {
		name   string
		digest string
		want   string
	}{
		{name: "empty"},
		{name: "short", digest: "sha256:1234", want: "sha256:1234"},
		{name: "exact boundary", digest: "1234567890123456789", want: "1234567890123456789"},
		{name: "truncated", digest: "12345678901234567890", want: "1234567890123456789..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShortDigest(tt.digest); got != tt.want {
				t.Fatalf("ShortDigest(%q) = %q, want %q", tt.digest, got, tt.want)
			}
		})
	}
}

func TestFirmwareUpdateRows(t *testing.T) {
	tests := []struct {
		name                       string
		deviceName, vendor         string
		currentVersion, newVersion string
		want                       Row
	}{
		{
			name:           "vendor and both versions",
			deviceName:     "ThinkPad Embedded Controller",
			vendor:         "Lenovo",
			currentVersion: "1.2",
			newVersion:     "1.3",
			want:           Row{Title: "ThinkPad Embedded Controller", Subtitle: "Lenovo · 1.2 → 1.3"},
		},
		{
			name:           "no vendor keeps the transition",
			deviceName:     "Thunderbolt Dock",
			currentVersion: "1.0",
			newVersion:     "2.0",
			want:           Row{Title: "Thunderbolt Dock", Subtitle: "1.0 → 2.0"},
		},
		{
			name:       "no current version keeps the new one",
			deviceName: "Thunderbolt Dock",
			vendor:     "Frostyard",
			newVersion: "2.0",
			want:       Row{Title: "Thunderbolt Dock", Subtitle: "Frostyard · 2.0"},
		},
		{
			name:           "no new version keeps the current one",
			deviceName:     "Thunderbolt Dock",
			vendor:         "Frostyard",
			currentVersion: "1.0",
			want:           Row{Title: "Thunderbolt Dock", Subtitle: "Frostyard · 1.0"},
		},
		{
			name: "empty device name falls back to a generic title",
			want: Row{Title: "Unknown device"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FirmwareUpdate(tt.deviceName, tt.vendor, tt.currentVersion, tt.newVersion)
			if got != tt.want {
				t.Fatalf("FirmwareUpdate() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestFirmwareBlockedUpdateRows(t *testing.T) {
	tests := []struct {
		name                       string
		deviceName, vendor         string
		currentVersion, newVersion string
		reason                     string
		want                       Row
	}{
		{
			name:           "blocked device keeps its version text and adds the reason",
			deviceName:     "ThinkPad Embedded Controller",
			vendor:         "Lenovo",
			currentVersion: "1.2",
			newVersion:     "1.3",
			reason:         "Needs attention: Not enough battery power",
			want: Row{
				Title:    "ThinkPad Embedded Controller",
				Subtitle: "Lenovo · 1.2 → 1.3 · Needs attention: Not enough battery power",
			},
		},
		{
			name:       "blocked device without vendor or versions",
			deviceName: "Keyboard",
			reason:     "This device cannot be updated now",
			want:       Row{Title: "Keyboard", Subtitle: "This device cannot be updated now"},
		},
		{
			name:       "empty reason keeps the normal text",
			deviceName: "Keyboard",
			vendor:     "Frostyard",
			newVersion: "1.1",
			want:       Row{Title: "Keyboard", Subtitle: "Frostyard · 1.1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FirmwareBlockedUpdate(tt.deviceName, tt.vendor, tt.currentVersion, tt.newVersion, tt.reason)
			if got != tt.want {
				t.Fatalf("FirmwareBlockedUpdate() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestFirmwareUpdateSubtitleStates(t *testing.T) {
	tests := []struct {
		name           string
		count          int
		err            error
		retainedRows   int
		wantSubtitle   string
		wantExpandable bool
	}{
		{name: "none found", count: 0, wantSubtitle: "No firmware updates found"},
		{name: "one", count: 1, wantSubtitle: "1 firmware update available", wantExpandable: true},
		{name: "several", count: 3, wantSubtitle: "3 firmware updates available", wantExpandable: true},
		{
			name:         "error with no retained rows cannot expand",
			count:        0,
			err:          errors.New("could not reach the daemon"),
			wantSubtitle: "Error checking firmware updates: could not reach the daemon",
		},
		{
			name:           "error with retained rows keeps them reachable",
			count:          0,
			err:            errors.New("could not reach the daemon"),
			retainedRows:   2,
			wantSubtitle:   "Error checking firmware updates: could not reach the daemon",
			wantExpandable: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FirmwareUpdatesSubtitle(tt.count, tt.err, tt.retainedRows)
			want := Status{Subtitle: tt.wantSubtitle, Expandable: tt.wantExpandable}
			if got != want {
				t.Fatalf("FirmwareUpdatesSubtitle() = %#v, want %#v", got, want)
			}
		})
	}
}

func TestFirmwareInstallConfirmation(t *testing.T) {
	const powerWarning = "Do not turn off or unplug the computer during the update. Keep the power connected."
	const noRestart = "Snow Manager will not restart the computer for you."

	tests := []struct {
		name                       string
		deviceName, newVersion     string
		needsReboot, needsShutdown bool
		wantHeading                string
		wantBody                   []string
		absentBody                 []string
	}{
		{
			name:        "restart needed",
			deviceName:  "ThinkPad Embedded Controller",
			newVersion:  "1.3",
			needsReboot: true,
			wantHeading: "Install firmware for ThinkPad Embedded Controller?",
			wantBody: []string{
				"Version 1.3 will be installed.",
				powerWarning,
				"The computer must restart to finish the update.",
				noRestart,
			},
			absentBody: []string{"must shut down", "disconnect while they update"},
		},
		{
			name:          "shutdown needed",
			deviceName:    "Thunderbolt Dock",
			newVersion:    "2.0",
			needsShutdown: true,
			wantHeading:   "Install firmware for Thunderbolt Dock?",
			wantBody: []string{
				powerWarning,
				"The computer must shut down to finish the update.",
				noRestart,
			},
			absentBody: []string{"must restart", "disconnect while they update"},
		},
		{
			name:        "no restart or shutdown",
			deviceName:  "Keyboard",
			newVersion:  "1.1",
			wantHeading: "Install firmware for Keyboard?",
			wantBody: []string{
				powerWarning,
				"Some devices restart or disconnect while they update.",
				noRestart,
			},
			absentBody: []string{"must restart", "must shut down"},
		},
		{
			name:        "unknown device without a version",
			wantHeading: "Install firmware for Unknown device?",
			wantBody:    []string{powerWarning, noRestart},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			heading, body := FirmwareInstallConfirmation(tt.deviceName, tt.newVersion, tt.needsReboot, tt.needsShutdown)
			if heading != tt.wantHeading {
				t.Errorf("heading = %q, want %q", heading, tt.wantHeading)
			}
			for _, want := range tt.wantBody {
				if !strings.Contains(body, want) {
					t.Errorf("body = %q, want it to contain %q", body, want)
				}
			}
			for _, absent := range tt.absentBody {
				if strings.Contains(body, absent) {
					t.Errorf("body = %q, must not contain %q", body, absent)
				}
			}
		})
	}
}

func TestHeldAndUnconfirmedSubtitlesAreNeutral(t *testing.T) {
	held := HeldRollbackSubtitle("2026-11-10T11:00:57-05:00")
	if !strings.HasPrefix(held, "At the last check (") || !strings.Contains(held, "matched another installed version") {
		t.Errorf("HeldRollbackSubtitle = %q", held)
	}
	if got := HeldRollbackSubtitle("garbage"); strings.Contains(got, "(") {
		t.Errorf("an unparseable time is shown: %q", got)
	}
	if got := SysupdateUpdateSubtitle("held-rollback", "", "", false, time.Now()); !strings.HasPrefix(got, "At the last check,") {
		t.Errorf("SysupdateUpdateSubtitle(held-rollback) = %q", got)
	}
	for _, bad := range []string{"you are", "now on", "connection is metered"} {
		if strings.Contains(DeferredUpdateNote, bad) {
			t.Errorf("DeferredUpdateNote %q claims the live connection: %q", DeferredUpdateNote, bad)
		}
	}
	for _, text := range []string{held, UnconfirmedSubtitle(false, ""), UnconfirmedSubtitle(true, "2026-11-10T11:00:57-05:00")} {
		for _, bad := range []string{"rolled back", "downgrade", "up to date)", " now"} {
			if strings.Contains(text, bad) {
				t.Errorf("%q contains %q", text, bad)
			}
		}
	}
	if got := UnconfirmedSubtitle(true, ""); !strings.Contains(got, "Last known up to date") {
		t.Errorf("UnconfirmedSubtitle = %q", got)
	}
}
