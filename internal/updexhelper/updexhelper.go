// Package updexhelper holds the argv-parsing and Options-building logic for
// cmd/chairlift-updex-helper, the privileged helper binary invoked via
// pkexec to turn updex features on and off. It imports only the standard
// library plus github.com/frostyard/updex/v2/updex, never a UI package, so its
// logic is unit-tested on any host and the root helper links no UI code. See
// docs/design/engineering-lessons.md#gates-run-only-internal-tests.
//
// cmd/chairlift-updex-helper/main.go is reduced to dispatching the validated
// Invocation returned here, then passing the per-subcommand Options struct to
// the corresponding updex client call.
package updexhelper

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/frostyard/updex/v2/updex"
)

const (
	CommandEnableFeature  = "enable-feature"
	CommandDisableFeature = "disable-feature"
)

// ExitFailure is the exit code of cmd/chairlift-updex-helper for any failure:
// invalid argv, an SDK error, an encode error. Exit 0 means success. pkexec
// passes the helper's exit code through unchanged.
const ExitFailure = 1

// Invocation is a validated privileged-helper command. PolicyKit selects an
// action from the executable path and first argument; ParseInvocation is the
// second boundary and rejects every argv shape the helper does not support.
type Invocation struct {
	Command string
	Feature string
	DryRun  bool
}

// SupportedCommands returns the complete first-argument set accepted by the
// privileged helper. The returned slice is a fresh value so callers cannot
// mutate the package's command surface.
func SupportedCommands() []string {
	return []string{CommandEnableFeature, CommandDisableFeature}
}

// ParseInvocation accepts only the two argv shapes ChairLift emits:
//
//	enable-feature <name> [--dry-run]
//	disable-feature <name> [--dry-run]
//
// pkexec does not validate arguments after selecting an action, so the
// privileged helper must reject extra, misplaced, and unknown arguments.
func ParseInvocation(args []string) (Invocation, error) {
	if len(args) == 0 {
		return Invocation{}, fmt.Errorf("usage: chairlift-updex-helper <command> [args...]")
	}

	switch args[0] {
	case CommandEnableFeature, CommandDisableFeature:
		if len(args) != 2 && len(args) != 3 {
			return Invocation{}, fmt.Errorf("usage: chairlift-updex-helper %s <name> [--dry-run]", args[0])
		}
		if args[1] == "" || args[1] == "--dry-run" {
			return Invocation{}, fmt.Errorf("usage: chairlift-updex-helper %s <name> [--dry-run]", args[0])
		}
		dryRun := len(args) == 3
		if dryRun && args[2] != "--dry-run" {
			return Invocation{}, fmt.Errorf("usage: chairlift-updex-helper %s <name> [--dry-run]", args[0])
		}
		return Invocation{Command: args[0], Feature: args[1], DryRun: dryRun}, nil
	default:
		return Invocation{}, fmt.Errorf("unknown command: %s", args[0])
	}
}

// EnableOptions builds the updex.EnableFeatureOptions for the
// enable-feature subcommand, with DryRun set to exactly dryRun.
func EnableOptions(dryRun bool) updex.EnableFeatureOptions {
	return updex.EnableFeatureOptions{DryRun: dryRun}
}

// DisableOptions builds the updex.DisableFeatureOptions for the
// disable-feature subcommand, with DryRun set to exactly dryRun.
func DisableOptions(dryRun bool) updex.DisableFeatureOptions {
	return updex.DisableFeatureOptions{DryRun: dryRun}
}

// WriteResult serializes a successful SDK result and preserves every SDK
// error for the helper's fatal path, including final sysext refresh failures.
func WriteResult(w io.Writer, value any, err error) error {
	if err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(value); err != nil {
		return fmt.Errorf("failed to encode JSON: %w", err)
	}
	return nil
}
