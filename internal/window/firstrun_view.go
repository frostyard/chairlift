package window

import (
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/frostui"
)

// The first-run wizard's metrics, in DIPs. Its toasts (frostui.TopToasts)
// grow as wide as the card, frostui.ToastWidth.
const (
	wizardWidth     = frostui.ToastWidth
	wizardMaxHeight = 640
)

// View draws the window: one card centered on the window's background,
// with the step indicator, the step's icon, title and description, its
// content, and the navigation buttons under it.
//
// MyGo 1.0 runs a view once. The wizard's state is plain Go state moved
// by the flow; handlers and posted results that change it bump the window's
// revision (changed). The step's content is made anew only when the step
// changes (ui.DynamicOn), so its lists keep their scroll; the parts that
// follow the state inside it, the step dots and the footer are
// ui.Dynamic over the revision. MyGo keeps the keyboard focus on the
// element in the same place, so the controls keep their place (see
// footer).
func (w *FirstRun) View() {
	c := ui.Current()
	frostui.Adapt()
	w.toaster = func(t ui.Toast) { c.AddToast(t) }
	w.openURL = c.OpenURLThen
	w.announce = c.Announce
	for _, toast := range w.toasts {
		c.AddToast(toast)
	}
	w.toasts = nil
	// At the top, with a close button: a persistent toast in MyGo's usual
	// bottom position would cover the navigation buttons.
	frostui.TopToasts(i18n.T(i18n.MsgClose))
	// Follow the introduction for each step after Welcome, including a
	// connectivity result that arrives while that step is still shown.
	// Unrelated revisions must not repeat the introduction.
	ui.Watch(w.stepAnnouncement, func(text, _ string) { c.Announce(text) })

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(frostui.SpaceXL),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		// The kit's card: the panel face over a hairline, square and with
		// no shadow, as the brand draws every card (frostui ADR-0011).
		frostui.Card().Style(s.Width(s.Fill), s.MaxWidth(wizardWidth), s.Grow(1), s.MaxHeight(wizardMaxHeight),
			s.Padding(28, 32, 24, 32), s.Gap(18)).Children(func() {
			w.follow(w.stepDots)
			ui.DynamicOn(w.currentStep, func(step firstrun.Step) {
				ui.Column().Key(step.String()).Style(s.Grow(1), s.Basis(0), s.Gap(18), s.Align(s.Stretch)).Children(func() {
					w.stepView(step)
				})
			})
			lastStep := w.flow.Current()
			w.follow(func() {
				step := w.flow.Current()
				w.footer(step, lastStep == firstrun.StepWelcome && step == firstrun.StepConnectivity)
				lastStep = step
			})
		})
	})
}

// changed has the card drawn anew: after a handler or a posted result
// moved the wizard's state.
func (w *FirstRun) changed() { w.rev.Set(w.rev.Peek() + 1) }

// follow makes what fn draws anew whenever the wizard's state changes.
func (w *FirstRun) follow(fn func()) {
	ui.Dynamic(func() {
		w.rev.Get()
		fn()
	})
}

// currentStep is the step shown, read with the revision.
func (w *FirstRun) currentStep() firstrun.Step {
	w.rev.Get()
	return w.flow.Current()
}

// stepHeading is shared by the visible hero and the spoken introduction.
func (w *FirstRun) stepHeading(step firstrun.Step) (title, description string) {
	var desc string
	switch step {
	case firstrun.StepWelcome:
		return i18n.Format(i18n.T(i18n.MsgHello), w.name), i18n.T(i18n.MsgWelcomeDesc)
	case firstrun.StepConnectivity:
		switch w.flow.Connectivity() {
		case firstrun.ConnChecking:
			title, desc = i18n.MsgCheckingConnection, i18n.MsgCheckingDesc
		case firstrun.ConnOnline:
			title, desc = i18n.MsgConnectionAvailable, i18n.MsgConnectionDesc
		case firstrun.ConnOffline:
			title, desc = i18n.MsgNoInternet, i18n.MsgOfflineDesc
		}
	case firstrun.StepStyle:
		title, desc = i18n.MsgColorScheme, i18n.MsgColorSchemeDesc
	case firstrun.StepReporting:
		title, desc = i18n.MsgReportingTitle, i18n.MsgReportingDesc
	case firstrun.StepApps:
		title, desc = i18n.MsgApplications, i18n.MsgApplicationsDesc
	case firstrun.StepProgress:
		title, desc = i18n.MsgProgress, i18n.MsgProgressDesc
	case firstrun.StepDone:
		title, desc = i18n.MsgFinished, w.done.Description
	}
	return i18n.T(title), i18n.T(desc)
}

