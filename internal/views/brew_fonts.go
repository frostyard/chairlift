package views

import (
	"context"
	"errors"
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/frostui"
)

type fontPanel struct {
	status                      fontRead
	selected                    string
	busy, ready, refreshPending bool
}

type fontRead struct {
	font      shellsetup.FontStatus
	lodgeBash bool
	icons     [len(shellsetup.Shells)][len(shellsetup.IconOptions)]shellsetup.ToolState
}

func (r fontRead) hasSavedChoice() bool {
	if r.font.Saved {
		return true
	}
	for _, shell := range r.icons {
		for _, icon := range shell {
			if icon.On {
				return true
			}
		}
	}
	return false
}

func (b *Brew) refreshFonts() {
	if !b.BundlesAvailable() || !b.bundles.loaded || b.be.fonts == nil || b.env.DryRun {
		return
	}
	p := &b.bundles.fonts
	if p.busy {
		p.refreshPending = true
		return
	}
	p.busy, p.refreshPending = true, false
	backend, fonts := b.bundles.shell.backend, b.be.fonts
	Go(b.env, func() fontRead {
		r := fontRead{font: fonts(backend), lodgeBash: backend.Inspect(shellsetup.Bash).HasLodgeSetup}
		for sh := range shellsetup.Shells {
			r.icons[sh] = backend.InspectIcons(shellsetup.Shell(sh))
		}
		return r
	}, func(r fontRead) {
		p.status, p.busy, p.ready = r, false, true
		if r.font.On || !slices.Contains(r.font.Families, p.selected) {
			p.selected = r.font.Family
		}
		if p.selected == "" && len(r.font.Families) > 0 {
			p.selected = r.font.Families[0]
		}
		if p.refreshPending {
			b.refreshFonts()
		}
	})
}

func (b *Brew) drawFontSetup() {
	p := &b.bundles.fonts
	st := p.status.font
	frostui.Card().Children(func() {
		frostui.Title("Set up Fonts")
		frostui.Muted("Choose one of the installed Nerd Fonts. A terminal with its own font set won't change. Other apps that follow the desktop monospace font change too.").Style(s.Wrap(true))
		if !p.ready {
			if b.env.DryRun {
				frostui.Muted("Preview only. Desktop font settings are not checked.")
			} else {
				frostui.Loading("Checking installed fonts and terminal settings…")
			}
			return
		}
		if st.Err != nil {
			frostui.Toned("Couldn't check all font settings: "+st.Err.Error(), frostui.Warning).Style(s.Wrap(true))
		}
		if !st.Follows {
			frostui.Caption("Font setup needs Ptyxis or Igloo with its desktop font setting turned on.").Style(s.Wrap(true))
		}
		if len(st.Families) == 0 {
			frostui.Caption("No installed monospace Nerd Fonts found.").Style(s.Wrap(true))
		}
		if st.Current != "" {
			frostui.Caption("Desktop monospace font: " + st.Current).Style(s.Wrap(true))
		}
		if st.Follows && len(st.Families) > 0 {
			ui.Row().Style(s.Gap(frostui.SpaceS), s.Wrap(true)).Children(func() {
				for _, family := range st.Families {
					btn := frostui.LabeledButton("preferences-desktop-font", family, p.selected == family).Disabled(st.Saved)
					target := appActionTarget{tab: appsTabBundles, key: "font-family:" + family}
					BusyButton(btn, func() bool { return p.busy }, func() { p.selected = family; b.env.appActionReturn = target; b.env.Changed() })
					b.env.restoreAppActionFocus(btn, target)
				}
			})
		}
		const label = "Use this font in the terminal"
		if st.Follows || st.Saved {
			switch {
			case st.Saved && !st.On:
				frostui.Caption("The saved choice is no longer active. Clearing it won't change your current font.").Style(s.Wrap(true))
				btn := ui.Button("Clear saved font choice")
				target := fontActionTarget("font-clear")
				BusyButton(btn, func() bool { return p.busy }, func() { b.askFont(target, "") })
				b.env.restoreAppActionFocus(btn, target)
			default:
				b.fontSwitch(label, "Changes the desktop monospace font. Turn it off before choosing a different font.",
					st.On, !st.On && (!st.Writable || st.Err != nil || p.selected == ""), fontActionTarget("font"), func(want bool) {
						family := ""
						if want {
							family = p.selected
						}
						b.askFont(fontActionTarget("font"), family)
					})
			}
		}
		frostui.RowDivider()
		frostui.Strong("Add icons if you want them")
		b.drawShellTabs()
		ui.Dynamic(func() { b.drawFontIcons(shellsetup.Shell(b.bundles.shell.selected.Get())) })
	})
}

func fontActionTarget(key string) appActionTarget {
	return appActionTarget{tab: appsTabBundles, key: key}
}

