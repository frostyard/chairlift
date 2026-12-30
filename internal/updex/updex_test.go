package updex

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	updexapi "github.com/frostyard/updex/v2/updex"
)

func TestDryRunStateAndDefaultContext(t *testing.T) {
	SetDryRun(true)
	t.Cleanup(func() { SetDryRun(false) })
	if !IsDryRun() {
		t.Fatal("IsDryRun() = false after SetDryRun(true)")
	}

	ctx, cancel := DefaultContext()
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("DefaultContext has no deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= DefaultTimeout-time.Second || remaining > DefaultTimeout {
		t.Fatalf("DefaultContext deadline remaining = %v, want approximately %v", remaining, DefaultTimeout)
	}
}

func TestPartitionFeatureChecksRetainsSuccessfulComponents(t *testing.T) {
	aggregateErr := errors.New("one or more components failed to check")
	checks := []updexapi.CheckFeaturesResult{
		{
			Feature: "desktop",
			Results: []CheckResult{
				{Component: "shell", CurrentVersion: "1.0", NewestVersion: "2.0", UpdateAvailable: true},
				{Component: "theme", Error: "manifest unavailable"},
			},
		},
		{Feature: "tools"}, // A successful empty answer alongside a failure.
	}

	got, failures, err := partitionFeatureChecks(checks, aggregateErr)
	if err != nil {
		t.Fatalf("partitionFeatureChecks returned aggregate error: %v", err)
	}
	want := []FeatureCheck{{
		Feature: "desktop", HasComponentError: true,
		Results: []CheckResult{
			{Component: "shell", CurrentVersion: "1.0", NewestVersion: "2.0", UpdateAvailable: true},
		},
	}, {Feature: "tools", Results: []CheckResult{}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filtered checks = %+v, want %+v", got, want)
	}
	wantFailures := []componentCheckError{{
		Feature:   "desktop",
		Component: "theme",
		Message:   "manifest unavailable",
	}}
	if !reflect.DeepEqual(failures, wantFailures) {
		t.Fatalf("component failures = %+v, want %+v", failures, wantFailures)
	}
}

func TestPartitionFeatureChecksPreservesAllFailedV1Behavior(t *testing.T) {
	aggregateErr := errors.New("one or more components failed to check")
	inactive := []InactiveTransfer{{Component: "drivers"}}
	checks := []updexapi.CheckFeaturesResult{{
		Feature:  "desktop",
		Inactive: inactive,
		Results: []CheckResult{
			{Component: "shell", Error: "manifest unavailable"},
			{Component: "theme", Error: "signature invalid"},
		},
	}}

	got, failures, err := partitionFeatureChecks(checks, aggregateErr)
	if err != nil {
		t.Fatalf("partitionFeatureChecks returned aggregate error: %v", err)
	}
	want := []FeatureCheck{{Feature: "desktop", Inactive: inactive, Results: []CheckResult{}, HasComponentError: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filtered checks = %+v, want v1-compatible empty feature results %+v", got, want)
	}
	if len(failures) != 2 {
		t.Fatalf("component failure count = %d, want 2", len(failures))
	}
}

func TestPartitionFeatureChecksPropagatesRequestFailure(t *testing.T) {
	requestErr := errors.New("failed to load feature definitions")

	got, failures, err := partitionFeatureChecks(nil, requestErr)
	if !errors.Is(err, requestErr) {
		t.Fatalf("partitionFeatureChecks error = %v, want %v", err, requestErr)
	}
	if len(got) != 0 || len(failures) != 0 {
		t.Fatalf("request failure returned checks=%+v failures=%+v, want none", got, failures)
	}
}

func TestUpdexAvailabilityRequiresNonEmptyFeatures(t *testing.T) {
	origLister := featuresLister
	t.Cleanup(func() { featuresLister = origLister })

	tests := []struct {
		name     string
		features []Feature
		err      error
		want     bool
	}{
		{name: "empty feature list", features: []Feature{}, want: false},
		{name: "nil feature list", features: nil, want: false},
		{name: "listing error", err: errors.New("failed to read features"), want: false},
		{name: "listing error with features", features: []Feature{{Name: "docker"}}, err: errors.New("partial"), want: false},
		{name: "one disabled feature", features: []Feature{{Name: "docker"}}, want: true},
		{name: "several features", features: []Feature{{Name: "docker", Enabled: true}, {Name: "devtools"}}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			featuresLister = func(ctx context.Context) ([]Feature, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("featuresLister called without a deadline")
				}
				return tt.features, tt.err
			}
			if got := IsInstalled(); got != tt.want {
				t.Fatalf("IsInstalled() = %v, want %v", got, tt.want)
			}
		})
	}
}
