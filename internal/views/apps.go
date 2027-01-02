package views

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/frostui"
)

// The Apps page's tabs.
const (
	appsTabInstalled = "installed"
	appsTabBundles   = "bundles"
	appsTabSearch    = "search"
	appsTabDefaults  = "defaults"
)

// The kind filter's choices, in its order.
const (
	appsShowAll      = "All"
	appsShowFlatpak  = "Flatpak"
	appsShowHomebrew = "Homebrew"
	appsShowCasks    = "Casks"
)

// The table's column IDs, which its SortOrder names.
const (
	appsColApp     = "app"
	appsColSource  = "source"
	appsColVersion = "version"
	appsColStatus  = "status"
)

// appsDefaultCenter is the software center the header opens when the
// configuration names none.
const appsDefaultCenter = "io.github.kolunmi.Bazaar"

// appsPage is the Apps page: every installed Flatpak app and Homebrew
// package in one sortable table with an inspector for the chosen row, and
// Homebrew's bundles and search in tabs of their own.
type appsPage struct {
	s *Store

	// The data and the actions, replaceable in tests. The page reads each
	// kind's entries only while its status says it is available.
	flatpakApps, brewApps     func() []AppEntry
	flatpakStatus, brewStatus func() AppsStatus
	actFlatpak, actBrew       func(key string, action AppAction)
	bundles, search           func() bool
	drawBundles, drawSearch   func()
	// defaults reports whether the Not installed tab applies; drawDefaults
	// draws it.
	defaults     func() bool
	drawDefaults func()
	// searchRequest reports, once, that the palette's "Search Homebrew…"
	// ran: the page opens its Search Homebrew tab.
	searchRequest func() bool

	// tab and filter are plain state: what changes them calls Changed.
	tab    string
	filter string
	// query, sort and chosen are the widgets' own state, kept outside the
	// page's rebuilds. chosen is the Key of the entry the inspector shows,
	// "" for none.
	query  *ui.Signal[string]
	sort   *ui.Signal[ui.SortOrder]
	chosen *ui.Signal[string]
	cols   []ui.TableColumn
	// scroll is where the table shows its rows: a table the page makes
	// anew, at each Env revision, starts where the last one was.
	scroll *ui.ScrollState

	brewRetryEl  ui.Element
	focusRefresh bool // one frame, when a successful reload removes the focused retry
}

// NewAppsPage returns the Apps page.
func NewAppsPage(s *Store) Page { return newAppsPage(s) }

func newAppsPage(st *Store) *appsPage {
	p := &appsPage{
		s:             st,
		flatpakApps:   func() []AppEntry { return st.Flatpak.Apps() },
		brewApps:      func() []AppEntry { return st.Brew.Apps() },
		flatpakStatus: func() AppsStatus { return st.Flatpak.AppsStatus() },
		brewStatus:    func() AppsStatus { return st.Brew.AppsStatus() },
		actFlatpak:    func(key string, a AppAction) { st.Flatpak.Act(key, a) },
		actBrew:       func(key string, a AppAction) { st.Brew.Act(key, a) },
		bundles:       func() bool { return st.Brew.BundlesAvailable() },
		search:        func() bool { return st.Brew.SearchShown() },
		drawBundles:   func() { st.Brew.DrawBundles() },
		defaults:      func() bool { return st.Flatpak.DefaultAppsAvailable() },
		drawDefaults:  func() { st.Flatpak.DrawDefaultApps() },
		searchRequest: func() bool { return st.Brew.TakeSearchRequest() },
		tab:           appsTabInstalled,
		filter:        appsShowAll,
		query:         ui.NewSignal(""),
		sort:          ui.NewSignal(ui.SortOrder{Column: appsColApp}),
		chosen:        ui.NewSignal(""),
		scroll:        ui.NewScrollState(),
		cols: []ui.TableColumn{
			{Title: "App", ID: appsColApp, Sortable: true, MinWidth: 180},
			{Title: "Source", ID: appsColSource, Width: 130, Sortable: true},
			{Title: "Version", ID: appsColVersion, Width: 130, Sortable: true},
			{Title: "", ID: appsColStatus, Width: 112},
		},
	}
	p.drawSearch = func() {
		open, _ := p.bazaar()
		st.Brew.DrawSearch(open)
	}
	return p
}

