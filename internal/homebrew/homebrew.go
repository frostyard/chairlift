// Package homebrew provides an interface to the Homebrew package manager
package homebrew

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

const (
	// readTimeout bounds read-only brew commands (listing, searching, info).
	readTimeout = 30 * time.Second
	// mutationTimeout bounds state-changing brew commands, which may download
	// and build packages and therefore need a far larger budget.
	mutationTimeout = 30 * time.Minute
	// waitDelay bounds how long Wait blocks after the process group has been
	// signalled. brew's helpers (git, curl, download workers) inherit the
	// stdout/stderr pipes, so a straggler could otherwise hold Wait open
	// forever even though the command itself is gone.
	waitDelay = 5 * time.Second
)

var dryRun = false

// SetDryRun sets the dry-run mode
func SetDryRun(mode bool) {
	dryRun = mode
	log.Printf("Homebrew dry-run mode: %v", mode)
}

// IsDryRun returns whether dry-run mode is enabled
func IsDryRun() bool {
	return dryRun
}

// Error represents a Homebrew-related error. Err, when non-nil, carries the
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

// NotFoundError is returned when Homebrew is not installed
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string {
	return e.Message
}

// Package represents an installed or outdated Homebrew package.
type Package struct {
	Kind               PackageKind `json:"kind"`
	Tap                string      `json:"tap,omitempty"` // empty when the source is unknown
	Name               string      `json:"name"`
	Version            string      `json:"version"`
	InstalledOnRequest bool        `json:"installed_on_request"`
	Pinned             bool        `json:"pinned"`
	Outdated           bool        `json:"outdated"`
	Dependencies       []string    `json:"dependencies,omitempty"`
	// Latest is the version an upgrade brings. For an installed cask,
	// brew info reports the available version even when no upgrade is due.
	Latest string `json:"latest,omitempty"`
}

// QualifiedName is the name Homebrew accepts as an argument. Include the
// source when known so a same-named package in another tap cannot be selected.
func (p Package) QualifiedName() string {
	if p.Tap != "" {
		return p.Tap + "/" + p.Name
	}
	return p.Name
}

// SearchResult represents a search result
type SearchResult struct {
	Name string
	Kind PackageKind
}

// PackageKind identifies the Homebrew namespace. Formulae and casks can
// share a name, including within a single tap.
type PackageKind string

const (
	Formula PackageKind = "formula"
	Cask    PackageKind = "cask"

	CoreTap     = "homebrew/core"
	CoreCaskTap = "homebrew/cask"
)

func (k PackageKind) DisplayName() string {
	if k == Cask {
		return "Cask"
	}
	return "Formula"
}

// stateChangingCommands are commands that modify system state
var stateChangingCommands = map[string]bool{
	"install":   true,
	"uninstall": true,
	"remove":    true,
	"upgrade":   true,
	"update":    true,
	"pin":       true,
	"unpin":     true,
	"bundle":    true,
	"cleanup":   true,
	"trust":     true,
}

func isTrustList(args []string) bool {
	return len(args) == 2 && args[0] == "trust" && args[1] == "--json=v1"
}

func changesState(args []string) bool {
	return len(args) > 0 && stateChangingCommands[args[0]] && !isTrustList(args)
}

// commandTimeout returns the timeout class for a brew invocation: the
// mutation timeout for state-changing commands, the read timeout otherwise.
func commandTimeout(args []string) time.Duration {
	if changesState(args) {
		return mutationTimeout
	}
	return readTimeout
}

// runBrewCommand executes a brew command and returns the output
func runBrewCommand(args ...string) (string, error) {
	if dryRun {
		if changesState(args) {
			msg := fmt.Sprintf("[DRY-RUN] Would execute: brew %s", strings.Join(args, " "))
			log.Println(msg)
			cmdlog.DryRun("brew", args...)
			return msg, nil
		}
		// Even an inventory or search can write Homebrew caches or run
		// setup for the brew command. Do not claim an empty inventory.
		return "", errors.New("skipped in a dry run to avoid writing package data")
	}

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout(args))
	defer cancel()

	return runBrewCommandAt(ctx, "brew", args...)
}

