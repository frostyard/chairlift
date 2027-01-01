// Package actionmsg builds the toast text (and, where the action itself is
// gated by dry-run, the execution decision) for maintenance-page,
// applications-page, updates-page, and features-page actions: Homebrew
// Brewfile dumps and installs, Homebrew/Flatpak cleanup, Homebrew package
// installs/uninstalls/pins/upgrades/self-updates, Flatpak application
// uninstalls/updates, Homebrew tap trust, bootc system update staging,
// firmware updates through fwupd, configured custom maintenance scripts,
// system feature toggles/updates, Problems page dismissals, problem report
// sends, and the problem-reporting consent switch.
//
// It imports no UI package, following the internal/views/trustmsg pattern:
// each decision is one tested function that gates the toast and the UI
// change together (ADR-0009). See
// docs/design/engineering-lessons.md#no-tests-in-puregotk-packages.
//
// Functions whose result only selects display text (BundleDump, Cleanup,
// Install, Uninstall, Pin, Upgrade, Update, SelfUpdate, BootcStage) return a
// plain string: the state-changing/no-op decision for those actions is already
// made and already tested inside their wrapper package (internal/homebrew,
// internal/flatpak, internal/bootc, internal/updex).
// Functions whose result gates a further decision return a decision struct,
// precisely so the gated decision — not just the wording of the toast that
// follows it — is what a table-driven test in actionmsg_test.go asserts.
// MaintenanceScript decides whether a configured custom script executes at
// all. BundleInstall decides whether its row becomes permanently installed
// or resets after a dry-run preview. TapTrust decides whether the Untrusted
// Homebrew Taps view removes a row, changes group visibility, and refreshes.
// FeatureToggle decides the toast, whether to record the saved setting in
// Recent activity, and whether to recheck. The switch follows the listing.
// FeatureUpdate decides the toast text and whether it persists from the
// update's per-feature results. FirmwareInstall decides whether the page
// publishes a verified device list, restores the install button, and shows an
// error toast, from fwupd's own verification of the install. ProblemDismiss
// decides whether the Problems page writes a dismissal and hides its row
// (problems.go). Report decides whether the Report dialog sends a report and
// marks its row sent, and ReportingConsent decides whether the reporting
// switch writes the consent file (reporting.go). Those latter UI-side
// decisions have no wrapper-package equivalent even though the wrappers
// already gate their underlying command.
package actionmsg

import (
	"errors"
	"fmt"
	"strings"

	"github.com/frostyard/chairlift/internal/fwupd"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views/featurestatus"
	"github.com/frostyard/chairlift/internal/views/pageview"
)

// BundleDump returns the toast text for a Homebrew Brewfile dump. When dryRun
// is true, homebrew.BundleDump itself never runs `brew bundle dump` (bundle
// is one of homebrew's stateChangingCommands, skipped entirely under dry-run)
// so path is never actually written, and the toast must say so rather than
// unconditionally claiming the file was saved.
func BundleDump(dryRun bool, path string) string {
	if dryRun {
		return fmt.Sprintf("[DRY-RUN] Preview: Brewfile would be saved to %s — no changes made", path)
	}
	return fmt.Sprintf("Brewfile saved to %s", path)
}

// BundleInstallDecision is the result of installing one configured Brew
// bundle. Complete is false under dry-run because homebrew.BundleInstall
// skipped the command; the row must become clickable again instead of
// claiming the bundle is installed.
type BundleInstallDecision struct {
	Complete bool
	Toast    string
}

// BundleInstall decides whether a successful wrapper return represents a real
// completed install and supplies the corresponding toast. The caller must use
// Complete for both its InstallGate transition and button state.
func BundleInstall(dryRun bool, name string) BundleInstallDecision {
	if dryRun {
		return BundleInstallDecision{
			Complete: false,
			Toast:    fmt.Sprintf("[DRY-RUN] Preview: Brew bundle %s would be installed — no changes made", name),
		}
	}
	return BundleInstallDecision{
		Complete: true,
		Toast:    fmt.Sprintf("Brew bundle %s installed", name),
	}
}

