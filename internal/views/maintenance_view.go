package views

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// maintenancePage draws Maintenance: the cleanups, the free space and the
// deployments.
type maintenancePage struct{ st *Store }

// NewMaintenancePage returns the Maintenance page.
func NewMaintenancePage(s *Store) Page { return &maintenancePage{st: s} }

func (p *maintenancePage) View(entry EntryFocus) {
	m := p.st.Maint
	if entry != nil {
		m.rollback.focusTarget = ""
	}
	if m.rollback.focusTarget != "" {
		// Expire the request even if the button is gone at redraw.
		ui.AfterFrame(func() { m.rollback.focusTarget = "" })
	}
	disk := m.disk()
	sub := "Clean up what the system no longer needs"
	if disk.Total > 0 {
		sub = fmt.Sprintf("%s free of %s", sysinfo.FormatBytes(disk.Free), sysinfo.FormatBytes(disk.Total))
	}
	cleanups := m.Cleanups()
	idle := m.idle()
	frostui.PageHeader("Maintenance", sub, func() {
		if len(m.ready()) == 0 {
			return
		}
		b := frostui.LabeledButton("user-trash", "Clean everything", true).Disabled(len(idle) == 0).OnClick(p.then(m.AskEverything))
		if len(idle) == 0 {
			b.Tooltip("Every cleanup is running or waiting")
		} else {
			entry.Offer(b)
		}
	})
	info := m.info()
	deployments := m.env.Enabled("system_page", "bootc_status_group") && info.Booted.Present
	ui.Row().Style(s.Gap(maintCardGap), s.Align(s.Start), s.Wrap(true)).Children(func() {
		frostui.Card().Style(s.Grow(2), s.Basis(0), s.MinWidth(440)).Children(func() {
			p.cleanupCard(cleanups)
		})
		if disk.Total == 0 && !deployments {
			return
		}
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(300), s.Gap(maintCardGap), s.Align(s.Stretch)).Children(func() {
			if disk.Total > 0 {
				maintFreeSpaceCard(disk)
			}
			if deployments {
				maintDeploymentsCard(m, info)
			}
		})
	})
}

// maintCardGap is the gap between the page's cards.
const maintCardGap = 16

func (p *maintenancePage) cleanupCard(cleanups []cleanup) {
	frostui.CardHeader("Clean up", "Each cleanup asks first, then runs as a job; its output goes to the console", nil)
	if len(cleanups) == 0 {
		frostui.Empty("user-trash", "Nothing to clean up here", "No cleanup is set up, and neither Homebrew nor Flatpak is installed.")
		return
	}
	for _, cl := range cleanups {
		ui.Column().Key(cl.Key).Style(s.Gap(frostui.SpaceS+2), s.Align(s.Stretch)).Children(func() {
			frostui.RowDivider()
			p.cleanupRow(cl)
			if cl.Blocked != "" {
				brewNotice(cl.Blocked)
			}
		})
	}
}

func (p *maintenancePage) cleanupRow(cl cleanup) {
	m := p.st.Maint
	frostui.CommandRow(frostui.CommandItem{
		Icon: cl.Icon, Title: cl.Title, Command: strings.Join(cl.Argv, " "), Admin: cl.Admin,
		Status: func() { frostui.JobStatus(p.cleanupStatus(cl)) },
		Action: func() {
			if !cl.Ready() {
				return
			}
			key := cl.Key
			ui.Button("Clean").Label("Clean: " + cl.Title).Disabled(m.Pending(key)).OnClick(p.then(func() { m.Ask(key) }))
		},
	})
}

// cleanupStatus is the state at the end of a cleanup's row: being
// checked, waiting or running, or how the last run ended; nothing before
// a first run.
func (p *maintenancePage) cleanupStatus(cl cleanup) frostui.RowStatus {
	m := p.st.Maint
	if cl.Checking {
		return frostui.RowStatus{State: frostui.StepRunning, Text: "Checking…", Label: "Checking"}
	}
	if j := m.env.Jobs.Find(maintSource, cl.Key); j != nil && !j.State.Ended() {
		if j.State == frostui.JobRunning {
			return frostui.RowStatus{State: frostui.StepRunning, Text: "Cleaning…"}
		}
		return frostui.RowStatus{State: frostui.StepQueued, Text: "Waiting"}
	}
	r := m.Result(cl.Key)
	when := ""
	if !r.At.IsZero() {
		when = r.At.Format("15:04")
	}
	switch r.Outcome {
	case cleanupDone:
		return frostui.RowStatus{State: frostui.StepDone, Text: "Cleaned", Tooltip: "Cleaned at " + when}
	case cleanupPreviewed:
		return frostui.RowStatus{State: frostui.StepSkipped, Text: "Previewed", Tooltip: "Dry run at " + when + ": nothing changed"}
	case cleanupFailed:
		return frostui.RowStatus{State: frostui.StepFailed, Text: "Failed", Tooltip: r.Err}
	case cleanupCanceled:
		return frostui.RowStatus{State: frostui.StepSkipped, Text: "Canceled"}
	}
	return frostui.RowStatus{}
}

