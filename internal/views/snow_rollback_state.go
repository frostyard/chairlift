package views

import (
	"bytes"
	"context"
	"io/fs"
	"time"

	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/chairlift/internal/whatsnew"
)

// snowRollbackOffer is an exact selection, including any downloaded update
// the user can agree to discard. It never uses the running digest as target.
type snowRollbackOffer struct {
	booted, bootedVersion, target, version, staged string
	stagedLocked                                   bool
}

func (o snowRollbackOffer) label() string {
	return pageview.GoBackLabel(sysupdate.VersionTime(o.bootedVersion), sysupdate.VersionTime(o.version))
}

// probeSnowRollback rechecks the evidence after an activation and again when
// the confirmed job reaches the front of the queue. Never prompt to read it.
func (b systemBackends) probeSnowRollback(ctx context.Context) (snowRollbackOffer, sysupdate.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if b.stagerRunning == nil || b.bootcStatus == nil || b.sysupdateStatus == nil {
		return snowRollbackOffer{}, sysupdate.Status{}, bootc.ErrRollbackStateChange
	}
	if err := b.rollbackLockError(); err != nil {
		return snowRollbackOffer{}, sysupdate.Status{}, err
	}
	status, _ := b.bootcStatus(ctx) // bootc status needs root on Snow
	// Read the local record again: an update might have completed while
	// bootc was reading, or a live result might contradict that record.
	record := b.sysupdateStatus()
	offer := b.snowRollback(b.snowDeployments(), status, record)
	if err := b.rollbackLockError(); err != nil {
		return snowRollbackOffer{}, record, err
	}
	if offer.target == "" || ctx.Err() != nil {
		return snowRollbackOffer{}, record, bootc.ErrRollbackStateChange
	}
	return offer, record, nil
}

func (b systemBackends) rollbackLockError() error {
	busy, err := b.stagerRunning()
	if err != nil {
		return bootc.ErrRollbackStateChange
	}
	if busy {
		return bootc.ErrRollbackBusy
	}
	return nil
}

// snowDeployments reads the root-published record only for this running image.
func (b systemBackends) snowDeployments() sysupdate.DeploymentSnapshot {
	data, err := b.readFile(sysupdate.DeploymentsPath)
	if err != nil {
		return sysupdate.DeploymentSnapshot{}
	}
	snap, ok := sysupdate.ParseDeployments(data)
	if !ok || snap.Booted.Version == "" {
		return sysupdate.DeploymentSnapshot{}
	}
	if snap.Booted.Version != osReleaseValue(b.snowRelease(), "Image Version") {
		return sysupdate.DeploymentSnapshot{}
	}
	return snap
}