// Cleanup returns the toast text for a Homebrew or Flatpak cleanup action.
// The wrapper package (internal/homebrew or internal/flatpak) already skips
// the state-changing cleanup command under dry-run and returns a mock
// message as output — this function only selects which string to show: the
// wrapper's mock output when dryRun is true, or a fixed completion message
// when the cleanup actually ran.
func Cleanup(dryRun bool, tool string, output string) string {
	if dryRun {
		return output
	}
	return fmt.Sprintf("%s cleanup completed", tool)
}

// Install returns the toast text for a Homebrew package install. The
// wrapper package (internal/homebrew) already skips the state-changing
// `brew install` command under dry-run — install is one of homebrew's
// stateChangingCommands — so this function only selects which string to
// show: a preview when dryRun is true, or a fixed completion message when
// the install actually ran.
func Install(dryRun bool, pkgName string) string {
	if dryRun {
		return fmt.Sprintf("[DRY-RUN] Preview: %s would be installed — no changes made", pkgName)
	}
	return fmt.Sprintf("%s installed", pkgName)
}

// Uninstall returns toast text for a Homebrew package or Flatpak application
// uninstall. Both wrappers skip their state-changing uninstall command under
// dry-run.
func Uninstall(dryRun bool, name string) string {
	if dryRun {
		return fmt.Sprintf("[DRY-RUN] Preview: %s would be uninstalled — no changes made", name)
	}
	return fmt.Sprintf("%s uninstalled", name)
}

// Pin returns toast text for a formula pin or unpin.
func Pin(dryRun bool, name string, pin bool) string {
	action := "unpinned"
	if pin {
		action = "pinned"
	}
	if dryRun {
		return fmt.Sprintf("[DRY-RUN] Preview: %s would be %s — no changes made", name, action)
	}
	return fmt.Sprintf("%s %s", name, action)
}

// Upgrade returns the toast text for a per-package Homebrew upgrade. The
// wrapper package (internal/homebrew) already skips the state-changing
// `brew upgrade` command under dry-run — upgrade is one of homebrew's
// stateChangingCommands — so this function only selects which string to
// show: a preview when dryRun is true, or a fixed completion message when
// the upgrade actually ran.
func Upgrade(dryRun bool, pkgName string) string {
	if dryRun {
		return fmt.Sprintf("[DRY-RUN] Preview: %s would be upgraded — no changes made", pkgName)
	}
	return fmt.Sprintf("%s upgraded", pkgName)
}

// Update returns the toast text for a per-app Flatpak update. The wrapper
// package (internal/flatpak) already skips the state-changing
// `flatpak update` command under dry-run. For a live run, the caller uses this
// completion text only after verifying that the installed commit changed.
func Update(dryRun bool, appID string) string {
	if dryRun {
		return fmt.Sprintf("[DRY-RUN] Preview: %s would be updated — no changes made", appID)
	}
	return fmt.Sprintf("%s updated", appID)
}

// SelfUpdate returns the toast text for a package manager self-update (e.g.
// Homebrew's own `brew update`). The wrapper package already skips the
// state-changing update command under dry-run, so this function only selects
// which string to show: a preview when dryRun is true, or a fixed completion
// message when the update actually ran.
func SelfUpdate(dryRun bool, tool string) string {
	if dryRun {
		return fmt.Sprintf("[DRY-RUN] Preview: %s would be updated — no changes made", tool)
	}
	return fmt.Sprintf("%s updated successfully", tool)
}

// FirmwareInstallDecision is the result of installing one device's firmware
// and asking fwupd what happened afterwards.
//
// fwupdmgr can exit 0 without flashing a device: the lid closes, the host
// leaves battery power, or an update error appears while the confirmation
// dialog is open. A zero exit is therefore not a success claim, and this
// decision is built from internal/fwupd's verification query, not from the
// exit status alone.
type FirmwareInstallDecision struct {
	// Toast is the message to show. ToastLog overrides it for the diagnostic log.
	Toast, ToastLog string
	// IsError is true when the toast must stay on screen as an error toast
	// because something needs the user's attention: a failed install, an
	// install fwupd did not apply, or an outcome ChairLift could not check.
	IsError bool
	// RestoreControl is true when the row's Install button becomes clickable
	// again, because the device is still updatable or the outcome is unknown.
	RestoreControl bool
	// PublishList is true when the update-list query returned an authoritative
	// device list. The caller publishes report.Updates; that list is the
	// refresh. It is set for every live outcome whose list could be read,
	// whatever the install result was.
	PublishList bool
	// CompletedLabel is the button label to set when the install finished but
	// the new list could not be read, so no fresh row replaces the old one.
	// The button stays insensitive: the action is done and must not repeat.
	// It is empty in every other case.
	CompletedLabel string
}