// maintFreeSpaceCard shows disk use and the amount still free.
func maintFreeSpaceCard(d sysinfo.Disk) {
	frostui.Card().Style(s.Align(s.Stretch)).Children(func() {
		frostui.CardHeader("Disk", d.Path, nil)
		ui.Row().Style(s.Gap(frostui.SpaceL), s.Align(s.Center)).Children(func() {
			diskUseGauge(d)
			ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
				frostui.Strong(sysinfo.FormatBytes(d.Free) + " free")
				frostui.Muted(sysinfo.FormatBytes(d.Used()) + " used of " + sysinfo.FormatBytes(d.Total)).Style(s.Wrap(true))
			})
		})
	})
}

// maintDeploymentsCard draws the deployment status, rollback action and guide.
func maintDeploymentsCard(m *Maintenance, info SystemInfo) {
	frostui.Card().Children(func() {
		frostui.CardHeader("Deployments", "Running, ready for restart and other versions", nil)
		ui.Column().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
			maintDeploymentRow("Ready for restart", "nothing yet", "folder-download", info.nextStart(), false)
			maintDeploymentRow("Running now", "", "object-select", info.Booted, true)
			offer := m.currentRollback()
			queued := m.rollbackQueued()
			if !queued {
				previousSnowNote(info, offer, true)
			}
			if info.Staged.Present {
				restartGuidance()
			}
			m.rollbackControl(offer, queued)
			m.env.ExternalLink(pageview.RollbackGuideLabel, pageview.RollbackGuideURL)
		})
	})
}

// maintDeploymentRow is one deployment of the chain; empty is what an empty
// slot says. The booted one is highlighted.
func maintDeploymentRow(role, empty, icon string, d Deployment, booted bool) {
	tile := frostui.Tile{Icon: icon, Caption: role, Value: empty, Current: booted, Dim: !d.Present}
	if d.Present {
		tile.Value = d.Version
		if tile.Value == "" {
			tile.Value = unknownDeploymentVersion
		}
		if d.Digest != "" {
			tile.Detail, tile.DetailTooltip = pageview.ShortDigest(d.Digest), d.Digest
		}
		if d.Pinned {
			tile.Pill, tile.PillIcon = "pinned", "changes-prevent"
		}
	}
	frostui.StepTile(tile)
}

// Commands are one "Clean up …" per cleanup that can run now, then "Clean
// everything". Each one asks first, as the page's buttons do.
func (p *maintenancePage) Commands() []frostui.Command {
	m := p.st.Maint
	ready := m.ready()
	if len(ready) == 0 {
		return nil
	}
	cmds := make([]frostui.Command, 0, len(ready)+1)
	for _, cl := range ready {
		key := cl.Key
		cmd := frostui.Command{
			ID:    "maintenance.clean." + key,
			Title: cl.paletteTitle(),
			Group: "Maintenance",
			Icon:  cl.Icon,
			Hint:  "clean up " + strings.Join(cl.Argv, " "),
			Run:   func() { m.Ask(key) },
		}
		if m.Pending(key) {
			cmd.Disabled, cmd.Reason = true, "Running"
		}
		cmds = append(cmds, cmd)
	}
	all := frostui.Command{
		ID:    "maintenance.clean-everything",
		Title: "Clean everything",
		Group: "Maintenance",
		Icon:  "user-trash",
		Hint:  "clean up all maintenance",
		Run:   m.AskEverything,
	}
	if len(m.idle()) == 0 {
		all.Disabled, all.Reason = true, "Running"
	}
	return append(cmds, all)
}

// Badge is none: Maintenance counts nothing.
func (p *maintenancePage) Badge() (string, frostui.Tone) { return "", frostui.Neutral }

// then returns fn followed by a rebuild of the page, for a handler that
// changes the page's plain state.
func (p *maintenancePage) then(fn func()) func() {
	return func() {
		fn()
		p.st.Maint.env.Changed()
	}
}
