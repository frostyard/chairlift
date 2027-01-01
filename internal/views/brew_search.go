package views

import (
	"errors"
	"fmt"
	"log"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

// appsBrewSearchErrorMessage keeps an ordinary search diagnostic off Apps.
// The full error remains in brewSearch.err and the log for a report.
const appsBrewSearchErrorMessage = "Snow Manager could not search Homebrew."

// brewSearch is the Search Homebrew tab (brew_search_group): a Homebrew search of
// both namespaces and installs from its results.
type brewSearch struct {
	// query is the field's text, the field's own state; searched is the
	// query the results are for.
	query    *ui.Signal[string]
	searched string
	// refresh orders the searches and their description lookups: only the
	// newest one shows. It is not the installed inventory's: a search and a
	// reload never retire each other.
	refresh actionstate.RefreshGate
	loading uint64 // the generation in flight, 0 when none
	ran     bool
	results []homebrew.SearchResult
	// descriptions are optional second lines by result key. descriptionLoads
	// counts the current search's typed lookups still in flight.
	descriptions     map[string]string
	descriptionLoads int
	err              string
	trustRefusal     bool // keep the established trust text instead of the plain error
	// rows are the results' install controls by key ("cask:firefox"); a
	// new search starts them afresh.
	rows map[string]*brewAction
	// focus asks the next draw to focus the field.
	focus bool
	// scroll is where the results list shows them: the list the page
	// makes anew, at each Env revision, starts where the last one was. A
	// new search starts at the top.
	scroll *ui.ScrollState
}

// SearchAvailable reports whether Homebrew can be searched
// (brew_search_group, once this account is known to have a Homebrew to use:
// a result offers its install).
func (b *Brew) SearchAvailable() bool {
	return b.enabled(brewAppsPage, groupBrewSearch) && b.have == brewInstalled
}

// SearchShown reports whether the Apps page shows the Search Homebrew tab: also
// while Homebrew is being looked for, and when it only says that Homebrew
// belongs to another account.
func (b *Brew) SearchShown() bool {
	return b.enabled(brewAppsPage, groupBrewSearch) && b.have != brewMissing
}

// Search searches Homebrew's formulae and casks for query. An empty query
// does nothing.
func (b *Brew) Search(query string) {
	b.search.query.Set(query)
	b.runSearch()
}

func (b *Brew) runSearch() {
	bs := &b.search
	query := strings.TrimSpace(bs.query.Peek())
	if query == "" || !b.SearchAvailable() {
		return
	}
	generation := bs.refresh.Begin()
	bs.loading = generation
	bs.searched = query
	bs.descriptions = make(map[string]string)
	bs.descriptionLoads = 0
	search := b.be.search
	type result struct {
		results []homebrew.SearchResult
		err     error
	}
	Go(b.env, func() result {
		r, err := search(query)
		return result{r, err}
	}, func(r result) {
		if !bs.refresh.IsCurrent(generation) {
			return
		}
		bs.loading = 0
		bs.ran = true
		if r.err != nil {
			log.Printf("Homebrew search failed: %v", r.err)
			bs.err = fmt.Sprintf("Error: %v", r.err)
			var trustErr *homebrew.UntrustedTapError
			bs.trustRefusal = errors.As(r.err, &trustErr)
			bs.results = nil
			return
		}
		bs.err = ""
		bs.trustRefusal = false
		bs.results = r.results
		bs.rows = brewKeepRunning(bs.rows)
		bs.scroll = nil
		b.loadDescriptions(generation, r.results)
	})
}

type brewDescriptionsResult struct {
	kind         homebrew.PackageKind
	names        []string
	descriptions map[string]string
	err          error
}

// loadDescriptions starts at most one optional lookup for each kind. The
// search's generation keeps a slow answer from an older query off the new rows.
func (b *Brew) loadDescriptions(generation uint64, results []homebrew.SearchResult) {
	for _, kind := range []homebrew.PackageKind{homebrew.Formula, homebrew.Cask} {
		names := make([]string, 0)
		for _, result := range results {
			if result.Kind == kind {
				names = append(names, result.Name)
			}
		}
		if len(names) > homebrew.SearchDescriptionLimit {
			names = names[:homebrew.SearchDescriptionLimit]
		}
		if len(names) != 0 {
			b.loadDescriptionKind(generation, kind, names)
		}
	}
}

func (b *Brew) loadDescriptionKind(generation uint64, kind homebrew.PackageKind, names []string) {
	bs := &b.search
	describe := b.be.descriptions
	bs.descriptionLoads++
	Go(b.env, func() brewDescriptionsResult {
		descriptions, err := describe(names, kind)
		return brewDescriptionsResult{kind: kind, names: names, descriptions: descriptions, err: err}
	}, func(r brewDescriptionsResult) {
		if !bs.refresh.IsCurrent(generation) {
			return
		}
		bs.descriptionLoads--
		if r.err != nil {
			log.Printf("Homebrew %s descriptions failed: %v", r.kind, r.err)
			return
		}
		missing := make([]string, 0)
		for _, name := range r.names {
			description := r.descriptions[name]
			if description == "" {
				missing = append(missing, name)
				continue
			}
			bs.descriptions[brewKey(r.kind, name)] = description
		}
		if len(missing) != 0 {
			log.Printf("Homebrew %s descriptions were not returned for: %s", r.kind, strings.Join(missing, ", "))
		}
	})
}

// askInstall asks before it installs a search result, of its own kind:
// `brew install` for a formula, `brew install --cask` for a cask.
func (b *Brew) askInstall(result homebrew.SearchResult) {
	key := brewKey(result.Kind, result.Name)
	a := brewActionFor(b.search.rows, key)
	if !a.take() {
		return
	}
	kind := strings.ToLower(result.Kind.DisplayName())
	b.env.askAppAction(appActionTarget{tab: appsTabSearch, key: key}, frostui.Confirm{
		Title:     fmt.Sprintf("Install %s?", result.Name),
		Body:      fmt.Sprintf("Homebrew will install the %s %s and run its package-defined installation steps.", kind, result.Name),
		Details:   []frostui.KeyValue{{Key: "Command", Value: pageview.BrewInstallCommand(result.Name, result.Kind == homebrew.Cask), Mono: true}},
		Action:    "Install",
		OnCancel:  a.restore,
		OnConfirm: func() { b.runInstall(result, a) },
	})
}

func (b *Brew) runInstall(result homebrew.SearchResult, a *brewAction) {
	a.running = "Installing…"
	install := b.be.install
	name, cask := result.Name, result.Kind == homebrew.Cask
	b.enqueue(brewKey(result.Kind, name), "Installing "+name, true, func() error { return install(name, cask) }, func(err error) {
		if brewCanceled(err) {
			a.restore()
			return
		}
		dryRun := b.dryRun()
		decision := actionstate.PackageInstall(err == nil, dryRun)
		if decision.RestoreControl {
			a.restore()
		}
		if err != nil {
			b.env.ToastError(fmt.Sprintf("Install failed: %v", err))
			return
		}
		if decision.CompleteControl {
			a.complete("Installed")
			b.env.Record(brewJobSource, "Installed "+name, strings.ToLower(result.Kind.DisplayName()))
		}
		b.notify(dryRun, actionmsg.Install(dryRun, name))
		if decision.Refresh {
			// Nothing when brew_group is off: there is no inventory.
			b.RefreshApps()
		}
	})
}

// brewNotice is the line that says why this account cannot use Homebrew.
func brewNotice(text string) {
	ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
		frostui.Icon("dialog-information").Style(s.TextColor(s.Palette.TextMuted))
		frostui.Body(text).Style(s.Wrap(true), s.Grow(1))
	})
}

