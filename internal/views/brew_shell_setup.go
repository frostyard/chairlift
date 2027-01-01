package views

import (
	"context"
	"errors"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/frostui"
)

// The Bundles group owns the setup panel, independent of installed-package
// inventory. Only this image's loaders make it available.
type shellPanel struct {
	backend        shellsetup.Setup
	states         shellsetup.States
	open           *ui.Signal[bool]
	help           *ui.Signal[bool]
	selected       *ui.Signal[int]
	busy           bool
	refreshPending bool
}

func newShellPanel() shellPanel {
	return shellPanel{open: ui.NewSignal(false), help: ui.NewSignal(false), selected: ui.NewSignal(0)}
}

func (p *shellPanel) available() bool {
	for _, st := range p.states {
		if st.Available {
			return true
		}
	}
	return false
}

func (b *Brew) drawShellSetup() {
	p := &b.bundles.shell
	if !p.available() {
		return
	}
	ctx := ui.Current()
	frostui.Card().Key("snow-shell-setup").Style(s.Gap(0), s.Padding(frostui.SpaceS, frostui.SpaceL)).Children(func() {
		var disclosure *ui.CollapsibleParts
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			disclosure = ui.CollapsibleBase(p.open)
			shellDisclosure(disclosure, p.open, "A nicer terminal", "Prompt, shortcuts and project environments.", "utilities-terminal")
			disclosure.Trigger.OnChange(func() {
				if p.open.Peek() {
					b.refreshShellStatus()
				}
			})
			ui.Dynamic(func() {
				st := p.states[p.selected.Get()]
				if st.Available && !st.HasLodgeSetup {
					btn := frostui.PrimaryButton("Use recommended").Label("Use recommended shell setup")
					target := shellActionTarget(st.Shell, "recommended")
					BusyButton(btn, func() bool { return p.busy }, func() {
						p.open.Set(true)
						b.requestShellEnable(ctx, st.Shell, target, "Recommended choices", func(backend shellsetup.Setup) error {
							return backend.Recommend(st.Shell)
						})
					})
					b.env.restoreAppActionFocus(btn, target)
				}
			})
		})
		disclosure.Panel(func(panel ui.Element) {
			panel.Style(s.Padding(frostui.SpaceS, 0), s.Gap(frostui.SpaceS))
			b.drawShellTabs()
			ui.Dynamic(func() { b.drawShellOptions(p.states[p.selected.Get()]) })
			ui.Dynamic(func() {
				if p.states[p.selected.Get()].HasLodgeSetup {
					return
				}
				parts := ui.CollapsibleBase(p.help)
				shellDisclosure(parts, p.help, "How this works", "", "")
				parts.Trigger.Style(s.MarginTop(frostui.SpaceM))
				parts.Panel(func(help ui.Element) {
					help.Style(s.Gap(frostui.SpaceXS), s.Padding(0, frostui.SpaceL, frostui.SpaceS, frostui.SpaceL))
					frostui.Muted("The recommended set changes your prompt, Ctrl+R and Ctrl+T. It leaves cat, ls, Tab and cd alone.").Style(s.Wrap(true))
					frostui.Muted("In Bash, fzf uses Ctrl+Z to switch editing modes. In Bash and Zsh vi command mode, Atuin uses / to search history.").Style(s.Wrap(true))
					frostui.Muted("Use one setup per shortcut. If you use Television, full fzf bindings, Bash preexec or a custom prompt, keep overlapping switches off.").Style(s.Wrap(true))
					frostui.Muted("Reopen your terminal after a change. Turn off a switch to stop using that tool in new terminals, or remove the line to turn off this whole setup. No tools are uninstalled.").Style(s.Wrap(true))
					frostui.Muted("Use a dotfile manager? Copy the line into its source template instead of the generated file.").Style(s.Wrap(true))
				})
			})
		})
	})
}

func shellDisclosure(parts *ui.CollapsibleParts, open *ui.Signal[bool], title, summary, icon string) {
	parts.Trigger.Label(title).Style(s.Grow(1), s.Basis(0), s.Gap(frostui.SpaceS), s.Align(s.Center),
		s.Padding(frostui.SpaceXS, 0), s.Hover(s.Background(s.Palette.SurfaceHover))).Children(func() {
		ui.Dynamic(func() {
			if open.Get() {
				frostui.Icon("go-down")
			} else {
				frostui.Icon("go-next")
			}
		})
		if icon != "" {
			frostui.IconTile(icon, frostui.Neutral, 32)
		}
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
			frostui.Strong(title).Style(s.Wrap(true))
			if summary != "" {
				frostui.Muted(summary).Style(s.Wrap(true))
			}
		})
	})
}