// FirmwareInstall decides the toast, its severity, whether the install button
// comes back, whether the verified device list is published, and what the
// button says when the list could not be read.
//
// The outcome comes from the device's own report (internal/fwupd's
// VerifyInstall), never from the exit status and never from the shape of the
// update offer: a device that vanished from the offer list, or that now offers
// a different version, proves nothing.
//
// Decision table, first match wins:
//
//	installErr != nil   "Firmware install failed: <err>", error toast, button
//	                    restored: nothing ran, so the row must stay usable
//	dryRun              the preview text, button restored: fwupdmgr never ran
//	flashed             the installed text naming a restart, a shutdown, or
//	                    nothing afterwards
//	staged              "Firmware for <name> is ready. Restart the computer to
//	                    finish."
//	not applied         "Firmware for <name> was not installed: <reason>",
//	                    error toast
//	unverified          "fwupdmgr finished for <name>, but Snow Manager could not
//	                    check the result: <reason>", error toast
//
// For every live result, PublishList is true exactly when the update list could
// be read (report.ListErr == nil). When that list failed, the old rows stay,
// so a finished install labels its button "Installed" or "Restart required"
// and keeps it insensitive, while a not-applied or unverified outcome restores
// the button instead.
func FirmwareInstall(dryRun bool, installErr error, report fwupd.InstallReport, name string, needsReboot, needsShutdown bool) FirmwareInstallDecision {
	if installErr != nil {
		return FirmwareInstallDecision{
			Toast:          fmt.Sprintf("Firmware install failed: %v", installErr),
			IsError:        true,
			RestoreControl: true,
		}
	}
	if dryRun {
		return FirmwareInstallDecision{
			Toast:          fmt.Sprintf("[DRY-RUN] Preview: firmware for %s would be installed — no changes made", name),
			RestoreControl: true,
		}
	}

	switch report.Result {
	case fwupd.InstallFlashed:
		return completedFirmwareDecision(
			installedFirmwareToast(name, needsReboot, needsShutdown),
			"Installed",
			report.ListErr,
		)
	case fwupd.InstallStaged:
		return completedFirmwareDecision(
			fmt.Sprintf("Firmware for %s is ready. Restart the computer to finish.", name),
			"Restart required",
			report.ListErr,
		)
	case fwupd.InstallNotApplied:
		return unfinishedFirmwareDecision(
			fmt.Sprintf("Firmware for %s was not installed: %s", name, report.Reason),
			report.ListErr,
		)
	default:
		// InstallUnverified, and any future result ChairLift does not know:
		// the outcome is unknown, so it must not read as a success.
		toast, diagnostic := namedToast("fwupdmgr finished for %s, but {app} could not check the result: %s", name, report.Reason)
		decision := unfinishedFirmwareDecision(toast, report.ListErr)
		decision.ToastLog = diagnostic
		return decision
	}
}

// completedFirmwareDecision builds the decision for an install the device
// confirmed. With a readable list the fresh rows replace the old button; with
// a failed list the label records the finished action and the button stays
// insensitive.
func completedFirmwareDecision(toast, completedLabel string, listErr error) FirmwareInstallDecision {
	decision := FirmwareInstallDecision{Toast: toast, PublishList: listErr == nil}
	if listErr != nil {
		decision.CompletedLabel = completedLabel
	}
	return decision
}

