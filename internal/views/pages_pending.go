//go:build !mygo1pending

// Stand-ins for the pages whose MyGo 1.0 port is pending. The files they
// replace build only with the mygo1pending tag; each later change of the
// port moves a page back and deletes its stand-in here.

package views

import (
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/frostui"
)

// pendingPage stands in for a page: one line of text, no commands and no
// badge.
type pendingPage struct{ title string }

func (p pendingPage) View() {
	frostui.Muted(p.title + " comes back with the MyGo 1.0 port.")
	ui.Spacer()
}
func (pendingPage) Commands() []frostui.Command   { return nil }
func (pendingPage) Badge() (string, frostui.Tone) { return "", frostui.Neutral }

// overviewPage stands in for the Overview.
type overviewPage struct{ pendingPage }

// loadHealthApp finds nothing while the Overview is pending.
func (*overviewPage) loadHealthApp() {}

// NewOverviewPage makes the Overview's stand-in.
func NewOverviewPage(*Store) Page { return &overviewPage{pendingPage{"The Overview"}} }

// NewAppsPage makes the Apps page's stand-in.
func NewAppsPage(*Store) Page { return pendingPage{"The Apps page"} }

// NewProblemsPage makes the Problems page's stand-in.
func NewProblemsPage(*Store) Page { return pendingPage{"The Problems page"} }