// changed tells the window that plain state changed (nothing in tests
// without a store).
func (p *appsPage) changed() {
	if p.s != nil && p.s.Env != nil {
		p.s.Env.Changed()
	}
}

// appsTab is one tab of the page.
type appsTab struct{ id, title, icon string }

// tabs are the tabs that apply: Installed while Flatpak or Homebrew lists
// anything or Homebrew belongs to another account, Bundles and Search
// Homebrew as Homebrew offers them, and Not installed when the image offers
// missing default apps (Flatpak.DefaultAppsAvailable).
func (p *appsPage) tabs(fp, br AppsStatus) []appsTab {
	var tabs []appsTab
	if fp.Available || br.Available || br.Notice != "" {
		tabs = append(tabs, appsTab{appsTabInstalled, "Installed", "package-x-generic"})
	}
	if p.bundles() {
		tabs = append(tabs, appsTab{appsTabBundles, "Bundles", "view-list-bullet"})
	}
	if p.search() {
		tabs = append(tabs, appsTab{appsTabSearch, "Search Homebrew", "edit-find"})
	}
	if p.defaults() {
		tabs = append(tabs, appsTab{appsTabDefaults, i18n.T(i18n.MsgNotInstalled), "starred"})
	}
	return tabs
}

// configuredAppsCenter names the software center, or returns "" when its
// group is off. It may be a native package or a Flatpak.
func configuredAppsCenter(env *Env) string {
	if !env.Enabled("applications_page", "applications_installed_group") {
		return ""
	}
	if g := env.Group("applications_page", "applications_installed_group"); g != nil && g.AppID != "" {
		return g.AppID
	}
	return appsDefaultCenter
}

// center powers the button, help text and palette command together. An
// unknown inventory must not hide a launcher that may be available.
func (p *appsPage) center() (appID, name string, ok bool) {
	appID = configuredAppsCenter(p.s.Env)
	f := p.s.Flatpak
	if appID == "" || f.centerMissing {
		return "", "", false
	}
	return appID, appsCenterName(strings.TrimSuffix(appID, ".desktop")), true
}

// bazaar supplies a link action for the Search Homebrew tab when the Apps
// page offers Open Bazaar, including while the inventory is unknown.
func (p *appsPage) bazaar() (open func(), ok bool) {
	appID, _, ok := p.center()
	if !ok || strings.TrimSuffix(appID, ".desktop") != appsDefaultCenter {
		return nil, false
	}
	return func() { p.s.Flatpak.LaunchApp(appID) }, true
}

// entries are the rows of every available kind.
func (p *appsPage) entries(fp, br AppsStatus) []AppEntry {
	var all []AppEntry
	if fp.Available {
		all = append(all, p.flatpakApps()...)
	}
	if br.Available {
		all = append(all, p.brewApps()...)
	}
	return all
}

// appActionTarget identifies a control across redraws, not by its label or
// position: two cards can show Install, and two results can share a name.
type appActionTarget struct {
	tab, key string
	action   AppAction // distinguishes actions on the same installed row
}

func installedAppAction(key string, action AppAction) appActionTarget {
	return appActionTarget{tab: appsTabInstalled, key: key, action: action}
}

// askAppAction redraws after either answer so the buttons reflect the updated
// action state, and requests focus if the action came from an Apps button.
func (e *Env) askAppAction(target appActionTarget, req frostui.Confirm) {
	afterAnswer := func(answer func()) func() {
		return func() {
			if answer != nil {
				answer()
			}
			if target != (appActionTarget{}) {
				e.appActionReturn = target
			}
			e.Changed()
		}
	}
	req.OnConfirm = afterAnswer(req.OnConfirm)
	req.OnCancel = afterAnswer(req.OnCancel)
	e.Dialogs.Ask(req)
}