// unfinishedFirmwareDecision builds the decision for an outcome that is not a
// finished install: an error toast, and a clickable button again whenever no
// fresh list replaces the old row.
func unfinishedFirmwareDecision(toast string, listErr error) FirmwareInstallDecision {
	decision := FirmwareInstallDecision{Toast: toast, IsError: true, PublishList: listErr == nil}
	if listErr != nil {
		decision.RestoreControl = true
	}
	return decision
}

// installedFirmwareToast returns the completion text for a verified install,
// naming what the device needs afterwards. ChairLift never restarts or shuts
// down the computer itself.
func installedFirmwareToast(name string, needsReboot, needsShutdown bool) string {
	switch {
	case needsReboot:
		return fmt.Sprintf("Firmware for %s installed. Restart to finish.", name)
	case needsShutdown:
		return fmt.Sprintf("Firmware for %s installed. Shut down to finish.", name)
	default:
		return fmt.Sprintf("Firmware for %s installed", name)
	}
}

// BootcStage is the dry-run preview or the legacy updater's staged or
// unconfirmed toast. Dry run never infers a result from live deployment state.
func BootcStage(dryRun bool, staged bool) string {
	if dryRun {
		return "[DRY-RUN] Preview: no changes made — system state was not checked or modified by this click"
	}
	if staged {
		return readyStageToast
	}
	// Nothing staged is not proof of "up to date": see ImageStage.
	return pageview.UnconfirmedImageCheck
}

const (
	readyStageToast   = "System update ready. Restart to apply."
	currentStageToast = "Already up to date"
)

// ImageStageEvidence separates the service's answer about this run from
// the refreshed deployment records. Legacy runs have no service answer.
type ImageStageEvidence struct {
	DryRun   bool
	Outcomes []string
	Message  string
	// Staged: the re-read status shows a deployment that can apply on restart.
	Staged bool
	// DownloadOnly: live bootc says the downloaded image cannot apply yet.
	DownloadOnly bool
	// Held: the status records a held-rollback outcome (no applicable stage).
	Held bool
	// CheckedAt is the timestamp of that recorded check.
	CheckedAt string
	// FreshCurrent: this run left an outcome=current record that differs
	// from the one before it (sysupdate.UpdateCheck.FreshSince).
	FreshCurrent bool
	// FreshFailed: likewise for an outcome=failed record.
	FreshFailed bool
}

// ImageStageDecision is the single decision of a stage run: the toast and
// whether the host may be treated as current derive from it and nowhere
// else (ADR-0009).
type ImageStageDecision struct {
	// Current is true only for a live run with a fresh current record.
	Current bool
	Toast   string
	// Success marks the toast as a success toast.
	Success bool
	// RecordStage allows an activity entry if a newly staged deployment was read.
	RecordStage bool
}

// ImageStage decides a finished run by its service outcome when available,
// and by refreshed records for a legacy run.
// Errors and cancellation are decided before this is called.
func ImageStage(e ImageStageEvidence) ImageStageDecision {
	if e.DryRun {
		return ImageStageDecision{Toast: BootcStage(true, false)}
	}
	if n := len(e.Outcomes); n > 0 {
		switch e.Outcomes[n-1] {
		case "unlocked":
			if e.DownloadOnly {
				break // Live evidence takes precedence over the service reply.
			}
			return ImageStageDecision{Toast: readyStageToast, Success: true, RecordStage: e.Outcomes[0] == "new"}
		case "nothing-new":
			if e.FreshCurrent && !e.Staged && !e.DownloadOnly {
				return ImageStageDecision{Current: true, Toast: currentStageToast}
			}
			return ImageStageDecision{Toast: "This check didn't prepare a new update for restart."}
		case "held":
			return ImageStageDecision{Toast: pageview.HeldRollbackSubtitle(e.CheckedAt)}
		default:
			return ImageStageDecision{Toast: e.Message}
		}
	}
	switch {
	case e.Staged:
		return ImageStageDecision{Toast: readyStageToast, Success: true, RecordStage: true}
	case e.Held:
		return ImageStageDecision{Toast: pageview.HeldRollbackSubtitle(e.CheckedAt)}
	case e.FreshFailed:
		return ImageStageDecision{Toast: pageview.FailedImageCheck}
	case e.FreshCurrent && !e.DownloadOnly:
		return ImageStageDecision{Current: true, Toast: currentStageToast}
	}
	return ImageStageDecision{Toast: pageview.UnconfirmedImageCheck}
}

