// Package window draws ChairLift's windows with MyGo: the command-center
// main window, which composes the frostui shell around the views' pages,
// and the first-run window (firstrun.go).
package window

import (
	_ "embed"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/version"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

//go:embed assets/chairlift-symbolic.svg
var logoSVG []byte

// LogoSVG is ChairLift's symbolic icon, as data/icons ships it.
func LogoSVG() []byte { return logoSVG }

// Main is the main window's state: the shell, the pages and the
// navigation inventory. It belongs to the UI thread.
type Main struct {
	Env   *views.Env
	Store *views.Store
	Shell frostui.Shell
	Items []navigation.Item

	// Quit closes the app; the app sets it.
	Quit func()

	help []pageview.HelpResource

	// Navigate requests entry focus; the rail selects directly in the shell.
	focusPage string
}

// NewMain builds the main window's state from the configuration in env.
func NewMain(env *views.Env, store *views.Store) *Main {
	m := &Main{Env: env, Store: store}
	m.Items = store.VisiblePages()
	m.Shell.Brand = frostui.Brand{Name: launchmode.DisplayName, Logo: ui.MustParseSVG(logoSVG)}
	m.Shell.Select(m.Items[0].Name)
	m.Shell.Dialogs = env.Dialogs
	m.Shell.Console.Subtitle = "Every command " + launchmode.DisplayName + " runs, as it runs"
	env.SetNavigate(m.Navigate)
	if env.Enabled(navigation.HelpConfigPage, navigation.HelpGroup) {
		if g := env.Group(navigation.HelpConfigPage, navigation.HelpGroup); g != nil {
			m.help = pageview.HelpResources(g.Website, g.Issues, g.Chat)
		}
	}
	return m
}

// Navigate shows page when it is visible. The shell handles the rail's
// selection directly; shortcuts, palette commands and page links come here.
func (m *Main) Navigate(page string) {
	if item, ok := navigation.Resolve(page, m.Items); ok {
		if m.Shell.Selected() != item.Name {
			m.focusPage = item.Name
		}
		m.Shell.Select(item.Name)
		m.Store.Live.SetVisible(item.Name == navigation.Overview)
	}
}

// ApplyLaunch applies the main window's launcher actions: Check for updates
// opens Updates and runs its own Check now, and Features opens Features. A
// page the configuration hides is left alone, so the app opens as usual with
// no error. Neither action installs, restarts or changes software.
//
// A second live launch reaches an open window. When the target page is
// visible, a launcher action deliberately differs from the window's own
// navigation shortcuts, which leave an open overlay open and the page
// unchanged: a dialog waiting for a decision (a confirmation, or the
// Problems page's Report dialog) is left exactly as it is, with no
// navigation, no check and no focus change, never answered or canceled; a
// dismissible overlay (the command palette, Help, Keyboard shortcuts, About)
// closes the normal way first, then the page opens. A hidden page returns
// before any of this, so nothing is closed.
func (m *Main) ApplyLaunch(o launchmode.Options) {
	page := ""
	switch {
	case o.CheckUpdates:
		page = navigation.Updates
	case o.Features:
		page = navigation.Features
	default:
		return
	}
	if _, ok := navigation.Resolve(page, m.Items); !ok {
		return
	}
	if m.Store.DecisionDialogShowing() {
		return
	}
	if m.Shell.Palette.Showing() {
		m.Shell.Palette.Hide()
	}
	if m.Shell.Info.Showing() {
		m.Shell.Info.Close()
	}
	m.Navigate(page)
	if o.CheckUpdates {
		m.Store.CheckNow()
	}
}

// WindowFocused refreshes image status, outstanding feature work, and
// external settings on the visible page when the window receives focus.
func (m *Main) WindowFocused() {
	m.Store.System.RefreshImageOnFocus()
	m.Store.Features.RefreshUnansweredOnFocus()
	switch m.Shell.Selected() {
	case navigation.Apps:
		m.Store.RefreshAppShellChoices()
	case navigation.Updates:
		m.Store.RefreshAppAutoUpdate()
	case navigation.Features:
		m.Store.RefreshPhoneLink()
	}
}

// CanClose reports whether closing the window now is safe: false while a
// job a cancel cannot stop runs, since the app would end with the work
// still going on, and a new ChairLift's empty queue could start a second
// change beside it. A stoppable job or one that only waits does not hold
// the window. The app vetoes the window's close, and so mygo.App.Quit and
// SIGTERM too, while it is false; a refusal shows a toast in the next frame.
// It runs on the UI thread.
func (m *Main) CanClose() bool {
	job := m.Env.RunningUnstoppable()
	if job == nil {
		return true
	}
	title := job.Title
	log.Printf("window: close refused while %q runs", title)
	// One ID: closing again replaces the toast instead of stacking it.
	m.Env.Post(func() {
		m.Env.AddToast(ui.Toast{ID: "close-refused", Title: closeRefusedText(title), Type: "info"})
	})
	return false
}

// View makes the window, once. The pages, the rail's badges, the palette's
// commands and the status bar follow the Env's Version.
func (m *Main) View() {
	c := ui.Current()
	type notice struct{ text, closeLabel string }
	notices := ui.NewSignalFunc[[]*notice](nil, nil).OwnedWrite()
	var noticeArea ui.Element
	addNotice := func(text, closeLabel string) {
		notices.Set(append([]*notice{{text, closeLabel}}, notices.Peek()...))
		// Reveal the new notice even if the person was reading older ones.
		if noticeArea != (ui.Element{}) {
			noticeArea.ScrollTo(0, 0)
		}
		c.Announce(text)
	}
	// SetToaster may deliver errors held before the first frame.
	m.Env.SetToaster(func(t ui.Toast) {
		// Only the plain errors from Env.ToastError move inline. Leave timed
		// toasts and any toast with MyGo identity or actions to MyGo.
		if t.Type != "error" || t.Timeout >= 0 || t.ID != "" || t.Description != "" || t.Action != "" || t.OnClose != nil {
			c.AddToast(t)
			return
		}
		addNotice(t.Title, "Close")
	})
	if m.Env.ConfigErr != nil {
		configWarning(c, configToastText(m.Env.ConfigErr), addNotice)
	}
	m.Env.SetAnnouncer(c.Announce)
	ui.Watch(c.WindowActive().Get, func(on, _ bool) { m.Env.WindowActive(on) })
	// The shell owns the shortcut and its buttons. Watch their shared
	// state so every route announces once without changing focus.
	consoleOpen := ui.Untrack(m.Shell.Console.IsOpen)
	ui.Watch(m.Shell.Console.IsOpen, func(open, _ bool) {
		if open == consoleOpen {
			return // The initial state is not an open or close action.
		}
		consoleOpen = open
		if open {
			c.Announce("Console opened")
		} else {
			c.Announce("Console closed")
		}
	})
	frostui.TopToasts("Close")
	m.bindShortcuts()
	// The rail, the palette and the pages' links select a page; only a
	// visible one stays, and Live samples while the Overview shows.
	ui.Watch(m.Shell.Selected, func(page, _ string) {
		item, ok := navigation.Resolve(page, m.Items)
		if !ok {
			m.Navigate(m.Items[0].Name)
			return
		}
		m.Store.Live.SetVisible(page == navigation.Overview)
		c.Announce(item.Title)
	})
	uptime := ui.NewMemo(func() string {
		m.Env.Version()
		m.Store.Live.Revision()
		return m.Store.System.Info().Uptime
	})
	var shownDisk diskStatus
	var lastJob *frostui.Job
	disk := ui.NewMemo(func() diskStatus {
		d := m.Store.Live.Disk()
		job := m.Env.Jobs.Current()
		// Hold only the displayed item. A different running job means the
		// previous one ended even if the queue never went visibly idle.
		hold := job != nil && (lastJob == nil || job == lastJob)
		lastJob = job
		if !hold {
			shownDisk = diskStatus{}
			if d.Total != 0 {
				shownDisk = diskStatus{text: sysinfo.FormatBytes(d.Free) + " free", path: d.Path}
			}
		}
		return shownDisk
	})
	// Env.Version and Jobs.Rev also change when no item actually changes.
	// Do not replace the shell's buttons just because those signals moved.
	start := ui.NewMemoFunc(func() []frostui.StatusItem { return m.statusStart(uptime.Get()) }, sameStatusItems)
	end := ui.NewMemoFunc(func() []frostui.StatusItem { return m.statusEnd(disk.Get()) }, sameStatusItems)
	// Startup focuses the region without putting an action under Enter.
	// Later, Navigate transfers focus into the page. Ordinary entry
	// focus leaves the heading at the top; section jumps may scroll.
	initial := true
	entryFocus := ui.FocusOptions{PreventScroll: true}
	frame := frostui.Frame{
		Nav:     m.nav,
		Actions: m.actions,
		Menu:    m.menu,
		RailFooter: func() {
			frostui.JobCard(m.Env.Jobs.Jobs)
			ui.Dynamic(func() {
				m.Env.Version()
				m.hostCard()
			})
		},
		Content: func() {
			// The shell keeps a single scroller around Content. Anchor at
			// its top edge, above the shell's SpaceXL page padding, so
			// aligning here restores the padding as well as the heading.
			top := ui.Box().Style(s.Position(s.Absolute), s.Top(-frostui.SpaceXL), s.Width(0), s.Height(0))
			ui.DynamicOn(m.Shell.Selected, func(id string) {
				pending := m.focusPage == id
				m.focusPage = ""
				item, ok := navigation.Resolve(id, m.Items)
				page := m.Store.Page(id)
				if !ok || page == nil {
					return
				}
				switch id {
				case navigation.Apps:
					m.Store.RefreshAppShellChoices()
				case navigation.Updates:
					m.Store.RefreshAppAutoUpdate()
				case navigation.Features:
					m.Store.RefreshPhoneLink()
				}
				region := ui.Column().Style(s.Gap(18), s.Align(s.Stretch)).
					Role(ui.RoleGroup).Label(item.Title + " content").TabStop(false)
				if initial {
					initial = false
					region.AutoFocus(entryFocus)
				} else {
					top.ScrollIntoView(ui.ScrollIntoViewOptions{Align: s.Start, NearestContainer: true})
				}
				region.Children(func() {
					ui.Dynamic(func() {
						m.Env.Version()
						if !pending {
							page.View(nil)
							return
						}
						pending = false
						var target ui.Element
						page.View(func(el ui.Element) {
							if target == (ui.Element{}) {
								target = el
							}
						})
						if target == (ui.Element{}) {
							target = region // No main control (e.g. while loading).
						}
						// Entry focus is a fallback. A page can focus a control
						// now or request AutoFocus when the frame lays out.
						if !ui.Untrack(region.FocusWithin) {
							target.Focus(entryFocus)
						}
					})
				})
			})
		},
		Commands:    m.Commands,
		Status:      start.Get,
		StatusEnd:   end.Get,
		ConsoleData: m.Env.Console,
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() { m.Shell.View(frame) })
		// The shell owns the page scroller; reserve a separate strip below
		// the shell so the notices neither scroll with nor cover the page.
		ui.Show(func() bool { return len(notices.Get()) > 0 }, func() {
			const noticeMaxHeight = 180 // less than a third of the minimum window height
			noticeArea = ui.ScrollView().Style(s.MaxHeight(noticeMaxHeight), s.Padding(frostui.SpaceS, frostui.SpaceXL),
				s.Gap(frostui.SpaceS), s.Align(s.Center), s.Background(s.Palette.Background)).Label("Persistent notices")
			noticeArea.Children(func() {
				ui.For(notices.Get, func(n *notice) *notice { return n }, func(n *notice) {
					persistentNotice(n.text, n.closeLabel, func() {
						notices.Set(slices.DeleteFunc(slices.Clone(notices.Peek()), func(o *notice) bool { return o == n }))
					})
				})
			})
			ui.OnCleanup(func() { noticeArea = ui.Element{} })
		})
	})
}

