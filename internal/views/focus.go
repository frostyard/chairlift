package views

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// EntryFocus offers the preferred focus target as a page is drawn. It is
// nil for redraws and when there is no navigation to handle.
type EntryFocus func(ui.Element)

// Offer nominates a visible, focusable target near the start of the page.
func (f EntryFocus) Offer(el ui.Element) {
	if f != nil {
		f(el)
	}
}

// focusSection moves focus to a named, programmatically focusable section
// and reveals it. Unlike the page's fallback focus, this is an explicit jump.
func focusSection(el ui.Element) {
	el.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
	el.AutoFocus(ui.FocusOptions{PreventScroll: true})
}

// BusyButton keeps a transiently unavailable action in the focus order.
// Dim it like MyGo's default Disabled style, without taking focus away.
// Gate every activation (including assistive technology's Press) in the
// click handler instead.
func BusyButton(el ui.Element, busy func() bool, action func()) ui.Element {
	return el.Style(s.When(busy, s.Opacity(0.5))).Busy(busy).OnClick(func() {
		if !busy() {
			action()
		}
	})
}
