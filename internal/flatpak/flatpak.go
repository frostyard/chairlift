// Package flatpak provides an interface to the Flatpak package manager
package flatpak

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

const (
	// readTimeout bounds read-only flatpak commands (listing, info, remotes).
	readTimeout = 30 * time.Second
	// mutationTimeout bounds state-changing flatpak commands, which may
	// download large application images and therefore need a far larger budget.
	mutationTimeout = 30 * time.Minute
	// waitDelay bounds how long Wait blocks after the process group has been
	// signalled. flatpak's helpers (download workers, ostree pulls) inherit
	// the stdout/stderr pipes, so a straggler could otherwise hold Wait open
	// forever even though the command itself is gone.
	waitDelay = 5 * time.Second
)

var dryRun = false

// SetDryRun sets the dry-run mode
func SetDryRun(mode bool) {
	dryRun = mode
	log.Printf("Flatpak dry-run mode: %v", mode)
}

// IsDryRun returns whether dry-run mode is enabled
func IsDryRun() bool {
	return dryRun
}

// Error represents a Flatpak-related error. Err, when non-nil, carries the
// underlying cause (for example context.DeadlineExceeded or
// context.Canceled) so callers can classify it with errors.Is.
type Error struct {
	Message string
	Err     error
}

func (e *Error) Error() string {
	return e.Message
}

// Unwrap exposes the underlying cause to errors.Is/errors.As.
func (e *Error) Unwrap() error {
	return e.Err
}

// NotFoundError is returned when Flatpak is not installed
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string {
	return e.Message
}

// OutcomeUnknownError reports that an update command returned but ChairLift
// could not read the installed commit afterwards, so it cannot say whether
// the application changed.
type OutcomeUnknownError struct {
	AppID string
	Err   error
}

func (e *OutcomeUnknownError) Error() string {
	return e.DisplayMessage(e.AppID)
}

// DisplayMessage returns the result sentence with the captured app name.
// Error keeps the application ID for diagnostic logs.
func (e *OutcomeUnknownError) DisplayMessage(appName string) string {
	return fmt.Sprintf("Could not confirm whether %s was updated: %v", appName, e.Err)
}

// Unwrap exposes the commit-read failure.
func (e *OutcomeUnknownError) Unwrap() error { return e.Err }

// Application represents an installed Flatpak application
type Application struct {
	Name          string `json:"name"`
	ApplicationID string `json:"application"`
	Version       string `json:"version"`
	Branch        string `json:"branch"`
	Origin        string `json:"origin"`
	Installation  string `json:"installation"` // "user" or "system"
	Ref           string `json:"ref"`
}

// stateChangingCommands are commands that modify system state
var stateChangingCommands = map[string]bool{
	"install":    true,
	"uninstall":  true,
	"remove":     true,
	"update":     true,
	"remote-add": true,
}

// commandTimeout returns the timeout class for a flatpak invocation: the
// mutation timeout for state-changing commands, the read timeout otherwise.
func commandTimeout(args []string) time.Duration {
	if len(args) > 0 && stateChangingCommands[args[0]] {
		return mutationTimeout
	}
	return readTimeout
}

// runFlatpakCommand executes a flatpak command under its own timeout class
// and returns the output.
func runFlatpakCommand(args ...string) (string, error) {
	return runFlatpakCommandCtx(context.Background(), args...)
}

// runFlatpakCommandCtx executes a flatpak command under the caller's ctx with
// the command's timeout class (commandTimeout) layered on top, so whichever
// deadline is nearer wins and cancelling ctx stops the command. It is the
// single dry-run gate for install and repository commands: no exec.Cmd
// is constructed in rehearsal. See runFlatpakCommandEnv.
func runFlatpakCommandCtx(ctx context.Context, args ...string) (string, error) {
	return runFlatpakCommandEnv(ctx, nil, args...)
}