// closeRefusedText says why the window stayed open after a close.
func closeRefusedText(job string) string {
	return launchmode.DisplayName + " cannot close yet: " + job + " must finish first."
}

// persistentNotice stays in the notice strip until closed.
func persistentNotice(text, closeLabel string, dismiss func()) {
	c := ui.Current()
	frostui.Card().Style(s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(frostui.SpaceM),
		s.Padding(frostui.SpaceS, frostui.SpaceM), s.Width(s.Fill), s.MaxWidth(frostui.ToastWidth), s.NoShrink(true),
		s.BorderColor(func() s.Color { return frostui.ColorsOf(c.Theme()).LineStrong })).Role(ui.RoleStatus).Label(text).
		OnKey(func(k ui.KeyEvent) bool {
			if k.Key != ui.KeyEscape || k.Mods != 0 {
				return false
			}
			dismiss()
			return true
		}).Children(func() {
		frostui.Icon("dialog-warning").Style(s.TextColor(s.Palette.Warning))
		message := ui.Text(text).Style(s.Grow(1), s.Shrink(1), s.Wrap(true))
		frostui.QuietIconButton("window-close", closeLabel).DescribedBy(message).OnClick(dismiss)
	})
}

// configWarning waits to announce the persistent startup notice until the
// screen reader has entered the window.
func configWarning(c *ui.Context, text string, show func(text, closeLabel string)) {
	active, hidden := c.WindowActive(), c.WindowHidden()
	shown := false
	ui.Watch(func() bool { return active.Get() && !hidden.Get() }, func(ready, _ bool) {
		if ready && !shown {
			// Add the warning and announce it only after startup focus settles.
			// Otherwise some screen readers also read it on entering the window.
			ui.OnCleanup(c.After(500*time.Millisecond, func() {
				shown = true
				show(text, "Dismiss configuration warning")
			}))
		}
	})
}