// DrawSearch draws the Search Homebrew tab of the Apps page: Homebrew search
// and install. It searches when the user presses Enter or the button, not on
// every key. When openBazaar is set, the tab points people who want an app
// with a window to Bazaar.
func (b *Brew) DrawSearch(openBazaar func()) {
	if !b.SearchShown() {
		return
	}
	drawBazaarLink := func() {
		if openBazaar != nil {
			ui.RichText(func() {
				ui.Text("Looking for an app with a window? Open ")
				ui.Link("Bazaar", "").OnClick(openBazaar).Style(s.Underline(true))
				ui.Text(".")
			}).Style(s.FontSize(textSize(12.5)), s.TextColor(s.Palette.TextMuted), s.Wrap(true))
		}
	}
	if notice := b.notice(); notice != "" {
		ui.Column().Style(s.Gap(frostui.SpaceM), s.Align(s.Stretch)).Children(func() {
			frostui.Card().Children(func() { brewNotice(notice) })
			drawBazaarLink()
		})
		return
	}
	bs := &b.search
	search := func() {
		b.runSearch()
		b.env.Changed()
	}
	ui.Column().Style(s.Gap(frostui.SpaceM), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			field := ui.SearchField(bs.query).Placeholder("Search Homebrew formulae and casks").OnSubmit(search)
			field.Label("Search Homebrew").Style(s.MaxWidth(560), s.Grow(1))
			if bs.focus {
				bs.focus = false
				field.AutoFocus()
			}
			loading := bs.loading != 0 || !b.SearchAvailable()
			frostui.LabeledButton("edit-find", "Search", true).
				Disabled(func() bool { return loading || strings.TrimSpace(bs.query.Get()) == "" }).
				OnClick(search)
		})
		drawBazaarLink()
		status := pageview.BrewSearchStatus(bs.loading != 0, bs.searched, bs.ran, len(bs.results), bs.err != "")
		if !b.SearchAvailable() {
			status = "Looking for Homebrew…"
		}
		frostui.Muted(status)
		b.drawResults()
	})
}

