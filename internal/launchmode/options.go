// Package launchmode defines ChairLift's shared desktop identities and launch switches.
package launchmode

// DisplayName is the name shown to users in both window modes. It is not an ID.
const DisplayName = "Snow Manager"

// AppID is the main window's application ID: the Wayland app ID and the
// name of the .desktop file.
const AppID = "org.frostyard.ChairLift"

// FirstRunAppID is the application ID of `chairlift --first-run`
// (ADR-0014). With the main ID, a running ChairLift would take the
// activation and the first-run window would never show.
const FirstRunAppID = "org.frostyard.ChairLift.FirstRun"

// Flags are the command-line switches the window understands.
const (
	FlagDryRun       = "--dry-run"
	FlagDryRunShort  = "-d"
	FlagFirstRun     = "--first-run"
	FlagCheckUpdates = "--check-updates"
	FlagFeatures     = "--features"
)

// Options are the parsed command line.
type Options struct {
	DryRun       bool
	FirstRun     bool
	CheckUpdates bool
	Features     bool
}

// ParseArgs reads the window's switches from args (os.Args[1:]).
func ParseArgs(args []string) Options {
	var o Options
	for _, a := range args {
		switch a {
		case FlagDryRun, FlagDryRunShort:
			o.DryRun = true
		case FlagFirstRun:
			o.FirstRun = true
		case FlagCheckUpdates:
			o.CheckUpdates, o.Features = true, false
		case FlagFeatures:
			o.Features, o.CheckUpdates = true, false
		}
	}
	return o
}

// ID is the application ID for o.
func (o Options) ID() string {
	if o.FirstRun {
		return FirstRunAppID
	}
	return AppID
}