// runFlatpakCommandEnv executes a flatpak command under the caller's ctx with
// the command's timeout class (commandTimeout) layered on top, so whichever
// deadline is nearer wins and cancelling ctx stops the command. It is the
// single dry-run gate for install and repository commands: no exec.Cmd
// is constructed in rehearsal. env entries are added to the inherited process
// environment; a nil env inherits it unchanged. The alt-id query passes
// LC_ALL=C, because flatpak translates the labels it prints with gettext.
func runFlatpakCommandEnv(ctx context.Context, env []string, args ...string) (string, error) {
	if dryRun {
		if len(args) > 0 && stateChangingCommands[args[0]] {
			msg := fmt.Sprintf("[DRY-RUN] Would execute: flatpak %s", strings.Join(args, " "))
			log.Println(msg)
			cmdlog.DryRun("flatpak", args...)
			return msg, nil
		}
		// Even list/remotes can initialize or update a Flatpak repository.
		// Do not turn an unread installation into a successful empty list.
		return "", errors.New("skipped in a dry run to avoid writing package data")
	}

	runCtx, cancel := context.WithTimeout(ctx, commandTimeout(args))
	defer cancel()

	return runFlatpakCommandAt(runCtx, "flatpak", env, args...)
}

// runFlatpakCommandAt runs exe with args under ctx and returns its stdout. The
// executable, extra environment entries and context are parameters so tests
// can drive a fake script, hand it a locale and control the deadline;
// runFlatpakCommandEnv is the only production caller and always passes
// "flatpak". A nil env leaves the child's environment exactly as inherited;
// otherwise the entries are appended to it, so a later value of a variable
// wins over the inherited one.
//
// The command runs in its own process group and cancellation signals the
// whole group, so flatpak's helper processes (download workers, ostree pulls)
// die with it rather than being orphaned. cmd.Run still reaps the child.
func runFlatpakCommandAt(ctx context.Context, exe string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = waitDelay

	var stdout, stderr bytes.Buffer
	trace := cmdlog.Start(exe, args...)
	cmd.Stdout = trace.Stdout(&stdout)
	cmd.Stderr = trace.Stderr(&stderr)

	err := cmd.Run()
	trace.End(err)
	if err != nil {
		display := exe
		if len(args) > 0 {
			display += " " + strings.Join(args, " ")
		}
		// Classify the context outcome first: the process was killed by our
		// own Cancel func, so the raw error would otherwise read
		// "signal: killed".
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return "", &Error{
				Message: fmt.Sprintf("Command '%s' timed out", display),
				Err:     context.DeadlineExceeded,
			}
		}
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
			return "", &Error{
				Message: fmt.Sprintf("Command '%s' was canceled", display),
				Err:     context.Canceled,
			}
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", &Error{Message: fmt.Sprintf("Flatpak command failed: %s", stderr.String()), Err: err}
		}
		// exec.ErrNotFound covers a bare name missing from $PATH;
		// fs.ErrNotExist covers an explicit path that does not exist.
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return "", &NotFoundError{Message: "Flatpak not found. Please install Flatpak first."}
		}
		return "", &Error{Message: err.Error(), Err: err}
	}

	return stdout.String(), nil
}

// IsInstalled checks if Flatpak is installed and accessible
func IsInstalled() bool {
	status, _ := probeOnce(context.Background(), "flatpak", probeTimeout)
	return status == ProbePresent
}

// probeTimeout bounds one `flatpak --version` probe.
const probeTimeout = 5 * time.Second

// ProbeStatus is what one probe of the flatpak command learned.
type ProbeStatus int

const (
	// ProbePresent: `flatpak --version` ran and succeeded.
	ProbePresent ProbeStatus = iota + 1
	// ProbeMissing: the executable does not exist. This is definitive.
	ProbeMissing
	// ProbeFailed: the probe could not tell (a timeout, a nonzero exit,
	// an exec failure other than absence). It is transient: nothing is
	// remembered of it, and the next probe runs afresh.
	ProbeFailed
)