// TapTrustDecision is the result of deciding whether trusting a Homebrew tap
// should mutate the Untrusted Homebrew Taps UI (remove the tap's row, hide
// the group when empty, refresh outdated packages), and what toast to show
// for that decision.
type TapTrustDecision struct {
	// MutateUI is true when the tap was actually trusted (homebrew.
	// TrustPackages ran `brew trust` for real) and the Untrusted Homebrew
	// Taps UI should reflect that: remove the row, hide the group if empty,
	// and refresh outdated packages. It is exactly !dryRun — under dry-run,
	// TrustPackages's underlying `brew trust` call never runs (trust is one
	// of homebrew's stateChangingCommands), so the tap is not actually
	// trusted and the UI must not act as though it were.
	MutateUI bool
	// Toast is the completion message to show immediately.
	Toast string
}

// TapTrust decides whether trusting a Homebrew tap (Brew.runTrust in
// internal/views/brew_source.go, following a successful
// homebrew.TrustPackages call) should mutate the tap's trust banner and the
// held items,
// and what toast to show. MutateUI is exactly !dryRun; the caller must not
// independently recompute that condition. Under dry-run, TrustPackages's
// `brew trust` call is skipped entirely by homebrew's stateChangingCommands
// gate, so nothing was actually trusted — removing the row, hiding the
// group, or refreshing outdated packages would make the tap disappear from
// the untrusted list as if it were now trusted, with no way to undo it from
// the UI. This function is what actionmsg_test.go asserts on, precisely so
// that decision — not just the wording of the toast that follows it — is
// tested.
func TapTrust(dryRun bool, tapName string) TapTrustDecision {
	if dryRun {
		return TapTrustDecision{
			MutateUI: false,
			Toast:    fmt.Sprintf("[DRY-RUN] Preview: %s would be trusted — no changes made", tapName),
		}
	}
	return TapTrustDecision{
		MutateUI: true,
		Toast:    fmt.Sprintf("Trusted %s. Its packages can update again.", tapName),
	}
}

// ScriptDecision is the result of deciding whether a configured custom
// maintenance script should actually execute, and what toast to show for
// that decision.
type ScriptDecision struct {
	// Execute is true when the script should actually be run (cmd.Run()
	// invoked, whether direct or via pkexec). It is false under dry-run, in
	// which case no exec.Cmd may be constructed or run at all.
	Execute bool
	// Toast is the completion message to show immediately (dry-run) or once
	// the script's cmd.Run() returns successfully (live run).
	Toast string
}

// MaintenanceScript decides whether a configured custom maintenance script
// (config.yml's `actions` entries, run by Maintenance.job in
// internal/views/maintenance.go) should execute. Custom scripts have no
// wrapper package of their own to gate their execution the way homebrew,
// flatpak, bootc, and updex do, so this is the one place that decision is
// made and tested. Execute is exactly !dryRun; the caller must not
// independently recompute that condition.
func MaintenanceScript(dryRun bool, title string) ScriptDecision {
	if dryRun {
		return ScriptDecision{
			Execute: false,
			Toast:   fmt.Sprintf("[DRY-RUN] Preview: %s would run — no changes made", title),
		}
	}
	return ScriptDecision{
		Execute: true,
		Toast:   fmt.Sprintf("%s completed", title),
	}
}

// FeatureToggleDecision is the result of deciding what the Features page does
// after a call to updex.EnableFeature or DisableFeature (Features.toggled in
// internal/views/features.go).
type FeatureToggleDecision struct {
	// Record marks a saved setting, to be reported and recorded after the
	// listing. The switch always follows the listing, not this reply.
	Record bool
	// Toast is the message to show. ToastLog overrides it for the diagnostic log.
	Toast, ToastLog string
	// Persistent is true when the message must stay on screen (an error toast).
	Persistent bool
	// Recheck is true when the caller must list the features again. It is false
	// only for a dry run, which called nothing.
	Recheck bool
}

