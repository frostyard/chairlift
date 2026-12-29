package views

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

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
	loadCore         func() ([]firstrun.App, error)
	online           func(context.Context) bool
	run              firstrun.Runner
	canInstallSystem func() (bool, error)

	catalogue []defaultApp
	selected  map[string]bool
	failed    map[string]string
	asking    bool
	offline   bool
	problem   string
	actions   []firstrun.Action
	states    []firstrun.ActionState
}

func newDefaultApps() defaultApps {
	return defaultApps{
		loadCore: firstrun.LoadCoreApps,
		online: func(ctx context.Context) bool {
			return firstrun.CheckConnectivity(ctx, firstrun.DefaultDial) == firstrun.ConnOnline
		},
		run:              firstrun.FlatpakRunner,
		canInstallSystem: flatpak.SystemInstallAllowed,
		selected:         map[string]bool{},
		failed:           map[string]string{},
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
	return (f.systemKnown && firstrun.DefaultAppInstalled(f.systemApps, a.ID)) ||
		(f.userKnown && firstrun.DefaultAppInstalled(f.userApps, a.ID))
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
// An install in either scope satisfies either kind of default app.
func (f *Flatpak) defaultMissing() (apps []defaultApp, unknown bool) {
	for _, a := range f.defaults.catalogue {
		if f.defaultInstalled(a) {
			continue
		}
		if !f.toolVerified() || !f.systemKnown || !f.userKnown {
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

// Give the user the names and scopes in the frozen offer, grouped to keep
// the confirmation compact even for a full image catalogue.
func defaultInstallDetails(actions []firstrun.Action, userFallback bool) []frostui.KeyValue {
	var core, starter []string
	for _, a := range actions {
		if a.Kind == firstrun.ActionInstall {
			if a.System {
				core = append(core, a.App.Name)
			} else {
				starter = append(starter, a.App.Name)
			}
		}
	}
	var details []frostui.KeyValue
	if len(core) != 0 {
		label := i18n.MsgDefaultForEveryone
		if userFallback {
			label = i18n.MsgDefaultForEveryoneIfAllowed
		}
		details = append(details, frostui.KeyValue{Key: i18n.T(label), Value: strings.Join(core, ", ")})
	}
	if len(starter) != 0 {
		details = append(details, frostui.KeyValue{Key: i18n.T(i18n.MsgDefaultForYou), Value: strings.Join(starter, ", ")})
	}
	return details
}

func (f *Flatpak) askDefaultInstall(target appActionTarget) {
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
	body := i18n.T(i18n.MsgDefaultInstallScope)
	core := slices.ContainsFunc(confirmed, func(a firstrun.Action) bool { return a.Kind == firstrun.ActionInstall && a.System })
	userFallback := f.userOn()
	if core {
		if userFallback {
			body += " " + i18n.T(i18n.MsgDefaultInstallFallback)
		} else {
			body += " " + i18n.T(i18n.MsgDefaultInstallAdmin)
		}
	}
	if (core && userFallback) || slices.ContainsFunc(confirmed, func(a firstrun.Action) bool { return a.Kind == firstrun.ActionAddFlathub }) {
		body += " " + i18n.T(i18n.MsgDefaultInstallUserRemote)
	}
	f.env.askAppAction(target, frostui.Confirm{
		Title:   i18n.T(i18n.MsgConfirmDefaultInstall),
		Body:    body,
		Note:    note,
		Details: defaultInstallDetails(confirmed, userFallback),
		Action:  i18n.T(i18n.MsgInstallDefaultSelection),
		OnConfirm: func() {
			f.defaults.asking = false
			// A refresh may remove apps from the offer, but never add an
			// action to what was offered for confirmation.
			switch {
			case f.appsLoading:
				f.env.Toast(i18n.T(i18n.MsgDefaultRefreshBeforeInstall))
			case !f.defaultJobPending():
				current := f.selectedDefaultActions()
				actions := slices.DeleteFunc(confirmed, func(a firstrun.Action) bool { return !slices.Contains(current, a) })
				if len(actions) != 0 {
					f.enqueueDefaultInstall(actions)
				} else {
					f.env.Toast(i18n.T(i18n.MsgDefaultOfferChanged))
				}
			}
		},
		OnCancel: func() {
			f.defaults.asking = false
		},
	})
}

func (f *Flatpak) enqueueDefaultInstall(actions []firstrun.Action) {
	f.defaults.offline, f.defaults.problem = false, ""
	f.defaults.actions = actions
	f.defaults.states = make([]firstrun.ActionState, len(actions))
	online, list, run, dryRun, post := f.defaults.online, f.listApps, f.defaults.run, f.dryRun(), f.env.Post
	canInstallSystem := f.defaults.canInstallSystem
	userFallback := f.userOn()
	var report firstrun.Report // the queue publishes these to Done after Run
	var installed []firstrun.App
	f.env.enqueueSoftwareChange(&frostui.Job{
		Source: string(SourceFlatpak), Key: defaultAppsJobKey, Title: i18n.T(i18n.MsgInstallingDefaultApps), Unstoppable: true,
		Run: func(ctx context.Context, p *frostui.Progress) error {
			p.Set(-1, i18n.T(i18n.MsgCheckingDefaultConnection))
			if !dryRun && !online(ctx) {
				return errFlathubOffline
			}
			install := scopeDefaultInstall(run, canInstallSystem, userFallback, dryRun)
			runner, err := recheckDefaultApps(actions, list, func(a firstrun.Action) error {
				if err := install(a); err != nil {
					return err
				}
				if a.Kind == firstrun.ActionInstall && !dryRun {
					installed = append(installed, a.App)
				}
				return nil
			})
			if err != nil {
				return err
			}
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
		Done: func(err error) { f.finishDefaultInstall(actions, report, installed, dryRun, err) },
	})
}

// Choose the core app's destination before running Flatpak. The same user
// remote setup serves fallback and starter installs, once per batch.
func scopeDefaultInstall(run firstrun.Runner, canInstallSystem func() (bool, error), userFallback, dryRun bool) firstrun.Runner {
	check := sync.OnceValues(canInstallSystem)
	addRemote := sync.OnceValue(func() error { return run(firstrun.Action{Kind: firstrun.ActionAddFlathub}) })
	return func(a firstrun.Action) error {
		if a.Kind == firstrun.ActionAddFlathub {
			return addRemote()
		}
		if a.System && !dryRun {
			allowed, err := check()
			// Only a definite denial selects user scope. An unavailable
			// check keeps the original system command and authorization.
			if err == nil && !allowed {
				if !userFallback {
					return flatpak.ErrAdministratorRequired
				}
				if err := addRemote(); err != nil {
					// The Flatpak trace already contains the command's
					// diagnostic; keep one clear explanation on the row.
					return errors.New(i18n.T(i18n.MsgDefaultUserFlathubFailed))
				}
				a.System = false
			}
		}
		return run(a)
	}
}

// Re-read both inventories before any mutation. If either recheck fails,
// the user must check again instead of installing on unverified inventory.
func recheckDefaultApps(actions []firstrun.Action, list func(bool) ([]flatpak.Application, error), run firstrun.Runner) (firstrun.Runner, error) {
	system, systemErr := list(false)
	if systemErr != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T(i18n.MsgDefaultSystemCheckFailed), systemErr)
	}
	user, userErr := list(true)
	if userErr != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T(i18n.MsgDefaultUserCheckFailed), userErr)
	}
	missing := func(a firstrun.Action) bool {
		return !firstrun.DefaultAppInstalled(system, a.App.ID) && !firstrun.DefaultAppInstalled(user, a.App.ID)
	}
	var remoteErr error
	return func(a firstrun.Action) error {
		if a.Kind == firstrun.ActionAddFlathub {
			// If every starter app arrived since confirmation, don't
			// change the remote just to skip the corresponding installs.
			if slices.ContainsFunc(actions, func(other firstrun.Action) bool {
				return other.Kind == firstrun.ActionInstall && !other.System && missing(other)
			}) {
				remoteErr = run(a)
			}
			return remoteErr
		}
		if !missing(a) {
			return nil
		}
		if !a.System && remoteErr != nil {
			return errors.New(i18n.T(i18n.MsgDefaultUserFlathubFailed))
		}
		return run(a)
	}, nil
}

// Keep local diagnostics readable: use a single, bounded line of plain text,
// preferring Flatpak's error over unrelated warnings printed before it.
func defaultInstallReason(err error) string {
	text := strings.TrimPrefix(err.Error(), "Flatpak command failed: ")
	line := ""
	for part := range strings.SplitSeq(text, "\n") {
		part = strings.TrimSpace(part)
		if why, ok := strings.CutPrefix(part, "error: "); ok {
			line = why
			break
		}
		if line == "" {
			line = part
		}
	}
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return ' '
		}
		return r
	}, line)
	chars := []rune(line)
	if len(chars) > 160 {
		return string(chars[:159]) + "…"
	}
	return strings.TrimSpace(line)
}

