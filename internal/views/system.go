package views

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/updateattempt"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/chairlift/internal/whatsnew"
	"github.com/frostyard/frostui"
)

// KindBootc identifies a bootc host in SystemInfo.Kind.
const KindBootc = "bootc"

// imageItemKey is the key of the system image source's look for an update and
// of the job that looks. A held image has a key of its own, so that what the
// job did never shows on it.
const (
	imageItemKey = "image"
	imageHeldKey = "held-image"
)

// imageCheckLabel names the button that runs that job, and its step.
const imageCheckLabel = "Check and download"

const imageCheckAfterGoBack = "Go back is queued. Restart before checking for a new system image."

// The fixed files System reads. They are never configuration.
const (
	sysOSReleasePath  = "/etc/os-release"
	sysUptimePath     = "/proc/uptime"
	sysProcStatPath   = "/proc/stat"
	sysDMIProductName = "/sys/class/dmi/id/product_name"
	sysDMIProductVer  = "/sys/class/dmi/id/product_version"
)

// systemBackends are where System reads and what it runs. NewSystem sets
// the real ones; tests replace them to avoid contacting the host.
type systemBackends struct {
	readFile func(path string) ([]byte, error)
	hostname func() (string, error)
	kernel   func() string

	// bootc: the boot gate, staging capability, unprivileged status and update.
	bootcBooted         func() bool
	bootcStageAvailable func() bool
	bootcStatus         func(ctx context.Context) (*bootc.Status, error)
	bootcStage          func(ctx context.Context, ch chan<- bootc.ProgressEvent) (bootc.StageResult, error)
	bootcDryRun         func() bool

	bootcRollbackAvailable func() bool

	// Unprivileged status records from the stager.
	sysupdateStatus func() sysupdate.Status
	stagerRunning   func() (bool, error)
}

func defaultSystemBackends() systemBackends {
	return systemBackends{
		readFile:            os.ReadFile,
		hostname:            os.Hostname,
		kernel:              sysinfo.Kernel,
		bootcBooted:         bootc.IsBootcBootedCached,
		bootcStageAvailable: bootc.StageAvailable,
		bootcStatus:         bootc.GetStatus,
		bootcStage:          bootc.StageUpdate,
		bootcDryRun:         bootc.IsDryRun,

		bootcRollbackAvailable: bootc.RollbackAvailable,
		sysupdateStatus:        sysupdate.GetStatus,
		stagerRunning:          sysupdate.StagerRunning,
	}
}

// hostFacts are what one read of the host found. They are cheap local
// reads (no external command), which the status bar and the rail's host
// card need whatever the configuration.
type hostFacts struct {
	osRelease   []pageview.OSReleaseEntry
	osReleaseOK bool
	hostname    string
	kernel      string
	model       string
	secureBoot  sysinfo.SecureBootState
	uptime      time.Duration
	uptimeOK    bool
}

// deployments are what one status read found from bootc or the stager's records.
type deployments struct {
	waitingNotes waitingImageNotes
	kind         string
	stageable    bool   // the image has a stager or the service
	err          string // the status read failed (bootc)
	imageRef     string
	builtAt      string    // the booted image's build time (bootc)
	fromStager   bool      // no live bootc status
	bootTime     time.Time // for rejecting pre-boot stager records, if known
	// refreshErr is the error of a read that failed after a good one: the
	// last known deployments stay, and the error shows beside them.
	refreshErr string

	booted, staged, rollback Deployment
	downloadOnly             bool // live bootc reports a staged slot that cannot apply on restart
	// stagedID identifies the staged image (its full digest or version
	// and time), so a stage run can tell a new image from one staged
	// before it.
	stagedID string

	// The state files' presentation and the running version
	// the stager saw.
	outcome, stagedVersion, checkedAt string
	runningVersion                    string

	// check is the stager's update-check record as read (nil when absent),
	// on every read path that has one. An unchanged earlier record is
	// not evidence about a later request.
	check             *sysupdate.UpdateCheck
	unansweredRequest bool

	record           sysupdate.Status
	stagedFromRecord bool
	rollbackOffer    snowRollbackOffer
	rollbackQueued   bool
	snapshot         sysupdate.DeploymentSnapshot
}

// returnPending reports whether the previous image is set to start. An unlocked
// live stage can replace the bootloader entries at shutdown (bootc composefs
// finalize); a download-only stage cannot.
func (d deployments) returnPending() bool { return d.rollbackQueued && !d.staged.Present }