// runBrewCommandAt runs exe with args under ctx and returns its stdout. The
// executable and context are parameters so tests can drive a fake script and
// control the deadline; runBrewCommand is the only production caller and
// always passes "brew".
//
// The command runs in its own process group and cancellation signals the
// whole group, so brew's helper processes (git, curl, download workers) die
// with it rather than being orphaned. cmd.Run still reaps the child.
func runBrewCommandAt(ctx context.Context, exe string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	if len(args) > 0 && args[0] == "tap-info" {
		// tap-info's JSON also reports each tap's "private" flag, which brew
		// asks the GitHub API for. On Linux its credential probe pipes into
		// a nonexistent `git credential-osxkeychain`, and brew intermittently
		// dies with "Error: Broken pipe". ChairLift needs only local tap
		// identity and trust fields, so every tap-info runs with the API lookup off.
		cmd.Env = append(os.Environ(), "HOMEBREW_NO_GITHUB_API=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = waitDelay

	var stdout, stderr bytes.Buffer
	trace := cmdlog.Start(exe, args...)
	if isTrustList(args) {
		cmd.Stdout = &stdout // Machine-readable trust entries, not console output.
	} else {
		cmd.Stdout = trace.Stdout(&stdout)
	}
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
			// A read-only command keeps its whole stderr in the error:
			// nothing else preserves it, and callers such as searchKind
			// match on the full text.
			diagnostic := stderr.String()
			message := diagnostic
			if changesState(args) {
				// A state-changing command splits its diagnosis across both
				// streams: `brew bundle install` replays a failing entry's
				// own installer output on stdout and prints only its
				// restatement on stderr. Join them (stdout first), log the
				// full text as the evidence a bug report needs, and distill
				// one line for the user-facing message.
				diagnostic = joinCommandStreams(stdout.String(), stderr.String())
				if trimmed := strings.TrimSpace(diagnostic); trimmed != "" {
					log.Printf("Command '%s' failed:\n%s", display, trimmed)
				}
				message = summarizeDiagnostic(diagnostic)
				if message == "" {
					message = exitErr.Error()
				}
			}
			if isUntrustedTapMessage(diagnostic) {
				return "", &UntrustedTapError{Message: fmt.Sprintf("Brew command failed: %s", message)}
			}
			return "", &Error{Message: fmt.Sprintf("Brew command failed: %s", message), Err: err}
		}
		// exec.ErrNotFound covers a bare name missing from $PATH;
		// fs.ErrNotExist covers an explicit path that does not exist.
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return "", &NotFoundError{Message: "Homebrew not found. Please install Homebrew first."}
		}
		return "", &Error{Message: err.Error(), Err: err}
	}

	return stdout.String(), nil
}

// IsInstalled checks if Homebrew is installed and accessible. A dry run
// only looks for the executable; it does not run brew.
func IsInstalled() bool {
	if dryRun {
		_, err := exec.LookPath("brew")
		return err == nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "brew", "--version")
	trace := cmdlog.Start("brew", "--version")
	err := cmd.Run()
	trace.End(err)
	return err == nil
}

var (
	installedOnce   sync.Once
	installedResult bool
)

// IsInstalledCached returns a cached result of IsInstalled, running the check at most once.
func IsInstalledCached() bool {
	installedOnce.Do(func() {
		installedResult = IsInstalled()
	})
	return installedResult
}

// ListInstalledFormulae returns all installed formulae
func ListInstalledFormulae() ([]Package, error) {
	output, err := runBrewCommand("info", "--installed", "--json=v2", "--formula")
	if err != nil {
		return nil, err
	}

	return parsePackagesJSON(output, true)
}

// ListInstalledCasks returns all installed casks
func ListInstalledCasks() ([]Package, error) {
	output, err := runBrewCommand("info", "--installed", "--json=v2", "--cask")
	if err != nil {
		return nil, err
	}

	return parsePackagesJSON(output, false)
}

// parsePackagesJSON parses the JSON output from brew info
func parsePackagesJSON(jsonData string, isFormula bool) ([]Package, error) {
	var data struct {
		Formulae []struct {
			Name      string `json:"name"`
			FullName  string `json:"full_name"`
			Tap       string `json:"tap"`
			Installed []struct {
				Version            string `json:"version"`
				InstalledOnRequest bool   `json:"installed_on_request"`
			} `json:"installed"`
			Pinned   bool `json:"pinned"`
			Outdated bool `json:"outdated"`
		} `json:"formulae"`
		Casks []struct {
			Token     string `json:"token"`
			FullToken string `json:"full_token"`
			Tap       string `json:"tap"`
			Pinned    bool   `json:"pinned"`
			Version   string `json:"version"`
			Installed string `json:"installed"`
			Outdated  bool   `json:"outdated"`
		} `json:"casks"`
	}

	if err := json.Unmarshal([]byte(jsonData), &data); err != nil {
		return nil, &Error{Message: fmt.Sprintf("Failed to parse JSON: %v", err)}
	}

	var packages []Package

	if isFormula {
		for _, f := range data.Formulae {
			if !validPackagePart(f.Name) || len(f.Installed) == 0 {
				continue
			}
			packages = append(packages, Package{
				Kind:               Formula,
				Tap:                packageTap(f.Name, f.FullName, f.Tap),
				Name:               f.Name,
				Version:            f.Installed[0].Version,
				InstalledOnRequest: f.Installed[0].InstalledOnRequest,
				Pinned:             f.Pinned,
				Outdated:           f.Outdated,
			})
		}
	} else {
		for _, c := range data.Casks {
			if !validPackagePart(c.Token) || c.Installed == "" {
				continue
			}
			packages = append(packages, Package{
				Kind:     Cask,
				Tap:      packageTap(c.Token, c.FullToken, c.Tap),
				Name:     c.Token,
				Version:  c.Installed,
				Latest:   c.Version,
				Outdated: c.Outdated,
				Pinned:   c.Pinned,
			})
		}
	}

	return packages, nil
}