// ProbeError is the failure of a probe that could not tell whether Flatpak
// is installed. It wraps the cause, so errors.Is sees context.DeadlineExceeded
// for a timeout.
type ProbeError struct {
	Message string
	Err     error
}

func (e *ProbeError) Error() string { return e.Message }

// Unwrap exposes the underlying cause.
func (e *ProbeError) Unwrap() error { return e.Err }

// probeOnce runs `exe --version` under timeout and classifies the outcome.
// The error is non-nil only for ProbeFailed.
func probeOnce(ctx context.Context, exe string, timeout time.Duration) (ProbeStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "--version")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = waitDelay
	trace := cmdlog.Start("flatpak", "--version")
	err := cmd.Run()
	trace.End(err)
	if err == nil {
		return ProbePresent, nil
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return ProbeFailed, &ProbeError{
			Message: fmt.Sprintf("Checking for Flatpak timed out after %s", timeout),
			Err:     context.DeadlineExceeded,
		}
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled):
		return ProbeFailed, &ProbeError{Message: "Checking for Flatpak was canceled", Err: context.Canceled}
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist):
		// Go reports ErrNotFound for a file that exists but is not
		// executable, and ENOENT for an executable whose interpreter is
		// missing. Only a lookup that establishes absence is definitive;
		// an indeterminate one (e.g. an untraversable PATH directory)
		// stays a retryable failure.
		if lookupFile(exe) == fileAbsent {
			return ProbeMissing, nil
		}
	}
	return ProbeFailed, &ProbeError{Message: "Could not check for Flatpak: " + err.Error(), Err: err}
}

type fileLookup int

const (
	fileAbsent fileLookup = iota
	fileFound
	fileUnknown
)

// lookupFile reports whether exe names an existing non-directory file,
// executable or not. A bare name is searched along PATH. Any stat error
// other than "does not exist"/"not a directory" makes the answer unknown.
func lookupFile(exe string) fileLookup {
	check := func(p string) fileLookup {
		fi, err := os.Stat(p)
		switch {
		case err == nil:
			if fi.IsDir() {
				return fileAbsent
			}
			return fileFound
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
			return fileAbsent
		}
		return fileUnknown
	}
	if strings.Contains(exe, "/") {
		return check(exe)
	}
	res := fileAbsent
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			dir = "."
		}
		switch check(filepath.Join(dir, exe)) {
		case fileFound:
			return fileFound
		case fileUnknown:
			res = fileUnknown
		}
	}
	return res
}

// prober caches a definitive probe result (present or missing) and shares
// one in-flight probe among concurrent callers. A failed probe is neither
// cached nor retried automatically: the next call probes again.
type prober struct {
	exe     string
	timeout time.Duration

	mu       sync.Mutex
	status   ProbeStatus // ProbePresent or ProbeMissing once known, else 0
	inflight *probeCall
}

type probeCall struct {
	done   chan struct{}
	status ProbeStatus
	err    error
	seq    uint64
}

// probeOrder numbers probe outcomes in the order they were obtained, across
// every prober. A caller that joined a shared probe gets the number of that
// probe, whenever it resumes, so a late waiter cannot make an old failure
// look newer than a later success.
var probeOrder atomic.Uint64

func newProber(exe string, timeout time.Duration) *prober {
	return &prober{exe: exe, timeout: timeout}
}

// probe returns the cached definitive status, or runs (or joins) a probe.
func (p *prober) probe() (ProbeStatus, error) {
	st, _, err := p.probeOrdered()
	return st, err
}