// held reports a known held-rollback outcome: the stager found the
// published digest equal to the rollback deployment and staged nothing.
// Staged evidence wins over it (the staged deployment is never hidden).
func (d deployments) held() bool {
	return d.kind == KindBootc && d.err == "" && !d.staged.Present && d.outcome == string(sysupdate.OutcomeHeldRollback)
}

// currentKnown reports a current record that carries a valid check time:
// the only form of current evidence that can end an unconfirmed run.
func (d deployments) currentKnown() bool {
	return d.outcome == string(sysupdate.OutcomeCurrent) && !recordedAt(d.checkedAt).IsZero()
}

// checkAnswered reports a stager record that says when a check ended and that
// it did not fail.
func (d deployments) checkAnswered() bool {
	if d.check == nil || recordedAt(d.check.CheckedAt).IsZero() {
		return false
	}
	switch d.check.Outcome {
	case sysupdate.OutcomeCurrent, sysupdate.OutcomeStaged, sysupdate.OutcomeHeldRollback:
		return true
	}
	return false
}

// failed reports a known failed check outcome on bootc: nothing is staged
// and the stager's latest record says the check failed. Staged evidence
// and command errors win over it.
func (d deployments) failed() bool {
	return d.kind == KindBootc && d.err == "" && !d.staged.Present && d.outcome == string(sysupdate.OutcomeFailed)
}

// recordedAt is the check time a record carries, zero when it has none or
// it is malformed. It is the last known time, never the reload time.
func recordedAt(checkedAt string) time.Time {
	t, err := time.Parse(time.RFC3339, checkedAt)
	if err != nil {
		return time.Time{}
	}
	return t
}

// fromRecord adds the stager's record to a readable `bootc status`, which
// itself says nothing of a check: how the last one ended shows only when
// nothing is staged by either source.
func (d *deployments) fromRecord(st sysupdate.Status) {
	d.check, d.record = st.Check, st
	if d.staged.Present {
		return
	}
	if d.downloadOnly {
		// A download-only slot is positive live evidence against an old
		// restart reminder or current result. Keep the record for the
		// check timestamp and rollback, but not those display claims.
		st.Staged = nil
		if st.Check != nil && (st.Check.Outcome == sysupdate.OutcomeStaged || st.Check.Outcome == sysupdate.OutcomeCurrent) {
			st.Check = nil
		}
	} else if st.IsStaged() {
		// A stage the live snapshot did not observe can still be newer.
		d.stageFromRecord(st)
		return
	}
	d.outcome, _, d.checkedAt = st.Presentation()
}

// System holds the deployments, the system image update source and the
// host facts. It belongs to the UI thread.
type System struct {
	env *Env
	// The running notes and their source are set before the window opens
	// and stay immutable; only waiting data follows deployment refreshes.
	notesRoot      fs.FS
	runningNotes   whatsnew.Running
	packageHistory []whatsnew.BootChange
	privateWaiting waitingImageNotes // What's new only, with both bootc groups off.
	systemBackends

	started  bool
	loaded   bool
	facts    hostFacts
	uptimeAt time.Time

	deps          deployments
	depsLoaded    bool
	checking      bool
	refreshGate   actionstate.RefreshGate
	rollbackStore *sysupdate.RollbackStore

	// Read-only observations live as long as the window, separate from requests.
	windowCtx            context.Context
	stopImageObservation context.CancelFunc
	imageRunning         bool

	// The last live stage run of this session found nothing newer, until
	// another record or run.
	runCurrent bool
	// unconfirmed: the last live run staged nothing and left no
	// affirmative record, so it proved nothing. runMark is the record when
	// runCurrent or unconfirmed was set: another record ends both.
	unconfirmed bool
	runMark     *sysupdate.UpdateCheck
	// stageErr is the last stage run's failure, until a run or a status
	// read succeeds.
	stageErr string

	info SystemInfo
	src  *imageSource
}

// NewSystem returns the system state; nothing loads until Start.
func NewSystem(env *Env) *System {
	s := &System{env: env, systemBackends: defaultSystemBackends()}
	if !env.DryRun {
		s.rollbackStore = sysupdate.NewRollbackStore(os.Getenv, os.ReadFile)
	}
	s.src = &imageSource{s: s}
	env.Jobs.onImageRequest = s.endImageObservation
	return s
}

