package views

import (
	"context"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/whatsnew"
	"github.com/frostyard/frostui"
)

type waitingImageNotes struct {
	whatsnew.Waiting
	digest string
}

func (s *System) readWaitingNotes(digest string) waitingImageNotes {
	return waitingImageNotes{Waiting: s.runningNotes.ReadWaiting(s.notesRoot, digest), digest: digest}
}

func (s *System) startImageNotes(ctx context.Context) {
	running, root := s.runningNotes, s.notesRoot
	if !running.Available() {
		return
	}
	Go(s.env, func() []whatsnew.BootChange { return running.ReadHistory(root) }, func(history []whatsnew.BootChange) {
		s.packageHistory = history
	})
	if s.wantsDeployments() {
		return // The shared deployment refresh also supplies waiting notes.
	}
	// Reuse the same stage evidence, but publish only the notes. This is a
	// startup snapshot, not the stager observation or a shared status refresh.
	Go(s.env, func() waitingImageNotes {
		readCtx, cancel := context.WithTimeout(ctx, bootc.DefaultTimeout)
		defer cancel()
		return s.readDeploymentsAfterRollback(readCtx).waitingNotes
	}, func(waiting waitingImageNotes) {
		if ctx.Err() == nil {
			s.privateWaiting = waiting
		}
	})
}

func (s *System) waitingNotes() waitingImageNotes {
	if s.wantsDeployments() {
		return s.deps.waitingNotes
	}
	return s.privateWaiting
}

type whatsNewPage struct {
	system *System
	// Keep an expanded comparison open across unrelated window redraws.
	open map[string]bool
}

func (p *whatsNewPage) View(_ EntryFocus) {
	running := p.system.runningNotes
	frostui.PageHeader("What's new", running.ImageName()+", day by day, newest first", nil)
	loc := time.Local
	now := p.system.now().In(loc)
	waiting := p.system.waitingNotes()
	if len(waiting.Notes) > 0 || (waiting.Packages != nil && len(waiting.Packages.Changes) > 0) {
		frostui.Card().Key("waiting").Children(func() {
			const when = "After the next restart"
			frostui.CardHeader(when, "Downloaded and ready. Restart when it suits you.", func() {
				frostui.Pill("Comes with restart", frostui.Warning)
			})
			restartGuidance()
			p.days(whatsnew.Days(waiting.Notes, nil, loc), now)
			if waiting.Packages != nil {
				frostui.RowDivider()
				whatsNewRow("Packages", func() {
					p.packages("waiting:"+waiting.digest, "What this update changes on this computer", when, waiting.Packages)
				})
			}
		})
	}
	frostui.Card().Key("running").Children(func() {
		frostui.CardHeader("On this computer", "This is running now.", func() {
			frostui.IconPill("object-select", "You have this", frostui.Accent)
		})
		days := whatsnew.Days(running.Notes(), p.system.packageHistory, loc)
		p.days(days, now)
		if len(days) == 0 {
			frostui.Muted("This image has no recent notes.")
		}
	})
}

func (p *whatsNewPage) days(days []whatsnew.Day, now time.Time) {
	for _, day := range days {
		frostui.RowDivider().Key("divider:" + day.Date)
		date, _ := time.Parse(time.DateOnly, day.Date)
		label, packageSubtitle := date.Format("Monday 2 January"), "Package changes on this computer that day"
		if day.Date == now.Format(time.DateOnly) {
			label, packageSubtitle = date.Format("Today, 2 January"), "Package changes on this computer today"
		} else if date.Year() != now.Year() {
			label = date.Format("2 January 2006")
		}
		whatsNewRow(label, func() {
			for _, note := range day.Notes {
				text := note.Text
				if note.Category == "Security" {
					text = "Security: " + text
				}
				ui.Row().Key(note.ID).Style(s.Gap(frostui.SpaceS), s.Align(s.Start)).Children(func() {
					frostui.Toned("•", frostui.Accent).AccessHidden(true)
					frostui.Body(text).Style(s.Grow(1), s.Wrap(true))
				})
			}
			for _, boot := range day.Boots {
				subtitle, when := packageSubtitle, label
				if len(day.Boots) > 1 {
					at := " at " + boot.At.In(now.Location()).Format("15:04")
					subtitle += at
					when += at
				}
				p.packages("boot:"+boot.Sequence, subtitle, when, boot.Packages)
			}
		})
	}
}