// ListOutdated returns all outdated packages.
func ListOutdated() ([]Package, error) {
	return listOutdatedWith(runBrewCommand)
}

func listOutdatedWith(run func(...string) (string, error)) ([]Package, error) {
	output, err := run("outdated", "--json=v2")
	if err != nil {
		return nil, err
	}
	packages, err := parseOutdated(output)
	if err != nil {
		return nil, err
	}
	for _, kind := range []PackageKind{Formula, Cask} {
		if !slices.ContainsFunc(packages, func(p Package) bool { return p.Kind == kind && p.Tap == "" }) {
			continue
		}
		// Homebrew 7.0.24's Cask#outdated_info writes a bare token even for
		// a tapped cask; Formula#full_name can be bare for core or no tap.
		// Query the same installed namespace as outdated, but with source
		// and per-package outdated evidence (Formula#to_hash / Cask#to_h).
		info, err := run("info", "--installed", "--json=v2", "--"+string(kind))
		if err != nil {
			log.Printf("Could not identify sources of Homebrew %s updates: %v", kind, err)
			continue
		}
		installed, err := parsePackagesJSON(info, kind == Formula)
		if err != nil {
			log.Printf("Could not identify sources of Homebrew %s updates: %v", kind, err)
			continue
		}
		resolveOutdatedTaps(packages, installed, kind)
	}
	return packages, nil
}

// resolveOutdatedTaps uses positive, version-specific evidence from brew info.
// A second installed candidate, even one with an unknown tap, makes a bare
// outdated name ambiguous. Never fill in a tap just because a name exists.
func resolveOutdatedTaps(packages, installed []Package, kind PackageKind) {
	byName := make(map[string]Package, len(installed))
	for _, p := range installed {
		if _, exists := byName[p.Name]; exists {
			byName[p.Name] = Package{} // ambiguous
		} else {
			byName[p.Name] = p
		}
	}
	counts := make(map[string]int)
	for _, p := range packages {
		if p.Kind == kind {
			counts[p.Name]++
		}
	}
	for i, p := range packages {
		if p.Kind != kind || p.Tap != "" || counts[p.Name] != 1 {
			continue
		}
		candidate := byName[p.Name]
		if candidate.Tap == "" || !candidate.Outdated || candidate.Version == "" {
			continue
		}
		switch kind {
		case Formula:
			// A non-core tapped formula is never bare in outdated.
			if candidate.Tap != CoreTap || !slices.Contains(strings.Split(p.Version, ", "), candidate.Version) {
				continue
			}
		case Cask:
			if candidate.Version != p.Version || p.Latest == "" || p.Latest != candidate.Latest {
				continue
			}
		}
		packages[i].Tap = candidate.Tap
	}
}