// LoadImageNotes runs before window construction: the running image decides
// whether the page and its shortcut exist for this window's lifetime.
func (s *System) LoadImageNotes(root fs.FS) {
	s.notesRoot, s.runningNotes = root, whatsnew.ReadRunning(root)
}

// Start begins the first load: host facts always, shared deployments only
// when a bootc group is enabled, and private notes data for What's new.
func (s *System) Start(ctx context.Context) {
	if s.started {
		return
	}
	s.started = true
	Go(s.env, s.readFacts, s.applyFacts)
	s.startImageNotes(ctx)
	s.windowCtx = ctx
	s.observeImage(ctx)
}

// Info is what the Overview hero, status bar and Maintenance show. It
// reads nothing: the window calls it each time it shows the state.
func (s *System) Info() SystemInfo {
	info := s.info
	if s.facts.uptimeOK {
		info.Uptime = sysinfo.FormatUptime(s.facts.uptime + s.now().Sub(s.uptimeAt))
	}
	return info
}

// OSRelease is the parsed os-release, for the System details card; ok is
// false when the file could not be read or parsed in full.
func (s *System) OSRelease() (entries []pageview.OSReleaseEntry, ok bool) {
	return s.facts.osRelease, s.facts.osReleaseOK
}

// ImageBuilt is when the booted image was built, as bootc reports it ("" when
// unknown): the old System page's "Built" row.
func (s *System) ImageBuilt() string { return s.deps.builtAt }

// DeploymentsLoading reports whether the first status read still runs.
func (s *System) DeploymentsLoading() bool { return s.checking && !s.depsLoaded }

// DeploymentsError is the last status read's failure, "" when it worked.
func (s *System) DeploymentsError() string { return s.deps.err }

// DeploymentsRefreshError is the error of the latest read when it failed
// after a good one: the deployments shown are the last known.
func (s *System) DeploymentsRefreshError() string { return s.deps.refreshErr }

// Source is nil when the bootc updates group is disabled. Its status is
// unavailable when the last load found no bootc host with its stage script.
func (s *System) Source() UpdateSource {
	if !s.env.Enabled("updates_page", "bootc_updates_group") {
		return nil
	}
	return s.src
}

func (s *System) now() time.Time {
	if s.env.Now != nil {
		return s.env.Now()
	}
	return time.Now()
}

// wantsDeployments reports whether either bootc group needs shared deployment
// status. The presence of image notes does not enable those groups.
func (s *System) wantsDeployments() bool {
	return s.env.Enabled("system_page", "bootc_status_group") || s.env.Enabled("updates_page", "bootc_updates_group")
}