func (e *Env) restoreAppActionFocus(el ui.Element, target appActionTarget) {
	if e.appActionReturn == target {
		el.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
}

// refreshShellChoices runs on Bundles entry and window refocus, not on redraw.
func (p *appsPage) refreshShellChoices() {
	if p.tab == appsTabBundles && p.s != nil && p.s.Brew != nil {
		p.s.Brew.refreshShellStatus()
		p.s.Brew.refreshBundleInventory()
		p.s.Brew.refreshFonts()
	}
}

// View draws the page.
func (p *appsPage) View(entry EntryFocus) {
	env := p.s.Env
	if entry != nil {
		env.appActionReturn = appActionTarget{}
	}
	if env.appActionReturn != (appActionTarget{}) {
		// Keep the request through multiple redraws before layout, but
		// never steal focus on a later frame (even if the action vanished).
		ui.AfterFrame(func() { env.appActionReturn = appActionTarget{} })
	}
	fp, br := p.flatpakStatus(), p.brewStatus()
	entries := p.entries(fp, br)
	tabs := p.tabs(fp, br)
	if p.searchRequest != nil && p.searchRequest() {
		p.tab = appsTabSearch
	}
	if len(tabs) > 0 && !slices.ContainsFunc(tabs, func(t appsTab) bool { return t.id == p.tab }) {
		p.tab = tabs[0].id
	}
	// Inherit focus only from the retry button that is about to disappear,
	// not when the user has moved to a different control or tab.
	if entry != nil || p.tab != appsTabInstalled || !br.Available || br.Loading || br.Err != "" {
		p.focusRefresh = false
	} else if ui.Untrack(p.brewRetryEl.Focused) {
		p.focusRefresh = true
	}
	p.brewRetryEl = ui.Element{}
	if p.focusRefresh {
		// Posts may rebuild the page more than once before layout.
		ui.AfterFrame(func() { p.focusRefresh = false })
	}
	ui.Column().Style(s.Gap(frostui.SpaceXS), s.Align(s.Stretch)).Children(func() {
		frostui.PageHeader("Apps", appsSubtitle(entries, fp, br), func() {
			if appID, name, ok := p.center(); ok {
				center := frostui.LabeledButton("system-software-install", "Open "+name, false).
					Tooltip("Open the application manager to install and manage applications").
					OnClick(func() { p.s.Flatpak.LaunchApp(appID) })
				entry.Offer(center)
			}
		})
		p.softwareIntro(fp)
	})
	// The tabs take a row of their own: beside Open Bazaar they would not
	// fit at the minimum window width and large text.
	// Keep the slot even without pills: adding Not installed must not shift
	// the positional focus path of the Installed controls below it.
	ui.Show(len(tabs) > 1, func() { p.tabBar(entry, tabs) })
	if len(tabs) == 0 {
		p.nothing()
		return
	}
	switch p.tab {
	case appsTabBundles:
		p.drawBundles()
	case appsTabSearch:
		p.drawSearch()
	case appsTabDefaults:
		p.drawDefaults()
	default:
		p.installed(entries, fp, br)
	}
}

// nothing is the page with only the software center: no group lists apps.
func (p *appsPage) nothing() {
	_, name, ok := p.center()
	body := ""
	if ok {
		body = "Find and install apps with " + name + "."
	}
	frostui.Card().Children(func() {
		frostui.Empty("package-x-generic", launchmode.DisplayName+" lists no apps here", body)
	})
}

// tabBar draws the tabs as pills. They choose an index of this rebuild's
// tabs; the page keeps the tab's ID.
func (p *appsPage) tabBar(entry EntryFocus, tabs []appsTab) {
	idx := max(slices.IndexFunc(tabs, func(t appsTab) bool { return t.id == p.tab }), 0)
	pills := make([]frostui.Tab, len(tabs))
	for i, tab := range tabs {
		pills[i] = frostui.Tab{Title: tab.title, Icon: tab.icon}
	}
	selected := ui.NewSignal(idx)
	entry.Offer(frostui.PillTabs(selected, pills).Label("App views").TabStop(false))
	ui.Watch(selected.Get, func(i, _ int) {
		if id := tabs[min(max(i, 0), len(tabs)-1)].id; id != p.tab {
			p.tab = id
			p.refreshShellChoices()
			p.changed()
		}
	})
}

// installed draws the Installed tab: the kind filter and the filter field,
// then the table and the inspector side by side.
func (p *appsPage) installed(entries []AppEntry, fp, br AppsStatus) {
	if !fp.Available && !br.Available {
		// There is nothing to list, filter or refresh.
		frostui.Card().Children(func() { brewNotice(br.Notice) })
		return
	}
	filters := appsFilters(fp, br)
	if !slices.Contains(filters, p.filter) {
		p.filter = appsShowAll
	}
	ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center)).Children(func() {
		ui.Show(len(filters) > 2, func() {
			selected := ui.NewSignal(max(slices.Index(filters, p.filter), 0))
			ui.Segmented(selected, filters...).Label("Show")
			ui.Watch(selected.Get, func(i, _ int) {
				if f := filters[min(max(i, 0), len(filters)-1)]; f != p.filter {
					p.filter = f
					p.changed()
				}
			})
		})
		ui.Spacer()
		refresh := BusyButton(frostui.IconButton("view-refresh", "Refresh installed apps"), func() bool {
			return appsLoading(p.flatpakStatus(), p.brewStatus())
		}, func() {
			p.refresh()
			p.changed()
		})
		if p.focusRefresh {
			refresh.AutoFocus(ui.FocusOptions{PreventScroll: true})
		}
		ui.SearchField(p.query).Placeholder("Filter apps").Label("Filter apps").Style(s.Width(260))
	})
	// The rows follow the field; the field itself stays out of this part,
	// so typing keeps its focus.
	ui.Dynamic(func() {
		rows := appsFilter(entries, p.filter, p.query.Get())
		ui.Row().Style(s.Gap(frostui.SpaceL), s.Align(s.Start)).Children(func() {
			frostui.Card().Style(s.Padding(6), s.Gap(0), s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				if br.Notice != "" {
					ui.Column().Key("brew-notice").Style(s.Padding(6, 12), s.Align(s.Stretch)).Children(func() { brewNotice(br.Notice) })
				}
				p.loadState(entries, fp, br)
				p.brewTrustHint(br)
				switch {
				case len(entries) == 0 && (appsLoading(fp, br) || fp.Err != "" || br.Err != ""):
					// The status lines explain why the inventory is not known empty.
				case len(entries) == 0:
					body := ""
					if _, name, ok := p.center(); ok {
						body = "Find apps to install with " + name + "."
					}
					title := "No apps installed"
					if br.Notice != "" {
						title = "No Flatpak apps installed"
					}
					frostui.Empty("package-x-generic", title, body)
				case len(rows) == 0:
					frostui.Empty("edit-find", "No apps match", "Try another name or source.")
				default:
					p.drawTable(rows)
				}
			})
			// Only the inspector follows the choice: the table keeps its
			// scroll and focus as rows are chosen.
			ui.Dynamic(func() {
				key := p.chosen.Get()
				var chosen *AppEntry
				if i := slices.IndexFunc(rows, func(e AppEntry) bool { return e.Key == key }); i >= 0 {
					chosen = &rows[i]
				}
				p.inspector(chosen)
			})
		})
	})
}

