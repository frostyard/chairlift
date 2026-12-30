package views

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"slices"
	"time"

	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/updateattempt"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views/featurestatus"
	"github.com/frostyard/chairlift/internal/views/pageview"
)

const (
	imageReceiptNote   = launchmode.DisplayName + " didn't see the last system image check finish."
	featureReceiptNote = launchmode.DisplayName + " didn't see an earlier feature change finish."
	featureEnableNote  = launchmode.DisplayName + " didn't see the request to turn on %s finish."
)

func (e *Env) updateAttempts() *updateattempt.Store {
	if e.DryRun {
		return nil
	}
	return e.UpdateAttempts
}

// imageVersion reads Snow's booted version even when bootc status needs root.
func (s *System) imageVersion() string {
	data, err := s.readFile(sysOSReleasePath)
	if err != nil {
		return ""
	}
	entries, err := pageview.ParseOSRelease(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	return osReleaseValue(entries, "Image Version")
}

// readImage pairs deployment readback with a receipt that preceded the read.
// Reconciliation only changes the note; it cannot change what's offered.
func (s *System) readImage(ctx context.Context, discardedStage sysupdate.Status) deployments {
	attempts := s.env.updateAttempts()
	r := attempts.Read(updateattempt.Image)
	d := s.readDeployments(ctx)
	d.discardOldStage(discardedStage) // A download already discarded by rollback cannot answer a request.
	if r.Started.IsZero() || d.kind != KindBootc || d.err != "" || ctx.Err() != nil {
		return d
	}
	if imageResolved(r, d, s.imageVersion()) {
		attempts.Clear(updateattempt.Image, r)
	} else {
		d.unansweredRequest = true
	}
	return d
}

func imageResolved(r updateattempt.Receipt, d deployments, booted string) bool {
	if d.staged.Present {
		return true
	}
	if before := sysupdate.VersionTime(r.Booted); !before.IsZero() && sysupdate.VersionTime(booted).After(before) {
		return true
	}
	if c := d.check; c != nil && c.CheckedAt != r.LastCheck && !recordedAt(c.CheckedAt).Before(r.Started.Truncate(time.Second)) {
		return c.Outcome == sysupdate.OutcomeCurrent || c.Outcome == sysupdate.OutcomeHeldRollback
	}
	return false
}

func imageOutcomeUnknown(err error) bool {
	var service *bootc.StageServiceError
	if errors.As(err, &service) {
		return service.Unconfirmed
	}
	// On the legacy path a signaled launcher has no terminal status
	// from the stager; in particular it isn't a pkexec refusal (126).
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() < 0
}

func featureOutcomeUnknown(err error) bool {
	var unknown *updex.OutcomeUnknownError
	return errors.As(err, &unknown)
}

// featureTargets remembers the work the UI knew about, so a newly offered
// update does not bring back the notice for a different, finished update.
func (f *Features) featureTargets() []updateattempt.Target {
	var targets []updateattempt.Target
	for _, row := range f.updatable() {
		for _, r := range f.checks[row.Name] {
			if r.UpdateAvailable {
				targets = append(targets, updateattempt.Target{Feature: row.Name, Component: r.Component, Version: r.NewestVersion})
			}
		}
	}
	return targets
}

// featureNotice identifies which existing control can run the remaining work.
// A zero value draws nothing, including when the fresh read was inconclusive.
type featureNotice struct {
	update    bool
	switchFor string
}

// reconcileFeatures uses only the fresh listing and check, never preserved
// rows from a failed read. An unrelated available update stays available
// regardless of this result.
func reconcileFeatures(r updateattempt.Receipt, rows []featureRow, checks []updex.FeatureCheck, checkErr error) (notice featureNotice, resolved bool) {
	if r.Started.IsZero() {
		return notice, false
	}
	if r.Enable != "" {
		i := slices.IndexFunc(rows, func(row featureRow) bool { return row.Name == r.Enable })
		if i < 0 || rows[i].Masked {
			return notice, true
		}
		if !rows[i].On {
			return featureNotice{switchFor: r.Enable}, false
		}
	}
	if checkErr != nil {
		return notice, false
	}
	allAnswered := true
	for _, row := range rows {
		if !row.On || (r.Enable != "" && row.Name != r.Enable) {
			continue
		}
		var results []updex.CheckResult
		var inactive []updex.InactiveTransfer
		for _, check := range checks {
			if check.Feature == row.Name {
				results, inactive = check.Results, check.Inactive
			}
		}
		status, _ := featurestatus.Feature(row.Name, results)
		components := row.Transfers
		if r.Enable == "" && len(r.Targets) > 0 {
			components = nil
			for _, t := range r.Targets {
				if t.Feature == row.Name && slices.Contains(row.Transfers, t.Component) {
					components = append(components, t.Component)
				}
			}
		}
		if !featurestatus.Answered(components, results, inactive) {
			allAnswered = false
		}
		if !status.HasUpdate {
			continue
		}
		for _, result := range results {
			if !result.UpdateAvailable {
				continue
			}
			switch {
			case r.Enable != "":
				// A later offer for an already linked component isn't an
				// unfinished install from enabling the feature.
				if result.LinkedVersion == "" {
					return featureNotice{update: true}, false
				}
			case len(r.Targets) == 0:
				return featureNotice{update: true}, false
			default:
				for _, t := range r.Targets {
					if t.Feature == row.Name && t.Component == result.Component &&
						featurestatus.OffersUnreachedVersion(result, t.Version) {
						return featureNotice{update: true}, false
					}
				}
			}
		}
	}
	return notice, allAnswered
}

// RefreshUnansweredOnFocus allows work done outside this window to retire the
// notice. Don't add routine feature checks to every focus event.
func (f *Features) RefreshUnansweredOnFocus() {
	if f != nil && f.hasUnansweredRequest && !f.updating() {
		f.Refresh()
	}
}

func (f *Features) showUpdateNotice() bool {
	return f.notice.update && !f.updating() && len(f.updatable()) > 0
}
