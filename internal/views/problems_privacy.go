package views

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/reporting"
	"github.com/frostyard/frostui"
)

// ReportingPrivacy draws the shared summary. The window supplies its URL opener.
func ReportingPrivacy(link func(label, uri string) ui.Element) {
	ui.Column().Style(s.Gap(frostui.SpaceS), s.Align(s.Stretch)).Children(func() {
		frostui.Strong(i18n.T(i18n.MsgReportingWhat)).Role(ui.RoleHeading).Style(s.Wrap(true))
		for _, msg := range []string{i18n.MsgReportingReportFields, i18n.MsgReportingCountFields, i18n.MsgReportingExcluded} {
			frostui.Body(i18n.T(msg)).Style(s.Wrap(true)).Focusable()
		}
		link(i18n.T(i18n.MsgReportingPrivacyPage), reporting.PrivacyURL).Style(s.Wrap(true), s.Underline(true))
	})
}