func (w *FirstRun) stepHero(step firstrun.Step, icon frostui.HeroIcon) {
	title, desc := w.stepHeading(step)
	frostui.Hero(icon, title, desc)
}

func (w *FirstRun) stepAnnouncement() string {
	step := w.currentStep()
	if step == firstrun.StepWelcome {
		return "" // The focused Start button carries the introduction.
	}
	title, desc := w.stepHeading(step)
	text := title + "\n" + desc
	if step == firstrun.StepApps {
		text += "\n" + i18n.T(i18n.MsgSelectApps)
	}
	if step == firstrun.StepDone && w.done.Note != "" {
		text += "\n" + i18n.T(w.done.Note)
	}
	return text
}

// stepView draws the current step.
func (w *FirstRun) stepView(step firstrun.Step) {
	switch step {
	case firstrun.StepWelcome:
		w.welcomeStep()
	case firstrun.StepConnectivity:
		w.follow(w.connectivityStep)
	case firstrun.StepStyle:
		w.stepHero(firstrun.StepStyle, frostui.HeroIcon{Name: "applications-graphics"})
		w.follow(w.styleStep)
	case firstrun.StepReporting:
		w.stepHero(firstrun.StepReporting, frostui.HeroIcon{Name: "send-to"})
		w.follow(w.reportingStep)
	case firstrun.StepApps:
		w.stepHero(firstrun.StepApps, frostui.HeroIcon{Name: "system-software-install"})
		w.appsStep()
	case firstrun.StepProgress:
		w.follow(func() {
			w.stepHero(firstrun.StepProgress, frostui.HeroIcon{Name: "folder-download", Busy: !w.flow.ProgressFinished()})
		})
		w.progressStep()
	case firstrun.StepDone:
		w.doneStep()
	}
}

// stepDots is the step indicator: one dot per visible step, the current
// one drawn long in the accent. Apps joins or leaves the row as the
// connectivity check decides.
func (w *FirstRun) stepDots() {
	steps := w.flow.VisibleSteps()
	current := 0
	for i, st := range steps {
		if st == w.flow.Current() {
			current = i
		}
	}
	frostui.StepDots(len(steps), current)
}

// footer holds Back and the primary action: Install with a nonempty app
// selection, Next otherwise. Welcome and Done have their own buttons in
// the content (Start, Exit).
func (w *FirstRun) footer(step firstrun.Step, fromStart bool) {
	if step == firstrun.StepWelcome || step == firstrun.StepDone {
		return
	}
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
		// Back has a slot of its own, empty when it hides: the primary
		// action keeps its place and keyboard focus when Back comes and goes.
		ui.Box().Children(func() {
			if w.flow.CanBack() {
				back := ui.Button(i18n.T(i18n.MsgBack)).Key("back").Ref(&w.backEl).OnClick(w.goBack)
				if fromStart {
					// Next cannot take focus while connectivity is checked.
					back.AutoFocus()
				}
			}
		})
		ui.Spacer()
		label := i18n.MsgNext
		var selected string
		if step == firstrun.StepApps {
			// Count the same apps that startProgress will use, not the
			// remembered switches in categories that are off.
			count := len(w.selection.Selected())
			selected = i18n.T(i18n.MsgOneAppSelected)
			if count != 1 {
				selected = i18n.Format(i18n.T(i18n.MsgAppsSelected), strconv.Itoa(count))
			}
			if count > 0 {
				label = i18n.MsgInstall
			}
		}
		// Keep the primary button at the same position in the tree so
		// MyGo restores focus when Next becomes Install.
		ui.Box().Children(func() {
			if selected != "" {
				frostui.Muted(selected)
			}
		})
		next := frostui.PrimaryButton(i18n.T(label)).Key("next").Disabled(!w.flow.CanNext()).OnClick(w.goNext)
		if w.focusNext {
			next.AutoFocus(ui.FocusOptions{PreventScroll: true})
			// Posts can rebuild several times before layout. Keep the request
			// through those builds but not into the next frame.
			ui.AfterFrame(func() { w.focusNext = false })
		}
	})
}