func (b *Brew) drawShellTabs() {
	parts := ui.TabsBase(b.bundles.shell.selected)
	parts.List.Label("Shell").Style(s.Direction(s.Horizontal), s.Gap(frostui.SpaceXS)).Children(func() {
		for _, sh := range shellsetup.Shells {
			parts.Tab().Label(sh.Name).Style(s.Padding(frostui.SpaceS, frostui.SpaceM), s.Radius(frostui.RadiusChip),
				s.Background(s.Palette.Surface), s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Checked(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))).Children(func() {
				ui.Text(sh.Name)
			})
		}
	})
}

func (b *Brew) drawShellOptions(st shellsetup.State) {
	if !st.Available {
		frostui.Muted("This image doesn't provide setup for this shell.").Style(s.Wrap(true))
		return
	}
	if st.HasLodgeSetup {
		drawLodgeBashOptions(st)
		return
	}
	ctx := ui.Current()
	p := &b.bundles.shell
	ui.Row().Style(s.Align(s.Center), s.Gap(frostui.SpaceS), s.Wrap(true)).Children(func() {
		label := "Not added to your shell file yet"
		if st.HasLine {
			label = "Added to your shell file"
		} else if !st.LineKnown {
			label = "Snow Manager couldn't check your shell file."
		}
		ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS)).Children(func() {
			frostui.Muted(label).Style(s.Wrap(true))
			if !st.HasLine && st.HasChoices() {
				frostui.Toned("Your choices have no effect without this line.", frostui.Warning).Style(s.Wrap(true))
			}
		})
		if st.CopyOnly == "" {
			label := "Add the line"
			if st.HasLine {
				label = "Remove the line"
			}
			target := shellActionTarget(st.Shell, "line")
			btn := ui.Button(label)
			BusyButton(btn, func() bool { return p.busy }, func() { b.askShellLine(st, target, "", nil) })
			b.env.restoreAppActionFocus(btn, target)
		}
		frostui.LabeledButton("edit-copy", "Copy line", false).OnClick(func() {
			ctx.WriteClipboard(st.Line)
			b.env.Toast("Paste the line at the end of " + st.Path + " or in its source template.")
		})
	})
	if st.CopyOnly != "" {
		frostui.Caption(st.CopyOnly).Style(s.Wrap(true))
		frostui.Mono(st.Path).Style(s.Wrap(true))
	}
	for i, tool := range shellsetup.Tools {
		state := st.Tools[i]
		frostui.RowDivider()
		ui.Row().Key(tool.ID).Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				frostui.Strong(tool.Name).Style(s.Wrap(true))
				frostui.Caption(tool.Detail).Style(s.Wrap(true))
				if state.Conflict != "" {
					frostui.Toned(state.Conflict, frostui.Warning).Style(s.Wrap(true))
				} else if !state.Available {
					frostui.Caption("Snippet not available.").Style(s.Wrap(true))
				}
			})
			on := ui.NewSignal(state.On)
			target := shellActionTarget(st.Shell, tool.ID)
			sw := ui.Switch(on, "").Label(tool.Name).Disabled(!state.On && (!state.Available || state.Conflict != ""))
			if state.On && !st.HasLine {
				sw.Style(s.Opacity(0.60))
			}
			sw.Busy(func() bool { return p.busy }).OnChange(func() {
				want := on.Peek()
				on.Set(state.On)
				change := func(backend shellsetup.Setup) error { return backend.SetTool(st.Shell, i, want) }
				if want {
					b.requestShellEnable(ctx, st.Shell, target, tool.Name, change)
				} else {
					b.changeShellSetup("Turn off "+tool.Name, change)
				}
			})
			b.env.restoreAppActionFocus(sw, target)
		})
	}
}

func drawLodgeBashOptions(st shellsetup.State) {
	ui.Column().Style(s.Gap(frostui.SpaceXS)).Children(func() {
		frostui.Strong("Lodge sets up Bash on this account.").Style(s.Wrap(true))
		frostui.Muted("Change the prompt and shortcuts in Lodge.").Style(s.Wrap(true))
		switch {
		case st.HasMarkerLine:
			frostui.RowDivider()
			frostui.Muted("The Snow shell setup line is still in ~/.bashrc, so any Snow tools you switched on load as well.").Style(s.Wrap(true))
			frostui.Muted("To leave Bash to Lodge, delete the active line marked # Snow shell setup from ~/.bashrc, then run lodge save. Snow Manager doesn't edit the file.").Style(s.Wrap(true))
		case !st.LineKnown:
			frostui.Muted("Snow Manager couldn't check ~/.bashrc for the Snow shell setup line.").Style(s.Wrap(true))
		case st.HasChoices():
			frostui.Toned("Your saved Snow Manager choices have no effect without the Snow shell setup line in ~/.bashrc.", frostui.Warning).Style(s.Wrap(true))
		}
	})
}