// probeOrdered is probe plus the order number of the underlying outcome.
func (p *prober) probeOrdered() (ProbeStatus, uint64, error) {
	p.mu.Lock()
	if p.status != 0 {
		st := p.status
		seq := probeOrder.Add(1)
		p.mu.Unlock()
		return st, seq, nil
	}
	if call := p.inflight; call != nil {
		p.mu.Unlock()
		<-call.done
		return call.status, call.seq, call.err
	}
	call := &probeCall{done: make(chan struct{})}
	p.inflight = call
	p.mu.Unlock()

	call.status, call.err = probeOnce(context.Background(), p.exe, p.timeout)

	p.mu.Lock()
	call.seq = probeOrder.Add(1) // numbered when the probe finished
	if call.status == ProbePresent || call.status == ProbeMissing {
		p.status = call.status
	}
	p.inflight = nil
	p.mu.Unlock()
	close(call.done)
	return call.status, call.seq, call.err
}

var defaultProber = newProber("flatpak", probeTimeout)

// Probe reports whether the flatpak command is there. Present and missing
// are cached for the session; a failed probe returns ProbeFailed with a
// *ProbeError and is not cached, so a later call probes again. Concurrent
// calls share one probe.
func Probe() (ProbeStatus, error) { return defaultProber.probe() }

// ProbeOrdered is Probe plus a number that orders probe outcomes: callers
// sharing one probe get the same number, and a probe that finished later has
// a higher one. A view uses it to keep an old failure from displacing a
// newer success however late its waiter resumes.
func ProbeOrdered() (ProbeStatus, uint64, error) { return defaultProber.probeOrdered() }

// IsInstalledCached reports whether Flatpak is known to be installed. A
// definitive answer is cached; a failed probe reports false without being
// remembered, so a later call can still find Flatpak.
func IsInstalledCached() bool {
	status, _ := defaultProber.probe()
	return status == ProbePresent
}

// ListUserApplications returns all user-installed Flatpak applications
func ListUserApplications() ([]Application, error) {
	return ListApplicationsContext(context.Background(), true)
}

// ListSystemApplications returns all system-installed Flatpak applications
func ListSystemApplications() ([]Application, error) {
	return ListApplicationsContext(context.Background(), false)
}

// ListApplicationsContext lists installed applications in the selected scope,
// respecting the caller's deadline in addition to the default read timeout.
func ListApplicationsContext(ctx context.Context, user bool) ([]Application, error) {
	installFlag := installationFlag(user)
	// Use columns format for structured output
	output, err := runFlatpakCommandCtx(ctx, "list", installFlag, "--app", "--columns=name,application,version,branch,origin,ref")
	if err != nil {
		return nil, err
	}

	return parseApplicationList(output, installFlag)
}

// parseApplicationList parses the tabular output from flatpak list
func parseApplicationList(output string, installFlag string) ([]Application, error) {
	var apps []Application

	installation := "system"
	if installFlag == "--user" {
		installation = "user"
	}

	for _, line := range splitTableLines(output) {
		fields, ok := tableFields(line, 6)
		if !ok {
			continue
		}

		apps = append(apps, Application{
			Name:          fields[0],
			ApplicationID: fields[1],
			Version:       fields[2],
			Branch:        fields[3],
			Origin:        fields[4],
			Ref:           fields[5],
			Installation:  installation,
		})
	}

	return apps, nil
}

// splitTableLines splits command output into non-blank lines without their
// line terminator (LF or CRLF). Lines are not trimmed, because a leading or
// trailing tab is an empty cell that must keep its position.
func splitTableLines(output string) []string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

// tableFields returns exactly width trimmed cells of one row. A row holding a
// tab is tabular: its cells keep their positions, empty cells included, and
// missing trailing cells are empty. Whitespace splitting is only the fallback
// for a row with no tab. ok is false for a row without a usable application
// ID (the second cell), which is skipped rather than shifted or invented. A
// tabular row has tabbed true.
func tableFields(line string, width int) (fields []string, ok bool) {
	fields, _, ok = tableRow(line, width)
	return fields, ok
}