var packagePart = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_+.@-]*$`)

func validPackagePart(part string) bool { return packagePart.MatchString(part) }

// packageTap reads the tap name, not its trust reference. Both brew info
// and the qualified names in brew outdated use owner/repo even for taps
// cloned from a custom address. A bare name never implies a tap.
func packageTap(name, fullName, tap string) string {
	if tap != "" {
		owner, repo, ok := strings.Cut(tap, "/")
		if !ok || !validPackagePart(owner) || !validPackagePart(repo) {
			return ""
		}
	}
	if fullName == "" || fullName == name {
		return tap
	}
	qualifiedTap, hasName := strings.CutSuffix(fullName, "/"+name)
	owner, repo, ok := strings.Cut(qualifiedTap, "/")
	if !hasName || !ok || !validPackagePart(owner) || !validPackagePart(repo) || (tap != "" && tap != qualifiedTap) {
		return ""
	}
	return qualifiedTap
}

// parseOutdated reads `brew outdated --json=v2`.
func parseOutdated(output string) ([]Package, error) {
	type entry struct {
		Name              string   `json:"name"`
		InstalledVersions []string `json:"installed_versions"`
		CurrentVersion    string   `json:"current_version"`
		Pinned            bool     `json:"pinned"`
	}
	var data struct {
		Formulae []entry `json:"formulae"`
		Casks    []entry `json:"casks"`
	}
	if err := json.Unmarshal([]byte(output), &data); err != nil {
		return nil, &Error{Message: fmt.Sprintf("Failed to parse JSON: %v", err)}
	}

	var packages []Package
	add := func(kind PackageKind, entries []entry) {
		for _, e := range entries {
			name := e.Name[strings.LastIndexByte(e.Name, '/')+1:]
			tap := packageTap(name, e.Name, "")
			if !validPackagePart(name) || (e.Name != name && tap == "") {
				continue // not a Homebrew package reference
			}
			packages = append(packages, Package{
				Kind: kind, Tap: tap, Name: name, Version: strings.Join(e.InstalledVersions, ", "),
				Latest: e.CurrentVersion, Outdated: true, Pinned: e.Pinned,
			})
		}
	}
	add(Formula, data.Formulae)
	add(Cask, data.Casks)
	return packages, nil
}

// Search searches both Homebrew namespaces and returns typed results.
func Search(query string) ([]SearchResult, error) {
	return searchWith(runBrewCommand, query)
}

func searchWith(run func(...string) (string, error), query string) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	formulae, err := searchKind(run, query, "--formula", Formula)
	if err != nil {
		return nil, err
	}
	casks, err := searchKind(run, query, "--cask", Cask)
	if err != nil {
		return nil, err
	}
	return append(formulae, casks...), nil
}

func searchKind(run func(...string) (string, error), query, flag string, kind PackageKind) ([]SearchResult, error) {
	output, err := run("search", flag, query)
	if err != nil {
		// Homebrew exits 1 when one namespace has no matches, even if the
		// other namespace may have results. Treat only that documented
		// no-result diagnostic as an empty category.
		if strings.Contains(err.Error(), "No formulae or casks found") {
			return nil, nil
		}
		return nil, err
	}

	return parseSearchOutput(output, kind), nil
}

func parseSearchOutput(output string, kind PackageKind) []SearchResult {
	var results []SearchResult
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "==>") {
			results = append(results, SearchResult{Name: line, Kind: kind})
		}
	}
	return results
}

// Install installs a package
func Install(name string, isCask bool) error {
	args := []string{"install"}
	if isCask {
		args = append(args, "--cask")
	}
	args = append(args, name)

	_, err := runBrewCommand(args...)
	return err
}

// Uninstall removes a package
func Uninstall(name string, isCask bool) error {
	args := []string{"uninstall"}
	if isCask {
		args = append(args, "--cask")
	}
	args = append(args, name)

	_, err := runBrewCommand(args...)
	return err
}

// Upgrade upgrades a single formula or cask.
func Upgrade(p Package) error {
	return upgradeWith(runBrewCommand, p)
}

func upgradeWith(run func(...string) (string, error), p Package) error {
	if (p.Kind != Formula && p.Kind != Cask) || !validPackagePart(p.Name) ||
		packageTap(p.Name, "", p.Tap) != p.Tap {
		return &Error{Message: "invalid Homebrew upgrade target"}
	}
	_, err := run("upgrade", "--"+string(p.Kind), p.QualifiedName())
	return err
}

// Update updates Homebrew itself
func Update() error {
	_, err := runBrewCommand("update")
	return err
}

// Pin pins a package
func Pin(name string) error {
	_, err := runBrewCommand("pin", name)
	return err
}

// Unpin unpins a package
func Unpin(name string) error {
	_, err := runBrewCommand("unpin", name)
	return err
}

// BundleDump dumps installed packages to a Brewfile
func BundleDump(path string, force bool) error {
	args := []string{"bundle", "dump"}
	if path != "" {
		args = append(args, "--file="+path)
	}
	if force {
		args = append(args, "--force")
	}

	_, err := runBrewCommand(args...)
	return err
}

// BundleInstall installs packages from a Brewfile
func BundleInstall(path string) error {
	args := []string{"bundle", "install"}
	if path != "" {
		args = append(args, "--file="+path)
	}

	_, err := runBrewCommand(args...)
	return err
}

// Cleanup removes old versions, outdated downloads, and clears cache
func Cleanup() (string, error) {
	return runBrewCommand("cleanup")
}
