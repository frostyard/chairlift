package views

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/frostui"
)

const defaultAppsJobKey = "default-apps"

var errFlathubOffline = errors.New("could not reach Flathub")

type defaultApp struct {
	firstrun.App
	system bool
}

// defaultApps holds the catalogue and UI-only state of the Not installed tab.
// Selection is opt-in and is never saved or read from the wizard's defaults.
type defaultApps struct {
	loadCore func() ([]firstrun.App, error)
	online   func(context.Context) bool
	run      firstrun.Runner

	catalogue []defaultApp
	selected  map[string]bool
	failed    map[string]bool
	asking    bool
	offline   bool
	problem   bool
	actions   []firstrun.Action
	states    []firstrun.ActionState
}

func newDefaultApps() defaultApps {
	return defaultApps{
		loadCore: firstrun.LoadCoreApps,
		online: func(ctx context.Context) bool {
			return firstrun.CheckConnectivity(ctx, firstrun.DefaultDial) == firstrun.ConnOnline
		},
		run:      firstrun.FlatpakRunner,
		selected: map[string]bool{},
		failed:   map[string]bool{},
	}
}

func (f *Flatpak) loadDefaultApps() {
	if !f.systemOn() {
		return
	}
	cfg, loadCore := f.env.Config, f.defaults.loadCore
	starter := f.userOn() && f.env.Enabled(firstrun.AppsConfigPage, firstrun.AppsConfigGroup)
	Go(f.env, func() []defaultApp {
		out := []defaultApp{}
		core, err := loadCore()
		if err != nil {
			log.Printf("Core apps hidden: %v", err)
		}
		for _, app := range core {
			out = append(out, defaultApp{App: app, system: true})
		}
		if starter {
			list, err := firstrun.LoadConfiguredApps(cfg)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("Starter apps hidden: %v", err)
			}
			if list != nil {
				for _, c := range list.Categories {
					for _, a := range c.Apps {
						if !slices.ContainsFunc(core, func(app firstrun.App) bool { return app.ID == a.ID }) {
							out = append(out, defaultApp{App: a})
						}
					}
				}
			}
		}
		return out
	}, func(apps []defaultApp) { f.defaults.catalogue = apps })
}

func hasFlatpak(apps []flatpak.Application, id string) bool {
	return slices.ContainsFunc(apps, func(a flatpak.Application) bool { return a.ApplicationID == id })
}

// A known positive inventory result is enough, even if the other scope
// could not be read.
func (f *Flatpak) defaultInstalled(a defaultApp) bool {
	return (f.systemKnown && hasFlatpak(f.systemApps, a.ID)) ||
		(!a.system && f.userKnown && hasFlatpak(f.userApps, a.ID))
}

// Don't reselect an app that a later inventory first finds installed and
// then finds deliberately removed.
func (f *Flatpak) forgetInstalledDefaults() {
	for _, a := range f.defaults.catalogue {
		if f.defaultInstalled(a) {
			delete(f.defaults.selected, a.ID)
			delete(f.defaults.failed, a.ID)
		}
	}
}

// defaultMissing never treats a failed inventory as an empty installation.
// Core means system-wide; for a starter app either scope satisfies the offer.
func (f *Flatpak) defaultMissing() (apps []defaultApp, unknown bool) {
	for _, a := range f.defaults.catalogue {
		if f.defaultInstalled(a) {
			continue
		}
		if !f.toolVerified() || !f.systemKnown || (!a.system && !f.userKnown) {
			unknown = true
			continue
		}
		apps = append(apps, a)
	}
	return apps, unknown
}

func (f *Flatpak) defaultJobPending() bool {
	return f.env.Jobs.Pending(string(SourceFlatpak), defaultAppsJobKey)
}

// DefaultAppsAvailable keeps the tab only while it has something to offer,
// a job in progress, or an inventory error the user can retry.
func (f *Flatpak) DefaultAppsAvailable() bool {
	if f.defaultJobPending() {
		return true
	}
	if f.tool == fpToolMissing {
		return false
	}
	apps, unknown := f.defaultMissing()
	return len(apps) > 0 || (unknown && f.tool != fpToolUnknown)
}

func (f *Flatpak) selectedDefaultActions() []firstrun.Action {
	missing, _ := f.defaultMissing()
	var core []firstrun.Action
	var starter []firstrun.App
	for _, a := range missing {
		if f.defaults.selected[a.ID] {
			if a.system {
				core = append(core, firstrun.Action{Kind: firstrun.ActionInstall, App: a.App, System: true})
			} else {
				starter = append(starter, a.App)
			}
		}
	}
	return append(core, firstrun.PlanActions(starter)...)
}