func tableRow(line string, width int) (fields []string, tabbed, ok bool) {
	fields = make([]string, width)
	var cells []string
	if strings.Contains(line, "\t") {
		tabbed = true
		cells = strings.Split(line, "\t")
	} else {
		cells = strings.Fields(line)
		if len(cells) < 2 {
			return nil, false, false
		}
	}
	for i := 0; i < width && i < len(cells); i++ {
		fields[i] = strings.TrimSpace(cells[i])
	}
	if fields[1] == "" {
		return nil, tabbed, false
	}
	return fields, tabbed, true
}

// InstallApp installs one application from the named remote of the user or
// system installation: `flatpak install -y --user --app REMOTE APPID`. Naming
// the remote stops flatpak from searching every configured remote, and --app
// stops it from matching a runtime of the same name.
func InstallApp(remote, appID string, user bool) error {
	_, err := runFlatpakCommand("install", "-y", installationFlag(user), "--app", remote, appID)
	return err
}

// FlathubRemoteName and FlathubRepoURL name the remote the first run adds
// before it installs applications (first-setup's setup-flatpak-remote).
const (
	FlathubRemoteName = "flathub"
	FlathubRepoURL    = "https://dl.flathub.org/repo/flathub.flatpakrepo"
)

// AddRemote adds a remote to the user or system installation with
// --if-not-exists, so an existing remote of that name is kept and is not an
// error. remote-add is a state-changing command: under dry-run it is logged
// and skipped.
func AddRemote(name, url string, user bool) error {
	_, err := runFlatpakCommand("remote-add", installationFlag(user), "--if-not-exists", name, url)
	return err
}

// appBranchRef is an app-only partial ref: Flatpak fills in the architecture,
// but must not choose the branch. Never fall back to an app ID (or to all apps).
func appBranchRef(appID, branch string) (string, error) {
	if appID == "" || branch == "" || strings.Contains(appID, "/") || strings.Contains(branch, "/") {
		return "", errors.New("missing or malformed Flatpak application ID or branch")
	}
	return "app/" + appID + "//" + branch, nil
}

// Uninstall removes one application's branch from the selected installation.
func Uninstall(appID, branch string, user bool) error {
	ref, err := appBranchRef(appID, branch)
	if err != nil {
		return err
	}
	_, err = runFlatpakCommand("uninstall", "-y", installationFlag(user), ref)
	if !user {
		return removalError(err)
	}
	return err
}

// Update updates one application's branch in the selected installation.
func Update(appID, branch string, user bool) error {
	ref, err := appBranchRef(appID, branch)
	if err != nil {
		return err
	}
	return updateRef(ref, user)
}

func updateRef(ref string, user bool) error {
	_, err := runFlatpakCommand("update", "-y", installationFlag(user), ref)
	return err
}

// UpdateAndVerify updates one application's branch and reports whether its
// installed commit (not its version string) changed. Flatpak can exit zero
// with "Nothing to do", so the command's error alone does not establish an
// update. A dry run keeps Update's preview behavior and reports no change.
func UpdateAndVerify(appID, branch string, user bool) (bool, error) {
	if IsDryRun() {
		return false, Update(appID, branch, user)
	}
	ref, err := appBranchRef(appID, branch)
	if err != nil {
		return false, err
	}
	before, err := installedCommit(ref, user)
	if err != nil {
		return false, fmt.Errorf("could not read the installed commit before updating: %w", err)
	}
	if err := updateRef(ref, user); err != nil {
		return false, err
	}
	after, err := installedCommit(ref, user)
	if err != nil {
		return false, &OutcomeUnknownError{AppID: appID, Err: err}
	}
	return before != after, nil
}

func installedCommit(ref string, user bool) (string, error) {
	output, err := runFlatpakCommand("info", installationFlag(user), "--show-commit", ref)
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(output)
	if commit == "" {
		return "", errors.New("flatpak info returned no installed commit")
	}
	return commit, nil
}

// UpdateInfo represents an available Flatpak update
type UpdateInfo struct {
	Name          string `json:"name"`
	ApplicationID string `json:"application"`
	NewVersion    string `json:"new_version"`
	Branch        string `json:"branch"`
	Origin        string `json:"origin"`
	Installation  string `json:"installation"` // "user" or "system"
}