// FeatureToggle decides what to do with the service's reply. A saved setting
// has no toast yet: only the next listing can confirm the effective setting.
func FeatureToggle(dryRun bool, on bool, title string, err error) FeatureToggleDecision {
	verb, state := "turn off", "off"
	if on {
		verb, state = "turn on", "on"
	}
	if dryRun {
		return FeatureToggleDecision{Toast: fmt.Sprintf("[DRY-RUN] Preview: would %s %s — no changes made", verb, title)}
	}

	var notPermitted *updex.NotPermittedError
	var notStarted *updex.NotStartedError
	var unknown *updex.OutcomeUnknownError
	switch {
	case errors.As(err, &notPermitted):
		return FeatureToggleDecision{
			Toast: fmt.Sprintf("Permission to %s %s wasn't given. Nothing changed.", verb, title), Recheck: true,
		}
	case errors.As(err, &notStarted):
		toast := fmt.Sprintf("Could not start turning %s %s. Nothing changed.", title, state)
		if notStarted.Reason == updex.NeedsNewerSystem {
			toast += " This needs a newer system."
		} else {
			toast += " See the console for details."
		}
		return FeatureToggleDecision{Toast: toast, ToastLog: err.Error(), Persistent: true, Recheck: true}
	case errors.As(err, &unknown):
		toast := fmt.Sprintf("We don't know if %s was turned %s. Checking its current setting.", title, state)
		return FeatureToggleDecision{Toast: toast, ToastLog: err.Error(), Persistent: true, Recheck: true}
	case err != nil:
		toast := fmt.Sprintf("Could not finish turning %s %s. See the console for details.", title, state)
		return FeatureToggleDecision{Toast: toast, ToastLog: err.Error(), Persistent: true, Recheck: true}
	}
	return FeatureToggleDecision{Record: true, Recheck: true}
}

// FeatureToggleResult describes the fresh listing after a saved setting. Nil
// means the feature could not be read. On means enabled and not masked, not
// that anything is running or that an app is visible in search. A feature
// that is off while still merged says so, and names the restart only when the
// listing shows no link for the next boot.
func FeatureToggleResult(on bool, title string, feature *updex.Feature) string {
	stillRunning := ""
	if feature != nil && (!feature.Enabled || feature.Masked) {
		stillRunning = featurestatus.OffButRunning(feature.TransferStatus)
	}
	withRunning := func(text string) string {
		if stillRunning == "" {
			return text
		}
		return text + " " + stillRunning
	}
	switch {
	case feature == nil:
		return fmt.Sprintf("Could not check whether %s is on or off.", title)
	case feature.Masked:
		return withRunning(fmt.Sprintf("This computer's settings keep %s off.", title))
	case feature.Enabled && !on:
		return fmt.Sprintf("%s is still on. Another setting may be keeping it on. No files were removed.", title)
	case !feature.Enabled && on:
		return withRunning(fmt.Sprintf("%s is still off. Another setting may be keeping it off.", title))
	case !feature.Enabled:
		return withRunning(fmt.Sprintf("%s is off. No files were removed.", title))
	}
	for _, status := range feature.TransferStatus {
		if status.Error == "" && status.NeedsImage != "" {
			return fmt.Sprintf("%s is waiting for a newer version of Snow.", title)
		}
	}
	for _, status := range feature.TransferStatus {
		if status.Error == "" && status.PendingReboot {
			return fmt.Sprintf("Changes for %s are waiting for a restart.", title)
		}
	}
	return fmt.Sprintf("%s is on. If it adds an app and the app doesn't appear in search, sign out and back in.", title)
}

