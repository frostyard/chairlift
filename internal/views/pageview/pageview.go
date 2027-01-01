// Package pageview derives widget-independent page content for the views package.
package pageview

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/frostyard/chairlift/internal/launchmode"
)

// Row is the text displayed by a view row.
type Row struct {
	Title    string
	Subtitle string
}

// HelpResource is one configured link on the Help page.
type HelpResource struct {
	Title string
	URL   string
}

// Command is the executable and arguments for a configured maintenance action.
type Command struct {
	Name string
	Args []string
}

// Privileged reports whether the command runs as root through pkexec, so
// nothing but pkexec itself can be signaled.
func (c Command) Privileged() bool { return c.Name == "pkexec" }

// OSReleaseEntry is one parsed field from an os-release file.
type OSReleaseEntry struct {
	Key   string
	Title string
	Value string
	IsURL bool
}

// BrewBundle returns the row text for a configured Homebrew bundle.
func BrewBundle(name, description, path string) Row {
	subtitle := path
	if description != "" {
		subtitle = fmt.Sprintf("%s — %s", description, path)
	}
	return Row{Title: name, Subtitle: subtitle}
}

// SearchResult returns the row text for a Homebrew search result.
func SearchResult(name, kind string) Row {
	return Row{Title: name, Subtitle: kind}
}

// UntrustedTap returns the row text for an untrusted Homebrew tap.
func UntrustedTap(name string, formulae, casks []string) Row {
	packages := make([]string, 0, len(formulae)+len(casks))
	for _, names := range [][]string{formulae, casks} {
		for _, packageName := range names {
			if i := strings.LastIndex(packageName, "/"); i >= 0 {
				packageName = packageName[i+1:]
			}
			packages = append(packages, packageName)
		}
	}
	return Row{
		Title:    name,
		Subtitle: fmt.Sprintf("%d installed: %s", len(packages), strings.Join(packages, ", ")),
	}
}

// FlatpakApp identifies one installed copy for action-message presentation.
type FlatpakApp struct {
	Name          string
	ApplicationID string
	Branch        string
	Installation  string
}

// FlatpakName returns an app's reported name, or its ID when the name is blank.
func FlatpakName(name, applicationID string) string {
	if strings.TrimSpace(name) == "" {
		return applicationID
	}
	return name
}

// FlatpakActionName names an app in an action result. When another known copy
// has the same ID or name, it adds the fewest fields that distinguish this
// copy: branch, installation, ID, then a combination. A single copy keeps just
// its name.
func FlatpakActionName(app FlatpakApp, others []FlatpakApp) string {
	name := FlatpakName(app.Name, app.ApplicationID)
	conflicts := make([]FlatpakApp, 0, len(others))
	for _, other := range others {
		if flatpakSameCopy(app, other) {
			continue
		}
		otherName := FlatpakName(other.Name, other.ApplicationID)
		if other.ApplicationID == app.ApplicationID || otherName == name {
			conflicts = append(conflicts, other)
		}
	}
	if len(conflicts) == 0 {
		return name
	}

	qualifiers := [][]string{
		{"branch"},
		{"installation"},
		{"applicationID"},
		{"branch", "installation"},
		{"branch", "applicationID"},
		{"installation", "applicationID"},
		{"branch", "installation", "applicationID"},
	}
	for _, fields := range qualifiers {
		parts := make([]string, 0, len(fields))
		for _, field := range fields {
			if value := flatpakActionField(app, field); value != "" {
				parts = append(parts, value)
			}
		}
		if len(parts) == 0 || !flatpakActionFieldsDistinguish(app, conflicts, fields) {
			continue
		}
		return fmt.Sprintf("%s (%s)", name, strings.Join(parts, ", "))
	}
	return name
}

func flatpakSameCopy(a, b FlatpakApp) bool {
	return a.ApplicationID == b.ApplicationID &&
		flatpakActionField(a, "branch") == flatpakActionField(b, "branch") &&
		a.Installation == b.Installation
}

func flatpakActionFieldsDistinguish(app FlatpakApp, conflicts []FlatpakApp, fields []string) bool {
	for _, other := range conflicts {
		same := true
		for _, field := range fields {
			if flatpakActionField(app, field) != flatpakActionField(other, field) {
				same = false
				break
			}
		}
		if same {
			return false
		}
	}
	return true
}

func flatpakActionField(app FlatpakApp, field string) string {
	switch field {
	case "branch":
		if app.Branch == "" {
			return "stable"
		}
		return app.Branch
	case "installation":
		switch app.Installation {
		case "user":
			return "your account"
		case "system":
			return "system installation"
		default:
			return app.Installation
		}
	case "applicationID":
		return app.ApplicationID
	default:
		return ""
	}
}