// welcomeStep greets the user by name, with Start and, when GNOME Settings
// is installed, Accessibility.
func (w *FirstRun) welcomeStep() {
	ui.Column().Style(s.Grow(1), s.Gap(28), s.Justify(s.Center), s.Align(s.Stretch)).Children(func() {
		title, desc := w.stepHeading(firstrun.StepWelcome)
		frostui.Hero(frostui.HeroIcon{Logo: w.logo}, title, desc)
		ui.Column().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
			// An announcement on the first frame can be lost before a
			// screen reader attaches. Keep the introduction with focus.
			frostui.PrimaryButton(i18n.T(i18n.MsgStart)).Style(s.MinWidth(200)).
				Description(title + "\n" + desc).AutoFocus().OnClick(w.goNext)
			if w.settings {
				frostui.LabeledButton("preferences-desktop-accessibility", i18n.T(i18n.MsgAccessibility), false).Style(s.MinWidth(200)).
					OnClick(func() { w.launchSettings(firstrun.PanelAccessibility) })
			}
		})
	})
}

// connectivityStep shows the connectivity status. It is status only:
// offline, the user can go on and the Apps step is skipped.
func (w *FirstRun) connectivityStep() {
	ui.Column().Style(s.Grow(1), s.Gap(24), s.Justify(s.Center), s.Align(s.Stretch)).Children(func() {
		offline := false
		switch w.flow.Connectivity() {
		case firstrun.ConnChecking:
			w.stepHero(firstrun.StepConnectivity, frostui.HeroIcon{Busy: true})
		case firstrun.ConnOnline:
			w.stepHero(firstrun.StepConnectivity, frostui.HeroIcon{Name: "network-transmit-receive", Tone: frostui.Success})
		case firstrun.ConnOffline:
			offline = true
			w.stepHero(firstrun.StepConnectivity, frostui.HeroIcon{Name: "network-offline", Tone: frostui.Warning})
		}
		if !offline && !w.checkingAgain {
			return
		}
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Justify(s.Center)).Children(func() {
			retry := frostui.LabeledButton("view-refresh", i18n.T(i18n.MsgCheckAgain), false).Ref(&w.retryEl)
			views.BusyButton(retry, func() bool { return w.checkCancel != nil }, func() {
				w.startConnectivityCheck(true)
				w.changed()
			})
			if w.settings && offline {
				frostui.LabeledButton("network-wireless", i18n.T(i18n.MsgOpenSettings), false).
					OnClick(func() { w.launchSettings(firstrun.PanelWifi) })
			}
		})
	})
}

// styleStep offers Light and Dark as two preview tiles. A choice applies
// at once, as in first-setup.
func (w *FirstRun) styleStep() {
	c := ui.Current()
	shown := w.chosen
	if shown == "" {
		// Before the first choice the step shows the desktop's scheme, as
		// the GTK window read its style manager.
		shown = firstrun.SchemeLight
		if c.Theme().Dark {
			shown = firstrun.SchemeDark
		}
	}
	ui.Row().Style(s.Gap(frostui.SpaceL), s.Justify(s.Center)).Role(ui.RoleRadioGroup).Label(i18n.T(i18n.MsgColorScheme)).Children(func() {
		for _, t := range []struct {
			scheme         firstrun.ColorScheme
			label, tooltip string
		}{
			{firstrun.SchemeLight, i18n.T(i18n.MsgLight), i18n.T(i18n.MsgLightMode)},
			{firstrun.SchemeDark, i18n.T(i18n.MsgDark), i18n.T(i18n.MsgDarkMode)},
		} {
			selected := t.scheme == shown
			scheme := t.scheme
			schemeTile(scheme == firstrun.SchemeDark, t.label, t.tooltip, selected).Key(string(scheme)).OnClick(func() {
				// Choosing the scheme that shows already changes nothing, as
				// a toggle that is already active.
				if !selected {
					w.applyColorScheme(scheme)
				}
			})
		}
	})
}

// schemeTile is a radio tile with a small drawing of a window in the light
// or dark theme, and its label under it. The chosen tile is the selected
// row of the brand: the selected fill inside an accent hairline.
func schemeTile(dark bool, label, tooltip string, selected bool) ui.Element {
	c := ui.Current()
	preview := schemePreview(c, dark)
	border, face := s.Palette.Border, s.Color{}
	icon, color := "radio", s.Palette.TextMuted
	if selected {
		border, face = s.Palette.Accent, frostui.ColorsOf(c.Theme()).SelectedFill
		icon, color = "object-select", s.Palette.Accent
	}
	tile := ui.ButtonBase().Role(ui.RoleRadio).Checked(selected).Label(label).Tooltip(tooltip).Style(s.Cursor(s.CursorPointer))
	tile.Children(func() {
		ui.Column().Style(s.Gap(10), s.Padding(10), s.Radius(frostui.RadiusCard), s.Background(face), s.BorderWidth(1), s.BorderColor(border),
			s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(196), s.Height(118)).Draw(func(p *ui.Painter, r ui.Rect) {
				drawWindowSketch(p, r, preview)
			})
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				frostui.Icon(icon).Style(s.TextColor(color))
				frostui.Strong(label).Style(s.SingleLine(true))
			})
		})
	})
	return tile
}