// brewTrustHint points to the same warnings as the Overview's review action.
func (p *appsPage) brewTrustHint(br AppsStatus) {
	brew := p.s.Brew
	// Keep a slot so the table's focus path is stable as the hint comes and goes.
	ui.Show(br.Available && brew.canReviewTaps(), func() {
		ui.RichText(func() {
			ui.Text("Homebrew skips some installed packages until you trust them. See the ")
			ui.Link("Homebrew warning on Updates", "").OnClick(brew.reviewTaps).Style(s.Underline(true))
			ui.Text(".")
		}).Style(s.FontSize(textSize(12.5)), s.TextColor(s.Palette.TextMuted), s.Wrap(true), s.Padding(frostui.SpaceXS, frostui.SpaceS))
	})
}

// loadState draws a line for each kind that loads or failed.
func (p *appsPage) loadState(entries []AppEntry, fp, br AppsStatus) {
	type line struct {
		key, loading, problem string
		retry                 bool
	}
	flatpak, brew := line{key: "flatpak"}, line{key: "brew"}
	has := func(flatpak bool) bool {
		return slices.ContainsFunc(entries, func(e AppEntry) bool { return appsIsFlatpak(e.Kind) == flatpak })
	}
	if fp.Available {
		if fp.Loading && !has(true) {
			flatpak.loading = "Loading Flatpak apps…"
		}
		if fp.Err != "" {
			flatpak.problem = "Flatpak: " + fp.Err
		}
	}
	if br.Available {
		if br.Loading && !has(false) && br.Err == "" {
			brew.loading = "Loading Homebrew packages…"
		}
		if br.Err != "" {
			// Never draw Homebrew's raw diagnostic here. Domain statuses with
			// established text, such as trust refusals, supply ErrorMessage.
			brew.problem = appsBrewErrorMessage
			brew.retry = true
			if br.ErrorMessage != "" {
				brew.problem = br.ErrorMessage
				brew.retry = br.Retry
			}
		}
	}
	for _, l := range []line{flatpak, brew} {
		// MyGo restores focus by position on redraw. Keep a group for
		// each source even when its line is hidden.
		ui.Show(l.loading != "" || l.problem != "", func() {
			ui.Column().Key(l.key).Style(s.Gap(frostui.SpaceXS), s.Padding(6, 12), s.Align(s.Stretch)).Children(func() {
				if l.loading != "" {
					frostui.Loading(l.loading)
				}
				if l.problem != "" {
					frostui.Problem(l.problem)
					if l.retry {
						ui.Row().Style(s.Align(s.Start)).Children(func() {
							BusyButton(ui.Button("Try again"), func() bool {
								return p.brewStatus().Loading
							}, func() {
								p.refreshBrew()
								p.changed()
							}).Ref(&p.brewRetryEl)
						})
					}
				}
			})
		})
	}
}