func configToastText(err error) string {
	type toaster interface{ ToastMessage() string }
	if t, ok := err.(toaster); ok {
		return t.ToastMessage()
	}
	return err.Error()
}

func (m *Main) nav() []frostui.NavSection {
	m.Env.Version()
	sec := frostui.NavSection{Title: "System"}
	for _, item := range m.Items {
		ni := frostui.NavItem{ID: item.Name, Title: item.Title, Icon: item.Icon, Shortcut: item.Display()}
		if p := m.Store.Page(item.Name); p != nil {
			ni.Badge, ni.BadgeTone = p.Badge()
		}
		sec.Items = append(sec.Items, ni)
	}
	return []frostui.NavSection{sec}
}

func (m *Main) actions() {
	desc := views.UpdateCheckDescription(m.Env.DryRun)
	check := frostui.IconButton("view-refresh", navigation.CheckUpdatesTitle+" (Ctrl R)").
		Tooltip("Ctrl R: " + desc)
	views.BusyButton(check,
		func() bool { m.Env.Version(); return m.Store.Checking() }, m.checkAll)
}

// checkAll refreshes update status without starting a download.
func (m *Main) checkAll() {
	m.Store.CheckAll()
	m.Env.Changed()
}

func (m *Main) menu(menu *ui.Menu) {
	menu.Item("Command palette").Shortcut(ui.Cmd, ui.KeyK).OnClick(m.Shell.Palette.Show)
	menu.Item("Keyboard shortcuts").Shortcut(ui.Cmd|ui.Shift, ui.KeySlash).OnClick(m.showShortcuts)
	menu.Item("Help").Shortcut(0, ui.KeyF1).OnClick(m.showHelp)
	menu.Item(aboutTitle).OnClick(m.showAbout)
	menu.Separator()
	menu.Item("Quit").Shortcut(ui.Cmd, ui.KeyQ).OnClick(func() {
		if m.Quit != nil {
			m.Quit()
		}
	})
}