func whatsNewRow(label string, content func()) {
	ui.Row().Key(label).Style(s.Gap(frostui.SpaceM), s.Align(s.Start)).Children(func() {
		frostui.Strong(label).Role(ui.RoleHeading).Style(s.Width(190), s.Shrink(0), s.Wrap(true))
		ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS), s.Align(s.Stretch)).Children(content)
	})
}

func (p *whatsNewPage) packages(key, subtitle, when string, diff *whatsnew.PackageDiff) {
	ui.Column().Key(key).Style(s.Gap(frostui.SpaceXS), s.Align(s.Stretch)).Children(func() {
		frostui.Muted(subtitle)
		if len(diff.Changes) == 0 {
			frostui.Muted("No package changes")
			return
		}
		for _, pkg := range diff.Changes {
			if pkg.Key {
				name := packageDisplayName(pkg.Name)
				// A text role makes both visible columns read as one label.
				ui.Row().Key(pkg.Name).Role(ui.RoleText).Label(packageChangeLabel(name, pkg, when)).
					Style(s.Gap(frostui.SpaceS), s.Align(s.Start)).Children(func() {
					frostui.Body(name).Style(s.Width(205), s.Shrink(0), s.Wrap(true))
					frostui.Mono(packageTransition(pkg)).Style(s.Grow(1), s.Wrap(true))
				})
			}
		}
		open := ui.NewSignal(p.open[key])
		label := fmt.Sprintf("All %d package changes", len(diff.Changes))
		if len(diff.Changes) == 1 {
			label = "Show the package change"
		}
		ui.Row().Children(func() {
			ui.ButtonBase().Style(s.Direction(s.Horizontal), s.Gap(frostui.SpaceXS), s.Align(s.Center),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover))).
				Label(label).Description(subtitle).Expanded(open).OnClick(func() {
				on := !open.Peek()
				if p.open == nil {
					p.open = make(map[string]bool)
				}
				p.open[key] = on
				open.Set(on)
			}).Children(func() {
				ui.Show(open, func() { frostui.Icon("pan-down") }, func() { frostui.Icon("pan-end") })
				frostui.Toned(label, frostui.Accent)
			})
		})
		ui.Show(open, func() {
			ui.Column().Style(s.Align(s.Stretch), s.Padding(frostui.SpaceM), s.Background(s.Palette.Background),
				s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
				for _, pkg := range diff.Changes {
					frostui.Mono(pkg.Name + "  " + packageTransition(pkg)).Key(pkg.Name).Style(s.Wrap(true)).
						Label(packageChangeLabel(pkg.Name, pkg, when))
				}
			})
		})
	})
}

func packageDisplayName(name string) string {
	switch name {
	case "frostyard-chairlift":
		return launchmode.DisplayName
	case "frostyard-updex":
		return "updex (add-ons)"
	case "gnome-shell":
		return "GNOME Shell"
	case "firmware-amd-graphics":
		return "AMD graphics firmware"
	default:
		return name
	}
}

func packageTransition(pkg whatsnew.PackageChange) string {
	switch {
	case pkg.From == "":
		return "Added " + pkg.To
	case pkg.To == "":
		return "Removed " + pkg.From
	default:
		return pkg.From + " → " + pkg.To
	}
}

func packageChangeLabel(name string, pkg whatsnew.PackageChange, when string) string {
	var change string
	switch {
	case pkg.From == "":
		change = "added at version " + pkg.To
	case pkg.To == "":
		change = "removed version " + pkg.From
	default:
		change = "changed from " + pkg.From + " to " + pkg.To
	}
	return name + ", " + change + ". " + when
}

func (p *whatsNewPage) Commands() []frostui.Command   { return nil }
func (p *whatsNewPage) Badge() (string, frostui.Tone) { return "", frostui.Neutral }

// imageNotesLink is a single navigation line; its count is the number of
// waiting notes, not packages, jobs, or separate updates.
func (src *imageSource) imageNotesLink() {
	count := len(src.s.deps.waitingNotes.Notes)
	if count == 0 {
		return
	}
	label := fmt.Sprintf("%d changes come with the restart", count)
	if count == 1 {
		label = "1 change comes with the restart"
	}
	ui.Row().Children(func() {
		frostui.Body(label).Style(s.TextColor(s.Palette.Accent), s.Cursor(s.CursorPointer)).
			Role(ui.RoleLink).Focusable().Description("Open What's new").
			OnClick(func() { src.s.env.Navigate(navigation.WhatsNew) })
	})
}