// schemePreview is the theme a scheme tile draws its window in: the kit's
// Frostyard theme of that darkness with the desktop's preferences but not
// its accent, as frostui.Adapt sets the window's own theme.
func schemePreview(c *ui.Context, dark bool) *ui.Theme {
	p := c.Preferences()
	p.Accent = s.Color{}
	return frostui.FrostyardTheme(dark).WithPreferences(p)
}

// drawWindowSketch paints a tiny window in theme pt, as the brand draws
// one: the chrome's title bar and side bar, and a square card on the panel
// face over a hairline, with two lines of text and a primary button in the
// accent. The kit dropped the card and button gradients with MyGo 1.0
// (frostui ADR-0022), so the sketch draws what the window now shows.
func drawWindowSketch(p *ui.Painter, r ui.Rect, pt *ui.Theme) {
	const bar = 18
	k := frostui.ColorsOf(pt)
	radius := pt.Radius
	p.Fill(r, pt.Background, radius)
	p.FillRadii(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: bar}, [4]float32{radius, radius, 0, 0}, k.Chrome)
	for i := range 3 {
		p.Fill(ui.Rect{X: r.X + r.W - 14 - float32(i)*10, Y: r.Y + 6, W: 6, H: 6}, pt.TextMuted.Alpha(0.5), 3)
	}
	side := ui.Rect{X: r.X, Y: r.Y + bar, W: r.W * 0.28, H: r.H - bar}
	p.FillRadii(side, [4]float32{0, 0, 0, radius}, k.Chrome)
	for i := range 3 {
		p.Fill(ui.Rect{X: side.X + 8, Y: side.Y + 10 + float32(i)*12, W: side.W - 16, H: 5}, pt.TextMuted.Alpha(0.45), frostui.RadiusChip)
	}
	card := ui.Rect{X: side.X + side.W + 10, Y: r.Y + bar + 10, W: r.W - side.W - 20, H: r.H - bar - 20}
	p.Fill(card, k.Panel, frostui.RadiusCard)
	p.Border(card, pt.Border, 1, frostui.RadiusCard)
	p.Fill(ui.Rect{X: card.X + 8, Y: card.Y + 10, W: card.W * 0.62, H: 6}, pt.Text.Alpha(0.75), frostui.RadiusChip)
	p.Fill(ui.Rect{X: card.X + 8, Y: card.Y + 22, W: card.W * 0.42, H: 5}, pt.TextMuted.Alpha(0.6), frostui.RadiusChip)
	p.Fill(ui.Rect{X: card.X + 8, Y: card.Y + card.H - 18, W: 40, H: 10}, pt.Accent, frostui.RadiusChip)
	p.Border(r, pt.Border, 1, radius)
}

// appsStep lists the configured applications: one section per category
// with a switch that turns the whole category on or off, and one row with
// a switch per application while its category is on. It shows no icons and
// fetches nothing from the network.
func (w *FirstRun) appsStep() {
	if w.apps == nil {
		return
	}
	frostui.Muted(i18n.T(i18n.MsgSelectApps)).Style(s.TextAlign(s.Center))
	ui.ScrollView().Style(s.Grow(1), s.Basis(0)).Children(func() {
		ui.Column().Style(s.Gap(frostui.SpaceM), s.Align(s.Stretch), s.Padding(0, 4, 0, 0)).Children(func() {
			for _, category := range w.apps.Categories {
				key := category.Key
				title := i18n.T(category.Title)
				on := ui.NewSignal(w.selection.CategoryOn(key))
				installable := slices.ContainsFunc(category.Apps, func(app firstrun.App) bool {
					return !w.selection.Installed(app.ID) && !w.selection.Hidden(app.ID)
				})
				ui.Column().Key("category:"+key).Style(s.Radius(frostui.RadiusCard), s.Background(s.Palette.Background),
					s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Align(s.Stretch)).Children(func() {
					ui.Row().Style(s.Gap(frostui.SpaceM), s.Padding(12, 14), s.Align(s.Center)).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							frostui.Strong(title)
							if category.Subtitle != "" {
								frostui.Muted(i18n.T(category.Subtitle))
							}
						})
						if installable {
							ui.Switch(on, "").Label(title).OnChange(func() {
								w.selection.SetCategory(key, on.Peek())
								w.changed()
							})
						}
					})
					w.appInstalledRows(category)
					if installable {
						ui.Show(on, func() {
							w.appMissingRows(category)
						})
					}
				})
			}
		})
	})
}