// installationFlag returns the scope flag every per-installation query passes.
func installationFlag(user bool) string {
	if user {
		return "--user"
	}
	return "--system"
}

// installationName returns the Installation value ("user" or "system") for a
// scope.
func installationName(user bool) string {
	if user {
		return "user"
	}
	return "system"
}

// updateRemoteListArgs lists the installation's remotes with their options.
// flatpak already omits disabled remotes unless --show-disabled is given; the
// options column lets parseUpdateRemotes check that rather than depend on it.
func updateRemoteListArgs(user bool) []string {
	return []string{"remotes", installationFlag(user), "--columns=name,options"}
}

// updateRemote is one remote an update query covers. oci is true when the
// remote's options include "oci", which makes it an OCI registry rather than
// an OSTree repository: its refs are named by image digest (see
// isInstalledImage).
type updateRemote struct {
	name string
	oci  bool
}

// parseUpdateRemotes returns the remotes an update query covers, in listed
// order: every listed remote except one whose options include "disabled",
// which is the set flatpak's own remote-less `remote-ls` visits. Each remote
// reports whether its options also include "oci".
func parseUpdateRemotes(output string) []updateRemote {
	var remotes []updateRemote
	for _, line := range strings.Split(output, "\n") {
		name, options, _ := strings.Cut(strings.TrimSpace(line), "\t")
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		optionList := strings.Split(strings.TrimSpace(options), ",")
		if slices.Contains(optionList, "disabled") {
			continue
		}
		remotes = append(remotes, updateRemote{name: name, oci: slices.Contains(optionList, "oci")})
	}
	return remotes
}

// originListArgs lists the origin remote of every installed application in
// the installation. "--app" matches the update query's own filter: runtimes
// never appear in the update inventory, so a remote that serves only
// runtimes (the usual leftover when an application is uninstalled without
// `--unused`) cannot hide an update the inventory would list.
func originListArgs(user bool) []string {
	return []string{"list", installationFlag(user), "--app", "--columns=origin"}
}

// parseOrigins returns the set of remotes named in `flatpak list
// --columns=origin` output.
func parseOrigins(output string) map[string]bool {
	origins := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		if origin := strings.TrimSpace(line); origin != "" {
			origins[origin] = true
		}
	}
	return origins
}

// updateListArgs builds the flatpak argument list used to query one remote's
// available updates. "--app" restricts the query to applications so runtimes
// never appear as updates. The commit column is last and only read for OCI
// remotes, where it carries the leading hex digits of the image digest; the
// remote stays the final argument, which the fake scripts in the tests rely
// on.
func updateListArgs(user bool, remote string) []string {
	return []string{"remote-ls", "--updates", "--app", "--columns=name,application,version,branch,origin,commit", installationFlag(user), remote}
}

// RemoteError reports a remote whose update query failed while an installed
// application in its installation still comes from it, so updates for that
// application are unknown.
type RemoteError struct {
	Remote       string
	Installation string // "user" or "system"
	Err          error
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("Flatpak remote %q in the %s installation could not be checked: %v", e.Remote, e.Installation, e.Err)
}

// Unwrap exposes the failed query's cause to errors.Is/errors.As.
func (e *RemoteError) Unwrap() error {
	return e.Err
}

// abortsUpdateQuery reports whether a query error is not one remote's own
// failure and must therefore abort the whole update query: a cancelled
// caller context or a missing flatpak executable.
func abortsUpdateQuery(ctx context.Context, err error) bool {
	var notFound *NotFoundError
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.As(err, &notFound)
}

// ListUpdates returns available updates for Flatpak applications in one
// installation. See listUpdates for the per-remote contract.
func ListUpdates(user bool) ([]UpdateInfo, error) {
	return listUpdates(context.Background(), user)
}

