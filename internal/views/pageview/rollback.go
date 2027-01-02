package pageview

import "time"

// GoBackLabel names the previous Snow by its UTC build date, adding the
// build time when the running Snow was built that day too.
func GoBackLabel(booted, previous time.Time) string {
	layout := "January 2"
	if by, bm, bd := booted.Date(); previous.Year() == by && previous.Month() == bm && previous.Day() == bd {
		layout += " at 15:04"
		if booted.Truncate(time.Minute).Equal(previous.Truncate(time.Minute)) {
			layout += ":05"
		}
	}
	return "Go back to Snow of " + previous.Format(layout)
}

// GoBackConfirmation describes the effect before any authentication is asked.
func GoBackConfirmation(suite string, hasDownload, downloadOnly, dryRun bool) (body, note string) {
	body = "You’ll need to restart to start the previous Snow"
	if suite != "" {
		body += " (" + suite + ")"
	}
	body += "."
	switch {
	case hasDownload && downloadOnly:
		body += " The downloaded system update will be lost."
	case hasDownload:
		body += " The system update waiting to install will be lost."
	}
	body += "\n\nFeatures turned on since then may need to be turned on again. Features removed since then may come back."
	if dryRun {
		return body, "Dry run: no password is asked and nothing changes."
	}
	return body, "An administrator password is needed."
}