// bindShortcuts binds every shortcut navigation advertises, except the
// palette's and the console's, which the shell binds itself.
func (m *Main) bindShortcuts() {
	for _, s := range navigation.Shortcuts(m.Items) {
		if s.Action == navigation.ActionPalette || s.Action == navigation.ActionConsole {
			continue
		}
		mods, key, ok := keyOf(s.Keys)
		if !ok {
			log.Printf("window: shortcut %v has no key binding", s.Keys)
			continue
		}
		action := s.Action
		ui.Shortcut(mods, key, func() { m.runAction(action) })
	}
}

func (m *Main) runAction(action string) {
	switch action {
	case navigation.ActionPalette:
		m.Shell.Palette.Show()
	case navigation.ActionConsole:
		m.Shell.Console.SetOpen(!m.Shell.Console.IsOpen())
	case navigation.ActionCheck:
		m.checkAll()
	case navigation.ActionShortcuts:
		m.showShortcuts()
	case navigation.ActionHelp:
		m.showHelp()
	case navigation.ActionQuit:
		if m.Quit != nil {
			m.Quit()
		}
	default:
		m.Navigate(action)
	}
}

// keyOf maps navigation's key names to MyGo's.
func keyOf(keys []string) (ui.Modifiers, ui.Key, bool) {
	var mods ui.Modifiers
	for i, k := range keys {
		last := i == len(keys)-1
		switch {
		case k == "Ctrl" && !last:
			mods |= ui.Cmd
		case k == "Alt" && !last:
			mods |= ui.Alt
		case k == "Shift" && !last:
			mods |= ui.Shift
		case last:
			key, ok := keyNames[k]
			if k == "?" {
				mods |= ui.Shift
			}
			return mods, key, ok
		default:
			return 0, 0, false
		}
	}
	return 0, 0, false
}