// appsRowHeight and appsHeaderHeight are the table's metrics, to size it
// to its rows: the page scrolls, so the table is only as tall as needed,
// up to the room the window leaves it.
const (
	appsRowHeight       = 46
	appsScopedRowHeight = 68 // room for a separate, wrapping scope caption
	appsHeaderHeight    = 38
	appsChromeHeight    = 270
	appsMinTableHeight  = 280
)

// drawTable draws the rows (already filtered) in the sortable table; it
// sorts them as the header says and chooses p.chosen.
func (p *appsPage) drawTable(rows []AppEntry) {
	c := ui.Current()
	t := c.Theme()
	size := c.Size()
	n := len(rows)
	rowHeight := float32(appsRowHeight)
	if slices.ContainsFunc(rows, func(e AppEntry) bool { return e.Kind == AppFlatpakUser }) {
		rowHeight = appsScopedRowHeight
	}
	height := func() float32 {
		room := max(size.Get().Height-appsChromeHeight, appsMinTableHeight)
		return min(appsHeaderHeight+rowHeight*float32(n), room)
	}
	sorted := func() []AppEntry { return appsSort(rows, p.sort.Get()) }
	// The table chooses rows in the accent; under this theme the chosen
	// row keeps a soft tint even without focus, so the pills on it still show.
	// The cells take their colors from t, the page's own theme.
	ui.Themed(frostui.SoftSelection(t)).Style(s.Background(s.Transparent), s.Height(height)).Children(func() {
		table := ui.Table(sorted, func(e AppEntry) string { return e.Key }, p.cols, func(e AppEntry, col int) {
			switch col {
			case 0:
				ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
					appsAvatar(e, 28)
					ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
						frostui.Body(e.Name).Style(s.FontWeight(600), s.TextColor(t.Text), s.SingleLine(true))
						frostui.Caption(e.ID).Style(s.TextColor(t.TextMuted), s.SingleLine(true))
						if e.Kind == AppFlatpakUser {
							frostui.Caption(i18n.T(i18n.MsgInstalledForYouOnly)).Style(s.TextColor(t.TextMuted), s.Wrap(true))
						}
					})
				})
			case 1:
				ui.Row().Children(func() { frostui.ColorPill(appsKindLabel(e.Kind), appsKindColor(t, e.Kind)) })
			case 2:
				if e.Version == "" {
					ui.Text("—").Style(s.TextColor(t.TextMuted))
				} else {
					frostui.Mono(e.Version).Style(s.TextColor(t.Text), s.SingleLine(true))
				}
			case 3:
				ui.Row().Children(func() { appsStatusPill(t, e) })
			}
		}).RowHeight(rowHeight).Sort(p.sort).Select(p.chosen).Label("Installed apps")
		table.Style(s.Grow(1))
		table.Rows.KeepAccent()
		table.Rows.TrackScroll(p.scroll)
	})
}

