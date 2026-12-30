// Package featurestatus turns the outcome of an updex feature update check —
// the per-component [updex.CheckResult] slice for one feature, and the totals
// across all features — into the text the Features page shows: a feature row's
// subtitle plus whether that feature has an update, and whether the check
// answered for all of it.
//
// A feature has an update when ANY of its components reports one — not the
// first component, not all of them. Status.HasUpdate is therefore an OR across
// every element of the results slice, and both halves of the answer come from
// the single Feature call so the subtitle and the update decision cannot drift
// apart (the same reason flatpakstatus.Subtitle returns a Result struct).
//
// A feature can instead WAIT for a newer OS image. When a component's check
// result carries NeedsImage ("needs image >= X"), its newest staged image is
// not linked and the next `features update` will not link it, because its
// UPDEX_MIN_IMAGE_VERSION is above the image that boots next (updex ADR-0016).
// That is not an error and it is not an update: nothing of that feature is
// linked until a newer OS image boots. Because updex links nothing of a feature
// when one of its transfers needs an image, ONE waiting component makes the
// whole feature wait.
//
// The waiting branch therefore has precedence over every update branch: a
// feature with a waiting component returns Status.WaitingForImage true and
// Status.HasUpdate false even when another component reports UpdateAvailable,
// and its subtitle names every waiting component and its image. A waiting
// feature is not counted as an update; the callers count it separately.
//
// A feature rollback can hold a feature that is otherwise current: a
// component's RollbackRejected or RollbackHeldBy is set and no update is
// offered. That row says "held by a feature rollback" with the version and, per
// held component, the rejected version or that a related component or feature holds it.
// It sits below the update, wait and pending-reboot branches, so a real change
// still shows, and it is never an update. Status.Held is set then.
//
// Below the first two of them sits a feature whose new version is linked and takes
// effect at the next boot: a component's check result carries PendingReboot
// when the systemd-sysext link names a version other than the merged one. That
// is neither an update nor a wait, and it is not nothing: the row says
// "changes apply after reboot" with the same words as the update action's own
// toast. Status.PendingReboot is true then, and the feature is counted as
// neither an update nor a wait.
//
// Summarize applies Feature to a whole check at once: it keeps the rows whose
// feature the page has and ignores a check entry for any other feature. A name
// it has no result for is deliberately absent from what it returns.
//
// OffButRunning is the short fact for a feature whose setting is off while a
// component is still merged: from the listing's TransferStatus, not the check.
//
// The package is separate from internal/views so the decisions are plain,
// table-tested functions, like internal/views/actionmsg, internal/views/trustmsg
// and internal/views/flatpakstatus. See
// docs/design/engineering-lessons.md#no-tests-in-puregotk-packages.
//
// The package is pure and holds no state, so it is safe to call from a worker
// goroutine or from inside an Env.Post function.
package featurestatus

import (
	"fmt"
	"slices"
	"strings"

	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/updex/v2/version"
)

// Status is the row state derived from one feature's check results. Both
// halves come from one call so the subtitle text and the update decision
// cannot drift apart.
type Status struct {
	// Subtitle is the text to show under the feature row's title.
	Subtitle string
	// HasUpdate reports whether any component of the feature has an update.
	// It is false when WaitingForImage is true: a feature that waits for a
	// newer OS image is not updatable now, so it is not an update.
	HasUpdate bool
	// WaitingForImage reports whether a component of the feature needs a newer
	// OS image. The callers use it to count the feature separately from the
	// updatable ones, never as an update.
	WaitingForImage bool
	// PendingReboot reports whether the feature has no update and no wait but a
	// component whose new version is linked and becomes active at the next
	// boot. The callers count such a feature as neither an update nor a wait.
	PendingReboot bool
	// Held reports that the feature has no update, no wait and no pending
	// reboot, but a component that a feature rollback record keeps at its
	// version (RollbackRejected or RollbackHeldBy). It is not an update and is
	// not counted as one; it says the feature, not the OS, was rolled back.
	Held bool
	// Version is the version every component of a held feature agrees on, ""
	// when they disagree or Held is false. The rows show it as context.
	Version string
}