// brewResultHeight is a result row's height, which sizes the list.
const brewResultHeight = 58

func (b *Brew) drawResults() {
	bs := &b.search
	t := ui.Current().Theme()
	frostui.Card().Style(s.Padding(6), s.Gap(0)).Children(func() {
		switch {
		case bs.loading != 0:
			ui.Row().Style(s.Padding(frostui.SpaceS, frostui.SpaceM)).Children(func() {
				frostui.Loading("Searching Homebrew…")
			})
		case bs.err != "":
			ui.Row().Style(s.Padding(frostui.SpaceM)).Children(func() {
				message := appsBrewSearchErrorMessage
				if bs.trustRefusal {
					message = bs.err
				}
				frostui.Problem(message)
			})
		case !bs.ran:
			frostui.Empty("edit-find", "Search Homebrew", "Find formulae and casks by name, then install them for your user. Nothing needs administrator rights.")
		case len(bs.results) == 0:
			frostui.Empty("edit-find", "Nothing found", "brew search found no formula or cask by that name.")
		default:
			results := bs.results
			height := float32(min(len(results), 10)*brewResultHeight + 2)
			if bs.scroll == nil {
				bs.scroll = ui.NewScrollState()
			}
			ui.List(results, func(r homebrew.SearchResult) string { return brewKey(r.Kind, r.Name) },
				func(r homebrew.SearchResult, _ ui.ListRow) { b.drawResult(r) }).
				RowHeight(brewResultHeight).Label("Homebrew search results").
				Style(s.Height(height)).Dividers(s.Rule{Width: 1, Color: t.Border}).TrackScroll(bs.scroll)
		}
	})
}

func (b *Brew) drawResult(r homebrew.SearchResult) {
	bs := &b.search
	key := brewKey(r.Kind, r.Name)
	cask := r.Kind == homebrew.Cask
	presentation := pageview.SearchResult(r.Name, r.Kind.DisplayName())
	ui.Row().Style(s.Height(brewResultHeight), s.Gap(frostui.SpaceM), s.Padding(0, frostui.SpaceM), s.Align(s.Center)).Children(func() {
		ui.Avatar(r.Name, nil).Style(s.Width(30), s.Height(30))
		ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
				frostui.Strong(presentation.Title).Style(s.SingleLine(true))
				tone := frostui.Warning
				if cask {
					tone = frostui.Accent
				}
				frostui.Pill(presentation.Subtitle, tone)
			})
			if description := bs.descriptions[key]; description != "" {
				frostui.Caption(description).Style(s.SingleLine(true))
			} else {
				frostui.Caption(pageview.BrewInstallCommand(r.Name, cask)).Style(s.Font("monospace"), s.SingleLine(true))
			}
		})
		ui.Row().Style(s.Width(130), s.Justify(s.End)).Children(func() {
			a := b.search.rows[key]
			switch {
			case a != nil && a.completed != "":
				frostui.IconPill("object-select", a.completed, frostui.Success)
			case b.installedKey(r.Kind, r.Name) && (a == nil || a.running == ""):
				frostui.IconPill("object-select", "Installed", frostui.Success)
			default:
				busy := (a != nil && a.running != "") || b.pending(key)
				label := "Install"
				if busy {
					label = "Installing…"
					if a != nil && a.running != "" {
						label = a.running
					}
				}
				btn := ui.Button(label).Label("Install " + r.Name + " (" + strings.ToLower(r.Kind.DisplayName()) + ")")
				BusyButton(btn, func() bool { return busy }, func() {
					b.askInstall(r)
					b.env.Changed()
				})
				b.env.restoreAppActionFocus(btn, appActionTarget{tab: appsTabSearch, key: key})
			}
		})
	})
}