// The app name beside the artwork already identifies the row or card.
func appsAvatar(e AppEntry, size float32) {
	if e.Icon != nil {
		ui.Image(e.Icon).Style(s.Size(s.Length(size), s.Length(size)), s.Shrink(0)).AccessHidden(true)
		return
	}
	frostui.SquareAvatar(e.Name, size)
}

// inspector is the card at the right: the chosen entry's facts and its
// actions.
func (p *appsPage) inspector(e *AppEntry) {
	t := ui.Current().Theme()
	frostui.Card().Style(s.Width(300), s.Gap(14), s.Shrink(0)).Children(func() {
		if e == nil {
			frostui.Empty("package-x-generic", "Pick an app", "Its details and actions show here.")
			return
		}
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			appsAvatar(*e, 52)
			ui.Column().Style(s.Gap(5), s.Grow(1), s.MinWidth(0), s.Align(s.Start)).Children(func() {
				ui.Text(e.Name).Style(s.FontSize(textSize(17)), s.FontWeight(s.Bold), s.MaxLines(2))
				frostui.ColorPill(appsKindLabel(e.Kind), appsKindColor(t, e.Kind))
			})
		})
		if e.Summary != "" {
			frostui.Muted(e.Summary).Style(s.Wrap(true))
		}
		frostui.RowDivider()
		facts := []frostui.KeyValue{{Key: "ID", Value: e.ID, Mono: true}}
		if e.Branch != "" {
			facts = append(facts, frostui.KeyValue{Key: "Branch", Value: e.Branch})
		}
		if e.Version != "" {
			facts = append(facts, frostui.KeyValue{Key: "Version", Value: e.Version})
		}
		if e.Origin != "" {
			facts = append(facts, frostui.KeyValue{Key: "Origin", Value: e.Origin})
		}
		if e.Update != "" {
			facts = append(facts, frostui.KeyValue{Key: "Update to", Value: e.Update})
		}
		if e.Pinned {
			facts = append(facts, frostui.KeyValue{Key: "Pinned", Value: "Upgrades leave it at this version"})
		}
		frostui.KeyValues(facts, frostui.KeyValuesStyle{KeyWidth: 72, Gap: 10, FontSize: 12.5})
		if len(e.Actions) == 0 {
			return
		}
		frostui.RowDivider()
		// Keep the action positions stable when the busy line comes and goes.
		ui.Show(e.Busy, func() { frostui.Loading("Working…") })
		for _, a := range e.Actions {
			p.actionButton(t, *e, a)
		}
	})
}

// actionButton draws one inspector action and dispatches it to the
// entry's domain.
func (p *appsPage) actionButton(t *ui.Theme, e AppEntry, a AppAction) {
	var b ui.Element
	switch a {
	case ActUpdate:
		b = frostui.LabeledButton("software-update-available", "Update to "+e.Update, true)
	case ActOpen:
		b = frostui.LabeledButton("window-new", "Open", false)
	case ActPin:
		b = frostui.LabeledButton("changes-prevent", "Pin this version", false)
	case ActUnpin:
		b = frostui.LabeledButton("changes-allow", "Unpin version", false)
	case ActUninstall:
		b = frostui.LabeledButton("user-trash", "Uninstall", false).Style(s.TextColor(t.Danger), s.AlignSelf(s.Start))
	default:
		return
	}
	b.Key(int(a))
	blocked := e.Busy || e.Confirming
	press := func() {
		p.act(e, a)
		p.changed()
	}
	switch a {
	case ActPin, ActUnpin, ActUninstall:
		// Focus can return here even while the confirmed job runs.
		BusyButton(b, func() bool { return blocked }, press)
		p.s.Env.restoreAppActionFocus(b, installedAppAction(e.Key, a))
	default:
		// Open starts the app and changes nothing, so it stays while a job runs.
		b.Disabled(blocked && a != ActOpen).OnClick(press)
	}
}

// act sends action to the domain of e's kind.
func (p *appsPage) act(e AppEntry, a AppAction) {
	if appsIsFlatpak(e.Kind) {
		p.actFlatpak(e.Key, a)
	} else {
		p.actBrew(e.Key, a)
	}
}

func (p *appsPage) refresh() {
	if p.flatpakStatus().Available || configuredAppsCenter(p.s.Env) != "" {
		p.s.Flatpak.RefreshApps()
	}
	p.refreshBrew()
}