// appRows draws one row with a switch per application of category.
func (w *FirstRun) appInstalledRows(category firstrun.Category) {
	for _, app := range category.Apps {
		if w.selection.Installed(app.ID) {
			w.appRow(category, app, true)
		}
	}
}

func (w *FirstRun) appMissingRows(category firstrun.Category) {
	for _, app := range category.Apps {
		if !w.selection.Installed(app.ID) && !w.selection.Hidden(app.ID) {
			w.appRow(category, app, false)
		}
	}
}

func (w *FirstRun) appRow(_ firstrun.Category, app firstrun.App, installed bool) {
	id := app.ID
	ui.Column().Key("app:" + id).Style(s.Align(s.Stretch)).Children(func() {
		frostui.RowDivider()
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Padding(10, 14, 10, 28), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(1)).Children(func() {
				frostui.Body(app.Name).Style(s.SingleLine(true))
				frostui.Caption(id).Style(s.Font("monospace"), s.SingleLine(true))
			})
			if installed {
				frostui.Muted(i18n.T(i18n.MsgAlreadyInstalled))
				return
			}
			on := ui.NewSignal(w.selection.AppOn(id))
			ui.Switch(on, "").Label(app.Name).OnChange(func() {
				w.selection.SetApp(id, on.Peek())
				w.changed()
			})
		})
	})
}

// progressStep lists the planned actions, each with its state: waiting,
// a spinner while it runs, then a check or a warning.
func (w *FirstRun) progressStep() {
	if len(w.actions) == 0 {
		return
	}
	w.follow(func() {
		views.DrawInstallFraction(w.states)
	})
	// The list is made anew inside the scroll view, which keeps its
	// place.
	ui.ScrollView().Style(s.Grow(1), s.Basis(0)).Children(func() {
		w.follow(func() { views.DrawInstallProgress(w.actions, w.states) })
	})
}

// doneStep says the first run finished, with Exit and, when an action or
// the completion failed, the warning icon and the error log.
func (w *FirstRun) doneStep() {
	done := w.done
	icon := frostui.HeroIcon{Name: "object-select", Tone: frostui.Success}
	if done.Warning {
		icon = frostui.HeroIcon{Name: "dialog-warning", Tone: frostui.Warning}
	}
	ui.Column().Style(s.Grow(1), s.Gap(24), s.Justify(s.Center), s.Align(s.Stretch)).Children(func() {
		w.stepHero(firstrun.StepDone, icon)
		if done.Note != "" {
			frostui.Muted(i18n.T(done.Note)).Style(s.TextAlign(s.Center))
		}
		ui.Row().Style(s.Justify(s.Center)).Children(func() {
			frostui.PrimaryButton(i18n.T(i18n.MsgExit)).Style(s.MinWidth(200)).AutoFocus().OnClick(w.exit)
		})
		if len(done.Entries) == 0 {
			return
		}
		ui.Column().Style(s.Padding(10, 14), s.Radius(frostui.RadiusCard), s.Background(s.Palette.Background), s.BorderWidth(1),
			s.BorderColor(s.Palette.Border), s.Align(s.Stretch)).Children(func() {
			ui.Collapsible(i18n.T(i18n.MsgErrorLog), w.errorLogOpen, func() {
				ui.ScrollView().Style(s.MaxHeight(180)).Children(func() {
					ui.Column().Style(s.Gap(frostui.SpaceS), s.Padding(frostui.SpaceS, 0, 0, 0), s.Align(s.Stretch)).Children(func() {
						for i, entry := range done.Entries {
							ui.Column().Key(i).Style(s.Gap(2)).Children(func() {
								frostui.Strong(entry.Title).Selectable()
								frostui.Mono(entry.Message).Selectable()
							})
						}
					})
				})
			})
		})
	})
}
