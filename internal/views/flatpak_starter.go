package views

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/frostui"
)

// The Apps page's Starter apps tab: the optional apps of the configured
// first-run list, offered one at a time after setup, for this user only.
//
// The catalogue is the first-run list (firstrun.LoadConfiguredApps, so
// first_run_apps_group and its apps_path apply as they do in the wizard),
// shown whole: the wizard's "active" defaults select nothing here. The tab
// is view-only until the user chooses Install on one app and confirms. The
// install is a normal tracked Flatpak job: it rechecks both installations,
// runs the first run's own user Flathub step (remote-add --user
// --if-not-exists, so an existing remote is kept), then installs the one
// app with `flatpak install -y --user --app flathub ID`, which names
// the user's Flathub remote: no other remote and no runtime can match. Nothing is retried silently, nothing
// touches the system installation and no privileged command runs.
//
// The tab needs both flatpak_user_group and flatpak_system_group: the
// "already installed" answer must come from both installations, so a
// disabled scope hides the tab instead of guessing.

// errStarterInstalled ends a job whose app turned up installed at its
// recheck: nothing was changed.
var errStarterInstalled = errors.New("already installed")

// starterApps is the Starter apps state of Flatpak.
type starterApps struct {
	// load reads the catalogue; addRemote is the first run's user Flathub
	// step. Both are replaceable in tests and run on goroutines.
	load      func(*config.Config) (*firstrun.AppList, error)
	addRemote func() error

	// list is the valid catalogue, nil while loading, absent or invalid.
	list *firstrun.AppList
	// loaded says that the catalogue load ended, whatever it found.
	loaded bool
	// failed is the last failure of each app's install, by app ID.
	failed map[string]string
	// asking is the app whose confirmation is open.
	asking string
}

func newStarterApps() starterApps {
	return starterApps{
		load: firstrun.LoadConfiguredApps,
		addRemote: func() error {
			return firstrun.FlatpakRunner(firstrun.Action{Kind: firstrun.ActionAddFlathub})
		},
		failed: map[string]string{},
	}
}

// starterGroupsOn reports whether the groups the tab needs are on.
func (f *Flatpak) starterGroupsOn() bool {
	return f.env.Enabled(firstrun.AppsConfigPage, firstrun.AppsConfigGroup) && f.userOn() && f.systemOn()
}

// loadStarterCatalogue reads the catalogue on a goroutine. A missing or
// invalid list only hides the tab: the first run reports it in its log.
func (f *Flatpak) loadStarterCatalogue() {
	if !f.starterGroupsOn() || f.starter.load == nil {
		return
	}
	cfg, load := f.env.Config, f.starter.load
	Go(f.env, func() *firstrun.AppList {
		list, err := load(cfg)
		if err != nil {
			log.Printf("Starter apps hidden: %v", err)
			return nil
		}
		return list
	}, func(list *firstrun.AppList) { f.starter.list, f.starter.loaded = list, true })
}

// StarterAvailable reports whether the Apps page offers the Starter apps
// tab: a valid, non-empty catalogue, both scopes and the first-run apps
// group on, and Flatpak not known to be missing.
func (f *Flatpak) StarterAvailable() bool {
	if !f.starterGroupsOn() || f.tool == fpToolMissing {
		return false
	}
	return slices.ContainsFunc(starterCategories(f.starter.list), func(c firstrun.Category) bool { return len(c.Apps) > 0 })
}

// starterState is what one catalogue app offers.
type starterState int

const (
	// starterInstall: not installed, both inventories known: Install.
	starterInstall starterState = iota
	// starterInstalled: installed for the user or for the system.
	starterInstalled
	// starterAsking: a confirmation is open, for this or another app.
	starterAsking
	// starterInstalling: this app's own job waits or runs.
	starterInstalling
	// starterBlocked: another app's starter job waits or runs; this row is
	// not actionable and claims no progress.
	starterBlocked
	// starterChecking: an inventory loads or has not loaded yet.
	starterChecking
	// starterUnknown: an inventory failed; the tab offers a retry.
	starterUnknown
)

func (f *Flatpak) starterInstalledIn(id string) bool {
	has := func(apps []flatpak.Application) bool {
		return slices.ContainsFunc(apps, func(a flatpak.Application) bool { return a.ApplicationID == id })
	}
	return has(f.userApps) || has(f.systemApps)
}

