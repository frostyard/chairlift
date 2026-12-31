package flatpakstatus

import (
	"errors"
	"slices"

	"github.com/frostyard/chairlift/internal/flatpak"
)

// ReconcileUpdates merges one update check into the last known rows and
// derives the status of the merged inventory. A successful installation query
// replaces that installation's rows. A query error without a RemoteError says
// nothing about its installation, so those rows stay. A RemoteError identifies
// the remotes left unanswered: their rows stay, while the healthy remotes'
// rows are replaced by the updates returned with the error, including by an
// empty slice. The returned Result reports whether either query learned
// anything; when neither did, the caller keeps its current rows and reports
// the failed check.
func ReconcileUpdates(
	current []flatpak.UpdateInfo,
	discovered []flatpak.UpdateInfo,
	userErr error,
	systemErr error,
) ([]flatpak.UpdateInfo, Result) {
	currentUser := rowsInInstallation(current, "user")
	currentSystem := rowsInInstallation(current, "system")
	discoveredUser := rowsInInstallation(discovered, "user")
	discoveredSystem := rowsInInstallation(discovered, "system")

	userRows, userLearned := reconcileInstallation(
		currentUser,
		discoveredUser,
		userErr,
		"user",
	)
	systemRows, systemLearned := reconcileInstallation(
		currentSystem,
		discoveredSystem,
		systemErr,
		"system",
	)
	rows := make([]flatpak.UpdateInfo, 0, len(userRows)+len(systemRows))
	rows = append(rows, userRows...)
	rows = append(rows, systemRows...)

	learned := userLearned || systemLearned
	statusCount := len(discovered)
	if learned {
		statusCount = len(rows)
	}
	status := Subtitle(statusCount, userErr != nil, systemErr != nil)
	// Subtitle's boolean-only API cannot distinguish a whole-query failure
	// from a RemoteError's partial answer. ReconcileUpdates has the errors and
	// therefore owns the authoritative decision for this load.
	status.Authoritative = learned
	return rows, status
}

func reconcileInstallation(
	current []flatpak.UpdateInfo,
	discovered []flatpak.UpdateInfo,
	err error,
	installation string,
) ([]flatpak.UpdateInfo, bool) {
	if err == nil {
		return slices.Clone(discovered), true
	}
	failed := failedRemotes(err, installation)
	if len(failed) == 0 {
		return slices.Clone(current), false
	}

	// An empty origin cannot be matched to a healthy remote, so it stays too.
	// Every named origin not reported failed was queried successfully; its old
	// rows are replaced even when the healthy answer contains no updates.
	rows := make([]flatpak.UpdateInfo, 0, len(current)+len(discovered))
	for _, update := range current {
		if update.Origin == "" || failed[update.Origin] {
			rows = append(rows, update)
		}
	}
	rows = append(rows, discovered...)
	return rows, true
}

func rowsInInstallation(rows []flatpak.UpdateInfo, installation string) []flatpak.UpdateInfo {
	out := make([]flatpak.UpdateInfo, 0, len(rows))
	for _, update := range rows {
		// fpUpdateKey has always treated an empty installation as system;
		// keep that identity rule here as well.
		switch installation {
		case "user":
			if update.Installation == "user" {
				out = append(out, update)
			}
		case "system":
			if update.Installation != "user" {
				out = append(out, update)
			}
		}
	}
	return out
}

// failedRemotes walks joined and wrapped errors because ListUpdates returns
// errors.Join of any remote failures, sometimes together with an origin-list
// error. The origin-list error does not make the healthy remotes' answers
// unusable, and every failed remote is present in that joined error.
func failedRemotes(err error, installation string) map[string]bool {
	failed := map[string]bool{}
	var visit func(error)
	visit = func(err error) {
		if err == nil {
			return
		}
		// AsType also searches descendants. Restrict the match to this node;
		// the walk below visits every joined and wrapped child in turn.
		if remoteErr, ok := errors.AsType[*flatpak.RemoteError](err); ok && remoteErr == err {
			sameInstallation := remoteErr.Installation == "" || remoteErr.Installation == installation
			if remoteErr.Remote != "" && sameInstallation {
				failed[remoteErr.Remote] = true
			}
		}
		switch err := err.(type) {
		case interface{ Unwrap() []error }:
			for _, joined := range err.Unwrap() {
				visit(joined)
			}
		case interface{ Unwrap() error }:
			visit(err.Unwrap())
		}
	}
	visit(err)
	return failed
}
