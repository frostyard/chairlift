package views

import (
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/problems"
	"github.com/frostyard/chairlift/internal/reporting"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// reportsColumnWidth is the width of the reporting card beside the
// problem lists.
const reportsColumnWidth = 320

// problemsView is the Problems page: the problem lists on the left, the
// reporting card on the right.
type problemsView struct{ p *Problems }

// NewProblemsPage returns the Problems page.
func NewProblemsPage(s *Store) Page { return &problemsView{p: s.Problems} }

// Badge is the number of problems shown, as a warning.
func (v *problemsView) Badge() (string, frostui.Tone) {
	if n := v.p.Summary().Count; n > 0 {
		return strconv.Itoa(n), frostui.Warning
	}
	return "", frostui.Neutral
}

// Commands are the page's palette entries: reload, turn reports on or off,
// and in Auto mode, send the pending reports.
func (v *problemsView) Commands() []frostui.Command {
	p := v.p
	var cmds []frostui.Command
	if p.dataOn() {
		cmds = append(cmds, frostui.Command{
			ID: "problems-reload", Title: "Reload problems", Group: "Problems", Icon: "view-refresh",
			Hint: "refresh snosi-health crashes", Disabled: p.loading || !p.started, Reason: "loading", Run: p.Reload,
		})
	}
	if p.reportingOn {
		title := "Turn problem reports on"
		if p.consentCopy().Allows() {
			title = "Turn problem reports off"
		}
		cmds = append(cmds, frostui.Command{
			ID: "problems-reporting", Title: title, Group: "Problems", Icon: "mail-send",
			Hint: "consent send problem reports", Disabled: !p.reportingLoaded, Reason: "loading",
			Run: func() { p.onReportingSwitched(!p.consentCopy().Allows()) },
		})
		if consent := p.consentCopy(); consent.Allows() && consent.Mode == reporting.ModeAuto {
			reason := p.sendPendingBlocked()
			cmds = append(cmds, frostui.Command{
				ID: "problems-send-pending", Title: pageview.ReportingSendPending, Group: "Problems", Icon: "mail-send",
				Disabled: reason != "", Reason: reason, Run: func() { p.runAutomaticReports(true) },
			})
		}
	}
	return cmds
}

// View makes the page.
func (v *problemsView) View(entry EntryFocus) {
	p := v.p
	now := p.env.Now()
	system := p.shownSystem()
	shown := len(system) + len(p.apps)
	subtitle := pageview.ProblemsSubtitle(shown, p.loaded, p.dataOn(), p.reportingOn, p.consentCopy())
	frostui.PageHeader("Problems", subtitle, func() {
		if p.dataOn() {
			reload := frostui.IconButton("view-refresh", "Reload problems")
			BusyButton(reload, func() bool { p.env.Version(); return p.loading || !p.started }, p.then(p.Reload))
			entry.Offer(reload)
		}
	})
	ui.Row().Style(s.Gap(frostui.SpaceL), s.Align(s.Start), s.Wrap(true)).Children(func() {
		if p.dataOn() {
			ui.Column().Key("problem-lists").Style(s.Grow(1), s.Basis(0), s.MinWidth(420), s.Gap(10), s.Align(s.Stretch)).Children(func() {
				filter := ui.SearchField(p.filter).Placeholder("Filter problems by name, kind, or text").Label("Filter problems")
				if p.focusFilter {
					filter.AutoFocus()
					// A fast dismiss write can rebuild the field again before
					// AutoFocus runs. Only the rendered field consumes the request.
					ui.AfterFrame(func() { p.focusFilter = false })
				}
				ui.Dynamic(func() {
					query := p.filter.Get()
					if p.systemOn {
						status := p.systemStatus(now)
						notes := pageview.ProblemsSystemNotes(p.outcome, p.generated, len(p.shownSystem()), p.systemHidden, now, p.loc)
						p.section(systemProblems, "computer", pageview.ProblemsSystemSection, pageview.ProblemsSystemSectionNote, notes, status, p.shownIn(systemProblems, query), now)
					}
					if p.appsOn {
						status := p.appsStatus()
						notes := pageview.ProblemsAppsNotes(p.appsHidden)
						p.section(appProblems, "avatar-default", pageview.ProblemsAppsSection, pageview.ProblemsAppsSectionNote, notes, status, p.shownIn(appProblems, query), now)
					}
				})
			})
		}
		if p.reportingOn {
			width := s.Width(reportsColumnWidth)
			if !p.dataOn() {
				width = s.MaxWidth(560)
			}
			ui.Column().Key("reports").Style(s.Gap(frostui.SpaceL), s.Align(s.Stretch), width, s.When(!p.dataOn(), s.Grow(1))).Children(func() {
				p.reportsCard(now, entry)
			})
		}
	})
	p.dialogView()
}

// section makes one problem list: its header with the status notes, then
// "Loading…", the status row that stands for no items, or the cards.
func (p *Problems) section(key problemSection, icon, title, note string, notes []string, status pageview.ProblemsStatus, items []problems.Item, now time.Time) {
	ui.Column().Key(key).Style(s.Gap(10), s.Align(s.Stretch), s.Padding(0, 0, 6, 0)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			frostui.SectionHeader(frostui.SectionHead{Icon: icon, Title: title, Note: note, Aside: strings.Join(notes, " · "), Quiet: true}).Style(s.Grow(1), s.MinWidth(0))
			if p.loaded && status.Empty == nil && len(items) != 0 {
				label := pageview.DismissShownLabel(len(items))
				frostui.LabeledButton("view-conceal", label, false).Label(label + " in " + title).
					Disabled(p.dismissShownBlocked()).OnClick(func() { p.confirmDismissShown(key, title, items) })
			}
		})
		switch {
		case !p.loaded:
			frostui.Loading(pageview.ProblemsLoading)
		case status.Empty != nil:
			p.emptyCard(*status.Empty, len(items) == 0 && p.outcome != problems.SourceUnreadable && p.outcome != problems.SourceMalformed)
		case len(items) == 0:
			p.emptyCard(pageview.ProblemsNoMatch(), true)
		default:
			ids := map[string]int{}
			for _, it := range items {
				// A broken file may repeat an id: the key stays unique.
				n := ids[it.ID]
				ids[it.ID] = n + 1
				p.problemCard(problemKey{it.ID, n}, it, now)
			}
		}
	})
}