func (f *Flatpak) askDefaultInstall() {
	if f.appsLoading || f.defaults.asking || f.defaultJobPending() {
		return
	}
	confirmed := f.selectedDefaultActions()
	if len(confirmed) == 0 {
		return
	}
	f.defaults.asking = true
	note := ""
	if f.dryRun() {
		note = i18n.T(i18n.MsgDefaultDryRun)
	}
	f.env.Dialogs.Ask(frostui.Confirm{
		Title:  i18n.T(i18n.MsgConfirmDefaultInstall),
		Body:   i18n.T(i18n.MsgDefaultInstallScope),
		Note:   note,
		Action: i18n.T(i18n.MsgInstallDefaultSelection),
		OnConfirm: func() {
			f.defaults.asking = false
			// A refresh may remove apps from the offer, but never add an
			// action to what was offered for confirmation.
			if !f.appsLoading && !f.defaultJobPending() {
				current := f.selectedDefaultActions()
				actions := slices.DeleteFunc(confirmed, func(a firstrun.Action) bool { return !slices.Contains(current, a) })
				if len(actions) != 0 {
					f.enqueueDefaultInstall(actions)
				}
			}
			f.env.Changed()
		},
		OnCancel: func() {
			f.defaults.asking = false
			f.env.Changed()
		},
	})
}

func (f *Flatpak) enqueueDefaultInstall(actions []firstrun.Action) {
	f.defaults.offline, f.defaults.problem = false, false
	f.defaults.actions = actions
	f.defaults.states = make([]firstrun.ActionState, len(actions))
	online, list, run, dryRun, post := f.defaults.online, f.listApps, f.defaults.run, f.dryRun(), f.env.Post
	var report firstrun.Report // the queue publishes it to Done after Run
	f.env.Jobs.Enqueue(&frostui.Job{
		Source: string(SourceFlatpak), Key: defaultAppsJobKey, Title: i18n.T(i18n.MsgInstallingDefaultApps), Unstoppable: true,
		Run: func(ctx context.Context, p *frostui.Progress) error {
			p.Set(-1, i18n.T(i18n.MsgCheckingDefaultConnection))
			if !dryRun && !online(ctx) {
				return errFlathubOffline
			}
			runner := recheckDefaultApps(actions, list, run)
			var completed int
			report = firstrun.Execute(actions, runner, func(e firstrun.Event) {
				if e.State != firstrun.ActionRunning {
					completed++
				}
				p.Set(float64(completed)/float64(len(actions)), actions[e.Index].Title())
				post(func() { f.defaults.states[e.Index] = e.State })
			})
			var errs []error
			for i, err := range report.Errors {
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", actions[i].Title(), err))
				}
			}
			return errors.Join(errs...)
		},
		Done: func(err error) { f.finishDefaultInstall(actions, report, dryRun, err) },
	})
}

// Re-read the needed inventories once, after the job reaches the front of
// the queue. A failed user inventory doesn't block core installs, and an
// already installed starter app doesn't trigger a user remote change.
func recheckDefaultApps(actions []firstrun.Action, list func(bool) ([]flatpak.Application, error), run firstrun.Runner) firstrun.Runner {
	system, systemErr := list(false)
	needsUser := slices.ContainsFunc(actions, func(a firstrun.Action) bool { return a.Kind == firstrun.ActionAddFlathub })
	var user []flatpak.Application
	var userErr error
	if needsUser && systemErr == nil {
		user, userErr = list(true)
	}
	missing := func(a firstrun.Action) bool {
		return !hasFlatpak(system, a.App.ID) && (a.System || !hasFlatpak(user, a.App.ID))
	}
	return func(a firstrun.Action) error {
		if a.Kind == firstrun.ActionAddFlathub {
			if systemErr == nil && userErr == nil && slices.ContainsFunc(actions, func(other firstrun.Action) bool {
				return other.Kind == firstrun.ActionInstall && !other.System && missing(other)
			}) {
				return run(a)
			}
			return nil
		}
		if systemErr != nil {
			return fmt.Errorf("could not check the system installation: %w", systemErr)
		}
		if !a.System && userErr != nil {
			return fmt.Errorf("could not check the user installation: %w", userErr)
		}
		if !missing(a) {
			return nil
		}
		return run(a)
	}
}