// Feature derives the row state for the feature called name from the check
// results of all of its components.
//
// Its branches, in precedence order: a component needs a newer OS image (the
// feature waits), a component has an update, a component is linked and pending
// a reboot, and finally the agreed-version or up-to-date subtitle.
//
// The second return value is false when results is empty: the check reported
// nothing about this feature, so the caller must not derive a status from it
// and must not count the feature (Summarize leaves it out of Rows). The
// returned Status is then meaningless and is not part of the caller contract.
func Feature(name string, results []updex.CheckResult) (Status, bool) {
	if len(results) == 0 {
		return Status{}, false
	}

	// The waiting branch comes first and wins over every update branch: one
	// component that needs a newer OS image keeps the whole feature unlinked.
	waits := make([]string, 0, len(results))
	for _, res := range results {
		if res.NeedsImage != "" {
			waits = append(waits, res.Component+": "+res.NeedsImage)
		}
	}
	if len(waits) > 0 {
		return Status{
			Subtitle: fmt.Sprintf("%s — waiting for a newer OS image (%s)",
				name, strings.Join(waits, ", ")),
			HasUpdate:       false,
			WaitingForImage: true,
		}, true
	}

	updates := make([]updex.CheckResult, 0, len(results))
	for _, res := range results {
		if res.UpdateAvailable {
			updates = append(updates, res)
		}
	}
	if len(updates) > 0 {
		return Status{
			Subtitle:  subtitleText(name, results, updates),
			HasUpdate: true,
		}, true
	}

	// A linked version that the next boot merges is not an update and not a
	// wait, so it is reported with the same words as the update action's
	// "Changes apply after reboot." toast.
	for _, res := range results {
		if res.PendingReboot {
			return Status{
				Subtitle:      fmt.Sprintf("%s — changes apply after reboot", name),
				PendingReboot: true,
			}, true
		}
	}

	// An otherwise current feature that a feature rollback record holds says
	// so: a hold is neither an update nor the OS rolling back.
	if status, ok := heldStatus(name, results); ok {
		return status, true
	}

	return Status{Subtitle: subtitleText(name, results, updates)}, true
}

// OffersUnreachedVersion reports whether this offer can still deliver an
// earlier requested version (or a newer version), without mistaking a staged
// file for the linked version. An unknown target accepts any offer.
func OffersUnreachedVersion(result updex.CheckResult, target string) bool {
	return result.UpdateAvailable && (target == "" || (version.Compare(result.NewestVersion, target) >= 0 &&
		(result.LinkedVersion == "" || version.Compare(result.LinkedVersion, target) < 0)))
}

// Held reports whether a feature rollback record holds a component, also when
// the feature's Status says something else first, as a pending reboot.
func Held(results []updex.CheckResult) bool {
	_, held := heldStatus("", results)
	return held
}

// OffButRunning is the short fact for a feature whose setting is off while a
// component is still merged, as the listing reports it. It names the restart
// only when every component's state was read and no component is linked for
// the next boot: updex 2.8.0 removes a feature's own links on disable, while
// older versions leave them and the next boot merges them again. Empty when no
// readable component is running.
func OffButRunning(transfers []updex.TransferStatus) string {
	running, stopsAtRestart := false, len(transfers) > 0
	for _, status := range transfers {
		if status.RunningVersion != "" {
			running = true
		}
		if status.Error != "" || status.LinkedVersion != "" {
			stopsAtRestart = false
		}
	}
	if !running {
		return ""
	}
	if stopsAtRestart {
		return "It keeps running until the restart."
	}
	return "It keeps running."
}

// Answered reports whether a check spoke for every one of a feature's
// transfers: with a result, or by calling it inactive. A transfer whose check
// failed, or for which the source offers no version, has neither.
func Answered(transfers []string, results []updex.CheckResult, inactive []updex.InactiveTransfer) bool {
	for _, transfer := range transfers {
		if !slices.ContainsFunc(results, func(r updex.CheckResult) bool { return r.Component == transfer && r.Error == "" }) &&
			!slices.ContainsFunc(inactive, func(in updex.InactiveTransfer) bool { return in.Component == transfer }) {
			return false
		}
	}
	return true
}

// NoVersionFound reports whether a successful check for this feature
// found no version for any active transfer, and the listing shows no
// component linked or running. An empty result can also come from a source
// that did not serve its manifest (for example, a login page).
func NoVersionFound(transfers []string, statuses []updex.TransferStatus, check updex.FeatureCheck) bool {
	if check.HasComponentError || len(check.Results) != 0 ||
		len(transfers) <= len(check.Inactive) || len(transfers) != len(statuses) {
		return false
	}
	for i, status := range statuses {
		if status.Component != transfers[i] || status.Error != "" ||
			status.LinkedVersion != "" || status.RunningVersion != "" || status.NeedsImage != "" {
			return false
		}
	}
	return true
}

