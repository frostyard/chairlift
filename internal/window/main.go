// Package window draws ChairLift's windows with MyGo: the command-center
// main window, which composes the frostui shell around the views' pages,
// and the first-run window (firstrun.go).
package window

import (
	_ "embed"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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

	// Only shortcut and palette commands request page entry focus.
	commandNavigation bool
	focusPage         string
}

// NewMain builds the main window's state from the configuration in env.
func NewMain(env *views.Env, store *views.Store) *Main {
	m := &Main{Env: env, Store: store}
	m.Items = navigation.VisibleItems(env.Enabled)
	m.Shell.Brand = frostui.Brand{Name: "ChairLift", Tagline: "Snow Linux command center", Logo: ui.MustParseSVG(logoSVG)}
	m.Navigate(m.Items[0].Name)
	m.Shell.Dialogs = env.Dialogs
	m.Shell.Console.Subtitle = "every command ChairLift runs, as it runs"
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
		if m.commandNavigation && m.Shell.Selected() != item.Name {
			m.focusPage = item.Name
		}
		m.Shell.Select(item.Name)
		m.Store.Live.SetVisible(item.Name == navigation.Overview)
	}
}

func (m *Main) navigationCommand(run func()) {
	wasCommand := m.commandNavigation
	m.commandNavigation = true
	defer func() { m.commandNavigation = wasCommand }()
	run()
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
	m.Env.SetToaster(func(t ui.Toast) { c.AddToast(t) })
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
	if m.Env.ConfigErr != nil {
		// The configuration error stays until the file is fixed and
		// ChairLift restarts (ADR-0003).
		m.Env.AddToast(ui.Toast{ID: "config-error", Title: "Configuration error", Description: configToastText(m.Env.ConfigErr), Type: "error", Timeout: -1})
	}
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
	// Any change of the status bar's text makes a screen reader read the
	// whole bar. Hold what moves by itself while a job runs, so the bar
	// does not talk over what the job says.
	uptime := heldWhileJobRuns(m.Env, func() string {
		m.Store.Live.Revision()
		return m.Store.System.Info().Uptime
	})
	disk := heldWhileJobRuns(m.Env, func() diskStatus {
		d := m.Store.Live.Disk()
		if d.Total == 0 {
			return diskStatus{}
		}
		return diskStatus{text: sysinfo.FormatBytes(d.Free) + " free", path: d.Path}
	})
	// Startup focuses the region without putting an action under Enter.
	// Later, only command navigation transfers focus into the page.
	initial := true
	m.Shell.View(frostui.Frame{
		Nav:     m.nav,
		Actions: m.actions,
		Menu:    m.menu,
		RailFooter: func() {
			frostui.JobCard(m.Env.Jobs)
			ui.Dynamic(func() {
				m.Env.Version()
				m.hostCard()
			})
		},
		Content: func() {
			ui.DynamicOn(m.Shell.Selected, func(id string) {
				pending := m.focusPage == id
				m.focusPage = ""
				item, ok := navigation.Resolve(id, m.Items)
				page := m.Store.Page(id)
				if !ok || page == nil {
					return
				}
				region := ui.Column().Style(s.Gap(18), s.Align(s.Stretch)).
					Role(ui.RoleGroup).Label(item.Title + " content").TabStop(false)
				if initial {
					initial = false
					region.AutoFocus()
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
							target.Focus()
						}
					})
				})
			})
		},
		Commands:    m.Commands,
		Status:      func() []frostui.StatusItem { return m.statusStart(uptime.Get()) },
		StatusEnd:   func() []frostui.StatusItem { return m.statusEnd(disk.Get()) },
		ConsoleData: m.Env.Console,
	})
}

// heldWhileJobRuns is read's value as a status item shows it: while one job
// runs it stays as it was when the job started. A different running job means
// the previous one ended, even if the queue never went visibly idle. The two
// items have a memo each, so that a change of one does not remake the other's
// half of the bar.
func heldWhileJobRuns[T comparable](env *views.Env, read func() T) *ui.Memo[T] {
	var shown T
	var last *frostui.Job
	return ui.NewMemo(func() T {
		env.Version()
		job := env.Jobs.Current()
		hold := job != nil && (last == nil || job == last)
		last = job
		if !hold {
			shown = read()
		}
		return shown
	})
}

// closeRefusedText says why the window stayed open after a close.
func closeRefusedText(job string) string {
	return "ChairLift cannot close yet: " + job + " must finish first."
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
	views.BusyButton(frostui.IconButton("view-refresh", "Check for updates (Ctrl R)"),
		func() bool { m.Env.Version(); return m.Store.Checking() }, m.checkAll)
}

// checkAll starts a check of every source and shows that they check.
func (m *Main) checkAll() {
	m.Store.CheckAll()
	m.Env.Changed()
}