// problemKey identifies a card among its siblings.
type problemKey struct {
	id string
	n  int
}

// emptyCard stands for an empty list or missing or unreadable results.
func (p *Problems) emptyCard(row pageview.Row, fine bool) {
	icon := "dialog-information"
	if row.Title == pageview.ProblemsNoneFound {
		icon = "object-select"
	}
	if !fine {
		icon = "dialog-warning"
	}
	frostui.Card().Style(s.Padding(4)).Children(func() {
		frostui.Empty(icon, row.Title, row.Subtitle)
	})
}

// problemIcon is the icon of a problem's kind.
func problemIcon(it problems.Item) string {
	if !it.KnownKind {
		return "dialog-question"
	}
	switch it.Kind {
	case problems.KindIntegrityError:
		return "security-low"
	case problems.KindBootedOlderImage:
		return "document-open-recent"
	case problems.KindUnitFailed:
		return "network-server"
	case problems.KindTPMUnlock:
		return "dialog-password"
	case problems.KindCrash:
		return "application-x-executable"
	case problems.KindAppProblem:
		return "dialog-information"
	case problems.KindUpdateStageFailed:
		return "software-update-urgent"
	case problems.KindSysextUpdateFailed:
		return "application-x-addon"
	}
	return "dialog-warning"
}

// severityTone is the tone of a severity.
func severityTone(s pageview.Severity) frostui.Tone {
	switch s {
	case pageview.SeverityDanger:
		return frostui.Danger
	case pageview.SeverityWarning:
		return frostui.Warning
	}
	return frostui.Accent
}

