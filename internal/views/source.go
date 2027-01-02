package views

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
)

// SourceID names one of the five update sources, in the order the Updates
// page and "Update everything" run them.
type SourceID string

// The update sources. They are also the Source of their jobs and of their
// activity entries.
const (
	SourceImage    SourceID = "image"
	SourceFeatures SourceID = "features"
	SourceFlatpak  SourceID = "flatpak"
	SourceBrew     SourceID = "brew"
	SourceFirmware SourceID = "firmware"
)

// UpdateItem is one thing a source can update: an image, a feature, an app,
// a package, a device.
type UpdateItem struct {
	// Key identifies the item within its source; jobs carry it.
	Key    string
	Title  string
	Detail string // an ID, a tap, a vendor
	From   string // the version installed, "" when unknown
	To     string // the version offered, "" when unknown
	// Held items are left out of "Update everything" and their button is
	// off: a package of an untrusted tap, a pinned formula. HeldWhy says
	// why, in a few words.
	Held    bool
	HeldWhy string
	// Confirm items are updated one at a time after a confirmation and
	// never by "Update everything": firmware.
	Confirm bool
	// Look items only look for an update, of which none is known: they run
	// with "Update everything" but do not count or show as an update.
	Look bool
	// Action labels the row's button: "Update", "Stage", "Install…".
	Action string
	// JobKey is the key of the job that updates the item when it is not
	// Key: one job may update several items, as the one call to
	// updex's service updates every feature.
	JobKey string
}

// jobKey is the key of the job that updates it.
func (it UpdateItem) jobKey() string {
	if it.JobKey != "" {
		return it.JobKey
	}
	return it.Key
}

// SourceStatus is the state of one source's last check.
type SourceStatus struct {
	// Available is false when the source does not apply here: its group
	// is disabled, its tool is missing, or the host is not that kind. The
	// Updates page leaves it out.
	Available bool
	// Checking is true while a check runs.
	Checking bool
	// Running marks a local image job or an observed system-wide stager lock.
	Running bool
	// Err is the last check's failure, "" when it worked.
	Err string
	// CheckedAt is when the last check ended, zero before one did. For
	// Features it is the last check that answered for every feature;
	// Homebrew gives none while a part has no answer.
	CheckedAt time.Time
	// Note is one line under the source's title, as "Update 2026.11.08 ready —
	// restart to apply". It may be empty.
	Note string
	// Restart and Shutdown are true when something waits for a restart, or
	// for a shutdown, to take effect.
	Restart, Shutdown bool
	// RollbackQueued is a previous image selected for restart, not an update.
	RollbackQueued bool
	// Held and Waiting count what is held back, or waits for a newer
	// system, and is not one of Items.
	Held, Waiting int
	// Unknown is true when no check failed and still none says whether
	// something newer exists.
	Unknown bool
	// NotChecked distinguishes a missing check from an inconclusive one.
	NotChecked bool
	// Deferred reports a scheduled update put off on a metered connection
	// and not superseded by a check. It is not a live connection reading.
	Deferred bool
	// Unanswered names the parts the last check did not answer for, when it
	// answered for others. Err says that the check as a whole failed.
	Unanswered []string
	// BrewUntrustedTaps are known skips, not check failures. BrewTapCheckOff
	// means the configuration turned off tap detection and its banners.
	BrewUntrustedTaps []string
	BrewTapCheckOff   bool
}

// UpdateSource is one of the five sources of the Updates page. Every
// method runs on the UI thread.
type UpdateSource interface {
	ID() SourceID
	Title() string
	Icon() string
	// Blurb says in one sentence what the source updates.
	Blurb() string
	Status() SourceStatus
	// Items are what can be updated now, as the last check found.
	Items() []UpdateItem
	// Refresh starts a check, unless one runs.
	Refresh()
	// Jobs returns the jobs that update the items with the given keys, in
	// order. With no keys it returns what "Update everything" covers: no
	// Held and no Confirm item. Each job's Done applies its result to the
	// source's state (and records activity); the caller queues them.
	Jobs(keys ...string) []*frostui.Job
	// Update updates one item from its row: it may ask first (firmware),
	// then queues the job.
	Update(key string)
	// Extra draws what only this source shows on the Updates page under
	// its card's header: a banner to trust a tap, the staged image,
	// blocked firmware. It may draw nothing.
	Extra()
}

