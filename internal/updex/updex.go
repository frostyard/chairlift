// Package updex provides an interface to system feature management via the updex API.
// Read operations use the updex Go library directly. Turning a feature on or off is
// delegated to the chairlift-updex-helper binary via pkexec. The feature update is a
// Varlink call to updex's own root service (service.go).
package updex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"sync"
	"time"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/updexhelper"
	updexapi "github.com/frostyard/updex/v2/updex"
)

const (
	// HelperPath is the fixed, absolute installed path of the privileged
	// updex helper binary. It must match the
	// org.freedesktop.policykit.exec.path annotation on both actions in
	// data/org.frostyard.ChairLift.updex.policy exactly. Each action also
	// selects one supported helper command through the exec.argv1 annotation.
	// A path mismatch (e.g. a bare, $PATH-resolved name) makes pkexec fall
	// back to the generic, more restrictive
	// org.freedesktop.policykit.pkexec.run-program action instead. This
	// constant is installed at $(PREFIX)/bin/chairlift-updex-helper by the
	// Makefile, which requires PREFIX=/usr (the default) to match.
	HelperPath = "/usr/bin/chairlift-updex-helper"

	pkexecCommand  = "pkexec"
	DefaultTimeout = 5 * time.Minute
)

var dryRun = false

// SetDryRun enables/disables dry-run mode
func SetDryRun(mode bool) {
	dryRun = mode
	log.Printf("updex dry-run mode: %v", mode)
}

// IsDryRun returns whether dry-run mode is enabled
func IsDryRun() bool {
	return dryRun
}

// DefaultContext returns a context with the default timeout
func DefaultContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), DefaultTimeout)
}

// Error represents an updex-related error
type Error struct {
	Message string
}

func (e *Error) Error() string {
	return e.Message
}

// ActivationIncompleteError is returned by UpdateFeatures when the feature
// links are in place and the extensions merged, but the activation did not
// finish. A reboot finishes it.
type ActivationIncompleteError struct {
	Message string
}

func (e *ActivationIncompleteError) Error() string {
	return e.Message
}

// NotFoundError is returned when pkexec is not installed
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string {
	return e.Message
}

// Type aliases to the updex API types
type (
	Feature      = updexapi.FeatureInfo
	CheckResult  = updexapi.CheckResult
	FeatureCheck = updexapi.CheckFeaturesResult
	// InactiveTransfer is a transfer a check left out because it is not active.
	InactiveTransfer = updexapi.InactiveTransfer
	// FeatureUpdate is one feature's result of the update command.
	FeatureUpdate = updexapi.UpdateFeaturesResult
	// TransferUpdate is one transfer's result inside a FeatureUpdate.
	TransferUpdate = updexapi.UpdateResult
)

// Singleton API client
var (
	clientOnce sync.Once
	apiClient  *updexapi.Client
)

// getClient returns the client of the read-only check side: the Features page
// lists and checks features with it as the ordinary, unprivileged user. Its
// bootc runner is checkBootcRunner (see bootcrunner.go), which turns an
// unprivileged "bootc status" failure into a comparison with the booted OS
// image; every write runs as root in the helper or in updex's service, which
// keep the real bootc and the fail-closed answer.
func getClient() *updexapi.Client {
	clientOnce.Do(func() {
		apiClient = updexapi.NewClient(updexapi.ClientConfig{BootcRunner: newCheckBootcRunner()})
	})
	return apiClient
}

// featuresLister lists the feature definitions IsInstalled judges. It is a
// variable only so tests can supply an empty, populated or failing list
// without depending on the host's definitions.
var featuresLister = func(ctx context.Context) ([]Feature, error) {
	return getClient().Features(ctx)
}

// IsInstalled reports whether updex features are configured on this system:
// the feature list must load without error and hold at least one feature.
// updex's Client.Features returns an empty list with a nil error when no
// feature definitions exist, which is not an available feature manager.
func IsInstalled() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	features, err := featuresLister(ctx)
	return err == nil && len(features) > 0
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

// ListFeatures returns all available features
func ListFeatures(ctx context.Context) ([]Feature, error) {
	features, err := getClient().Features(ctx)
	if err != nil {
		return nil, &Error{Message: fmt.Sprintf("failed to list features: %v", err)}
	}
	return features, nil
}