// FeatureUpdateDecision is the result of deciding what the Features page's
// "Update" button reports: the toast text, whether the toast must stay
// on screen (an error toast) because something needs the user's attention, and
// whether the update check must run again.
type FeatureUpdateDecision struct {
	// Toast is the completion message to show. ToastLog overrides it for the diagnostic log.
	Toast, ToastLog string
	// Persistent is true when any feature waits for a newer OS image, is
	// held by a rollback, or failed, or when the update returned an error.
	// The caller shows it with ShowErrorToast; otherwise with ShowToast.
	Persistent bool
	// Recheck is true when the caller must run the feature update check again
	// after showing the toast, so the rows show the state AFTER the update: a
	// feature whose staged image was linked and a feature that now waits for a
	// newer OS image both stop reading as "update available".
	//
	// It is true for every outcome that ran the update, errors and failures
	// included, because a failed run can still change state in part (one
	// feature updated, another failed). After a lost connection the check is
	// the only news about the update. It is false only for dry-run, where
	// nothing was called, no state changed, and the check would only report
	// what the startup check already said.
	Recheck bool
}

// Fixed FeatureUpdate texts. featureRebootText and featureMayRebootText
// follow another sentence, and only when updex advises a reboot:
// featureRebootText when nothing failed, featureMayRebootText when something
// did.
const (
	featureUpdatedText    = "Features updated."
	featureCurrentText    = "Features are already up to date."
	featureNoneText       = "No enabled features to update."
	featureUnreadableText = "{app} could not read the answer of the update service and does not know whether the update finished. " +
		"It checks the features again now."
	featureRebootText     = "Changes apply after reboot."
	featureMayRebootText  = "A restart may finish activation."
	featureActivationText = "Extensions merged, but activation did not finish. Reboot to finish."
	featureCanceledText   = "Canceled: Updating features. Administrator permission was not given, so nothing changed."
	featureUnknownText    = "{app} lost the connection to the update service and does not know whether the update finished. " +
		"It checks the features again now."
)