func (p *appsPage) refreshBrew() {
	if p.brewStatus().Available {
		p.s.Brew.RefreshApps()
	}
}

// show opens the Installed tab with a kind filter.
func (p *appsPage) show(filter string) {
	p.tab, p.filter = appsTabInstalled, filter
	p.query.Set("")
	p.changed()
	p.s.Env.Navigate(navigation.Apps)
}

// Commands are the page's palette entries: refresh the inventory, open the
// software center, show one kind, and Homebrew's own.
func (p *appsPage) Commands() []frostui.Command {
	fp, br := p.flatpakStatus(), p.brewStatus()
	var cmds []frostui.Command
	if fp.Available || br.Available {
		cmds = append(cmds, frostui.Command{
			ID: "apps-refresh", Title: "Refresh installed apps", Group: "Apps", Icon: "view-refresh",
			Hint:     "reload installed flatpak homebrew packages",
			Disabled: appsLoading(fp, br), Reason: "loading", Run: p.refresh,
		})
	}
	if appID, name, ok := p.center(); ok {
		cmds = append(cmds, frostui.Command{
			ID: "apps-open-center", Title: "Open " + name, Group: "Apps", Icon: "system-software-install",
			Hint: "software center store install find apps",
			Run:  func() { p.s.Flatpak.LaunchApp(appID) },
		})
	}
	if fp.Available {
		cmds = append(cmds, frostui.Command{
			ID: "apps-show-flatpak", Title: "Show Flatpak apps", Group: "Apps", Icon: "package-x-generic",
			Run: func() { p.show(appsShowFlatpak) },
		})
	}
	if br.Available {
		cmds = append(cmds, frostui.Command{
			ID: "apps-show-homebrew", Title: "Show Homebrew packages", Group: "Apps", Icon: "package-x-generic",
			Hint: "formulae casks brew", Run: func() { p.show(appsShowHomebrew) },
		})
	}
	return append(cmds, p.s.Brew.Commands()...)
}

// Badge is none: the Updates page counts the updates.
func (p *appsPage) Badge() (string, frostui.Tone) { return "", frostui.Neutral }

// --- Pure helpers -----------------------------------------------------------

func appsIsFlatpak(k AppKind) bool { return k == AppFlatpakSystem || k == AppFlatpakUser }

func appsLoading(fp, br AppsStatus) bool {
	return (fp.Available && fp.Loading) || (br.Available && br.Loading)
}

// appsFilters are the kind filter's choices: All, then each kind whose
// inventory is available.
func appsFilters(fp, br AppsStatus) []string {
	out := []string{appsShowAll}
	if fp.Available {
		out = append(out, appsShowFlatpak)
	}
	if br.Available {
		out = append(out, appsShowHomebrew, appsShowCasks)
	}
	return out
}

// appsFilter returns the entries of the kinds filter shows whose name or
// ID holds query, ignoring case. Homebrew shows formulae and casks; Casks
// only casks.
func appsFilter(rows []AppEntry, filter, query string) []AppEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []AppEntry
	for _, e := range rows {
		switch filter {
		case appsShowFlatpak:
			if !appsIsFlatpak(e.Kind) {
				continue
			}
		case appsShowHomebrew:
			if appsIsFlatpak(e.Kind) {
				continue
			}
		case appsShowCasks:
			if e.Kind != AppCask {
				continue
			}
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Name), q) && !strings.Contains(strings.ToLower(e.ID), q) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// appsSort sorts a copy of rows by order's column: the name (the default),
// the source (the kinds' order) or the version (numbers as numbers), then
// by name and key so equal rows keep a stable order.
func appsSort(rows []AppEntry, order ui.SortOrder) []AppEntry {
	out := slices.Clone(rows)
	slices.SortStableFunc(out, func(a, b AppEntry) int {
		r := 0
		switch order.Column {
		case appsColSource:
			r = cmp.Compare(a.Kind, b.Kind)
		case appsColVersion:
			r = appsNaturalCompare(a.Version, b.Version)
		}
		if r == 0 {
			r = appsNaturalCompare(a.Name, b.Name)
		}
		if r == 0 {
			r = strings.Compare(a.Key, b.Key)
		}
		if order.Descending {
			r = -r
		}
		return r
	})
	return out
}

