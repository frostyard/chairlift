// Package updex provides an interface to system feature management via the updex API.
// Read operations use the updex Go library directly. Turning a feature on or off and
// the feature update are Varlink calls to updex's own root service (service.go).
package updex

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	updexapi "github.com/frostyard/updex/v2/updex"
)

// DefaultTimeout bounds the read operations (DefaultContext).
const DefaultTimeout = 5 * time.Minute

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

// Type aliases to the updex API types
type (
	Feature        = updexapi.FeatureInfo
	TransferStatus = updexapi.TransferStatus
	CheckResult    = updexapi.CheckResult
	// InactiveTransfer is a transfer a check left out because it is not active.
	InactiveTransfer = updexapi.InactiveTransfer
	// FeatureUpdate is one feature's result of the update command.
	FeatureUpdate = updexapi.UpdateFeaturesResult
	// TransferUpdate is one transfer's result inside a FeatureUpdate.
	TransferUpdate = updexapi.UpdateResult
)

// FeatureCheck is a read-only check result for one feature. Failed components
// are logged and omitted from Results, but still distinguish a failed check
// from one that found no version.
type FeatureCheck struct {
	Feature           string
	Results           []CheckResult
	Inactive          []InactiveTransfer
	HasComponentError bool
}

// FeatureOriginImage marks a definition shipped in the image, not a third-party catalogue or local override.
const FeatureOriginImage = updexapi.FeatureOriginImage

// Singleton API client
var (
	clientOnce sync.Once
	apiClient  *updexapi.Client
)

// getClient returns the client of the read-only check side: the Features page
// lists and checks features with it as the ordinary, unprivileged user. Its
// bootc runner is checkBootcRunner (see bootcrunner.go), which turns an
// unprivileged "bootc status" failure into a comparison with the booted OS
// image; every write runs as root in updex's service, which keeps the real bootc
// and the fail-closed answer.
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
	filtered, componentErrors, err := partitionFeatureChecks(checks, err)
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
	return filtered, nil
}

type componentCheckError struct {
	Feature   string
	Component string
	Message   string
}

// partitionFeatureChecks preserves Updex v1's partial-failure behavior while
// retaining v2's structured component errors for diagnostics. A request-level
// error is returned only when no component result explains it.
func partitionFeatureChecks(checks []updexapi.CheckFeaturesResult, err error) ([]FeatureCheck, []componentCheckError, error) {
	filtered := make([]FeatureCheck, 0, len(checks))
	var componentErrors []componentCheckError

	for _, check := range checks {
		out := FeatureCheck{
			Feature: check.Feature, Inactive: check.Inactive,
			Results: make([]CheckResult, 0, len(check.Results)),
		}
		for _, result := range check.Results {
			if result.Error == "" {
				out.Results = append(out.Results, result)
				continue
			}
			out.HasComponentError = true
			componentErrors = append(componentErrors, componentCheckError{
				Feature:   check.Feature,
				Component: result.Component,
				Message:   result.Error,
			})
		}
		filtered = append(filtered, out)
	}

	if len(componentErrors) == 0 {
		return filtered, nil, err
	}
	return filtered, componentErrors, nil
}