// heldStatus reports the hold of a feature whose components a feature
// rollback record keeps at their version. RollbackHeldBy wins over
// RollbackRejected on one component, as it does in updex's own output. A
// component that failed its check is not judged. The reason text of
// RollbackHeldBy is not shown: it can carry a command.
func heldStatus(name string, results []updex.CheckResult) (Status, bool) {
	var details []string
	for _, res := range results {
		if res.Error != "" {
			continue
		}
		var detail string
		switch {
		case res.RollbackHeldBy != "":
			detail = "held with a related component or feature"
		case rejectionHolds(res):
			detail = "rejected v" + strings.TrimPrefix(res.RollbackRejected, "v")
		default:
			continue
		}
		if len(results) > 1 {
			detail = res.Component + " " + detail
		}
		details = append(details, detail)
	}
	if len(details) == 0 {
		return Status{}, false
	}
	ver, _ := commonVersion(results)
	head := "held by a feature rollback"
	if ver != "" {
		head = "held at v" + ver + " by a feature rollback"
	}
	return Status{
		Subtitle: fmt.Sprintf("%s — %s — %s", name, head, strings.Join(details, ", ")),
		Held:     true,
		Version:  ver,
	}, true
}

// rejectionHolds reports whether a component's RollbackRejected still holds
// it: updex holds only while the newest version is not newer than the rejected
// one. A retained record below the newest (or current) version is history.
func rejectionHolds(res updex.CheckResult) bool {
	if res.RollbackRejected == "" {
		return false
	}
	newest := res.NewestVersion
	if newest == "" {
		newest = res.CurrentVersion
	}
	if newest == "" {
		return true
	}
	return version.Compare(newest, res.RollbackRejected) <= 0
}

func subtitleText(name string, results, updates []updex.CheckResult) string {
	switch len(updates) {
	case 0:
		if version, ok := commonVersion(results); ok {
			return fmt.Sprintf("%s — v%s", name, version)
		}
		return fmt.Sprintf("%s — up to date", name)
	case 1:
		up := updates[0]
		if up.CurrentVersion == "" {
			return fmt.Sprintf("%s — update available for %s (→ v%s)", name, up.Component, up.NewestVersion)
		}
		return fmt.Sprintf("%s — update available for %s (v%s → v%s)",
			name, up.Component, up.CurrentVersion, up.NewestVersion)
	default:
		return fmt.Sprintf("%s — updates available for %d components", name, len(updates))
	}
}

// commonVersion reports the version every component agrees on, and whether
// there is one. It is not ok when any component's CurrentVersion is empty
// (which would render a bare `v`) or when the components disagree — presenting
// one component's version as the feature's version would be a lie in both
// cases.
func commonVersion(results []updex.CheckResult) (string, bool) {
	version := results[0].CurrentVersion
	if version == "" {
		return "", false
	}
	for _, res := range results[1:] {
		if res.CurrentVersion != version {
			return "", false
		}
	}
	return version, true
}

// Summary is the whole check turned into rows: the derived status of every
// feature the check answered for.
type Summary struct {
	// Rows holds one Status per feature of the check, keyed by feature name.
	// A feature with no result from the check is absent, and so is a check
	// entry for a feature that is not one of the rows' names.
	Rows map[string]Status
}

// Summarize derives the rows of names from the check results.
//
// names are the features the page has rows for; a check entry for any other
// feature is ignored. A feature whose check reported no components is absent
// from Rows, so the caller can tell it apart from a feature whose check said
// something.
//
// To keep what an earlier check said of a component, the caller passes its
// result again.
//
// When several check entries name one feature, the last one wins.
func Summarize(names []string, checks []updex.FeatureCheck) Summary {
	known := make(map[string]struct{}, len(names))
	for _, name := range names {
		known[name] = struct{}{}
	}

	summary := Summary{Rows: make(map[string]Status, len(names))}
	for _, check := range checks {
		if _, ok := known[check.Feature]; !ok {
			continue
		}
		status, ok := Feature(check.Feature, check.Results)
		if !ok {
			continue
		}
		summary.Rows[check.Feature] = status
	}

	return summary
}