// starterCategories are the catalogue's categories, none without a list.
func starterCategories(list *firstrun.AppList) []firstrun.Category {
	if list == nil {
		return nil
	}
	return list.Categories
}

// starterKey is the job key of an app's install: the user's Flatpak key,
// shared with the Apps table.
func starterKey(id string) string { return fpKey(true, id, "") }

// starterJobPending reports whether any starter install waits or runs.
func (f *Flatpak) starterJobPending() bool {
	for _, c := range starterCategories(f.starter.list) {
		for _, a := range c.Apps {
			if f.env.Jobs.Pending(string(SourceFlatpak), starterKey(a.ID)) {
				return true
			}
		}
	}
	return false
}

// starterStateOf is the state of the catalogue app id.
func (f *Flatpak) starterStateOf(id string) starterState {
	switch {
	case f.starterInstalledIn(id):
		return starterInstalled
	case f.env.Jobs.Pending(string(SourceFlatpak), starterKey(id)):
		return starterInstalling
	case f.starterJobPending():
		return starterBlocked
	case f.starter.asking != "":
		return starterAsking
	case f.appsLoading || (f.tool == fpToolUnknown):
		return starterChecking
	case !f.toolVerified() || !f.userKnown || !f.systemKnown:
		return starterUnknown
	}
	return starterInstall
}

// starterInventoryErr says which installation could not be read, "" when
// both are known or still loading.
func (f *Flatpak) starterInventoryErr() string {
	if f.appsLoading || f.tool == fpToolUnknown {
		return ""
	}
	if msg := f.toolMessage("Nothing can be installed until it is checked."); msg != "" {
		return msg
	}
	var errs []string
	if !f.userKnown {
		errs = append(errs, "your user installation"+starterWhy(f.userErr))
	}
	if !f.systemKnown {
		errs = append(errs, "the system installation"+starterWhy(f.systemErr))
	}
	if len(errs) == 0 {
		return ""
	}
	return "Could not read " + strings.Join(errs, " and ") + ". Nothing can be installed until both are known."
}

func starterWhy(err error) string {
	if err == nil {
		return ""
	}
	return " (" + err.Error() + ")"
}

// AskStarterInstall asks before it installs app. It does nothing unless the
// app offers Install now, and only one question is open at a time.
func (f *Flatpak) AskStarterInstall(app firstrun.App) {
	if !f.StarterAvailable() || f.starterStateOf(app.ID) != starterInstall {
		return
	}
	f.starter.asking = app.ID
	body := fmt.Sprintf("Flatpak will install %s from Flathub for your user account only. "+
		"Nothing is installed for other people or in the system installation.", app.Name)
	note := "If Flathub is not set up for you yet, ChairLift adds the Flathub remote to your user installation first. An existing remote is kept."
	if f.dryRun() {
		note += " This is a dry run: no changes will be made."
	}
	f.env.Dialogs.Ask(frostui.Confirm{
		Title: fmt.Sprintf("Install %s?", app.Name),
		Body:  body,
		Note:  note,
		Details: []frostui.KeyValue{
			{Key: "ID", Value: app.ID, Mono: true},
			{Key: "For", Value: "You only (user installation)"},
			{Key: "Remote", Value: "Flathub, added for you if missing"},
		},
		Action: "Install",
		OnConfirm: func() {
			f.starter.asking = ""
			f.env.Changed()
			// The state may have moved while the question was open.
			if f.starterStateOf(app.ID) == starterInstall {
				f.env.Jobs.Enqueue(f.starterJob(app))
			}
		},
		OnCancel: func() {
			f.starter.asking = ""
			f.env.Changed()
		},
	})
}

// starterJob installs one app for the user. It is Unstoppable like every
// Flatpak mutation: the backend runs from its own context.
func (f *Flatpak) starterJob(app firstrun.App) *frostui.Job {
	list, addRemote, install := f.listApps, f.starter.addRemote, f.installApp
	return &frostui.Job{
		Source:      string(SourceFlatpak),
		Key:         starterKey(app.ID),
		Title:       "Installing " + app.Name,
		Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error {
			// Recheck both installations before any change: the app may
			// have been installed since the page listed them.
			for _, scope := range []struct {
				user bool
				name string
			}{{true, "user"}, {false, "system"}} {
				apps, err := list(scope.user)
				if err != nil {
					return fmt.Errorf("could not check the %s installation: %w", scope.name, err)
				}
				if slices.ContainsFunc(apps, func(a flatpak.Application) bool { return a.ApplicationID == app.ID }) {
					return errStarterInstalled
				}
			}
			if err := addRemote(); err != nil {
				return fmt.Errorf("could not set up Flathub for you: %w", err)
			}
			return install(flatpak.FlathubRemoteName, app.ID, true)
		},
		Done: func(err error) { f.finishStarter(app, err) },
	}
}