var keyNames = map[string]ui.Key{
	"1": ui.Key1, "2": ui.Key2, "3": ui.Key3, "4": ui.Key4, "5": ui.Key5,
	"6": ui.Key6, "7": ui.Key7, "8": ui.Key8, "9": ui.Key9,
	"K": ui.KeyK, "J": ui.KeyJ, "R": ui.KeyR, "Q": ui.KeyQ, "?": ui.KeySlash, "F1": ui.KeyF1,
}

// Commands are the palette's: every page's, then "Go to" each page, then
// the window's own. Each one's Run ends with Changed, so the pages show
// what it did.
func (m *Main) Commands() []frostui.Command {
	m.Env.Version()
	var cmds []frostui.Command
	for _, item := range m.Items {
		if p := m.Store.Page(item.Name); p != nil {
			cmds = append(cmds, p.Commands()...)
		}
	}
	for _, item := range m.Items {
		name := item.Name
		cmds = append(cmds, frostui.Command{
			ID: "go-" + name, Title: "Go to " + item.Title, Group: "Go to", Icon: item.Icon,
			Keys: item.Keys, Run: func() { m.Navigate(name) },
		})
	}
	cmds = append(cmds,
		frostui.Command{ID: "check", Title: navigation.CheckUpdatesTitle, Group: launchmode.DisplayName, Icon: "view-refresh", Keys: []string{"Ctrl", "R"},
			Disabled: m.Store.Checking(), Reason: "checking", Run: m.Store.CheckAll},
		frostui.Command{ID: "stop-jobs", Title: "Stop the running jobs", Group: launchmode.DisplayName, Icon: "process-stop",
			Hint: "cancel queue", Disabled: !m.Env.Jobs.Busy(), Reason: "nothing runs", Run: m.Env.Jobs.CancelAll},
		frostui.Command{ID: "console", Title: "Show or hide the console", Group: launchmode.DisplayName, Icon: "utilities-terminal", Keys: []string{"Ctrl", "J"},
			Run: func() { m.Shell.Console.SetOpen(!m.Shell.Console.IsOpen()) }},
		frostui.Command{ID: "shortcuts", Title: "Keyboard shortcuts", Group: launchmode.DisplayName, Icon: "input-keyboard", Keys: []string{"Ctrl", "?"}, Run: m.showShortcuts},
		frostui.Command{ID: "help", Title: "Help", Group: launchmode.DisplayName, Icon: "help-browser", Keys: []string{"F1"}, Run: m.showHelp},
		frostui.Command{ID: "about", Title: aboutTitle, Group: launchmode.DisplayName, Icon: "help-about", Run: m.showAbout},
	)
	cmds = uniqueCommands(cmds)
	for i := range cmds {
		if run := cmds[i].Run; run != nil {
			cmds[i].Run = func() {
				run()
				m.Env.Changed()
			}
		}
	}
	return cmds
}