func (b *Brew) fontSwitch(label, detail string, on, disabled bool, target appActionTarget, change func(bool)) {
	p := &b.bundles.fonts
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(frostui.SpaceXS)).Children(func() {
			frostui.Strong(label).Style(s.Wrap(true))
			frostui.Caption(detail).Style(s.Wrap(true))
		})
		value := ui.NewSignal(on)
		sw := ui.Switch(value, "").Label(label).Disabled(disabled).Busy(func() bool { return p.busy })
		sw.OnChange(func() {
			want := value.Peek()
			value.Set(on)
			if !p.busy && !disabled {
				change(want)
			}
		})
		b.env.restoreAppActionFocus(sw, target)
	})
}

func (b *Brew) askFont(target appActionTarget, family string) {
	title, action, body := "Turn off the font choice?", "Turn off", "Restore the earlier desktop font only if the current value is still what Snow Manager wrote."
	if family != "" {
		title, action = "Use "+family+"?", "Use font"
		body = "Change the desktop monospace font. Other apps using that setting will change too. Terminal-specific fonts stay as they are."
	}
	b.askFontChange(target, title, body, action, func(backend shellsetup.Setup) error { return backend.SetFont(family) })
}

func (b *Brew) drawFontIcons(sh shellsetup.Shell) {
	p, shell := &b.bundles.fonts, &b.bundles.shell
	st := p.status.font
	lodgeBash := sh == shellsetup.Bash && p.status.lodgeBash
	if lodgeBash {
		frostui.Muted("Lodge sets up Bash on this account.").Style(s.Wrap(true))
	} else {
		frostui.Muted("Icons need the Snow setup line for the selected shell. Open a new terminal after changing a choice. Your own Starship file and ls alias take priority.").Style(s.Wrap(true))
	}
	for i, icon := range shellsetup.IconOptions {
		status := p.status.icons[sh][i]
		target := fontActionTarget(fmt.Sprintf("font-icon:%d:%s", sh, icon.ID))
		ask := func(want bool) {
			title, action := "Turn off this icon choice?", "Turn off"
			if want {
				title, action = "Turn on this icon choice?", "Turn on"
			}
			b.askFontChange(target, title, icon.Name+". Open a new terminal to see changes.", action,
				func(backend shellsetup.Setup) error { return backend.SetIcons(sh, i, want) })
		}
		if lodgeBash {
			if status.On {
				b.drawClearIcon(icon.ClearLabel, target, func() { ask(false) })
			}
			continue
		}
		setup := shell.states[sh]
		tool := setup.Tools[icon.Tool]
		note := ""
		switch {
		case !status.Available:
			note = "Icon setup isn't available for this shell or image."
		case !st.Follows || st.Family == "":
			note = "Use an installed Nerd Font in a terminal that follows the desktop font."
		case !shell.tools[icon.Tool]:
			note = shellsetup.ToolCommands[icon.Tool] + " is not installed."
		case status.Conflict != "":
			note = status.Conflict
		case tool.Conflict != "":
			note = tool.Conflict
		case !tool.Available || !tool.On:
			note = "Turn on “" + shellsetup.Tools[icon.Tool].Name + "” first."
		case !setup.HasLine:
			note = "Add the setup line for this shell first."
			if title := b.shellToolBundleTitle(icon.Tool); title != "" {
				note = "In Bundles, choose Set it up on " + title + ", then add the line."
			}
		}
		active := status.On && note == ""
		detail := note
		if detail == "" {
			detail = "Only changes Snow’s shell setup for new terminals."
		}
		b.fontSwitch(icon.Name, detail, active, note != "", target, ask)
		if status.On && !active {
			b.drawClearIcon(icon.ClearLabel, target, func() { ask(false) })
		}
	}
}

func (b *Brew) shellToolBundleTitle(tool int) string {
	var legacy string
	for _, row := range b.bundleRows() {
		switch row.setup {
		case shellToolBundle(tool):
			return bundleTitle(row)
		case legacySetup:
			legacy = bundleTitle(row)
		}
	}
	return legacy
}

func (b *Brew) drawClearIcon(label string, target appActionTarget, clear func()) {
	btn := ui.Button(label)
	BusyButton(btn, func() bool { return b.bundles.fonts.busy }, clear)
	b.env.restoreAppActionFocus(btn, target)
}

func (b *Brew) askFontChange(target appActionTarget, title, body, action string, apply func(shellsetup.Setup) error) {
	p := &b.bundles.fonts
	if p.busy {
		return
	}
	b.env.askAppAction(target, frostui.Confirm{Title: title, Body: body, Action: action, OnConfirm: func() {
		if p.busy || b.env.DryRun {
			return
		}
		p.busy = true
		backend := b.bundles.shell.backend
		b.env.Jobs.Enqueue(&frostui.Job{Source: "shell-setup", Key: "fonts", Title: title, Unstoppable: true,
			Run: func(context.Context, *frostui.Progress) error { return apply(backend) },
			Done: func(err error) {
				p.busy = false
				switch {
				case brewCanceled(err):
				case errors.Is(err, shellsetup.ErrLodge):
					b.env.ToastError("Lodge sets up Bash on this account.")
				case err != nil:
					b.env.ToastError("Couldn't change font setup: " + err.Error())
				}
				b.refreshFonts()
				b.env.Changed()
			},
		})
	}})
}