// problemCard makes one problem as a card that a click expands: its icon,
// title and "subject · last seen" line, how often it happened, and when
// open, what it means, the recorded values, the local details and its
// actions. p.open keeps which cards are open across rebuilds.
func (p *Problems) problemCard(key problemKey, it problems.Item, now time.Time) {
	text := pageview.ProblemCardText(it, now, p.loc)
	id := it.ID
	open := ui.NewSignal(p.open[id])
	frostui.DisclosureCard(open, frostui.Disclosure{
		Icon: problemIcon(it), Title: text.Title, Subtitle: text.Subtitle,
		Trailing: func() {
			if !it.LocalCrashGroup() {
				frostui.Pill(text.Count, severityTone(text.Severity))
			}
		},
		Body: func() { p.problemBody(it, text) },
		OnToggle: func(o bool) {
			if o {
				p.open[id] = true
				p.env.say(pageview.ProblemExplanation(it))
			} else {
				delete(p.open, id)
			}
		},
	}).Key(key)
}

// problemBody is an open card's content: pageview.ProblemDetails (the
// hint, the recorded values, what this computer adds), when it was first
// seen, and Copy details, Report… and Dismiss.
func (p *Problems) problemBody(it problems.Item, text pageview.ProblemCard) {
	c := ui.Current()
	details := pageview.ProblemDetails(it)
	if len(details) > 0 {
		frostui.Body(details[0].Subtitle).Style(s.Wrap(true))
	}
	if len(details) > 1 {
		// The details sit on the kit's code face, as the console does,
		// inside a hairline.
		code := func() s.Color { return frostui.ColorsOf(c.Theme()).Code }
		ui.Column().Style(s.Padding(10, 12), s.Radius(frostui.RadiusChip), s.Background(code), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Gap(frostui.SpaceS), s.Align(s.Stretch)).Children(func() {
			for i, row := range details[1:] {
				ui.Column().Key(i).Style(s.Gap(3), s.Align(s.Stretch)).Children(func() {
					frostui.Caption(row.Title)
					if row.Title == pageview.ProblemFoldersTitle {
						ui.TextArea(ui.NewSignal(row.Subtitle)).ReadOnly(true).Lines(1, 10).
							Label(row.Title).Style(s.Font("monospace"), s.FontSize(textSize(12)), s.MinHeight(0))
					} else {
						frostui.Mono(row.Subtitle).Style(s.Wrap(true)).Selectable()
					}
				})
			}
		})
	}
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center), s.Wrap(true)).Children(func() {
		frostui.Muted(text.FirstSeen).Style(s.Grow(1))
		frostui.LabeledButton("edit-copy", "Copy details", false).OnClick(p.then(func() {
			p.copyDetails(c.WriteClipboard, it, text.Title)
		}))
		switch {
		case p.reported[it.ID]:
			frostui.LabeledButton("object-select", pageview.ReportedLabel, false).Disabled(true)
		case p.reportOffered(it):
			frostui.LabeledButton("mail-send", pageview.ReportButtonLabel, false).Disabled(p.reportBusy[it.ID]).OnClick(p.then(func() {
				p.reportItem(it, text.Title)
			}))
		}
		label := "Dismiss"
		if it.LocalCrashGroup() {
			label = "Dismiss group"
		}
		frostui.LabeledButton("view-conceal", label, false).Disabled(p.batchBusy || p.dismissing[it.ID]).OnClick(p.then(func() {
			p.dismiss(it, text.Title)
		}))
	})
}

