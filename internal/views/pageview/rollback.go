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