// FlatpakUpdate returns the row text for an available Flatpak update.
func FlatpakUpdate(name, applicationID, newVersion, installation string) Row {
	subtitle := applicationID
	if newVersion != "" {
		subtitle = fmt.Sprintf("%s → %s", applicationID, newVersion)
	}
	if installation == "user" {
		subtitle += " (user)"
	}
	return Row{Title: FlatpakName(name, applicationID), Subtitle: subtitle}
}

// BootcUpdateSubtitle returns the system-update expander subtitle.
func BootcUpdateSubtitle(staged bool, version string) string {
	if !staged {
		return "Check for and download the latest system image"
	}
	if version == "" {
		return "Update ready — restart to apply"
	}
	return fmt.Sprintf("Update %s ready — restart to apply", version)
}

// BootcStageResultSubtitle returns the subtitle after a staging action completes.
func BootcStageResultSubtitle(staged bool, version, lastMessage string) string {
	if staged {
		return BootcUpdateSubtitle(true, version)
	}
	if lastMessage != "" {
		return lastMessage
	}
	return "System is up to date"
}

// DeferredUpdateNote explains why Snow's timer put off the last scheduled
// update when no higher-priority system image note applies. It describes a
// past decision, not the live connection.
const DeferredUpdateNote = "Last scheduled update was put off because the connection was metered"

// SysupdateUpdateSubtitle returns the system image source's line from the
// /run/snosi state-file presentation (the outcome grammar is
// internal/sysupdate.Status.Presentation's):
// "staged" shows the pending version, "held-rollback" explains the hold,
// "current" shows the time of the check, and "failed" prompts a retry.
// A deferral not superseded by a check shows DeferredUpdateNote unless the
// staged or held-rollback line takes precedence. Without any of those results, or a
// readable time for a current record, the line is "Not checked yet".
func SysupdateUpdateSubtitle(outcome, version, checkedAt string, deferred bool, now time.Time) string {
	switch {
	case outcome == "staged":
		return BootcUpdateSubtitle(true, version)
	case outcome == "held-rollback":
		return HeldRollbackSubtitle(checkedAt)
	case deferred:
		return DeferredUpdateNote
	}
	switch outcome {
	case "current":
		if at, err := time.Parse(time.RFC3339, checkedAt); err == nil {
			// The day shows only when it is not today.
			return "Up to date · checked " + strings.TrimPrefix(whenText(at, now, time.Local), "today at ")
		}
	case "failed":
		return FailedImageCheck
	}
	return "Not checked yet"
}

// HeldRollbackWhy is the few-word reason of the held system image item.
const HeldRollbackWhy = "matches another installed version"

// FailedImageCheck is the result of a check recorded as failed.
const FailedImageCheck = "Update check failed. It didn't prepare an update."

// UnconfirmedImageCheck carries no claim about the result of the latest check.
const UnconfirmedImageCheck = "Couldn't confirm the update check. Check again later."

// HeldRollbackSubtitle is the note of a system image whose published digest
// equals the rollback deployment. The wording is neutral on purpose: the
// match proves neither direction of version movement nor who started it,
// and the check time is the last known one, not now.
func HeldRollbackSubtitle(checkedAt string) string {
	text := "At the last check, the published update matched another installed version."
	if formatted := formatCheckedAt(checkedAt); formatted != "" {
		text = fmt.Sprintf("At the last check (%s), the published update matched another installed version.", formatted)
	}
	return text + " This check didn't prepare an update for restart."
}

// UnconfirmedSubtitle is the note after a stage run that staged nothing and
// left no affirmative record of its own check: the host is neither shown
// as current nor as failed. When an earlier record said current, that stays
// visible as the last known state, with its own check time.
func UnconfirmedSubtitle(lastKnownCurrent bool, checkedAt string) string {
	if lastKnownCurrent {
		if formatted := formatCheckedAt(checkedAt); formatted != "" {
			return UnconfirmedImageCheck + fmt.Sprintf(" Last known up to date (checked %s).", formatted)
		}
		return UnconfirmedImageCheck + " Last known up to date."
	}
	return UnconfirmedImageCheck
}

// formatCheckedAt renders a stager ISO-8601 timestamp as a local wall-clock
// time, or "" when unparseable.
func formatCheckedAt(checkedAt string) string {
	parsed, err := time.Parse(time.RFC3339, checkedAt)
	if err != nil {
		return ""
	}
	return parsed.Local().Format("15:04")
}

// Feature returns the initial row text for an updex feature.
func Feature(name, description string) Row {
	return Row{Title: description, Subtitle: name}
}

// HelpResources returns configured Help links in their display order.
func HelpResources(website, issues, chat string) []HelpResource {
	candidates := []HelpResource{
		{Title: "Website", URL: website},
		{Title: "Report Issues", URL: issues},
		{Title: "Community Discussions", URL: chat},
	}
	resources := make([]HelpResource, 0, len(candidates))
	for _, resource := range candidates {
		if resource.URL != "" {
			resources = append(resources, resource)
		}
	}
	return resources
}