func (s *System) readTrimmed(path string) string {
	data, err := s.readFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// readFacts reads the host facts. It runs on a goroutine and reads no state.
func (s *System) readFacts() hostFacts {
	var f hostFacts
	if data, err := s.readFile(sysOSReleasePath); err == nil {
		entries, parseErr := pageview.ParseOSRelease(bytes.NewReader(data))
		f.osRelease, f.osReleaseOK = entries, parseErr == nil
	}
	if host, err := s.hostname(); err == nil {
		f.hostname = host
	}
	f.kernel = s.kernel()
	f.model = sysinfo.Model(s.readTrimmed(sysDMIProductName), s.readTrimmed(sysDMIProductVer))
	if data, err := s.readFile(sysinfo.SecureBootVariable); err == nil {
		f.secureBoot = sysinfo.ParseSecureBoot(data)
	}
	if data, err := s.readFile(sysUptimePath); err == nil {
		if up, err := sysinfo.ParseUptime(data); err == nil {
			f.uptime, f.uptimeOK = up, true
		}
	}
	return f
}

func (s *System) applyFacts(f hostFacts) {
	s.facts, s.uptimeAt, s.loaded = f, s.now(), true
	s.compose()
}

// loadDeployments starts a status read, unless the configuration wants
// none. A newer read wins over an older one still running.
func (s *System) loadDeployments() {
	if !s.wantsDeployments() {
		return
	}
	gen := s.refreshGate.Begin()
	s.checking = true
	Go(s.env, func() deployments {
		ctx, cancel := context.WithTimeout(context.Background(), bootc.DefaultTimeout)
		defer cancel()
		return s.readImage(ctx)
	}, func(d deployments) {
		if !s.refreshGate.IsCurrent(gen) {
			return
		}
		s.checking = false
		s.stageErr = ""
		s.applyDeployments(d)
	})
}

// readDeployments reads bootc status or the stager's records. It runs on a
// goroutine and reads no state.
func (s *System) readDeployments(ctx context.Context) deployments {
	var d deployments
	var live *bootc.Status
	switch {
	case s.bootcBooted():
		d.kind = KindBootc
		d.stageable = s.bootcStageAvailable()
		status, err := s.bootcStatus(ctx)
		if err != nil {
			d.err = fmt.Sprintf("Error: %v", err)
			return d
		}
		live = status
		d.fromBootc(status)
		record := s.sysupdateStatus()
		if d.returnPending() {
			// A queued return and empty stage slot are live evidence that
			// an old stager result is not a waiting update.
			if record.Check != nil && record.Check.Outcome == sysupdate.OutcomeStaged {
				record.Check = nil
			}
			record.Staged = nil
		}
		d.fromRecord(record)
		// Only a live, applicable slot can supply the waiting notes here.
		if status != nil && !d.rollbackQueued && status.Status.Staged != nil && !d.downloadOnly {
			d.waitingNotes = s.readWaitingNotes(status.Status.Staged.Digest())
		}
	case s.bootcStageAvailable():
		// Newer bootc answers `bootc status` only as root, so the
		// unprivileged boot gate reads false on a bootc host. The snosi
		// stager records what it checked and staged in /run/snosi:
		// read the deployments from there.
		// After a reboot /run/snosi is empty until the stager's timer
		// runs: the host is still a bootc host with its stager (core
		// ADR-0005), so Stage stays offered and the booted version comes
		// from os-release.
		d.kind = KindBootc
		d.stageable = true
		record := s.sysupdateStatus()
		d.fromSnosiBootc(record)
		d.bootTime = s.readBootTime()
		if record.Staged != nil && (record.Check == nil || (!record.Check.StagedLocked && !record.Check.RollbackQueued)) {
			d.waitingNotes = s.readWaitingNotes(record.Staged.Digest)
		}
	}
	if d.kind == KindBootc {
		snap := s.snowDeployments()
		d.rollbackOffer = s.snowRollback(snap, live, d.record)
		if d.fromStager && !snap.ReadAt.Before(d.bootTime) {
			d.snapshot = snap
			d.applyQueuedSnapshot()
		}
	}
	return d
}

// fromSnosiBootc reads a bootc host from the snosi stager's state files,
// for when `bootc status` is root-only: the image, the running version, and
// what is staged. The previous version is checked against host facts in
// compose; the record cannot confirm an empty slot.
func (d *deployments) fromSnosiBootc(st sysupdate.Status) {
	d.outcome, d.stagedVersion, d.checkedAt = st.Presentation()
	d.check, d.record = st.Check, st
	if st.Check != nil {
		d.imageRef, d.runningVersion = st.Check.Image, st.Check.RunningVersion
	}
	d.booted = Deployment{Present: true, Version: d.runningVersion}
	d.fromStager = true
	if !st.IsStaged() {
		return
	}
	d.stageFromRecord(st)
}

// readBootTime reads Linux's boot time in Unix seconds. /run is cleared at
// boot, but a dated record that predates this boot is not evidence even if
// present there.
func (s *System) readBootTime() time.Time {
	data, err := s.readFile(sysProcStatPath)
	if err == nil {
		for line := range strings.SplitSeq(string(data), "\n") {
			if value, ok := strings.CutPrefix(line, "btime "); ok {
				if seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && seconds > 0 {
					return time.Unix(seconds, 0)
				}
				break
			}
		}
	}
	return time.Time{}
}

// previousFromStager accepts only a dated version from the current running
// image. An empty label also covers an unreadable status or missing image
// metadata, so it never proves absence.
func (d deployments) previousFromStager(imageVersion string) Deployment {
	c := d.check
	if c == nil || c.RunningVersion != imageVersion || sysupdate.VersionTime(imageVersion).IsZero() || sysupdate.VersionTime(c.RollbackVersion).IsZero() {
		return Deployment{}
	}
	at := recordedAt(c.CheckedAt)
	if at.IsZero() || at.Before(d.bootTime) {
		return Deployment{}
	}
	return Deployment{Present: true, Version: c.RollbackVersion}
}

// stageFromRecord sets the staged deployment from the stager's records.
func (d *deployments) stageFromRecord(st sysupdate.Status) {
	d.stagedFromRecord = true
	_, version, _ := st.Presentation()
	if c := st.Check; c != nil && c.Outcome == sysupdate.OutcomeStaged && c.RemoteVersion != "" {
		version = c.RemoteVersion
	}
	d.staged = Deployment{Present: true, Version: version}
	if staged := st.Staged; staged != nil {
		if d.imageRef == "" {
			d.imageRef = staged.Image
		}
		d.staged.Digest = pageview.ShortDigest(staged.Digest)
		d.stagedID = staged.Version + staged.Digest + staged.StagedAt
	} else {
		d.stagedID = version
	}
}

func (d *deployments) fromBootc(status *bootc.Status) {
	if status == nil {
		return
	}
	d.rollbackQueued = status.Status.RollbackQueued
	booted := status.Status.Booted
	d.imageRef = booted.ImageRef()
	if d.imageRef == "" && status.Spec.Image != nil {
		d.imageRef = status.Spec.Image.Image
	}
	d.builtAt = booted.Timestamp()
	d.booted = bootcDeployment(booted)
	d.rollback = bootcDeployment(status.Status.Rollback)
	if staged := status.Status.Staged; staged != nil {
		d.downloadOnly = staged.DownloadOnly
		if !d.downloadOnly {
			d.staged = bootcDeployment(staged)
			d.stagedID = staged.Digest()
		}
	}
}

func bootcDeployment(dep *bootc.Deployment) Deployment {
	if dep == nil {
		return Deployment{}
	}
	return Deployment{Present: true, Version: dep.Version(), Digest: pageview.ShortDigest(dep.Digest()), Pinned: dep.Pinned}
}

func (s *System) applyDeployments(d deployments) {
	if d.err != "" && s.depsLoaded && s.deps.err == "" && s.deps.kind == d.kind {
		// A failed read after a good one keeps what is known.
		kept := s.deps
		kept.refreshErr = d.err
		kept.waitingNotes = waitingImageNotes{} // No current evidence for the waiting digest.
		kept.rollbackOffer = snowRollbackOffer{}
		d = kept
	}
	s.deps, s.depsLoaded = d, true
	if d.downloadOnly {
		s.runCurrent = false
	}
	if d.staged.Present || ((s.runCurrent || s.unconfirmed) && !sameCheck(s.runMark, s.deps.check)) {
		// A replacement current record with no valid check time is no
		// affirmative evidence: it cannot end an unconfirmed attempt.
		keep := s.unconfirmed && !s.runCurrent && !d.staged.Present && d.err == "" &&
			d.outcome == string(sysupdate.OutcomeCurrent) && !d.currentKnown()
		if !keep {
			s.runCurrent, s.unconfirmed = false, false
		}
	}
	s.compose()
}

// sameCheck reports whether two records are the same (both absent is the
// same).
func sameCheck(a, b *sysupdate.UpdateCheck) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// osReleaseValue is the value of the os-release field ParseOSRelease titled
// title ("Name" for NAME, "Image Version" for IMAGE_VERSION).
func osReleaseValue(entries []pageview.OSReleaseEntry, titles ...string) string {
	for _, title := range titles {
		for _, e := range entries {
			if e.Title == title && e.Value != "" {
				return e.Value
			}
		}
	}
	return ""
}

// compose builds SystemInfo from the last facts and deployments.
func (s *System) compose() {
	f, d := s.facts, s.deps
	info := SystemInfo{
		Loaded:   s.loaded,
		Kind:     d.kind,
		OSName:   osReleaseValue(f.osRelease, "Name", "Pretty Name"),
		ImageRef: d.imageRef,
		Channel:  pageview.ImageChannel(d.imageRef),
		Booted:   d.booted,
		Staged:   d.staged,
		Rollback: d.rollback,
		Hostname: f.hostname,
		Kernel:   f.kernel,
		Model:    f.model,
	}
	imageVersion := osReleaseValue(f.osRelease, "Image Version")
	if d.returnPending() {
		info.returnTo = Deployment{Present: true, Version: d.rollback.Version}
	}
	if d.fromStager {
		info.Rollback = d.previousFromStager(imageVersion)
		info.RollbackUnknown = !info.Rollback.Present
	}
	info.OSVersion = imageVersion
	if info.OSVersion == "" {
		info.OSVersion = osReleaseValue(f.osRelease, "Version", "Version Id")
	}
	if info.Booted.Present && info.Booted.Version == "" {
		info.Booted.Version = imageVersion
		if info.Booted.Version == "" {
			info.Booted.Version = d.runningVersion
		}
	}
	switch f.secureBoot {
	case sysinfo.SecureBootOn:
		info.SecureBoot = "on"
	case sysinfo.SecureBootOff:
		info.SecureBoot = "off"
	}
	s.info = info
}

// sourceAvailable reports whether the group is enabled and the last read
// found a bootc host with a stager or the system image service.
func (s *System) sourceAvailable() bool {
	return s.deps.kind == KindBootc && s.deps.stageable && s.env.Enabled("updates_page", "bootc_updates_group")
}

// imageOffered reports whether "Update everything" also looks for a newer
// image. Only the stage script can look, and it needs root, so this never means
// that one exists.
func (s *System) imageOffered() bool {
	d := s.deps
	if d.err != "" || d.rollbackQueued || d.staged.Present || d.held() {
		return false
	}
	if d.kind != KindBootc {
		return false
	}
	// An old current record stops the look only where the state files
	// are all there is to read, and not after an unconfirmed run, which
	// proved nothing.
	recorded := d.fromStager && d.outcome == string(sysupdate.OutcomeCurrent) && !s.unconfirmed
	return !recorded && !s.runCurrent
}

// imageNote says what is known of the system image: what waits for a restart,
// or how and when the stager's last check ended. Nothing here can tell that a
// newer image exists.
func (s *System) imageNote() string {
	d := s.deps
	if d.staged.Present {
		return pageview.BootcUpdateSubtitle(true, d.staged.Version)
	}
	if d.returnPending() {
		return snowRollbackDone
	}
	if s.unconfirmed && !d.held() {
		// Only a valid earlier current record is last-known information.
		known := d.check != nil && d.check.Outcome == sysupdate.OutcomeCurrent && !recordedAt(d.check.CheckedAt).IsZero()
		at := ""
		if known {
			at = d.check.CheckedAt
		}
		return pageview.UnconfirmedSubtitle(known, at)
	}
	if d.kind == "" || d.err != "" {
		return "" // Nothing was read; Status shows the error.
	}
	note := pageview.SysupdateUpdateSubtitle(d.outcome, d.stagedVersion, d.checkedAt, d.record.Deferred, s.now())
	if rest, ok := strings.CutPrefix(note, "Up to date"); ok && s.runCurrent {
		return "Already up to date" + rest
	}
	return note
}

// stageResult is what a stage job's goroutine hands its Done.
type stageResult struct {
	// ran is false when the queue dropped the job before it ran: then
	// nothing happened and deps is empty.
	ran  bool
	deps deployments
	// reply identifies this invocation, separate from the live status re-read.
	reply bootc.StageResult
	// before is the stager's record read just before the run.
	before *sysupdate.UpdateCheck
}

// stageJob requests the system image update, shows progress, then re-reads
// the deployments so the source and hero show what is staged now.
func (s *System) stageJob() *frostui.Job {
	before := s.deps.stagedID
	name := s.info.OSName
	if name == "" {
		name = "the system"
	}
	stage, dryRun := s.bootcStage, s.bootcDryRun
	attempts := s.env.updateAttempts()
	res := &stageResult{}
	// Disconnecting cannot stop the privileged stager, so the job is
	// Unstoppable and has no deadline.
	job := &frostui.Job{Source: string(SourceImage), Key: imageItemKey, Title: "Checking for a newer " + name + " image", Unstoppable: true}
	job.Run = func(ctx context.Context, p *frostui.Progress) error {
		p.Set(-1, "Checking for updates…")
		res.before = s.sysupdateStatus().Check
		events := make(chan bootc.ProgressEvent)
		errc := make(chan error, 1)
		go func() {
			var err error
			var receipt updateattempt.Receipt
			store := attempts
			if dryRun() {
				store = nil
			}
			if store != nil {
				receipt.Booted = s.imageVersion()
				if res.before != nil {
					receipt.LastCheck = res.before.CheckedAt
				}
			}
			finish := store.Begin(updateattempt.Image, receipt)
			res.reply, err = stage(ctx, events)
			// A legacy invocation may exit successfully without doing
			// work (e.g. the stager lock was held). Reconcile the old
			// receipt against status instead of dropping it on that exit.
			finish(imageOutcomeUnknown(err), err == nil && len(res.reply.Outcomes) > 0)
			errc <- err
		}()
		for ev := range events {
			switch ev.Type {
			case bootc.EventMessage:
				if text := ev.DisplayMessage(); text != "" {
					p.Set(-1, text)
				}
			case bootc.EventComplete:
				p.Set(1, "Complete")
			}
		}
		err := <-errc
		// Re-read in both modes: it is a plain read, so the source shows
		// what is really staged rather than a guess from the output.
		readCtx, readCancel := context.WithTimeout(context.Background(), bootc.DefaultTimeout)
		defer readCancel()
		res.deps = s.readImage(readCtx)
		res.ran = true
		return err
	}
	job.Done = func(err error) { s.finishStage(name, before, *res, err, dryRun()) }
	return job
}

// finishStage applies a stage run on the UI thread: the re-read status,
// the toast (dry-run aware, as actionmsg says) and, after a live run that
// staged a new image, the activity entry.
func (s *System) finishStage(name, before string, res stageResult, err error, dryRun bool) {
	if !res.ran {
		// Dropped from the queue before it started: nothing ran.
		return
	}
	// The run's read is newer than any status read still in flight.
	s.refreshGate.Begin()
	s.checking = false
	s.applyDeployments(res.deps)
	if err != nil {
		if errors.Is(err, bootc.ErrStageNotPermitted) {
			s.env.Toast(bootc.ErrStageNotPermitted.Error())
			return
		}
		if errors.Is(err, context.Canceled) {
			s.env.Toast("System update canceled")
			return
		}
		// A failed run is no longer "current", whatever an earlier one found.
		s.runCurrent, s.unconfirmed = false, false
		s.stageErr = err.Error()
		if _, ok := errors.AsType[*bootc.StageServiceError](err); !ok {
			s.stageErr = "Update failed: " + s.stageErr
		}
		s.env.ToastError(s.stageErr)
		return
	}
	s.stageErr = ""
	staged := res.deps.staged.Present
	// One decision drives the toast and whether the host is treated as
	// current. An empty staged slot proves nothing. The legacy updater
	// has no service reply, so its decision still uses deployment records.
	after := res.deps.check
	fresh := res.deps.err == "" && after.FreshSince(res.before)
	heldAt := ""
	if after != nil && after.Outcome == sysupdate.OutcomeHeldRollback {
		heldAt = after.CheckedAt
	}
	decision := actionmsg.ImageStage(actionmsg.ImageStageEvidence{
		Outcomes:     res.reply.Outcomes,
		Message:      res.reply.Message,
		DryRun:       dryRun,
		Staged:       staged,
		DownloadOnly: res.deps.downloadOnly,
		Held:         res.deps.held(),
		CheckedAt:    heldAt,
		FreshCurrent: fresh && after.Outcome == sysupdate.OutcomeCurrent,
		FreshFailed:  fresh && after.Outcome == sysupdate.OutcomeFailed,
	})
	s.runCurrent, s.unconfirmed = false, false
	if !dryRun && !staged {
		s.runCurrent = decision.Current
		s.unconfirmed = (len(res.reply.Outcomes) == 0 || res.deps.downloadOnly) &&
			!decision.Current && !res.deps.held() && (!fresh || after.Outcome != sysupdate.OutcomeFailed)
		s.runMark = s.deps.check
	}
	if decision.Success {
		s.env.ToastSuccess(decision.Toast)
	} else {
		s.env.Toast(decision.Toast)
	}
	if !dryRun && decision.RecordStage && staged && res.deps.stagedID != before {
		s.env.Record(string(SourceImage), strings.TrimSpace("Update ready: "+name+" "+res.deps.staged.Version), res.deps.imageRef)
	}
}

// imageSource is the "System image" update source. It is a view on System.
type imageSource struct{ s *System }

func (src *imageSource) ID() SourceID  { return SourceImage }
func (src *imageSource) Title() string { return "System image" }
func (src *imageSource) Icon() string  { return "drive-harddisk-system" }
func (src *imageSource) Blurb() string {
	return "The operating system itself, updated as one image"
}

func (src *imageSource) Status() SourceStatus {
	s := src.s
	if s.imageRunning {
		return SourceStatus{Available: s.sourceAvailable(), Running: true}
	}
	st := SourceStatus{
		// Until the first load knows better, the image counts as being checked.
		Available: s.sourceAvailable() || s.DeploymentsLoading(),
		Checking:  s.checking, Note: s.imageNote(), Deferred: s.deps.record.Deferred,
		Restart: s.deps.staged.Present, RollbackQueued: s.deps.returnPending(),
	}
	// Only the stager's record says how its last check ended, and when.
	switch {
	case s.runCurrent, s.deps.held():
	case s.deps.staged.Present:
		// A staged image outlives a later check, which can have failed.
		st.Unknown = !s.deps.checkAnswered()
	default:
		st.Unknown = s.unconfirmed || !s.deps.currentKnown()
	}
	if c := s.deps.check; c != nil {
		// When the stager checked, not when its record was read: without a
		// record nothing did.
		st.CheckedAt = recordedAt(c.CheckedAt)
	}
	switch {
	case s.stageErr != "":
		st.Err = s.stageErr
	case s.deps.err != "":
		st.Err = s.deps.err
	case s.deps.refreshErr != "":
		st.Err = s.deps.refreshErr
	case s.deps.failed():
		st.Err = pageview.FailedImageCheck
	}
	st.NotChecked = st.Unknown && st.Err == "" && !st.Restart && s.deps.check == nil && !s.unconfirmed
	return st
}

func (src *imageSource) Items() []UpdateItem {
	s := src.s
	held := s.deps.held()
	if !s.sourceAvailable() || s.imageRunning || (!s.imageOffered() && !held) {
		return nil
	}
	title := s.info.OSName
	if title == "" {
		title = "System image"
	}
	detail := s.deps.imageRef
	if detail == "" {
		detail = s.deps.kind
	}
	item := UpdateItem{Key: imageItemKey, Title: title, Detail: detail, From: s.info.Booted.Version, Action: "Stage", Look: !held}
	if held {
		// Never ready or current, and left out of Update everything.
		item.Key, item.Held, item.HeldWhy = imageHeldKey, true, pageview.HeldRollbackWhy
	}
	return []UpdateItem{item}
}

// Refresh re-reads the deployments. Only the stage script itself can ask
// the registry for a newer image, and it needs root, so a check here never
// prompts.
func (src *imageSource) Refresh() {
	if src.s.checking || src.s.imageRunning {
		return
	}
	src.s.loadDeployments()
}

func (src *imageSource) Jobs(keys ...string) []*frostui.Job {
	s := src.s
	if !s.sourceAvailable() || s.stageBlocked() {
		return nil
	}
	if len(keys) == 0 {
		if !s.imageOffered() {
			return nil
		}
		return []*frostui.Job{s.stageJob()}
	}
	for _, k := range keys {
		if k == imageItemKey {
			return []*frostui.Job{s.stageJob()}
		}
	}
	return nil
}

func (s *System) stageBlocked() bool {
	// Do not let an image job wait behind a Go back that might succeed.
	// Check the queued selection even when an applicable stage wins boot order.
	return s.deps.rollbackQueued || s.env.Jobs.Pending(maintSource, snowRollbackKey) ||
		s.imageRunning || s.env.Jobs.Pending(string(SourceImage), imageItemKey)
}

// Update queues the image check. Its backend handles PolicyKit.
func (src *imageSource) Update(key string) {
	if jobs := src.Jobs(key); len(jobs) > 0 {
		src.s.env.enqueueSoftwareChange(jobs...)
	}
}

// Extra draws the manual image check or explains why it is not offered.
func (src *imageSource) Extra() {
	sys := src.s
	if !sys.sourceAvailable() {
		return
	}
	if sys.deps.rollbackQueued {
		frostui.Muted(imageCheckAfterGoBack).Style(s.Wrap(true))
		return
	}
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS)).Children(func() {
			frostui.Muted("Check now only reads the last system image result. Check and download looks for a new image as administrator and downloads it if available.").Style(s.Wrap(true))
			if sys.deps.unansweredRequest && !sys.stageBlocked() {
				frostui.Muted(imageReceiptNote).Style(s.Wrap(true))
			}
		})
		const purpose = "Check for a new system image and download it if available."
		check := frostui.LabeledButton("view-refresh", imageCheckLabel, false).Tooltip(purpose)
		BusyButton(check, sys.stageBlocked, func() { src.Update(imageItemKey) })
	})
}