func shellActionTarget(sh shellsetup.Shell, key string) appActionTarget {
	return appActionTarget{tab: appsTabBundles, key: fmt.Sprintf("shell:%d:%s", sh, key)}
}

// A native focus or page-entry event must not be lost if it arrives during
// an inspection or write. Coalesce the requests and read once more afterward.
func (b *Brew) refreshShellStatus() {
	p := &b.bundles.shell
	if p.busy {
		p.refreshPending = true
		return
	}
	p.refreshPending = false
	b.refreshShellSetup(nil)
}

func (b *Brew) finishShellRefresh() {
	if b.bundles.shell.refreshPending {
		b.refreshShellStatus()
	}
}

// Read the file again when a user returns from an editor or asks to change a
// choice. A preview describes what is there now, not what was seen at startup.
func (b *Brew) refreshShellSetup(done func()) {
	p := &b.bundles.shell
	if p.busy || !p.available() {
		return
	}
	p.busy = true
	backend := p.backend
	Go(b.env, backend.InspectAll, func(states shellsetup.States) {
		p.states, p.busy = states, false
		defer b.finishShellRefresh()
		if done != nil {
			done()
		}
	})
}

func (b *Brew) requestShellEnable(ctx *ui.Context, sh shellsetup.Shell, target appActionTarget, choice string, change func(shellsetup.Setup) error) {
	b.refreshShellSetup(func() {
		st := b.bundles.shell.states[sh]
		if !st.Available || st.HasLodgeSetup {
			return
		}
		switch {
		case st.HasLine:
			b.changeShellSetup("Apply shell choices", func(backend shellsetup.Setup) error {
				if !backend.Inspect(sh).HasLine {
					return errors.New("the line is no longer in your shell file; try again to review it")
				}
				return change(backend)
			})
		case st.CopyOnly != "":
			b.env.askAppAction(target, frostui.Confirm{
				Title:   "Copy one line for your shell file?",
				Body:    "Snow Manager saves your choice (“" + choice + "”), but it has no effect until you paste the line into your shell file or its source template.",
				Details: shellLineDetails(st),
				Action:  "Save choices and copy line",
				OnConfirm: func() {
					ctx.WriteClipboard(st.Line)
					b.changeShellSetup("Save shell choices", change)
				},
			})
		default:
			b.askShellLine(st, target, choice, change)
		}
	})
}

func shellLineDetails(st shellsetup.State) []frostui.KeyValue {
	return []frostui.KeyValue{
		{Key: "File", Value: st.Path, Mono: true},
		{Key: "Line", Value: st.Line, Mono: true},
	}
}

func (b *Brew) askShellLine(st shellsetup.State, target appActionTarget, choice string, enable func(shellsetup.Setup) error) {
	if b.bundles.shell.busy || !st.Available || st.HasLodgeSetup || st.CopyOnly != "" {
		return
	}
	add := !st.HasLine
	verb, title := "Add", "Add one line to your shell file?"
	details := "Snow Manager adds this line at the end and leaves the rest of the file alone."
	action := "Add line"
	switch {
	case !add:
		verb, title, action = "Remove", "Remove this line from your shell file?", "Remove line"
		details = "Snow Manager removes only this line. Your other settings stay as they are."
	case enable != nil:
		details += " Also turns on: " + choice + "."
		action = "Add line and turn on"
	}
	b.env.askAppAction(target, frostui.Confirm{
		Title: title, Body: details, Action: action, Details: shellLineDetails(st),
		OnConfirm: func() {
			b.changeShellSetup(verb+" the shell setup line", func(backend shellsetup.Setup) error {
				if err := backend.ChangeLoader(st, add); err != nil {
					return err
				}
				if enable != nil {
					return enable(backend)
				}
				return nil
			})
		},
	})
}

func (b *Brew) changeShellSetup(title string, change func(shellsetup.Setup) error) {
	p := &b.bundles.shell
	if p.busy {
		return
	}
	if b.env.DryRun {
		b.env.Toast("Preview only. No shell settings changed.")
		return
	}
	p.busy = true
	backend := p.backend
	var states shellsetup.States
	var checked bool
	b.env.Jobs.Enqueue(&frostui.Job{
		Source: "shell-setup", Key: "settings", Title: title, Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error {
			err := change(backend)
			states, checked = backend.InspectAll(), true
			return err
		},
		Done: func(err error) {
			p.busy = false
			defer b.finishShellRefresh()
			if checked {
				p.states = states
			}
			switch {
			case brewCanceled(err):
			case errors.Is(err, shellsetup.ErrLodge):
				b.env.ToastError("Lodge sets up Bash on this account.")
			case err != nil:
				b.env.ToastError("Couldn't change all shell settings: " + err.Error())
			default:
				b.env.Toast("Shell settings saved. Open a new terminal to see changes.")
			}
			b.env.Changed()
		},
	})
	b.env.Changed()
}
