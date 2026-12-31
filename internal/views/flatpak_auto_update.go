package views

import (
	"context"
	"errors"
	"log"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/appautoupdate"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/frostui"
)

const (
	appAutoLabel       = "Update apps automatically"
	appAutoSource      = "Flatpak update settings"
	appAutoHelp        = "Controls Snow’s background Flatpak updates for this account. Other accounts can still update shared apps. You can still check for and install updates by hand."
	appAutoReadError   = "Could not read the automatic app update setting. Use Check now to try again."
	appAutoChangeError = "Could not change the automatic app update setting."
)

type flatpakAutoUpdate struct {
	read func() (appautoupdate.State, error)
	set  func(bool) (appautoupdate.State, error)

	state                                  appautoupdate.State
	reading, asking, changing, returnFocus bool
	readFailed, changeFailed               bool
}

func (f *Flatpak) refreshAutoUpdate() {
	a := &f.autoUpdate
	if !f.updatesOn() || f.env.DryRun || a.read == nil || a.reading || a.asking || a.changing {
		return
	}
	a.reading = true
	read, post := a.read, f.env.Post
	go func() {
		state, err := read()
		if err != nil {
			log.Printf("Flatpak automatic updates: %v", err)
		}
		post(func() {
			a.reading = false
			a.state, a.readFailed = state, err != nil
		})
	}()
}

func (f *Flatpak) autoUpdateRow() {
	a := &f.autoUpdate
	hasSwitch := a.state == appautoupdate.Off || a.state == appautoupdate.On
	ui.Show(hasSwitch || a.readFailed || a.changeFailed, func() {
		ui.Column().Style(s.Gap(frostui.SpaceXS)).Children(func() {
			if hasSwitch {
				listed := a.state == appautoupdate.On
				on := ui.NewSignal(listed)
				busy := a.reading || a.asking || a.changing
				ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS)).Children(func() {
						frostui.Strong(appAutoLabel)
						frostui.Muted(appAutoHelp).Style(s.Wrap(true))
					})
					sw := ui.Switch(on, "").Label(appAutoLabel).Description(appAutoHelp).Busy(busy)
					if busy {
						sw.Style(s.Opacity(0.5))
					}
					if a.returnFocus {
						sw.AutoFocus(ui.FocusOptions{PreventScroll: true})
					}
					sw.OnChange(func() {
						want := on.Peek()
						on.Set(listed)
						f.askAutoUpdate(want)
					})
				})
			}
			if a.changeFailed {
				frostui.Problem(appAutoChangeError)
			}
			if a.readFailed {
				frostui.Problem(appAutoReadError)
			}
		})
	})
	a.returnFocus = false
}

func (f *Flatpak) askAutoUpdate(want bool) {
	a := &f.autoUpdate
	if !f.updatesOn() || f.env.DryRun || a.set == nil || a.reading || a.asking || a.changing {
		return
	}
	verb, body := "off", "Snow will stop scheduling background Flatpak checks for this account. A check already running can finish."
	if want {
		verb, body = "on", "Snow will resume background Flatpak checks for this account. If Bazaar has a saved Manual choice, "+launchmode.DisplayName+" will clear it without starting Bazaar’s updater."
	}
	a.asking = true
	closeDialog := func() {
		a.asking, a.returnFocus = false, true
		f.env.Changed()
	}
	f.env.Dialogs.Ask(frostui.Confirm{
		Title: "Turn automatic app updates " + verb + "?", Body: body, Action: "Turn " + verb,
		OnConfirm: func() {
			f.setAutoUpdate(want)
			closeDialog()
		},
		OnCancel: closeDialog,
	})
}

func (f *Flatpak) setAutoUpdate(want bool) {
	a := &f.autoUpdate
	a.changing, a.changeFailed = true, false
	set := a.set
	var state appautoupdate.State
	var ran bool
	job := &frostui.Job{
		Source: appAutoSource, Key: "schedule", Title: "Change automatic app updates",
		// Stopping systemctl would not cancel a request already at the user manager.
		Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error {
			ran = true
			var err error
			state, err = set(want)
			return err
		},
		Done: func(err error) {
			a.changing = false
			if !ran && errors.Is(err, context.Canceled) {
				f.refreshAutoUpdate()
			} else {
				a.state, a.readFailed = state, state == appautoupdate.Unknown
				a.changeFailed = err != nil
				if err != nil {
					f.env.Toast(appAutoChangeError)
				}
			}
			f.env.Changed()
		},
	}
	f.env.Jobs.Enqueue(job)
}