// uniqueCommands keeps the first command of each ID: two pages may list
// the same shared command (Homebrew's on Apps and Updates), and the palette
// keys its rows by ID.
func uniqueCommands(cmds []frostui.Command) []frostui.Command {
	seen := make(map[string]bool, len(cmds))
	out := cmds[:0]
	for _, c := range cmds {
		if !seen[c.ID] {
			seen[c.ID] = true
			out = append(out, c)
		}
	}
	return out
}

func (m *Main) showShortcuts() {
	var entries []frostui.ShortcutEntry
	for _, s := range navigation.Shortcuts(m.Items) {
		entries = append(entries, frostui.ShortcutEntry{Group: s.Group, Title: s.Title, Keys: s.Keys})
	}
	m.Shell.Info.Show("Keyboard shortcuts", frostui.ShortcutsBody(entries))
}

func (m *Main) showHelp() {
	links := m.help
	m.Shell.Info.Show("Help", func() {
		frostui.Muted(launchmode.DisplayName + " keeps Snow Linux up to date and tidy. " +
			"Everything it runs shows in the console (Ctrl J).").Style(s.Wrap(true))
		ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
			frostui.Icon("web-browser")
			m.Env.ExternalLink(pageview.RollbackGuideLabel, pageview.RollbackGuideURL)
		})
		for _, l := range links {
			ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
				frostui.Icon("web-browser")
				m.Env.ExternalLink(l.Title, l.URL)
			})
		}
	})
}

const aboutTitle = "About " + launchmode.DisplayName

func (m *Main) showAbout() {
	about := frostui.About{
		Name: launchmode.DisplayName, Version: "ChairLift " + version.Version, Summary: "The system manager of Snow Linux.",
		Logo: "org.frostyard.ChairLift-symbolic", Website: "https://github.com/frostyard/chairlift",
		Issues: "https://github.com/frostyard/chairlift/issues", License: "MIT",
		Copyright: "© 2025-2026 Brian Ketelsen", Developers: []string{"Brian Ketelsen", "ChairLift contributors"},
	}
	if m.Env.OpenURI == nil {
		m.Shell.Info.Show(aboutTitle, frostui.AboutBody(about))
		return
	}
	// AboutBody's links have no opener hook. Keep its details but use
	// rehearsal-aware links for the browser.
	website, issues := about.Website, about.Issues
	about.Website, about.Issues = "", ""
	body := frostui.AboutBody(about)
	m.Shell.Info.Show(aboutTitle, func() {
		body()
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Justify(s.Center)).Children(func() {
			m.Env.ExternalLink("Website", website)
			m.Env.ExternalLink("Report an issue", issues)
		})
	})
}

func (m *Main) hostCard() {
	info := m.Store.System.Info()
	host := info.Hostname
	if host == "" {
		return
	}
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Avatar(host, nil).Style(s.Width(32), s.Height(32))
		ui.Column().Style(s.Grow(1)).Children(func() {
			frostui.Strong(host).Style(s.SingleLine(true))
			sub := info.Model
			if sub == "" && info.OSVersion != "" {
				sub = strings.TrimSpace(info.OSName + " " + info.OSVersion)
			}
			frostui.Caption(sub).Style(s.SingleLine(true))
		})
	})
}

// The main window's status actions are fixed: they navigate to a particular
// page or show the console, and never capture changing state from an item.
func sameStatusItems(a, b []frostui.StatusItem) bool {
	return slices.EqualFunc(a, b, func(a, b frostui.StatusItem) bool {
		return a.Icon == b.Icon && a.Text == b.Text && a.Tone == b.Tone &&
			a.Tooltip == b.Tooltip && a.Progress == b.Progress &&
			(a.OnClick == nil) == (b.OnClick == nil) && a.Menu == nil && b.Menu == nil
	})
}

