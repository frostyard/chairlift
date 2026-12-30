package pageview

import (
	"strings"
	"time"
)

// GoBackLabel names the previous Snow by build date and short manifest digest.
func GoBackLabel(day time.Time, digest string) string {
	digest = strings.TrimPrefix(digest, "sha256:")
	return "Go back to " + day.Format("2 Jan 2006") + " · " + digest[:min(len(digest), 12)]
}

// GoBackConfirmation describes the effect before any authentication is asked.
func GoBackConfirmation(waitingUpdate, dryRun bool) (body, note string) {
	body = "You’ll need to restart to start the previous Snow."
	if waitingUpdate {
		body += " The system update waiting to install will be lost."
	}
	if dryRun {
		return body, "Dry run: no password is asked and nothing changes."
	}
	return body, "An administrator password is needed."
}
