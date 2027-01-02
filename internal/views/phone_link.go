package views

import (
	"context"
	"log"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/phonelink"
	"github.com/frostyard/frostui"
)

const (
	phoneLinkTitle   = "Connect your phone"
	phoneLinkLabel   = "Phone link for this account"
	phoneLinkHelp    = "Share files and see phone notifications on this computer. Your phone needs the KDE Connect app and must be on the same network."
	phoneLinkNetwork = "While the phone link is on, other devices on this network can find this computer, even when the screen is locked."
	phoneLinkFailure = "Couldn’t change the phone link."
	phoneLinkWait    = 15 * time.Second
	phoneLinkCheck   = time.Second
)

type phoneLink struct {
	env  *Env
	read func() (phonelink.State, error)
	set  func(bool) (phonelink.State, error)

	state, failedState       phonelink.State
	waitingSince             time.Time
	cancel                   context.CancelFunc
	generation               uint64
	refreshAgain             bool
	asking, changing, failed bool
	returnFocus              bool
	switchEl, stopEl         ui.Element
}

func (p *phoneLink) enabled() bool {
	return p.env != nil && !p.env.DryRun && p.env.Enabled(featuresPage, featuresGroup)
}

func (p *phoneLink) refresh() {
	if !p.enabled() || p.read == nil || p.asking || p.changing {
		return
	}
	if p.cancel != nil {
		p.refreshAgain = true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.generation++
	gen := p.generation
	read, post := p.read, p.env.Post
	last, since := p.state, p.waitingSince
	go func() {
		defer cancel()
		observePhoneLink(ctx, read, last, since, func(state phonelink.State, since time.Time, observed, done bool) {
			post(func() {
				if gen != p.generation {
					return
				}
				p.state, p.waitingSince = state, since
				if observed && state != p.failedState {
					p.failed = false
				}
				if done {
					p.cancel = nil
					if p.refreshAgain {
						p.refreshAgain = false
						p.refresh()
					}
				}
			})
		})
	}()
}

func observePhoneLink(ctx context.Context, read func() (phonelink.State, error), last phonelink.State, since time.Time,
	publish func(state phonelink.State, since time.Time, observed, done bool),
) {
	for {
		if ctx.Err() != nil {
			return
		}
		state, err := read()
		now := time.Now()
		if err != nil {
			log.Printf("phone link: %v", err)
			if phoneLinkWaiting(last) && !since.IsZero() && now.Sub(since) < phoneLinkWait {
				state = last
			}
		}
		if !phoneLinkWaiting(state) {
			publish(state, time.Time{}, err == nil, true)
			return
		}
		changed := state != last || since.IsZero()
		if changed {
			last, since = state, now
		}
		left := phoneLinkWait - now.Sub(since)
		if left <= 0 {
			publish(state, since, err == nil, true)
			return
		}
		if changed {
			publish(state, since, err == nil, false)
		}
		timer := time.NewTimer(min(phoneLinkCheck, left))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func phoneLinkWaiting(state phonelink.State) bool {
	return state == phonelink.Starting || state == phonelink.Stopping
}

func phoneLinkStatus(state phonelink.State, timedOut bool) string {
	switch state {
	case phonelink.Off:
		return "Off"
	case phonelink.TileOff:
		return "The phone link is off in Quick Settings."
	case phonelink.ExtensionsOff:
		return "GNOME’s user extensions are off. Open Extension Manager and turn on Use Extensions to use the phone link."
	case phonelink.OwnCopy:
		return "You’re using your own copy of the phone link. " + launchmode.DisplayName + " only controls the copy that comes with Snow."
	case phonelink.Starting:
		if timedOut {
			return "The phone link hasn’t started. Turn it off, then turn it on again to retry."
		}
		return "Starting…"
	case phonelink.On:
		return "On. To pair your phone, open Mobile Settings from the GSConnect tile in Quick Settings."
	case phonelink.Stopping:
		if timedOut {
			return "The phone link is still listening. Sign out to end this session, then sign back in and check again."
		}
		return "Stopping…"
	case phonelink.Unknown:
		return "Couldn’t check the phone link. Switch to another window and back to try again."
	default:
		return ""
	}
}

func (p *phoneLink) view() {
	ui.Show(p.enabled() && p.state != phonelink.Unavailable, func() {
		hasSwitch := p.state == phonelink.Off || p.state == phonelink.TileOff || p.state == phonelink.On || phoneLinkWaiting(p.state)
		busy := p.asking || p.changing || phoneLinkWaiting(p.state)
		status := phoneLinkStatus(p.state, !p.waitingSince.IsZero() && time.Since(p.waitingSince) >= phoneLinkWait)
		if p.changing {
			status = "Changing the phone link…"
		}
		canStop := p.state == phonelink.Starting
		focusSwitch := p.returnFocus || ui.Untrack(p.switchEl.Focused) || (!canStop && ui.Untrack(p.stopEl.Focused))
		focusStop := canStop && ui.Untrack(p.stopEl.Focused)
		if p.returnFocus {
			ui.AfterFrame(func() { p.returnFocus = false })
		}
		p.switchEl, p.stopEl = ui.Element{}, ui.Element{}
		frostui.Card().Children(func() {
			frostui.Strong(phoneLinkTitle)
			frostui.Muted(phoneLinkHelp).Style(s.Wrap(true))
			frostui.Muted(phoneLinkNetwork).Style(s.Wrap(true))
			if hasSwitch {
				listed := p.state == phonelink.On
				on := ui.NewSignal(listed)
				p.switchEl = ui.Switch(on, phoneLinkLabel).Description(status).Busy(busy)
				if busy {
					p.switchEl.Style(s.Opacity(0.5))
				}
				if focusSwitch {
					p.switchEl.AutoFocus(ui.FocusOptions{PreventScroll: true})
				}
				p.switchEl.OnChange(func() {
					want := on.Peek()
					on.Set(listed)
					p.toggle(want)
				})
			}
			frostui.Muted(status).Style(s.Wrap(true))
			if canStop {
				p.stopEl = frostui.LabeledButton("", "Turn off", false).OnClick(func() {
					p.toggle(false)
				}).Style(s.AlignSelf(s.Start)).Busy(p.changing)
				if focusStop {
					p.stopEl.AutoFocus(ui.FocusOptions{PreventScroll: true})
				}
			}
			if p.failed {
				frostui.Problem(phoneLinkFailure)
			}
		})
	})
}

func (p *phoneLink) toggle(on bool) {
	if !p.enabled() || p.set == nil || p.asking || p.changing {
		return
	}
	if !on {
		if p.state == phonelink.On || p.state == phonelink.Starting {
			p.enqueue(false)
		}
		return
	}
	if p.state != phonelink.Off && p.state != phonelink.TileOff {
		return
	}
	p.asking = true
	closeDialog := func() {
		p.asking, p.returnFocus = false, true
		p.env.Changed()
	}
	p.env.Dialogs.Ask(frostui.Confirm{
		Title: "Turn on the phone link?", Body: phoneLinkNetwork, Action: "Turn on",
		OnConfirm: func() {
			p.enqueue(true)
			closeDialog()
		},
		OnCancel: func() {
			closeDialog()
			p.refresh()
		},
	})
}

func (p *phoneLink) enqueue(on bool) {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
		p.generation++
		p.refreshAgain = false
	}
	p.changing, p.failed = true, false
	set := p.set
	var state phonelink.State
	var ran bool
	p.env.Jobs.Enqueue(&frostui.Job{
		Source: "Phone link", Key: "account", Title: "Change the phone link",
		// Canceling the client cannot undo a request already at Shell or dconf.
		Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error {
			ran = true
			var err error
			state, err = set(on)
			return err
		},
		Done: func(err error) {
			p.changing = false
			if ran {
				p.state, p.waitingSince = state, time.Time{}
				p.failed, p.failedState = err != nil, state
				if phoneLinkWaiting(state) {
					p.waitingSince = time.Now()
				}
				if err != nil {
					log.Printf("change phone link: %v", err)
					p.env.Toast(phoneLinkFailure)
				}
			}
			if !ran || err != nil || phoneLinkWaiting(state) {
				p.refresh()
			}
			p.env.Changed()
		},
	})
	p.env.Changed()
}
