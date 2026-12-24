package views

import "github.com/egoist/mygo/ui"

// EntryFocus offers the preferred focus target as a page is drawn. It is
// nil for redraws and when there is no navigation to handle.
type EntryFocus func(ui.Element)

// Offer nominates a visible, focusable target near the start of the page.
func (f EntryFocus) Offer(el ui.Element) {
	if f != nil {
		f(el)
	}
}

// BusyButton keeps a transiently unavailable action in the focus order.
// MyGo's Disabled would take focus away. Gate every activation (including
// assistive technology's Press) in the click handler instead.
func BusyButton(el ui.Element, busy func() bool, action func()) ui.Element {
	return el.Busy(busy).OnClick(func() {
		if !busy() {
			action()
		}
	})
}