func (m *Main) statusStart(uptime string) []frostui.StatusItem {
	m.Env.Version()
	info := m.Store.System.Info()
	var items []frostui.StatusItem
	if info.Booted.Present {
		name := info.OSName
		if name == "" {
			name = "Running now"
		}
		items = append(items, frostui.StatusItem{Icon: "security-high", Text: name + " " + info.Booted.Version, Tooltip: "The running system image", Progress: -1})
	}
	if info.Channel != "" {
		items = append(items, frostui.StatusItem{Icon: "media-playlist-shuffle", Text: info.Channel, Tooltip: "Update channel", Progress: -1})
	}
	if uptime != "" {
		items = append(items, frostui.StatusItem{Icon: "preferences-system-time", Text: uptime, Progress: -1})
	}
	if info.Staged.Present {
		text := "Update ready"
		if info.Staged.Version != "" {
			text = info.Staged.Version + " ready"
		}
		items = append(items, frostui.StatusItem{Icon: "system-reboot", Text: text, Tone: frostui.Accent,
			Tooltip: "Open Overview for restart instructions", Progress: -1, OnClick: func() { m.Navigate(navigation.Overview) }})
	}
	if m.Env.DryRun {
		items = append(items, frostui.StatusItem{Icon: "dialog-information", Text: "Dry run: preview only", Tone: frostui.Warning, Progress: -1})
	}
	return items
}

type diskStatus struct{ text, path string }

func (m *Main) statusEnd(disk diskStatus) []frostui.StatusItem {
	m.Env.Version()
	var items []frostui.StatusItem
	if cur := m.Env.Jobs.Current(); cur != nil {
		items = append(items, frostui.StatusItem{Text: cur.Title, Progress: max(m.Env.Jobs.BatchFraction(), 0.01),
			OnClick: func() { m.Shell.Console.SetOpen(true) }, Tooltip: "Show the console"})
	}
	if _, ok := navigation.Resolve(navigation.Updates, m.Items); ok {
		n, _ := m.Store.UpdateCount()
		staged := m.Store.System.Info().Staged.Present
		if src := m.Store.System.Source(); src != nil && src.Status().Running {
			staged = false
		}
		text, tone := plural(n, "update", "updates"), frostui.Neutral
		switch {
		case n > 0:
			tone = frostui.Accent
		case staged:
			text, tone = "Restart to finish", frostui.Accent
			if slices.ContainsFunc(m.Store.Sources(), func(src views.UpdateSource) bool {
				st := src.Status()
				return st.Available && !st.Running && st.Shutdown
			}) {
				text = "Shut down to finish"
			}
		}
		items = append(items, frostui.StatusItem{Icon: "software-update-available", Text: text, Progress: -1,
			Tone: tone, OnClick: func() { m.Navigate(navigation.Updates) }, Tooltip: "Open Updates"})
	}
	if _, ok := navigation.Resolve(navigation.Problems, m.Items); ok {
		if p := m.Store.Problems.Summary(); p.Known && (!p.SystemUnavailable || p.Count > 0) {
			tone := frostui.Neutral
			if p.Attention > 0 {
				tone = frostui.Warning
			}
			items = append(items, frostui.StatusItem{Icon: "dialog-warning", Text: plural(p.Count, "problem", "problems"), Tone: tone, Progress: -1,
				OnClick: func() { m.Navigate(navigation.Problems) }, Tooltip: "Open Problems"})
		}
	}
	if disk.text != "" {
		items = append(items, frostui.StatusItem{Icon: "drive-harddisk", Text: disk.text, Progress: -1,
			Tooltip: "Free space on " + disk.path})
	}
	return items
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// Ready logs the startup marker the end-to-end test waits for (ADR-0008).
func Ready(since time.Time) {
	log.Printf("app: window presented in %s (since activate)", time.Since(since))
}

// Describe is a one-line description of the window for logs.
func (m *Main) Describe() string {
	names := make([]string, len(m.Items))
	for i, it := range m.Items {
		names[i] = it.Name
	}
	return fmt.Sprintf("pages=%s", strings.Join(names, ","))
}