// listUpdates queries each enabled remote of the installation separately,
// because a single remote-less `remote-ls --updates` fails outright when any
// one remote is unreachable, so a leftover remote from an uninstalled
// application hid every other remote's updates. A remote whose query fails is
// logged and ignored when no installed application in the installation comes
// from it; otherwise it is reported as a *RemoteError. When the returned
// error is a remote failure, the slice still holds the updates the healthy
// remotes reported. A cancelled ctx or a missing executable aborts the whole
// query with a nil slice. Every query runs under ctx with the read timeout
// applied per query, so one slow remote cannot starve the others.
func listUpdates(ctx context.Context, user bool) ([]UpdateInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	remotesOutput, err := runFlatpakCommandCtx(ctx, updateRemoteListArgs(user)...)
	if err != nil {
		return nil, err
	}

	installation := installationName(user)
	var updates []UpdateInfo
	var failed []*RemoteError
	for _, remote := range parseUpdateRemotes(remotesOutput) {
		output, err := runFlatpakCommandCtx(ctx, updateListArgs(user, remote.name)...)
		if err != nil {
			if abortsUpdateQuery(ctx, err) {
				return nil, err
			}
			failed = append(failed, &RemoteError{Remote: remote.name, Installation: installation, Err: err})
			continue
		}
		for _, row := range parseUpdateRows(output, user) {
			// A non-OCI remote (Flathub) is listed exactly as before: no
			// extra query, no filtering.
			if remote.oci {
				installed, err := isInstalledOCIUpdate(ctx, user, row)
				if err != nil {
					return nil, err
				}
				if installed {
					continue
				}
			}
			updates = append(updates, row.info)
		}
	}
	if len(failed) == 0 {
		return updates, nil
	}

	originsOutput, err := runFlatpakCommandCtx(ctx, originListArgs(user)...)
	if err != nil {
		if abortsUpdateQuery(ctx, err) {
			return nil, err
		}
		// Without the origins no failed remote can be shown unused.
		errs := []error{err}
		for _, remoteErr := range failed {
			errs = append(errs, remoteErr)
		}
		return updates, errors.Join(errs...)
	}
	origins := parseOrigins(originsOutput)
	var errs []error
	for _, remoteErr := range failed {
		if !origins[remoteErr.Remote] {
			log.Printf("flatpak: ignoring %s remote %q, which no installed application uses: %v", installation, remoteErr.Remote, remoteErr.Err)
			continue
		}
		errs = append(errs, remoteErr)
	}
	return updates, errors.Join(errs...)
}

// updateRow is one parsed row of a remote's update query: the update itself
// plus the commit the remote offers, which is only meaningful for an OCI
// remote. UpdateInfo stays free of it, so the exported contract does not
// change.
type updateRow struct {
	info   UpdateInfo
	commit string
}

// parseUpdateRows parses the tabular output of one remote's update query. The
// commit is the sixth tab-separated field; the whitespace fallback cannot
// tell an empty field from a missing one, so it leaves the commit empty
// (unknown), which keeps the row.
func parseUpdateRows(output string, user bool) []updateRow {
	var rows []updateRow
	installation := installationName(user)

	for _, line := range splitTableLines(output) {
		fields, tabbed, ok := tableRow(line, 6)
		if !ok {
			continue
		}

		row := updateRow{info: UpdateInfo{
			Name:          fields[0],
			ApplicationID: fields[1],
			NewVersion:    fields[2],
			Branch:        fields[3],
			Origin:        fields[4],
			Installation:  installation,
		}}
		// The whitespace fallback cannot tell an empty field from a missing
		// one, so only a tabular row has a commit.
		if tabbed {
			row.commit = fields[5]
		}

		rows = append(rows, row)
	}

	return rows
}

// altIDInfoArgs builds the argument list of the `flatpak info` call that reads
// one installed application's Alt-id. The ref is spelled <application>//<branch>
// so that it names the deployment the update row is about when several
// branches are installed; with no branch, flatpak chooses the installed one.
func altIDInfoArgs(user bool, appID, branch string) []string {
	ref := appID
	if branch != "" {
		ref = appID + "//" + branch
	}
	return []string{"info", installationFlag(user), ref}
}