func (f *Flatpak) finishDefaultInstall(actions []firstrun.Action, report firstrun.Report, installed []firstrun.App, dryRun bool, err error) {
	f.defaults.actions, f.defaults.states = nil, nil
	if err == context.Canceled {
		return
	}
	if errors.Is(err, errFlathubOffline) {
		f.defaults.offline = true
		return
	}
	if err != nil && len(report.Errors) == 0 {
		f.defaults.problem = i18n.Format(i18n.T(i18n.MsgDefaultInstallProblem), defaultInstallReason(err))
	}
	for i, actionErr := range report.Errors {
		a := actions[i]
		if a.Kind == firstrun.ActionAddFlathub {
			if actionErr != nil {
				f.defaults.problem = i18n.Format(i18n.T(i18n.MsgDefaultFlathubSetupFailed), defaultInstallReason(actionErr))
			}
			continue
		}
		if actionErr != nil {
			f.defaults.failed[a.App.ID] = defaultInstallReason(actionErr)
		} else if !dryRun {
			delete(f.defaults.failed, a.App.ID)
			delete(f.defaults.selected, a.App.ID)
		}
	}
	if dryRun {
		f.env.Toast(i18n.T(i18n.MsgDefaultDryRun))
		return
	}
	installedTitle := func(app firstrun.App) string {
		return i18n.Format(i18n.T(i18n.MsgDefaultAppInstalled), app.Name)
	}
	for _, app := range installed {
		f.env.Record(string(SourceFlatpak), installedTitle(app), app.ID)
	}
	switch len(installed) {
	case 0:
		if err == nil {
			f.env.Toast(i18n.T(i18n.MsgDefaultAlreadyInstalled))
		}
	case 1:
		f.env.ToastSuccess(installedTitle(installed[0]))
	default:
		f.env.ToastSuccess(i18n.Format(i18n.T(i18n.MsgDefaultAppsInstalled), strconv.Itoa(len(installed))))
	}
	if err != nil {
		f.env.ToastError(i18n.T(i18n.MsgDefaultInstallIncomplete))
	}
	f.loadApps()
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
	}
	if unknown {
		retry := ui.Button(i18n.T(i18n.MsgCheckDefaultAppsAgain)).Style(s.AlignSelf(s.Start))
		BusyButton(retry, func() bool { return f.appsLoading }, func() {
			f.RefreshApps()
			f.env.Changed()
		})
	}
	if f.defaults.offline {
		frostui.Body(i18n.T(i18n.MsgDefaultAppsOffline)).Style(s.Wrap(true))
	}
	if f.defaults.problem != "" {
		frostui.Problem(f.defaults.problem)
	}
	if len(missing) == 0 {
		return
	}
	label := i18n.MsgInstallDefaultSelection
	if f.defaults.offline {
		label = i18n.MsgTryDefaultInstallAgain
	}
	target := appActionTarget{tab: appsTabDefaults, key: defaultAppsJobKey}
	btn := frostui.PrimaryButton(i18n.T(label)).Style(s.AlignSelf(s.Start)).
		Disabled(len(f.selectedDefaultActions()) == 0)
	BusyButton(btn, func() bool { return f.appsLoading || f.defaults.asking }, func() {
		f.askDefaultInstall(target)
		f.env.Changed()
	})
	f.env.restoreAppActionFocus(btn, target)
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
				if why, failed := f.defaults.failed[a.ID]; failed {
					if why == "" {
						why = i18n.T(i18n.MsgDefaultTryLater)
					}
					frostui.Problem(i18n.Format(i18n.T(i18n.MsgDefaultAppFailed), a.Name, why))
				}
			})
		}
	})
}
