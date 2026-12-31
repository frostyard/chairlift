// ChairLift is the command center of Snow Linux: a MyGo desktop app
// written in Go with no CGO.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/frostyard/chairlift/internal/app"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/problems"
	"github.com/frostyard/chairlift/internal/reporting"
	"github.com/frostyard/chairlift/internal/selfreport"
	"github.com/frostyard/chairlift/internal/version"
)

// Build information set via ldflags by goreleaser
var (
	buildVersion = "dev"
	buildCommit  = "unknown"
	buildDate    = "unknown"
	buildBy      = "unknown"
)

// sendPendingFlag runs the automatic problem-report send and exits (ADR-0015).
const sendPendingFlag = "--send-pending-reports"

func main() {
	processStart := time.Now()
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Println("main: process start")

	// Set version info for use by the rest of the application
	version.Version = buildVersion
	version.Commit = buildCommit
	version.Date = buildDate
	version.BuiltBy = buildBy

	args := os.Args[1:]
	opts := app.ParseArgs(args)
	if !opts.DryRun {
		// Init writes a crash output file and processes earlier crashes on
		// release builds (ADR-0015). Rehearsals leave those files alone
		// and do not submit problem records.
		recorder := selfreport.Init(version.Version)
		defer recorder.RecoverPanic()
	}

	// --send-pending-reports sends what the consent allows and exits, with
	// no window: MyGo loads GTK only in App.Run (ADR-0015).
	if hasArgument(args, sendPendingFlag) {
		os.Exit(sendPendingReports(opts.DryRun))
	}

	if hasArgument(args, "--help") || hasArgument(args, "-h") {
		printUsage()
		return
	}

	log.Printf("main: starting the window after %s", time.Since(processStart))
	if err := app.Run(opts); err != nil {
		log.Printf("main: %v", err)
		os.Exit(1)
	}
}

// printUsage prints the command line, as GLib's option parser did.
func printUsage() {
	fmt.Print(`Usage:
  chairlift [OPTION…]

Help Options:
  -h, --help                 Show help options

Application Options:
  -d, --dry-run              Preview changes without saving them.
  --first-run                Show the first-run setup window (started by chairlift-first-run).
  --check-updates            Open Updates and check for app, feature and firmware updates.
  --features                 Open Features.
  --send-pending-reports     Send the problem reports that your consent allows, then exit; no window.
`)
}

// hasArgument reports whether args hold name.
func hasArgument(args []string, name string) bool {
	for _, arg := range args {
		if arg == name {
			return true
		}
	}
	return false
}

// sendPendingReports runs the windowless problem-report send and returns the
// exit code: 1 for a configuration error or a failed send, and 0 otherwise.
func sendPendingReports(dryRun bool) int {
	cfg, cfgErr := config.Load()
	var configErr error
	if cfgErr != nil {
		configErr = cfgErr
	}
	now := time.Now
	in := reporting.CLIInput{
		Getenv:      os.Getenv,
		Config:      cfg,
		ConfigErr:   configErr,
		Version:     version.Version,
		DryRun:      dryRun,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
		Now:         now,
		Pace:        7 * time.Second,
		InstallInfo: reporting.DefaultInstallInfo,
		NewSender:   func(endpoint string) reporting.Sender { return reporting.NewHTTPSender(endpoint) },
		Load: func(ctx context.Context, system, apps bool, seen *problems.Seen) problems.Snapshot {
			fixtures := problems.DecideFixtures(os.Getenv(problems.FixturesEnv), dryRun)
			if fixtures.Log != "" {
				fmt.Fprintln(os.Stderr, fixtures.Log)
			}
			return problems.Load(ctx, problems.Options{
				Now:      now(),
				UID:      os.Getuid(),
				System:   system,
				Apps:     apps,
				Fixtures: fixtures,
				Seen:     seen,
			})
		},
	}
	return reporting.SendPending(context.Background(), in)
}