// parseAltID returns the value of the `Alt-id:` line of `flatpak info` output,
// or "" when the output has none. flatpak prints labels padded on the left, so
// the line's trimmed text is what is matched; the label itself goes through
// gettext, which is why the query runs with LC_ALL=C.
func parseAltID(output string) string {
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(trimmed, "Alt-id:"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// isInstalledImage reports whether a listed update commit is the image that
// installation already holds, named by its Alt-id. An OCI remote names each
// ref by its image digest, which flatpak keeps as the deployment's Alt-id
// after importing the image, so the listed commit is a prefix of the Alt-id
// (flatpak prints the first 12 characters of a commit). Both values may carry
// a "sha256:" prefix. Every unknown case returns false, because wrongly
// dropping a row would hide a real update.
func isInstalledImage(commit, altID string) bool {
	commit = strings.TrimPrefix(strings.TrimSpace(commit), "sha256:")
	altID = strings.TrimPrefix(strings.TrimSpace(altID), "sha256:")
	if len(commit) < 12 || altID == "" {
		return false
	}
	return strings.HasPrefix(altID, commit)
}

// isInstalledOCIUpdate reports whether one row of an OCI remote's update query
// is the image the installation already holds, and so not an update at all. A
// row whose commit is unknown is kept, and a failed `flatpak info` affects only
// its own row: only a cancelled caller context or a missing executable ends the
// whole query, exactly as for a failed remote query (abortsUpdateQuery).
//
// Workaround for Flatpak releases before flatpak/flatpak@a819741d13
// (https://github.com/flatpak/flatpak/pull/6875): `remote-ls --updates`
// compares the remote commit with the installed commit only, while
// `flatpak update` also compares it with the deployment's Alt-id. Remove this
// check once the oldest Flatpak that ChairLift supports includes that commit.
func isInstalledOCIUpdate(ctx context.Context, user bool, row updateRow) (bool, error) {
	if row.commit == "" {
		return false, nil
	}
	// LC_ALL=C keeps the "Alt-id:" label untranslated.
	output, err := runFlatpakCommandEnv(ctx, []string{"LC_ALL=C"}, altIDInfoArgs(user, row.info.ApplicationID, row.info.Branch)...)
	if err != nil {
		if abortsUpdateQuery(ctx, err) {
			return false, err
		}
		log.Printf("flatpak: cannot read the installed image of %s in the %s installation, keeping its update: %v", row.info.ApplicationID, row.info.Installation, err)
		return false, nil
	}
	if isInstalledImage(row.commit, parseAltID(output)) {
		log.Printf("flatpak: %s in the %s installation is the installed OCI image, not an update", row.info.ApplicationID, row.info.Installation)
		return true, nil
	}
	return false, nil
}

// UninstallUnused removes unused Flatpak runtimes and extensions. It passes
// no scope flag on purpose: flatpak parses `uninstall` with
// FLATPAK_BUILTIN_FLAG_ALL_DIRS, so a scope-less `--unused` cleans the user
// installation, the default system installation and every extra system
// installation. A --user or --system flag would narrow that.
func UninstallUnused() (string, error) {
	out, err := runFlatpakCommand("uninstall", "--unused", "-y")
	if !errors.Is(removalError(err), ErrAdministratorRequired) {
		return out, err
	}
	// Flatpak visits installations in no guaranteed order and stops on the
	// first refusal. Finish user cleanup even if we never reached it. If
	// Flatpak already cleaned that scope, this invocation is a no-op.
	out, userErr := runFlatpakCommand("uninstall", "--unused", "-y", "--user")
	if userErr != nil {
		return out, fmt.Errorf("an administrator has to clean up unused system runtimes; could not clean up your runtimes: %w", userErr)
	}
	return out, ErrAdministratorRequired
}
