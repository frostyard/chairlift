package pageview

import (
	"time"

	"github.com/frostyard/chairlift/internal/sysupdate"
)

// These instructions describe actions outside Snow Manager. The rollback
// guide is useful even when the app cannot tell if an older image exists.
const (
	RestartGuidance    = "To restart, open the system menu at the top right of your screen, then open the power menu and choose Restart."
	RollbackGuideLabel = "How to go back after an update"
	RollbackGuideURL   = "https://frostyard.org/docs/images/install-update/#roll-back"
)

// PreviousSnow names the other deployment by build date. Only live status
// can confirm an empty slot, and only an older build is described as one to
// go back to.
func PreviousSnow(booted, other time.Time, confirmedEmpty bool) string {
	if confirmedEmpty {
		return "No previous version"
	}
	if other.IsZero() {
		return "Snow Manager can't tell yet which earlier Snow is kept."
	}
	snow := "Snow of " + other.Format("January 2")
	if sysupdate.OlderBuild(booted, other) {
		return "You can go back to " + snow
	}
	return snow + " is also installed"
}