// reportsCard is the reporting card: the consent switch, the mode, the
// limits, the send or weekly count action, the privacy link and the sent
// reports.
func (p *Problems) reportsCard(now time.Time, entry EntryFocus) {
	consent := p.consentCopy()
	state := p.stateCopy()
	description := pageview.ReportingDescription(consent)
	if p.reportingEndpointErr != nil {
		description = pageview.ReportingEndpointInvalid
	}
	frostui.Card().Style(s.Gap(14)).Children(func() {
		frostui.CardHeader(pageview.ReportingCardTitle, description, nil)

		// Both controls show the in-memory consent, including a choice
		// made for this rehearsal only.
		on := ui.NewSignal(consent.Allows())
		switchRow := frostui.SwitchRow(pageview.ReportingSwitchTitle, "", on).Key("reporting-switch").Disabled(!p.reportingLoaded).OnChange(p.then(func() {
			p.onReportingSwitched(on.Peek())
		}))
		if p.reportingLoaded {
			entry.Offer(switchRow)
		}

		mode := ui.NewSignal(modeIndex(consent.Mode))
		ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
			frostui.Caption(pageview.ReportingModeTitle)
			// Keep each segment at its natural width; move the second to
			// a new row when larger text makes the pair too wide.
			ui.Segmented(mode, pageview.ReportingModeAsk, pageview.ReportingModeAuto).Key("reporting-mode").Style(s.Wrap(true)).
				Label(pageview.ReportingModeTitle).Disabled(!p.reportingLoaded || !consent.Allows()).OnChange(p.then(func() {
				p.onReportingModeSelected(modeOf(mode.Peek()))
			}))
		})
		if p.env.DryRun {
			frostui.Muted(i18n.T(i18n.MsgReportingPreview)).Style(s.Wrap(true))
		}
		frostui.Muted(pageview.ReportingLimits()).Style(s.Wrap(true))

		if consent.Allows() && consent.Mode == reporting.ModeAuto {
			blocked := p.sendPendingBlocked()
			b := frostui.LabeledButton("mail-send", pageview.ReportingSendPending, false).Disabled(blocked != "").OnClick(p.then(func() {
				p.runAutomaticReports(true)
			}))
			if blocked != "" {
				b.Tooltip("Not now: " + blocked)
			}
		}
		if row, offered := pageview.ReportingCountRow(consent, state, now); offered {
			ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					frostui.Strong(row.Title)
					frostui.Muted(row.Subtitle).Style(s.Wrap(true))
				})
				ui.Button(pageview.ReportingCountAction).OnClick(p.then(p.reviewWeeklyCount))
			})
		}

		what := pageview.ReportingWhat()
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			frostui.Icon("web-browser").Style(s.TextColor(s.Palette.TextMuted))
			p.env.ExternalLink(what.Title, what.Subtitle).Tooltip(what.Subtitle)
		})

		frostui.RowDivider()
		p.sentList(consent, state)
	})
}

// sentList shows how many reports were sent and, opened, each with its
// date, kind and report ID (pageview.SentRows: newest first, at most 50).
func (p *Problems) sentList(consent reporting.Consent, state *reporting.State) {
	rows := pageview.SentRows(state, p.loc)
	summary := pageview.ReportingSentSummary(state)
	if len(rows) == 0 {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			frostui.Icon("document-send").Style(s.TextColor(s.Palette.TextMuted))
			frostui.Muted(summary)
		})
		return
	}
	open := ui.NewSignal(p.sentOpen)
	ui.Collapsible(summary, open, func() {
		ui.ScrollView().Style(s.MaxHeight(260)).TrackScroll(p.sentScroll).Children(func() {
			ui.Column().Style(s.Gap(frostui.SpaceS), s.Align(s.Stretch), s.Padding(frostui.SpaceS, 0, 0, 0)).Children(func() {
				for i, row := range rows {
					ui.Column().Key(i).Style(s.Gap(2), s.Align(s.Stretch)).Children(func() {
						frostui.Body(row.Title).Style(s.FontSize(textSize(12.5)))
						frostui.Caption(row.Subtitle).Style(s.Font("monospace")).Selectable()
					})
				}
			})
		})
	}).Key("sent-reports").Disabled(!consent.Allows()).OnChange(func() { p.sentOpen = open.Peek() })
}

// dialogView makes the Report dialog while it is open: the report's text,
// exactly the bytes Send posts, in a scrollable monospaced box.
func (p *Problems) dialogView() {
	if !p.dialog.open {
		return
	}
	d := p.dialog
	shown := ui.NewSignal(&frostui.CodeText{
		Title: d.title, Summary: pageview.ReportSummary(d.report.Kind), Text: d.report.Text(), Action: "Send",
	})
	frostui.CodeDialog(shown, func(*frostui.CodeText) { p.then(p.sendDialogReport)() },
		func(*frostui.CodeText) { p.then(p.cancelReport)() })
}

// then returns fn followed by a rebuild of the page, for a handler that
// changes the page's plain state.
func (p *Problems) then(fn func()) func() {
	return func() {
		fn()
		p.env.Changed()
	}
}