// MaintenanceCommand returns the invocation for a configured maintenance action.
func MaintenanceCommand(script string, sudo bool) Command {
	if sudo {
		return Command{Name: "pkexec", Args: []string{script}}
	}
	return Command{Name: script}
}

// ParseOSRelease parses displayable fields from an os-release stream.
func ParseOSRelease(reader io.Reader) ([]OSReleaseEntry, error) {
	var entries []OSReleaseEntry
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}

		parts := strings.SplitN(line, "=", 2)
		key := parts[0]
		value := strings.Trim(parts[1], "\"'")
		readableKey := strings.ReplaceAll(key, "_", " ")
		readableKey = cases.Title(language.English).String(strings.ToLower(readableKey))

		entries = append(entries, OSReleaseEntry{
			Key:   key,
			Title: readableKey,
			Value: value,
			IsURL: strings.HasSuffix(key, "URL"),
		})
	}
	return entries, scanner.Err()
}

// ShortDigest returns a compact bootc digest for display.
func ShortDigest(digest string) string {
	if len(digest) > 19 {
		return digest[:19] + "..."
	}
	return digest
}

// Status is display text plus whether its container may expand.
type Status struct {
	Subtitle   string
	Expandable bool
}

// FirmwareUpdate returns the row text for an available firmware update: the
// device name (or "Unknown device"), and a subtitle built from the vendor and
// the version transition. Empty parts are omitted rather than left as gaps.
func FirmwareUpdate(name, vendor, currentVersion, newVersion string) Row {
	title := name
	if title == "" {
		title = "Unknown device"
	}

	parts := make([]string, 0, 2)
	if vendor != "" {
		parts = append(parts, vendor)
	}
	if versions := versionTransition(currentVersion, newVersion); versions != "" {
		parts = append(parts, versions)
	}

	return Row{Title: title, Subtitle: strings.Join(parts, " · ")}
}

// FirmwareBlockedUpdate returns the row text for a device whose update cannot
// be installed now: the same text FirmwareUpdate gives, plus the reason fwupd
// reports. The row has no install control, so the reason must be visible.
func FirmwareBlockedUpdate(name, vendor, currentVersion, newVersion, reason string) Row {
	row := FirmwareUpdate(name, vendor, currentVersion, newVersion)

	parts := make([]string, 0, 2)
	if row.Subtitle != "" {
		parts = append(parts, row.Subtitle)
	}
	if reason != "" {
		parts = append(parts, reason)
	}

	return Row{Title: row.Title, Subtitle: strings.Join(parts, " · ")}
}

// versionTransition renders the version change, keeping only the parts that
// are known.
func versionTransition(currentVersion, newVersion string) string {
	switch {
	case currentVersion != "" && newVersion != "":
		return fmt.Sprintf("%s → %s", currentVersion, newVersion)
	case newVersion != "":
		return newVersion
	default:
		return currentVersion
	}
}

// FirmwareUpdatesSubtitle returns the firmware expander's subtitle and whether
// it can expand. An empty list says only that no updates were found, not
// whether there are devices to update. If a query fails, any rows retained
// from an earlier load remain reachable.
func FirmwareUpdatesSubtitle(count int, err error, retainedRows int) Status {
	if err != nil {
		return Status{
			Subtitle:   fmt.Sprintf("Error checking firmware updates: %v", err),
			Expandable: retainedRows > 0,
		}
	}
	return Status{
		Subtitle:   firmwareAvailableText(count),
		Expandable: count > 0,
	}
}

// firmwareAvailableText formats the firmware update count.
func firmwareAvailableText(count int) string {
	switch count {
	case 0:
		return "No firmware updates found"
	case 1:
		return "1 firmware update available"
	default:
		return fmt.Sprintf("%d firmware updates available", count)
	}
}

// FirmwareInstallConfirmation returns the heading and body of the dialog shown
// before one device's firmware update is installed. The body always carries
// the power warning: an interrupted firmware write can leave a device
// unusable. The completion sentence says what the device needs afterwards, and
// the last sentence states that Snow Manager itself never restarts the computer.
func FirmwareInstallConfirmation(name, newVersion string, needsReboot, needsShutdown bool) (string, string) {
	device := name
	if device == "" {
		device = "Unknown device"
	}

	sentences := make([]string, 0, 4)
	if newVersion != "" {
		sentences = append(sentences, fmt.Sprintf("Version %s will be installed.", newVersion))
	}
	sentences = append(sentences, "Do not turn off or unplug the computer during the update. Keep the power connected.")
	switch {
	case needsReboot:
		sentences = append(sentences, "The computer must restart to finish the update.")
	case needsShutdown:
		sentences = append(sentences, "The computer must shut down to finish the update.")
	default:
		sentences = append(sentences, "Some devices restart or disconnect while they update.")
	}
	sentences = append(sentences, launchmode.DisplayName+" will not restart the computer for you.")

	return fmt.Sprintf("Install firmware for %s?", device), strings.Join(sentences, " ")
}