func (f *Flatpak) finishDefaultInstall(actions []firstrun.Action, report firstrun.Report, dryRun bool, err error) {
	f.defaults.actions, f.defaults.states = nil, nil
	if err == context.Canceled {
		return
	}
	if errors.Is(err, errFlathubOffline) {
		f.defaults.offline = true
		return
	}
	f.defaults.problem = err != nil && len(report.Errors) == 0
	for i, actionErr := range report.Errors {
		a := actions[i]
		if a.Kind == firstrun.ActionAddFlathub {
			f.defaults.problem = f.defaults.problem || actionErr != nil
			continue
		}
		f.defaults.failed[a.App.ID] = actionErr != nil
		if actionErr == nil && !dryRun {
			delete(f.defaults.selected, a.App.ID)
		}
	}
	if dryRun {
		f.env.Toast(i18n.T(i18n.MsgDefaultDryRun))
	} else {
		f.loadApps()
	}
}

// DrawDefaultApps shows the offer and its in-page progress only in Apps.
func (f *Flatpak) DrawDefaultApps() {
	if f.defaultJobPending() {
		frostui.Strong(i18n.T(i18n.MsgInstallingDefaultApps))
		job := f.env.Jobs.Current()
		switch {
		case job == nil || job.Key != defaultAppsJobKey:
			frostui.Muted(i18n.T(i18n.MsgWaitingDefaultInstall)).Style(s.Wrap(true))
		case job.Fraction < 0:
			frostui.Loading(i18n.T(i18n.MsgPreparingDefaultInstall))
		}
		DrawInstallFraction(f.defaults.states)
		DrawInstallProgress(f.defaults.actions, f.defaults.states)
		return
	}
	missing, unknown := f.defaultMissing()
	frostui.Muted(i18n.T(i18n.MsgDefaultAppsOffer)).Style(s.Wrap(true))
	if f.appsLoading {
		frostui.Loading(i18n.T(i18n.MsgCheckingDefaultApps))
	} else if unknown {
		frostui.Muted(i18n.T(i18n.MsgDefaultInventoryFailed)).Style(s.Wrap(true))
		ui.Button(i18n.T(i18n.MsgCheckDefaultAppsAgain)).Style(s.AlignSelf(s.Start)).OnClick(func() {
			f.RefreshApps()
			f.env.Changed()
		})
	}
	if f.defaults.offline {
		frostui.Body(i18n.T(i18n.MsgDefaultAppsOffline)).Style(s.Wrap(true))
	}
	if f.defaults.problem {
		frostui.Problem(i18n.T(i18n.MsgDefaultInstallProblem))
	}
	if len(missing) == 0 {
		return
	}
	label := i18n.MsgInstallDefaultSelection
	if f.defaults.offline {
		label = i18n.MsgTryDefaultInstallAgain
	}
	frostui.PrimaryButton(i18n.T(label)).Style(s.AlignSelf(s.Start)).
		Disabled(f.appsLoading || f.defaults.asking || len(f.selectedDefaultActions()) == 0).OnClick(func() {
		f.askDefaultInstall()
		f.env.Changed()
	})
	f.drawMissingDefaults(missing, true, i18n.MsgCoreApps, i18n.MsgCoreAppsScope)
	f.drawMissingDefaults(missing, false, i18n.MsgStarterApps, i18n.MsgStarterAppsScope)
}

func (f *Flatpak) drawMissingDefaults(missing []defaultApp, system bool, title, subtitle string) {
	if !slices.ContainsFunc(missing, func(a defaultApp) bool { return a.system == system }) {
		return
	}
	frostui.Card().Style(s.MinWidth(0)).Children(func() {
		frostui.CardHeader(i18n.T(title), i18n.T(subtitle), nil)
		for _, a := range missing {
			if a.system != system {
				continue
			}
			ui.Column().Key(a.ID).Style(s.Gap(frostui.SpaceXS), s.MinWidth(0)).Children(func() {
				check := ui.NewSignal(f.defaults.selected[a.ID])
				ui.Checkbox(check, a.Name).Label(a.Name).Disabled(f.appsLoading || f.defaults.asking).OnChange(func() {
					f.defaults.selected[a.ID] = check.Peek()
					f.env.Changed()
				})
				if f.defaults.failed[a.ID] {
					frostui.Problem(i18n.Format(i18n.T(i18n.MsgDefaultAppFailed), a.Name))
				}
			})
		}
	})
}
