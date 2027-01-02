package window

import (
	"log"
	"os"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/reporting"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/frostui"
)

// This file holds the optional problem-reporting step of the first run
// (ADR-0015). It is user-level: it runs no privileged command, and it never
// records the completion. Outside rehearsal the switch writes the same
// consent file as the Problems page, through internal/reporting.

// reportingStep draws the Reporting step's content: the consent switch
// (off unless the consent file says on) and the inline privacy summary.
func (w *FirstRun) reportingStep() {
	ui.Column().Style(s.Padding(14, 16), s.Radius(frostui.RadiusCard), s.Background(s.Palette.Background), s.BorderWidth(1),
		s.BorderColor(s.Palette.Border), s.Align(s.Stretch), s.Gap(frostui.SpaceS)).Children(func() {
		// The switch shows the record in memory; it changes only through
		// onReportingSwitched, and the card is drawn anew from the record
		// after it, so a failed grant turns the switch back.
		on := ui.NewSignal(w.reportingRecord.Allows())
		status := i18n.T(firstrun.ReportingStatusMsgid(w.reportingRecord))
		frostui.SwitchRow(i18n.T(i18n.MsgReportingSwitch), status, on).OnChange(func() {
			w.onReportingSwitched(on.Peek())
		})
		if firstrun.IsDryRun() {
			frostui.Muted(i18n.T(i18n.MsgReportingPreview)).Style(s.Wrap(true))
		}
		views.ReportingPrivacy(func(label, uri string) ui.Element {
			return ui.Link(label, uri).OnClick(func() { w.openPrivacyPage(uri) })
		})
	})
}

// onReportingSwitched takes the user's choice. The consent file is about 200
// bytes, so it is written here, on the UI thread, with
// reporting.SaveConsent: a small local file write, and because it is
// synchronous an exit cannot lose an Off. One value in memory
// (w.reportingRecord) is the only authority.
//
// A withdrawal (Off) reaches the in-memory value BEFORE the save, so a
// running ChairLift window that sends stops at once; a grant reaches it only
// after a successful save. The first run sends nothing, so this only orders
// the text.
func (w *FirstRun) onReportingSwitched(enabled bool) {
	defer w.changed()
	if !reporting.SwitchChanged(w.reportingRecord, enabled) {
		return
	}
	before := w.reportingRecord
	mode := before.Mode
	if mode != reporting.ModeAuto {
		mode = reporting.ModeAsk
	}
	decision := actionmsg.ReportingConsent(firstrun.IsDryRun(), enabled, string(mode))
	if decision.Log != "" {
		log.Println(decision.Log)
	}
	record := reporting.Decide(enabled, mode, w.now())
	withdraw := before.Allows() && (!record.Allows() || record.Mode != reporting.ModeAuto)
	if !decision.Persist {
		w.reportingRecord = record
		w.toast(decision.Toast)
		return
	}
	if w.reportingPath == "" {
		if withdraw {
			w.reportingRecord = record
		}
		w.toast(i18n.T(i18n.MsgReportingSaveFailed))
		return
	}
	if withdraw {
		w.reportingRecord = record
	}
	if err := w.saveConsent(w.reportingPath, record); err != nil {
		log.Printf("first-run: save problem reporting: %v", err)
		// A withdrawal stays in memory (fail safe); a grant never arrived, so
		// the switch keeps the value in memory.
		w.toast(i18n.T(i18n.MsgReportingSaveFailed))
		return
	}
	if !withdraw {
		w.reportingRecord = record
	}
	w.toast(decision.Toast)
}

// openPrivacyPage hands the optional link to the URL opener, including in rehearsal.
func (w *FirstRun) openPrivacyPage(uri string) {
	onError := func(err error) {
		if err != nil {
			log.Printf("first-run: open %s: %v", uri, err)
		}
	}
	if launch := w.externalURI; launch != nil {
		go func() { onError(launch(uri)) }()
	} else if w.openURL != nil {
		w.openURL(uri, onError)
	}
}

// reportingStepAvailable reports whether the first run shows the optional
// reporting step, and reads the saved consent for its switch.
func reportingStepAvailable(cfg *config.Config) (bool, reporting.Consent, string) {
	groupOn := true
	if cfg != nil {
		groupOn = cfg.IsGroupEnabled("problems_page", "problems_reporting_group")
	}
	if !firstrun.ReportingAvailable(groupOn, os.Stat) {
		return false, reporting.Consent{}, ""
	}
	path, err := reporting.ConsentPath(os.Getenv)
	if err != nil {
		return false, reporting.Consent{}, ""
	}
	consent, err := reporting.LoadConsent(path)
	if err != nil {
		log.Printf("first-run: problem reporting is off: %v", err)
	}
	return true, consent, path
}