func (m *Main) menu(menu *ui.Menu) {
	menu.Item("Command palette").Shortcut(ui.Cmd, ui.KeyK).OnClick(m.Shell.Palette.Show)
	menu.Item("Keyboard shortcuts").Shortcut(ui.Cmd|ui.Shift, ui.KeySlash).OnClick(m.showShortcuts)
	menu.Item("Help").Shortcut(0, ui.KeyF1).OnClick(m.showHelp)
	menu.Item("About ChairLift").OnClick(m.showAbout)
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
		ui.Shortcut(mods, key, func() { m.navigationCommand(func() { m.runAction(action) }) })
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
		frostui.Command{ID: "check", Title: "Check for updates", Group: "ChairLift", Icon: "view-refresh", Keys: []string{"Ctrl", "R"},
			Disabled: m.Store.Checking(), Reason: "checking", Run: m.Store.CheckAll},
		frostui.Command{ID: "stop-jobs", Title: "Stop the running jobs", Group: "ChairLift", Icon: "process-stop",
			Hint: "cancel queue", Disabled: !m.Env.Jobs.Busy(), Reason: "nothing runs", Run: m.Env.Jobs.CancelAll},
		frostui.Command{ID: "console", Title: "Show or hide the console", Group: "ChairLift", Icon: "utilities-terminal", Keys: []string{"Ctrl", "J"},
			Run: func() { m.Shell.Console.SetOpen(!m.Shell.Console.IsOpen()) }},
		frostui.Command{ID: "shortcuts", Title: "Keyboard shortcuts", Group: "ChairLift", Icon: "input-keyboard", Keys: []string{"Ctrl", "?"}, Run: m.showShortcuts},
		frostui.Command{ID: "help", Title: "Help", Group: "ChairLift", Icon: "help-browser", Keys: []string{"F1"}, Run: m.showHelp},
		frostui.Command{ID: "about", Title: "About ChairLift", Group: "ChairLift", Icon: "help-about", Run: m.showAbout},
	)
	cmds = uniqueCommands(cmds)
	for i := range cmds {
		if run := cmds[i].Run; run != nil {
			cmds[i].Run = func() {
				m.navigationCommand(run)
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
		frostui.Muted("ChairLift keeps Snow Linux up to date and tidy. Everything it runs shows in the console (Ctrl J).").Style(s.Wrap(true))
		if len(links) == 0 {
			frostui.Muted("No help links are configured.")
			return
		}
		for _, l := range links {
			ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
				frostui.Icon("web-browser")
				ui.Link(l.Title, l.URL)
			})
		}
	})
}

func (m *Main) showAbout() {
	m.Shell.Info.Show("About ChairLift", frostui.AboutBody(frostui.About{
		Name: "ChairLift", Version: version.Version, Summary: "The system manager of Snow Linux.",
		Logo: "org.frostyard.ChairLift-symbolic", Website: "https://github.com/frostyard/chairlift",
		Issues: "https://github.com/frostyard/chairlift/issues", License: "MIT",
		Copyright: "© 2025-2026 Brian Ketelsen", Developers: []string{"Brian Ketelsen", "ChairLift contributors"},
	}))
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

func (m *Main) statusStart(uptime string) []frostui.StatusItem {
	m.Env.Version()
	info := m.Store.System.Info()
	var items []frostui.StatusItem
	if info.Booted.Present {
		name := info.OSName
		if name == "" {
			name = "Booted"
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
		items = append(items, frostui.StatusItem{Icon: "system-reboot", Text: info.Staged.Version + " staged", Tone: frostui.Accent,
			Tooltip: "Restart to use it", Progress: -1, OnClick: func() { m.Navigate(navigation.Overview) }})
	}
	if m.Env.DryRun {
		items = append(items, frostui.StatusItem{Icon: "dialog-information", Text: "Dry run: nothing changes", Tone: frostui.Warning, Progress: -1})
	}
	return items
}

type diskStatus struct{ text, path string }

func (m *Main) statusEnd(disk diskStatus) []frostui.StatusItem {
	m.Env.Version()
	var items []frostui.StatusItem
	if cur := m.Env.Jobs.Current(); cur != nil {
		m.statusJob(cur)
	}
	if _, ok := navigation.Resolve(navigation.Updates, m.Items); ok {
		n, _ := m.Store.UpdateCount()
		items = append(items, frostui.StatusItem{Icon: "software-update-available", Text: plural(n, "update", "updates"), Progress: -1,
			Tone:    map[bool]frostui.Tone{true: frostui.Accent, false: frostui.Neutral}[n > 0],
			OnClick: func() { m.Navigate(navigation.Updates) }, Tooltip: "Open Updates"})
	}
	if _, ok := navigation.Resolve(navigation.Problems, m.Items); ok {
		if p := m.Store.Problems.Summary(); p.Known {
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

// statusJob draws the running job in the status bar, before the items
// statusEnd returns: the bar calls statusEnd where it makes its items. It is
// not a frostui.StatusItem, because an item that comes and goes changes the
// bar's text, and a screen reader then reads the whole bar at the start and
// the end of each job. So this one is for the eye and the pointer. The
// rail's job card has the job for assistive technology, and the Console item
// and Ctrl J open the console from the keyboard.
func (m *Main) statusJob(job *frostui.Job) {
	ui.ButtonBase().Style(s.Direction(s.Horizontal), s.Gap(6), s.Padding(2, 4), s.Radius(frostui.RadiusChip), s.Align(s.Center),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover))).
		AccessHidden(true).TabStop(false).Tooltip("Show the console").
		OnClick(func() { m.Shell.Console.SetOpen(true) }).
		Children(func() {
			ui.Text(job.Title).Style(s.FontSize(frostui.TextSize(12)), s.SingleLine(true))
			ui.ProgressBar(max(m.Env.Jobs.BatchFraction(), 0.01)).Style(s.Width(90))
		})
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
