package views

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
	tools          [len(shellsetup.Tools)]bool
	help           *ui.Signal[bool]
	selected       *ui.Signal[int]
	busy           bool
	refreshPending bool
}

func newShellPanel() shellPanel {
	return shellPanel{help: ui.NewSignal(false), selected: ui.NewSignal(0)}
}

func (p *shellPanel) available() bool {
	for _, st := range p.states {
		if st.Available {
			return true
		}
	}
	return false
}

func availableShellTools(probe func(shellsetup.Setup) [len(shellsetup.Tools)]bool, backend shellsetup.Setup) (tools [len(shellsetup.Tools)]bool) {
	if probe != nil {
		return probe(backend)
	}
	for i := range tools {
		tools[i] = true
	}
	return tools
}

func (b *Brew) drawShellSetup(section bundleSetup) {
	p := &b.bundles.shell
	ctx := ui.Current()
	frostui.Card().Key("snow-shell-setup").Children(func() {
		frostui.Title("A nicer terminal")
		b.drawShellTabs()
		ui.Dynamic(func() {
			st := p.states[p.selected.Get()]
			if st.Available && !st.HasLodgeSetup && section != everydaySetup {
				btn := frostui.PrimaryButton("Use recommended").Label("Use recommended shell setup").
					Disabled(st.RecommendedTools(p.tools) == [len(shellsetup.Tools)]bool{})
				target := shellActionTarget(st.Shell, "recommended")
				BusyButton(btn, func() bool { return p.busy }, func() {
					b.requestShellEnable(ctx, st.Shell, target, recommendedShellChoices)
				})
				b.env.restoreAppActionFocus(btn, target)
			}
			b.drawShellOptions(st, section)
		})
		ui.Dynamic(func() {
			if p.states[p.selected.Get()].HasLodgeSetup {
				return
			}
			parts := ui.CollapsibleBase(p.help)
			shellDisclosure(parts, p.help, "How this works", "", "")
			parts.Panel(func(help ui.Element) {
				help.Style(s.Gap(frostui.SpaceXS))
				frostui.Muted("The recommended set can change your prompt, Ctrl+R and Ctrl+T when the matching tools are installed. It does not select cat or ls aliases or change Tab or cd.").Style(s.Wrap(true))
				frostui.Muted("In Bash, fzf uses Ctrl+Z to switch editing modes. In Bash and Zsh vi command mode, Atuin uses / to search history.").Style(s.Wrap(true))
				frostui.Muted("Use one setup per shortcut. If you use Television, full fzf bindings, Bash preexec or a custom prompt, keep overlapping switches off.").Style(s.Wrap(true))
				frostui.Muted("Turn off a switch to stop using that tool in new terminals, or remove the line to stop loading all of these choices. No tools are uninstalled.").Style(s.Wrap(true))
				frostui.Muted("Use a dotfile manager? Copy the line into its source template instead of the generated file.").Style(s.Wrap(true))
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

func shellToolBundle(tool int) bundleSetup {
	if tool >= 1 && tool <= 3 {
		return everydaySetup
	}
	return workflowSetup
}

func (b *Brew) drawShellOptions(st shellsetup.State, section bundleSetup) {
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
	frostui.Muted("Starship replaces your prompt, Atuin takes Ctrl+R, and fzf takes Ctrl+T. Leave overlapping switches off to keep your own setup. Changes apply the next time a shell loads your choices.").Style(s.Wrap(true))
	b.drawShellLine(st)
	for i, tool := range shellsetup.Tools {
		if section != legacySetup && section != shellToolBundle(i) {
			continue
		}
		state := st.Tools[i]
		installed := p.tools[i]
		frostui.RowDivider()
		ui.Row().Key(tool.ID).Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				frostui.Strong(tool.Name).Style(s.Wrap(true))
				frostui.Caption(tool.Detail).Style(s.Wrap(true))
				if !installed {
					frostui.Caption(shellsetup.ToolCommands[i] + " is not installed.")
				} else if state.Conflict != "" {
					frostui.Toned(state.Conflict, frostui.Warning).Style(s.Wrap(true))
				} else if !state.Available {
					frostui.Caption("Snippet not available.").Style(s.Wrap(true))
				}
			})
			active := installed && state.On && state.Available && st.HasLine
			on := ui.NewSignal(active)
			target := shellActionTarget(st.Shell, tool.ID)
			sw := ui.Switch(on, "").Label(tool.Name).Disabled(!active && (!installed || !state.Available || state.Conflict != ""))
			sw.Busy(func() bool { return p.busy }).OnChange(func() {
				want := on.Peek()
				on.Set(active)
				change := func(backend shellsetup.Setup) error { return backend.SetTool(st.Shell, i, false) }
				if want {
					b.requestShellEnable(ctx, st.Shell, target, i)
				} else {
					b.changeShellSetup("Turn off "+tool.Name, change)
				}
			})
			b.env.restoreAppActionFocus(sw, target)
			if state.On && !active {
				btn := ui.Button("Clear saved choice").Label("Clear saved choice: " + tool.Name)
				BusyButton(btn, func() bool { return p.busy }, func() {
					b.changeShellSetup("Clear saved choice", func(backend shellsetup.Setup) error {
						return backend.SetTool(st.Shell, i, false)
					})
				})
			}
		})
	}
}

func (b *Brew) drawShellLine(st shellsetup.State) {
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
			btn := ui.Button(label).Disabled(!st.HasLine && shellChoicesWithLine(st, p.tools, noNewShellChoice) == "")
			BusyButton(btn, func() bool { return p.busy }, func() { b.askShellLine(st, target, noNewShellChoice, nil) })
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
}

func drawLodgeBashOptions(st shellsetup.State) {
	ui.Column().Style(s.Gap(frostui.SpaceXS)).Children(func() {
		frostui.Strong("Lodge sets up Bash on this account.").Style(s.Wrap(true))
		frostui.Muted("Change the prompt and shortcuts in Lodge.").Style(s.Wrap(true))
		switch {
		case st.HasMarkerLine:
			frostui.RowDivider()
			frostui.Muted("The Snow shell setup line in ~/.bashrc can still load any Snow tools you switched on.").Style(s.Wrap(true))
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
	backend, probe := p.backend, b.be.shellTools
	type read struct {
		states shellsetup.States
		tools  [len(shellsetup.Tools)]bool
	}
	Go(b.env, func() read { return read{backend.InspectAll(), availableShellTools(probe, backend)} }, func(r read) {
		p.states, p.tools, p.busy = r.states, r.tools, false
		defer b.finishShellRefresh()
		if done != nil {
			done()
		}
	})
}

const (
	recommendedShellChoices = -1
	noNewShellChoice        = -2
)

func (b *Brew) requestShellEnable(ctx *ui.Context, sh shellsetup.Shell, target appActionTarget, requested int) {
	probe := b.be.shellTools
	b.refreshShellSetup(func() {
		st, installed := b.bundles.shell.states[sh], b.bundles.shell.tools
		if st.HasLodgeSetup {
			return
		}
		selected := shellToolsToEnable(st, installed, requested)
		if !st.Available || selected == [len(shellsetup.Tools)]bool{} {
			b.env.Toast("No new shell choices can be turned on.")
			return
		}
		choice := shellToolNames(selected)
		change := func(backend shellsetup.Setup) error {
			current, tools := backend.Inspect(sh), availableShellTools(probe, backend)
			if shellToolsToEnable(current, tools, requested) != selected {
				return errors.New("available shell choices changed; try again to review setup")
			}
			if requested == recommendedShellChoices {
				return backend.RecommendInstalled(sh, selected)
			}
			return backend.SetTool(sh, requested, true)
		}
		apply := func(backend shellsetup.Setup) error {
			if current := backend.Inspect(sh); !current.HasLine {
				return errors.New("this shell no longer loads your choices; try again to review setup")
			}
			return change(backend)
		}
		switch {
		case st.HasLine:
			b.changeShellSetup("Apply shell choices", apply)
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
			b.askShellLine(st, target, requested, change)
		}
	})
}

func shellLineDetails(st shellsetup.State) []frostui.KeyValue {
	return []frostui.KeyValue{
		{Key: "File", Value: st.Path, Mono: true},
		{Key: "Line", Value: st.Line, Mono: true},
	}
}

func shellToolsToEnable(st shellsetup.State, installed [len(shellsetup.Tools)]bool, requested int) (out [len(shellsetup.Tools)]bool) {
	if requested == recommendedShellChoices {
		return st.RecommendedTools(installed)
	}
	if requested >= 0 {
		t := st.Tools[requested]
		out[requested] = installed[requested] && t.Available && (t.On || t.Conflict == "")
	}
	return out
}

func shellToolNames(selected [len(shellsetup.Tools)]bool) string {
	var names []string
	for i, on := range selected {
		if on {
			names = append(names, shellsetup.Tools[i].Name)
		}
	}
	return strings.Join(names, ", ")
}

// Adding the line activates named, installed choices, including saved links.
func shellChoicesWithLine(st shellsetup.State, installed [len(shellsetup.Tools)]bool, requested int) string {
	selected := shellToolsToEnable(st, installed, requested)
	for i, state := range st.Tools {
		selected[i] = selected[i] || installed[i] && state.Available && state.On
	}
	return shellToolNames(selected)
}

func (b *Brew) askShellLine(st shellsetup.State, target appActionTarget, requested int, enable func(shellsetup.Setup) error) {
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
		action = "Add line and turn on"
	}
	choices := shellChoicesWithLine(st, b.bundles.shell.tools, requested)
	if add {
		if choices == "" {
			return
		}
		details += "\nChoices this line can load: " + choices + "."
	}
	probe := b.be.shellTools
	b.env.askAppAction(target, frostui.Confirm{
		Title: title, Body: details, Action: action, Details: shellLineDetails(st),
		OnConfirm: func() {
			b.changeShellSetup(verb+" the shell setup line", func(backend shellsetup.Setup) error {
				if !add {
					return backend.ChangeLoader(st, false)
				}
				return backend.AddLoaderWithChoices(st, func() error {
					current, installed := backend.Inspect(st.Shell), availableShellTools(probe, backend)
					if shellChoicesWithLine(current, installed, requested) != choices {
						return errors.New("saved shell choices changed; try again to review setup")
					}
					if enable != nil {
						if err := enable(backend); err != nil {
							return err
						}
						current, installed = backend.Inspect(st.Shell), availableShellTools(probe, backend)
						if shellChoicesWithLine(current, installed, noNewShellChoice) != choices {
							return errors.New("saved shell choices changed; try again to review setup")
						}
					}
					return nil
				})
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
				b.refreshFonts()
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