// appsNaturalCompare compares a and b ignoring case, with runs of digits
// compared as numbers: "1.9" before "1.10", "gh" before "GIMP".
func appsNaturalCompare(a, b string) int {
	for a != "" && b != "" {
		if appsIsDigit(a[0]) && appsIsDigit(b[0]) {
			na, ra := appsDigits(a)
			nb, rb := appsDigits(b)
			if r := cmp.Compare(len(na), len(nb)); r != 0 {
				return r
			}
			if r := strings.Compare(na, nb); r != 0 {
				return r
			}
			a, b = ra, rb
			continue
		}
		ca, sa := utf8.DecodeRuneInString(a)
		cb, sb := utf8.DecodeRuneInString(b)
		if r := cmp.Compare(unicode.ToLower(ca), unicode.ToLower(cb)); r != 0 {
			return r
		}
		a, b = a[sa:], b[sb:]
	}
	return cmp.Compare(len(a), len(b))
}

func appsIsDigit(c byte) bool { return c >= '0' && c <= '9' }

// appsDigits splits the leading digits off s, without leading zeros.
func appsDigits(s string) (digits, rest string) {
	i := 0
	for i < len(s) && appsIsDigit(s[i]) {
		i++
	}
	digits = strings.TrimLeft(s[:i], "0")
	return digits, s[i:]
}

// appsSubtitle counts the installed entries by source, leaving out a source
// whose inventory failed even if the table still shows some of its rows.
func appsSubtitle(entries []AppEntry, fp, br AppsStatus) string {
	flatpaks, brews := 0, 0
	for _, e := range entries {
		if appsIsFlatpak(e.Kind) {
			flatpaks++
		} else {
			brews++
		}
	}
	if len(entries) == 0 && appsLoading(fp, br) {
		return "Looking for installed apps…"
	}
	fps := appsCount(flatpaks, "Flatpak app", "Flatpak apps")
	bws := appsCount(brews, "Homebrew package", "Homebrew packages")
	fpCounted, brCounted := fp.Available && fp.Err == "", br.Available && br.Err == ""
	switch {
	case fpCounted && brCounted:
		return fmt.Sprintf("%d installed: %s and %s", flatpaks+brews, fps, bws)
	case fpCounted:
		return fps + " installed"
	case brCounted:
		return bws + " installed"
	}
	return "Find and install apps"
}

func appsCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// appsCenterName names a software center by its application ID: the last
// part of the ID, with the usual centers spelled as their desktops do.
func appsCenterName(appID string) string {
	switch appID {
	case "org.gnome.Software":
		return "Software"
	case "org.kde.discover":
		return "Discover"
	}
	name := appID[strings.LastIndex(appID, ".")+1:]
	if name == "" {
		return appID
	}
	return name
}

// appsKindLabel is the Source pill's text.
func appsKindLabel(k AppKind) string {
	switch k {
	case AppFlatpakSystem:
		return "Flatpak"
	case AppFlatpakUser:
		return "Flatpak (you)"
	case AppFormula:
		return "Formula"
	case AppCask:
		return "Cask"
	}
	return ""
}

// appsKindColor is the Source pill's color: Flatpak in the accent, the
// user's Flatpak apps in green, formulae in amber, casks in violet.
func appsKindColor(t *ui.Theme, k AppKind) s.Color {
	switch k {
	case AppFlatpakSystem:
		return t.Accent
	case AppFlatpakUser:
		return t.Success
	case AppFormula:
		return t.Warning
	}
	if t.Dark {
		return s.Oklch(0.78, 0.13, 300)
	}
	return s.Oklch(0.5, 0.2, 300)
}

// appsStatusPill is the last column: a spinner while a job works on the
// entry, else Update or Pinned. The table draws it under SoftSelection, so
// the Update pill takes the page theme's accent from t.
func appsStatusPill(t *ui.Theme, e AppEntry) {
	switch {
	case e.Busy:
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Spinner().Style(s.Width(14), s.Height(14)).Label("Working")
			frostui.Caption("Working").Style(s.TextColor(t.TextMuted))
		})
	case e.Update != "":
		frostui.DotPill("Update", t.Accent).Tooltip("Update to " + e.Update)
	case e.Pinned:
		frostui.IconPill("changes-prevent", "Pinned", frostui.Neutral)
	}
}
