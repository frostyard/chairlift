package views

import (
	"context"
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

const (
	snowRollbackKey = "go-back"
	// Job history describes waiting for an answer, not the success or
	// failure of the rollback. A lost answer ends the wait as canceled.
	snowRollbackJobTitle = "Waiting for Snow’s answer"
	snowRollbackDone     = "The previous Snow is set to start at the next restart."
	snowRollbackUnknown  = launchmode.DisplayName + " couldn’t tell whether Snow will go back. Check which version is set to start before restarting."
)

type maintenanceRollback struct {
	pending, ended bool
	rejected       snowRollbackOffer
	notice         string
	focusTarget    string // target digest to refocus after Cancel
	run            func(context.Context, string, string) (bootc.RollbackResult, error)
}

func (m *Maintenance) currentRollback() snowRollbackOffer {
	if m.store == nil || m.store.System == nil || m.rollback.ended || !m.env.Enabled("system_page", "bootc_status_group") {
		return snowRollbackOffer{}
	}
	sys := m.store.System
	offer := sys.deps.rollbackOffer
	if offer == m.rollback.rejected || sys.imageRunning || m.env.Jobs.Pending(string(SourceImage), imageItemKey) {
		return snowRollbackOffer{}
	}
	return offer
}

func (m *Maintenance) rollbackControl(offer snowRollbackOffer) {
	if text := m.rollback.notice; text != "" {
		frostui.Muted(text).Style(s.Wrap(true))
	}
	if offer.target != "" {
		button := frostui.LabeledButton("edit-undo", offer.label(), false).
			Key("maintenance-go-back").Tooltip("Snow image: " + offer.target).
			OnClick(func() { m.askRollback(offer) })
		if m.rollback.focusTarget == offer.target {
			button.AutoFocus(ui.FocusOptions{PreventScroll: true})
		}
	}
}

func (m *Maintenance) askRollback(shown snowRollbackOffer) {
	if m.rollback.pending || shown.target == "" || shown != m.currentRollback() {
		return
	}
	m.rollback.pending = true
	probe := m.store.System.probeSnowRollback
	type checkedOffer struct {
		offer snowRollbackOffer
		err   error
	}
	Go(m.env, func() checkedOffer {
		fresh, _, err := probe(context.Background())
		return checkedOffer{offer: fresh, err: err}
	}, func(fresh checkedOffer) {
		if fresh.err != nil {
			m.finishRollback(shown, sysupdate.Status{}, bootc.RollbackResult{}, fresh.err)
			return
		}
		if m.store.System.imageRunning || m.env.Jobs.Pending(string(SourceImage), imageItemKey) {
			m.finishRollback(shown, sysupdate.Status{}, bootc.RollbackResult{}, bootc.ErrRollbackBusy)
			return
		}
		if fresh.offer != shown || shown != m.currentRollback() {
			m.finishRollback(shown, sysupdate.Status{}, bootc.RollbackResult{}, bootc.ErrRollbackStateChange)
			return
		}
		body, note := pageview.GoBackConfirmation(shown.staged != "", m.env.DryRun)
		m.env.Dialogs.Ask(frostui.Confirm{
			Title: shown.label() + "?", Body: body, Note: note,
			Action: "Go back", Destructive: shown.staged != "",
			OnCancel: func() {
				m.rollback.pending = false
				m.rollback.focusTarget = shown.target
				m.env.Changed()
			},
			OnConfirm: func() {
				m.store.System.endImageObservation()
				m.env.enqueueSoftwareChange(m.rollbackJob(shown))
				m.env.Changed()
			},
		})
	})
}

func (m *Maintenance) rollbackJob(shown snowRollbackOffer) *frostui.Job {
	dryRun, run := m.env.DryRun, m.rollback.run
	probe := m.store.System.probeSnowRollback
	var result bootc.RollbackResult
	var before sysupdate.Status
	var outcome error
	return &frostui.Job{
		Source: maintSource, Key: snowRollbackKey, Title: snowRollbackJobTitle, Unstoppable: !dryRun,
		Run: func(ctx context.Context, _ *frostui.Progress) error {
			fresh, record, err := probe(ctx)
			if err != nil {
				return err
			}
			if fresh != shown {
				return bootc.ErrRollbackStateChange
			}
			if dryRun {
				bootc.PreviewRollback()
				return nil
			}
			before = record
			result, outcome = run(ctx, shown.target, shown.staged)
			if errors.Is(outcome, bootc.ErrRollbackUnknown) || errors.Is(outcome, bootc.ErrRollbackDenied) {
				return context.Canceled // The wait ended; see the service outcome below.
			}
			return outcome
		},
		Done: func(err error) {
			if outcome != nil {
				err = outcome
			}
			if dryRun && err == nil {
				m.rollback.pending = false
				m.env.Toast("Dry run: Snow stays as it is.")
				return
			}
			m.finishRollback(shown, before, result, err)
		},
	}
}

func (m *Maintenance) finishRollback(shown snowRollbackOffer, before sysupdate.Status, result bootc.RollbackResult, err error) {
	m.rollback.pending = false
	sys := m.store.System
	switch {
	case errors.Is(err, context.Canceled):
		return // Dropped before the job ran.
	case errors.Is(err, bootc.ErrRollbackUnknown):
		m.rollback.ended, m.rollback.notice = true, snowRollbackUnknown
		m.env.Toast(snowRollbackUnknown)
		sys.refreshAfterRollback(sysupdate.Status{}, false)
	case errors.Is(err, bootc.ErrRollbackBusy):
		m.env.Toast("A system update or another image change is running. Try again when it finishes.")
		sys.RefreshImageOnFocus() // Follow this run, without rejecting the deployment.
	case err != nil:
		if errors.Is(err, bootc.ErrRollbackStateChange) || errors.Is(err, bootc.ErrRollbackUnavailable) {
			m.rollback.rejected = shown
			sys.refreshAfterRollback(sysupdate.Status{}, false)
		}
		text := err.Error()
		m.env.Toast(strings.ToUpper(text[:1]) + text[1:] + ".")
	default:
		m.rollback.ended, m.rollback.notice = true, snowRollbackDone
		m.env.ToastSuccess(snowRollbackDone)
		sys.refreshAfterRollback(before, result.Changed)
	}
}