// finishStarter applies an install's result on the UI thread. A failure
// stays visible on the app's row (its button becomes Retry); a dry run
// changes nothing and reloads nothing; the installed status is refreshed
// after a live success, a failure and a late install.
func (f *Flatpak) finishStarter(app firstrun.App, err error) {
	dryRun := f.dryRun()
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, errStarterInstalled):
		delete(f.starter.failed, app.ID)
		f.env.Toast(app.Name + " is already installed")
		f.loadApps()
	case err != nil:
		f.starter.failed[app.ID] = err.Error()
		f.env.ToastError(fmt.Sprintf("Could not install %s: %v", app.Name, err))
		f.loadApps()
	case dryRun:
		delete(f.starter.failed, app.ID)
		f.env.Toast(actionmsg.Install(true, app.Name))
	default:
		delete(f.starter.failed, app.ID)
		f.env.ToastSuccess(actionmsg.Install(false, app.Name))
		f.env.Record(string(SourceFlatpak), "Installed "+app.Name, app.ID)
		f.loadApps()
	}
}

// --- The tab ----------------------------------------------------------------

// DrawStarter draws the Starter apps tab.
func (f *Flatpak) DrawStarter() {
	frostui.Muted("Optional apps from your image's first-run list. Nothing is installed until you choose an app and confirm. " +
		"Each one installs for you only.").Style(s.Wrap(true))
	if f.appsLoading {
		frostui.Loading("Checking installed apps…")
	}
	if msg := f.starterInventoryErr(); msg != "" {
		frostui.Card().Children(func() {
			frostui.Problem(msg)
			ui.Row().Children(func() {
				ui.Button("Check again").Label("Check installed apps again").OnClick(func() {
					f.RefreshApps()
					f.env.Changed()
				})
			})
		})
	}
	for _, c := range starterCategories(f.starter.list) {
		frostui.Card().Style(s.MinWidth(0)).Key(c.Key).Children(func() {
			title, subtitle := i18n.T(c.Title), ""
			if c.Subtitle != "" {
				subtitle = i18n.T(c.Subtitle)
			}
			frostui.CardHeader(title, subtitle, nil)
			for _, app := range c.Apps {
				f.drawStarterApp(app)
			}
		})
	}
}

func (f *Flatpak) drawStarterApp(app firstrun.App) {
	state := f.starterStateOf(app.ID)
	ui.Row().Key(app.ID).Style(s.Gap(frostui.SpaceM), s.Align(s.Center), s.MinWidth(0)).Children(func() {
		frostui.SquareAvatar(app.Name, 30)
		ui.Column().Style(s.Gap(2), s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
			frostui.Strong(app.Name).Style(s.Wrap(true))
			frostui.Caption(app.ID).Style(s.SingleLine(true))
			if why := f.starter.failed[app.ID]; why != "" && state != starterInstalled {
				frostui.Problem("Install failed: " + why)
			}
		})
		ui.Row().Style(s.Shrink(0), s.Justify(s.End)).Children(func() {
			switch state {
			case starterInstalled:
				frostui.IconPill("object-select", "Installed", frostui.Success)
			case starterInstalling:
				ui.Button("Installing…").Disabled(true)
			case starterChecking:
				ui.Button("Checking…").Disabled(true)
			case starterUnknown, starterAsking, starterBlocked:
				label := "Install"
				if f.starter.failed[app.ID] != "" {
					label = "Retry"
				}
				ui.Button(label).Label(label + " " + app.Name).Disabled(true)
			default:
				label := "Install"
				if f.starter.failed[app.ID] != "" {
					label = "Retry"
				}
				ui.Button(label).Label(label + " " + app.Name).OnClick(func() {
					f.AskStarterInstall(app)
					f.env.Changed()
				})
			}
		})
	})
}