// Page is one page of the rail. Every method runs on the UI thread.
type Page interface {
	// View makes the page's content; the shell scrolls it. The window
	// makes it anew on each Env.Version. On navigation it supplies an
	// EntryFocus callback to take the first offered target.
	View(EntryFocus)
	// Commands are the page's entries in the command palette.
	Commands() []frostui.Command
	// Badge is the count at the page's rail item, "" for none.
	Badge() (string, frostui.Tone)
}

// ProblemSummary is what the Overview and the status bar show of the
// Problems page.
type ProblemSummary struct {
	// Known is false until the first load ended, or when the page's
	// groups are disabled.
	Known bool
	// Count is the number of problems shown; Attention those that need
	// the user (system problems of the current boot, say).
	Count, Attention int
	// SystemUnavailable means the enabled system group has no readable results.
	SystemUnavailable bool
}

// FeatureSummary is what the Overview shows of the Features page.
type FeatureSummary struct {
	Known     bool
	On, Total int
}

// Deployment is one system image of the deployment chain.
type Deployment struct {
	// Present is false for an empty slot (nothing staged).
	Present bool
	Version string
	Digest  string
	Pinned  bool
}

// SystemInfo is what the Overview hero, the status bar and Maintenance
// show of the host.
type SystemInfo struct {
	Loaded bool
	// Kind is "bootc" on a bootc host, or "" when none was found.
	Kind      string
	OSName    string // "Snow Linux"
	OSVersion string
	// Channel is the image's tag or update channel, as "stable".
	Channel  string
	ImageRef string
	Booted   Deployment
	Staged   Deployment
	Rollback Deployment
	returnTo Deployment
	// RollbackUnknown distinguishes no evidence from a confirmed empty slot.
	RollbackUnknown bool
	Hostname        string
	Kernel          string
	Model           string
	// SecureBoot is "on", "off" or "" when unknown.
	SecureBoot string
	// Uptime is "up 3d 4h 12m", "" when unknown.
	Uptime string
}

const unknownDeploymentVersion = "unknown version"

// RestartReady reports a deployment waiting to start: an applicable stage
// or the previous Snow selected by Go back. Neither is an available update.
func (i SystemInfo) RestartReady() bool { return i.nextStart().Present }

// nextStart is the deployment shown by the ready slot, not an update count.
func (i SystemInfo) nextStart() Deployment {
	if !i.returnTo.Present {
		return i.Staged
	}
	target := i.returnTo
	if target.Version == "" {
		target.Version = unknownDeploymentVersion
	}
	return target
}

// AppKind is where an installed app or package comes from.
type AppKind int

// The kinds of the Apps table, in its filter's order.
const (
	AppFlatpakSystem AppKind = iota
	AppFlatpakUser
	AppFormula
	AppCask
)

// AppAction is something the Apps inspector can do to one entry.
type AppAction int

// The inspector's actions.
const (
	// ActUpdate updates the entry to AppEntry.Update.
	ActUpdate AppAction = iota
	// ActOpen launches it (Flatpak apps).
	ActOpen
	// ActPin and ActUnpin hold a formula at its version or release it.
	ActPin
	ActUnpin
	// ActUninstall removes it, after a confirmation.
	ActUninstall
)

// AppEntry is one row of the Apps table: a Flatpak app or a Homebrew
// formula or cask. Flatpak and Brew each give their own.
type AppEntry struct {
	// Key is unique across every kind, as "flatpak:user:org.mozilla.firefox"
	// or "formula:gh"; the table and the actions use it.
	Key     string
	Kind    AppKind
	Name    string
	Icon    *ui.Bitmap // the decoded app icon, nil for the letter avatar
	ID      string     // the application ID or the package name
	Version string
	Branch  string // Flatpak branch, otherwise empty
	Origin  string // a remote or a tap, "" when unknown
	Summary string // a description, "" when unknown
	// Update is the version an update would bring, "" when current.
	Update string
	Pinned bool
	// Confirming blocks mutations without showing work in progress.
	Confirming bool
	// Busy covers queued or running work and a completed Homebrew control
	// that is still waiting for a successful inventory read.
	Busy bool
	// Actions are what the inspector offers for the entry now.
	Actions []AppAction
}

// AppsStatus is the state of one kind's inventory load.
type AppsStatus struct {
	// Available is false when the kind's groups are disabled or its tool
	// is missing: the Apps table leaves its rows and filter out.
	Available bool
	Loading   bool
	Err       string
	// ErrorMessage is the established text to draw instead of Err's diagnostic.
	// Retry reports whether the error row offers another inventory load.
	ErrorMessage string
	Retry        bool
	// Notice says why this account cannot use a tool that is installed;
	// Available is false then.
	Notice string
}