func (b systemBackends) snowRelease() []pageview.OSReleaseEntry {
	data, err := b.readFile("/usr/lib/os-release") // image-owned, not an /etc override
	if err != nil {
		return nil
	}
	entries, err := pageview.ParseOSRelease(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return entries
}

// rollbackDestinationSuite is copy for the question, not part of the offer
// or proof of what will boot. A boot history filename does not carry a digest.
func (b systemBackends) rollbackDestinationSuite(root fs.FS, offer snowRollbackOffer) string {
	if root == nil {
		return ""
	}
	entries := b.snowRelease()
	if osReleaseValue(entries, "Image Version") != offer.bootedVersion {
		return ""
	}
	running := osReleaseValue(entries, "Version Codename")
	if running != "trixie" && running != "forky" {
		return ""
	}
	previous := whatsnew.RecordedSuite(root, offer.version)
	if previous == running {
		return ""
	}
	return previous
}

func (b systemBackends) snowRollback(snap sysupdate.DeploymentSnapshot, live *bootc.Status, record sysupdate.Status) snowRollbackOffer {
	if b.bootcRollbackAvailable == nil || !b.bootcRollbackAvailable() || !snap.Previous.Present || snap.RollbackQueued ||
		!sysupdate.ValidImageDigest(snap.Booted.Digest) || !sysupdate.ValidImageDigest(snap.Previous.Digest) ||
		snap.Booted.Digest == snap.Previous.Digest ||
		(snap.Staged.Present && !sysupdate.ValidImageDigest(snap.Staged.Digest)) {
		return snowRollbackOffer{}
	}
	if !sysupdate.OlderBuild(sysupdate.VersionTime(snap.Booted.Version), sysupdate.VersionTime(snap.Previous.Version)) {
		return snowRollbackOffer{}
	}
	return wantPreviousSnow(snap, live, record)
}

func wantPreviousSnow(snap sysupdate.DeploymentSnapshot, live *bootc.Status, record sysupdate.Status) snowRollbackOffer {
	var stagedLocked bool
	if live != nil {
		now := live.Status
		if now.RollbackQueued || now.Booted.Digest() != snap.Booted.Digest ||
			now.Rollback.Digest() != snap.Previous.Digest || now.Rollback.Version() != snap.Previous.Version ||
			(now.Staged != nil) != snap.Staged.Present || now.Staged.Digest() != snap.Staged.Digest {
			return snowRollbackOffer{} // The record is not the live deployment set.
		}
		stagedLocked = now.Staged != nil && now.Staged.DownloadOnly
	} else {
		// The snapshot is a candidate on root-only bootc, not proof of boot
		// order. If a newer local observation contradicts it, withhold it.
		if check := record.Check; check != nil && possiblyNewer(check.CheckedAt, snap.ReadAt) {
			if check.RollbackQueued || (check.RollbackVersion != "" && check.RollbackVersion != snap.Previous.Version) ||
				(check.RunningVersion != "" && check.RunningVersion != snap.Booted.Version) ||
				(check.Outcome == sysupdate.OutcomeStaged && (!snap.Staged.Present ||
					check.RemoteVersion != "" && check.RemoteVersion != snap.Staged.Version)) {
				return snowRollbackOffer{}
			}
		}
		if stage := record.Staged; stage != nil && possiblyNewer(stage.StagedAt, snap.ReadAt) &&
			(!snap.Staged.Present || stage.Digest != snap.Staged.Digest) {
			return snowRollbackOffer{}
		}
	}
	return snowRollbackOffer{
		booted: snap.Booted.Digest, bootedVersion: snap.Booted.Version,
		target: snap.Previous.Digest, version: snap.Previous.Version, staged: snap.Staged.Digest,
		stagedLocked: stagedLocked,
	}
}

func possiblyNewer(stamp string, observed time.Time) bool {
	t := recordedAt(stamp)
	return t.IsZero() || !t.Before(observed)
}

// applyQueuedSnapshot uses Snow's recorded boot order on root-only bootc.
// A stale update-check or semaphore is not evidence against that observation.
func (d *deployments) applyQueuedSnapshot() {
	snap := d.snapshot
	if !snap.RollbackQueued {
		return
	}
	d.rollbackQueued = true
	d.rollback = Deployment{Present: true, Version: snap.Previous.Version}
	if stage := d.record.Staged; stage != nil && recordedAt(stage.StagedAt).After(snap.ReadAt) {
		return
	}
	if check := d.check; d.record.Staged == nil && check != nil && check.Outcome == sysupdate.OutcomeStaged &&
		!check.RollbackQueued && !check.StagedLocked && recordedAt(check.CheckedAt).After(snap.ReadAt) {
		return
	}
	d.staged, d.stagedID, d.stagedFromRecord = Deployment{}, "", false
	d.waitingNotes = waitingImageNotes{}
	if snap.Staged.Present && !snap.StagedLocked {
		d.staged = Deployment{Present: true, Version: snap.Staged.Version, Digest: pageview.ShortDigest(snap.Staged.Digest)}
		d.stagedID = snap.Staged.Digest
		return
	}
	if d.check != nil && d.check.Outcome == sysupdate.OutcomeStaged {
		d.check = nil
	}
	d.outcome, d.stagedVersion, d.checkedAt = (sysupdate.Status{Check: d.check}).Presentation()
}

// discardOldStage hides only legacy stage evidence already seen before the
// confirmed boot order change. A real live stage or a new record wins.
func (d *deployments) discardOldStage(old sysupdate.Status) {
	if !d.stagedFromRecord || !old.IsStaged() {
		return
	}
	kept := d.record
	if kept.Staged != nil && old.Staged != nil && *kept.Staged == *old.Staged {
		kept.Staged = nil
	}
	if kept.Check != nil && kept.Check.Outcome == sysupdate.OutcomeStaged && sameCheck(kept.Check, old.Check) {
		kept.Check = nil
	}
	if kept.Staged == d.record.Staged && kept.Check == d.record.Check {
		return
	}
	d.staged, d.stagedID = Deployment{}, ""
	if kept.Staged != d.record.Staged {
		d.waitingNotes = waitingImageNotes{}
	}
	d.outcome, d.stagedVersion, d.checkedAt = kept.Presentation()
	if kept.IsStaged() {
		d.stageFromRecord(kept)
	}
}

// readDeploymentsAfterRollback applies the same hint for a reopened window
// and for a window that just got the reply, before reconciling update receipts.
func (s *System) readDeploymentsAfterRollback(ctx context.Context) deployments {
	d := s.readDeployments(ctx)
	if d.kind != KindBootc || d.err != "" {
		return d
	}
	if confirmed := s.rollbackStore.Read(); confirmed != nil {
		d.discardOldStage(*confirmed.Discarded)
		if d.fromStager && !snapshotSupersedesHint(d.snapshot, confirmed.At) {
			d.rollbackOffer = snowRollbackOffer{}
			d.rollbackQueued = true
			d.rollback = Deployment{Present: true, Version: confirmed.Version}
		}
	}
	return d
}

// snapshotSupersedesHint needs an observation after the reply to undo it.
// Old hints have no time, so only a snapshot affirming the return can name it.
func snapshotSupersedesHint(snap sysupdate.DeploymentSnapshot, confirmedAt time.Time) bool {
	if confirmedAt.IsZero() {
		return snap.RollbackQueued
	}
	return snap.ReadAt.After(confirmedAt)
}

func (s *System) refreshAfterRollback(confirmed *sysupdate.ConfirmedRollback, shown snowRollbackOffer) {
	// Drop any read posted before the reply. The next read may still see
	// legacy staged records that the RollBack service does not rewrite.
	s.endImageObservation()
	s.refreshGate.Begin()
	s.checking = false
	if confirmed != nil {
		d := s.deps
		d.discardOldStage(*confirmed.Discarded)
		if shown.staged != "" && d.stagedID == shown.staged {
			d.staged, d.stagedID = Deployment{}, ""
			d.waitingNotes = waitingImageNotes{}
		}
		d.rollbackQueued, d.rollbackOffer = true, snowRollbackOffer{}
		d.rollback = Deployment{Present: true, Version: confirmed.Version}
		s.applyDeployments(d)
	}
	s.loadDeployments()
}