// CheckFeatures checks enabled features for available updates
func CheckFeatures(ctx context.Context) ([]FeatureCheck, error) {
	checks, err := getClient().CheckFeatures(ctx, updexapi.CheckFeaturesOptions{})
	checks, componentErrors, err := partitionFeatureChecks(checks, err)
	for _, componentErr := range componentErrors {
		log.Printf(
			"Feature update component check failed: feature=%q component=%q: %s",
			componentErr.Feature,
			componentErr.Component,
			componentErr.Message,
		)
	}
	if err != nil {
		return nil, &Error{Message: fmt.Sprintf("failed to check features: %v", err)}
	}
	return checks, nil
}

type componentCheckError struct {
	Feature   string
	Component string
	Message   string
}

// partitionFeatureChecks drops the components that could not be checked from
// the results and returns their errors for diagnostics. A component without a
// result is thus one that did not answer (featurestatus.Answered). The error is
// not nil when nothing explains a request-level error, or when no component
// answered at all, as offline: such a check says nothing about any feature.
func partitionFeatureChecks(checks []FeatureCheck, err error) ([]FeatureCheck, []componentCheckError, error) {
	filtered := make([]FeatureCheck, 0, len(checks))
	var componentErrors []componentCheckError
	answered := false

	for _, check := range checks {
		results := make([]CheckResult, 0, len(check.Results))
		for _, result := range check.Results {
			if result.Error == "" {
				results = append(results, result)
				answered = true
				continue
			}
			componentErrors = append(componentErrors, componentCheckError{
				Feature:   check.Feature,
				Component: result.Component,
				Message:   result.Error,
			})
		}
		check.Results = results
		filtered = append(filtered, check)
	}

	if len(componentErrors) == 0 {
		return filtered, nil, err
	}
	if !answered {
		return nil, componentErrors, errors.New(componentErrors[0].Message)
	}
	return filtered, componentErrors, nil
}

// EnableFeature enables a feature for download
func EnableFeature(ctx context.Context, name string) error {
	_, _, err := runHelper(ctx, pkexecCommand, updexhelper.CommandEnableFeature, name)
	return err
}

// DisableFeature disables a feature
func DisableFeature(ctx context.Context, name string) error {
	_, _, err := runHelper(ctx, pkexecCommand, updexhelper.CommandDisableFeature, name)
	return err
}

// runHelper executes HelperPath via pkexec for privileged operations. pkexecPath
// is the pkexec binary to invoke — always pkexecCommand in production, but an
// explicit parameter (mirroring internal/stageexec.Run's executable seam) so
// tests can substitute a fake pkexec stand-in without invoking the real
// pkexec/polkit stack or requiring root. HelperPath itself is never overridden: it is the fixed
// absolute path that must match the policy's exec.path annotation, so tests
// assert it by inspecting the fake pkexec's captured argv rather than by
// substituting a different one in.
//
// A non-zero exit gives *Error with the helper's stderr.
func runHelper(ctx context.Context, pkexecPath string, args ...string) (string, string, error) {
	if dryRun {
		args = append(args, "--dry-run")
		log.Printf("[DRY-RUN] would execute: %s %s %v", pkexecPath, HelperPath, args)
		cmdlog.DryRun(pkexecPath, append([]string{HelperPath}, args...)...)
		return "", "", nil
	}

	fullArgs := append([]string{HelperPath}, args...)
	cmd := exec.CommandContext(ctx, pkexecPath, fullArgs...)

	var stdout, stderr bytes.Buffer
	trace := cmdlog.Start(pkexecPath, fullArgs...)
	cmd.Stdout = trace.Stdout(&stdout)
	cmd.Stderr = trace.Stderr(&stderr)

	err := cmd.Run()
	trace.End(err)

	if stderr.Len() > 0 {
		log.Printf("updex helper stderr: %s", stderr.String())
	}

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", stderr.String(), &Error{Message: "command timed out"}
		}
		if execErr, ok := err.(*exec.Error); ok && execErr.Err == exec.ErrNotFound {
			return "", stderr.String(), &NotFoundError{Message: "pkexec or chairlift-updex-helper not found"}
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			msg := fmt.Sprintf("command failed (exit %d): %s", exitErr.ExitCode(), stderr.String())
			return stdout.String(), stderr.String(), &Error{Message: msg}
		}
		return "", stderr.String(), &Error{Message: err.Error()}
	}

	return stdout.String(), stderr.String(), nil
}