// FeatureUpdate decides the toast for the features update job
// (Features.updated, after Features.UpdateAll) from updex.UpdateFeatures's
// results and error.
// updex returns a nil error when the next-boot image gate or a rollback
// record holds a feature, so the results, not the error alone, say what
// happened. The dry-run preview comes first: updex.UpdateFeatures calls
// nothing under dry-run, so there are no results to read.
//
// Decision table, first match wins:
//
//	dryRun                          preview text, not persistent
//	*NotPermittedError              "Canceled: Updating features. ...", not
//	                                persistent: a dismissed password question is
//	                                not a failure
//	*NotStartedError                "Nothing was updated: <reason>.", persistent
//	*OutcomeUnknownError            the connection was lost, or the answer could not
//	                                be read (Unreadable): ChairLift does not know
//	                                whether the update finished, persistent; never a
//	                                success
//	err, no results                 *ActivationIncompleteError: "Features merged, but
//	                                activation did not finish. Reboot to finish.";
//	                                other: "Update failed: <err>"; both persistent
//	nil results, nil err            the same unreadable text, persistent: the outcome
//	                                is unknown, so it must not claim success
//	empty results, nil err          "No enabled features to update."
//	only Updated/Current, nil err   "Features updated.", then "Changes apply after
//	                                reboot." when updex reports a pending restart
//	only Current, nil err           "Features are already up to date."
//	otherwise                       sentences "Updated: ..." / "Waiting for a newer OS
//	                                image: ..." / "Held by a rollback: ..." / "Failed:
//	                                ...", then, when updex advises a reboot: "Changes
//	                                apply after reboot." if err is nil and no feature
//	                                failed, else "A restart may finish activation."
//	                                (neither with *ActivationIncompleteError, whose
//	                                sentence says it), then
//	                                the activation sentence or "Update failed: <err>",
//	                                which can say more than the features' reasons;
//	                                persistent when any feature waits, is held or
//	                                failed, or err is set
//
// Recheck is true on every row but the dry-run row: an update that ran may have
// changed the system in part even when it failed, so the caller must check the
// features again to show their state after the update.
func FeatureUpdate(dryRun bool, results []updex.FeatureUpdate, err error) FeatureUpdateDecision {
	if dryRun {
		return FeatureUpdateDecision{Toast: "[DRY-RUN] Preview: features would be updated — no changes made", Recheck: false}
	}

	var notPermitted *updex.NotPermittedError
	var notStarted *updex.NotStartedError
	var unknown *updex.OutcomeUnknownError
	switch {
	case errors.As(err, &notPermitted):
		return FeatureUpdateDecision{Toast: featureCanceledText, Recheck: true}
	case errors.As(err, &notStarted):
		return FeatureUpdateDecision{Toast: "Nothing was updated: " + notStarted.Reason + ".", Persistent: true, Recheck: true}
	case errors.As(err, &unknown) && unknown.Unreadable:
		return featureUpdateUnknown(featureUnreadableText)
	case errors.As(err, &unknown):
		return featureUpdateUnknown(featureUnknownText)
	}

	var activation *updex.ActivationIncompleteError
	activationIncomplete := errors.As(err, &activation)

	if err != nil && len(results) == 0 {
		if activationIncomplete {
			return FeatureUpdateDecision{
				Toast:      "Features merged, but activation did not finish. Reboot to finish.",
				Persistent: true,
				Recheck:    true,
			}
		}
		return FeatureUpdateDecision{Toast: fmt.Sprintf("Update failed: %v", err), Persistent: true, Recheck: true}
	}
	if results == nil {
		return featureUpdateUnknown(featureUnreadableText)
	}
	if len(results) == 0 {
		return FeatureUpdateDecision{Toast: featureNoneText, Recheck: true}
	}

	summary := updex.SummarizeUpdate(results)
	updated := summary.Of(updex.ClassUpdated)
	waiting := summary.Of(updex.ClassWaitingForImage)
	held := summary.Of(updex.ClassHeld)
	failed := summary.Of(updex.ClassFailed)

	if err == nil && len(waiting) == 0 && len(held) == 0 && len(failed) == 0 {
		if len(updated) > 0 {
			toast := featureUpdatedText
			if summary.RestartPending {
				toast += " " + featureRebootText
			}
			return FeatureUpdateDecision{Toast: toast, Recheck: true}
		}
		return FeatureUpdateDecision{Toast: featureCurrentText, Recheck: true}
	}

	var sentences []string
	if len(updated) > 0 {
		sentences = append(sentences, "Updated: "+joinOutcomes(updated, ", ", false)+".")
	}
	if len(waiting) > 0 {
		sentences = append(sentences, "Waiting for a newer OS image: "+joinOutcomes(waiting, "; ", true)+".")
	}
	if len(held) > 0 {
		sentences = append(sentences, "Held by a rollback: "+joinOutcomes(held, "; ", true)+".")
	}
	if len(failed) > 0 {
		sentences = append(sentences, "Failed: "+joinOutcomes(failed, "; ", true)+".")
	}
	// After a failure, updex's advice does not say that a restart is enough.
	switch {
	case !summary.RestartPending || activationIncomplete:
	case err == nil && len(failed) == 0:
		sentences = append(sentences, featureRebootText)
	default:
		sentences = append(sentences, featureMayRebootText)
	}
	switch {
	case activationIncomplete:
		sentences = append(sentences, featureActivationText)
	case err != nil:
		sentences = append(sentences, fmt.Sprintf("Update failed: %v", err))
	}

	return FeatureUpdateDecision{Toast: strings.Join(sentences, " "), Persistent: true, Recheck: true}
}

// namedToast substitutes only the app in the template, never in a device name,
// feature name, or service-provided reason.
func namedToast(format string, args ...any) (toast, diagnostic string) {
	return fmt.Sprintf(strings.Replace(format, "{app}", launchmode.DisplayName, 1), args...),
		fmt.Sprintf(strings.Replace(format, "{app}", "ChairLift", 1), args...)
}

func featureUpdateUnknown(format string) FeatureUpdateDecision {
	toast, diagnostic := namedToast(format)
	return FeatureUpdateDecision{Toast: toast, ToastLog: diagnostic, Persistent: true, Recheck: true}
}

// joinOutcomes lists feature names, each followed by its reason in
// parentheses when withReason is set and the reason is not empty.
func joinOutcomes(outcomes []updex.FeatureOutcome, sep string, withReason bool) string {
	parts := make([]string, 0, len(outcomes))
	for _, o := range outcomes {
		if withReason && o.Reason != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", o.Feature, o.Reason))
			continue
		}
		parts = append(parts, o.Feature)
	}
	return strings.Join(parts, sep)
}
