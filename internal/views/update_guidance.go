package views

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// UpdateCheckDescription describes the shared manual check. The image
// source only re-reads local status; its download is a separate action.
func UpdateCheckDescription(dryRun bool) string {
	if dryRun {
		return "Dry run: skips Flatpak and Homebrew checks. It checks for feature and firmware updates and reads the last system image result."
	}
	return "Checks for app, feature and firmware updates and reads the last system image result. It does not download updates."
}

func checkNowButton(dryRun bool) ui.Element {
	return frostui.LabeledButton("view-refresh", "Check now", false).Tooltip(UpdateCheckDescription(dryRun))
}

// restartGuidance is text, not a restart action. It takes keyboard focus so
// the instructions can be read directly without a pointer or a tooltip.
func restartGuidance() {
	frostui.Muted(pageview.RestartGuidance).Style(s.Wrap(true)).Focusable()
}

// previousSnowNote is shared by Overview and Maintenance. Put the sentence on
// its own line so it can wrap rather than squeezing it into a deployment chip.
// offer is the Snow the Go back button names, if the deployment read found
// one, and offerButton tells whether this page shows that button. The note
// never names a different Snow from the button.
func previousSnowNote(info SystemInfo, offer snowRollbackOffer, offerButton bool) {
	other := sysupdate.VersionTime(info.Rollback.Version)
	booted := sysupdate.VersionTime(info.Booted.Version)
	empty := !info.RollbackUnknown && !info.Rollback.Present
	if offered := sysupdate.VersionTime(offer.version); offer.target != "" && !empty && !offered.IsZero() {
		if offerButton && other.IsZero() {
			return // The button already names the previous Snow from the deployment snapshot.
		}
		// The offer is the Snow going back targets, so the note names it too.
		other, booted = offered, sysupdate.VersionTime(offer.bootedVersion)
	}
	frostui.Muted(pageview.PreviousSnow(booted, other, empty)).Style(s.Wrap(true))
	if !other.IsZero() && info.Rollback.Pinned && sysupdate.VersionTime(info.Rollback.Version).Equal(other) {
		frostui.Caption("Pinned in the boot menu")
	}
}
