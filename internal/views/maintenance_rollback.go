package views

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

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
	focusTarget    string // target digest to refocus after canceling or refusing
	run            func(context.Context, string, string) (bootc.RollbackResult, error)
}

func (m *Maintenance) currentRollback() snowRollbackOffer {
	if m.store == nil || m.store.System == nil || m.rollback.ended || !m.env.Enabled("system_page", "bootc_status_group") {
		return snowRollbackOffer{}
	}
	sys := m.store.System
	offer := sys.deps.rollbackOffer
	if offer == m.rollback.rejected || sys.deps.returnPending() || sys.imageRunning || m.env.Jobs.Pending(string(SourceImage), imageItemKey) {
		return snowRollbackOffer{}
	}
	return offer
}

func (m *Maintenance) rollbackQueued() bool {
	return m.store != nil && m.store.System != nil && m.store.System.deps.returnPending()
}

func (m *Maintenance) rollbackControl(offer snowRollbackOffer, queued bool) {
	text := m.rollback.notice
	if queued {
		text = snowRollbackDone
	}
	if text != "" {
		frostui.Muted(text).Style(s.Wrap(true))
	}
	if offer.target != "" {
		label := offer.label()
		button := ui.Button("").Key("maintenance-go-back").Label(label).
			Children(func() {
				frostui.Icon("edit-undo").Style(s.NoShrink(true))
				frostui.Body(label).Style(s.MinWidth(0), s.Wrap(true))
			}).OnClick(func() { m.askRollback(offer) })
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
	sys := m.store.System
	backends, root := sys.systemBackends, sys.notesRoot
	type checkedOffer struct {
		offer snowRollbackOffer
		suite string
		err   error
	}
	Go(m.env, func() checkedOffer {
		fresh, _, err := backends.probeSnowRollback(context.Background())
		result := checkedOffer{offer: fresh, err: err}
		if err == nil && fresh == shown {
			result.suite = backends.rollbackDestinationSuite(root, fresh)
		}
		return result
	}, func(fresh checkedOffer) {
		if fresh.err != nil {
			m.finishRollback(shown, nil, fresh.err)
			return
		}
		if m.store.System.imageRunning || m.env.Jobs.Pending(string(SourceImage), imageItemKey) {
			m.finishRollback(shown, nil, bootc.ErrRollbackBusy)
			return
		}
		if fresh.offer != shown || shown != m.currentRollback() {
			m.finishRollback(shown, nil, bootc.ErrRollbackStateChange)
			return
		}
		body, note := pageview.GoBackConfirmation(fresh.suite, shown.staged != "", shown.stagedLocked, m.env.DryRun)
		m.env.Dialogs.Ask(frostui.Confirm{
			Title: shown.label() + "?", Body: body, Note: note,
			Details: []frostui.KeyValue{{Key: "Snow image", Value: pageview.ShortDigest(shown.target), Mono: true}},
			Action:  "Go back", Destructive: shown.staged != "",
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
	probe, store := m.store.System.probeSnowRollback, m.store.System.rollbackStore
	var confirmed *sysupdate.ConfirmedRollback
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
			result, err := run(ctx, shown.target, shown.staged)
			outcome = err
			if outcome == nil {
				discarded := &sysupdate.Status{}
				if result.Changed {
					discarded.Staged = record.Staged
					if record.Check != nil && record.Check.Outcome == sysupdate.OutcomeStaged {
						discarded.Check = record.Check
					}
				}
				confirmed = &sysupdate.ConfirmedRollback{Discarded: discarded, Version: shown.version, At: time.Now()}
				if err := store.Save(*confirmed); err != nil {
					log.Printf("remembering confirmed Snow rollback: %v", err)
				}
			}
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
			m.finishRollback(shown, confirmed, err)
		},
	}
}

func (m *Maintenance) finishRollback(shown snowRollbackOffer, confirmed *sysupdate.ConfirmedRollback, err error) {
	m.rollback.pending = false
	sys := m.store.System
	switch {
	case errors.Is(err, context.Canceled):
		return // Dropped before the job ran.
	case errors.Is(err, bootc.ErrRollbackUnknown):
		m.rollback.ended, m.rollback.notice = true, snowRollbackUnknown
		m.env.Toast(snowRollbackUnknown)
		sys.refreshAfterRollback(nil, shown)
	case errors.Is(err, bootc.ErrRollbackBusy):
		m.env.Toast("A system update or another image change is running. Try again when it finishes.")
		sys.RefreshImageOnFocus() // Follow this run, without rejecting the deployment.
	case err != nil:
		if errors.Is(err, bootc.ErrRollbackDenied) || errors.Is(err, bootc.ErrRollbackNoPassword) {
			m.rollback.focusTarget = shown.target
		}
		if errors.Is(err, bootc.ErrRollbackStateChange) || errors.Is(err, bootc.ErrRollbackUnavailable) {
			m.rollback.rejected = shown
			sys.refreshAfterRollback(nil, shown)
		}
		text := err.Error()
		m.env.Toast(strings.ToUpper(text[:1]) + text[1:] + ".")
	default:
		m.env.ToastSuccess(snowRollbackDone)
		sys.refreshAfterRollback(confirmed, shown)
	}
}
