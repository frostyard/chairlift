package window

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/version"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

// newTestMain builds the main window over a Store whose update sources
// are empty, posting through the Tester's Context.Post, which runs what
// workers post at the next frame, as the window's Update does. It fails
// the test if anything starts an external command.
func newTestMain(t *testing.T) (*Main, *ui.Tester) {
	t.Helper()
	m, post := newTestMainPost(t)
	tt := ui.NewTester(func() {
		post.bind(ui.Current())
		m.View()
	}, 1360, 880)
	return m, tt
}

// testPost holds what is posted before the window's first run, then
// passes it, and what comes after, to the window's Context.Post.
type testPost struct {
	mu   sync.Mutex
	c    *ui.Context
	held []func()
	// n counts the posts.
	n int
}

// Post runs fn on the UI thread at the next frame; any goroutine may call
// it.
func (p *testPost) Post(fn func()) {
	p.mu.Lock()
	p.n++
	c := p.c
	if c == nil {
		p.held = append(p.held, fn)
	}
	p.mu.Unlock()
	if c != nil {
		c.Post(fn)
	}
}

// count returns the posts so far.
func (p *testPost) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

// bind sends what is posted to c from now on, and what was held.
func (p *testPost) bind(c *ui.Context) {
	p.mu.Lock()
	p.c = c
	held := p.held
	p.held = nil
	p.mu.Unlock()
	for _, fn := range held {
		c.Post(fn)
	}
}

// newTestMainPost is newTestMain for a test that makes the window itself.
func newTestMainPost(t *testing.T) (*Main, *testPost) {
	t.Helper()
	return newTestMainPostConfig(t, &config.Config{})
}

func newTestMainPostConfig(t *testing.T, cfg *config.Config) (*Main, *testPost) {
	t.Helper()
	frostui.SetIcons(frostui.NewIcons(map[string][]byte{"org.frostyard.ChairLift-symbolic": LogoSVG()}))
	var mu sync.Mutex
	var started []string
	cmdlog.SetSink(func(e cmdlog.Event) {
		if e.Kind == cmdlog.KindStart {
			mu.Lock()
			started = append(started, strings.Join(e.Argv, " "))
			mu.Unlock()
		}
	})
	t.Cleanup(func() {
		cmdlog.SetSink(nil)
		mu.Lock()
		defer mu.Unlock()
		if len(started) > 0 {
			t.Errorf("the window test started commands: %q", started)
		}
	})
	post := &testPost{}
	env := views.NewEnv(cfg, true, post.Post)
	store := views.NewStore(env)
	store.SourcesOverride = func() []views.UpdateSource { return nil }
	return NewMain(env, store), post
}

func TestMainWindowShowsTheShell(t *testing.T) {
	m, tt := newTestMain(t)
	for _, want := range []string{"Snow Manager", "Overview", "Search or run a command", "Dry run: preview only"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %q", want, tt.Texts())
		}
	}
	if m.Shell.Selected() != "overview" {
		t.Errorf("first page = %q", m.Shell.Selected())
	}
	if dir := os.Getenv("CHAIRLIFT_SNAPSHOT_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "window-shell.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

// Check the same accessible brand the desktop's screen reader will receive,
// at large text and the minimum window size. The live Orca check is separate.
func TestMainBrandFitsAtLargeText(t *testing.T) {
	m, post := newTestMainPost(t)
	tt := ui.NewTesterWith(func() {
		post.bind(ui.Current())
		m.View()
	}, 1040, 640, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	tt.UseScreenReader()
	tt.Frame()
	brand, ok := tt.AccessNamed("Snow Manager")
	if !ok || brand.Bounds.W <= 0 || brand.Bounds.H <= 0 || brand.Bounds != brand.UnclippedBounds ||
		brand.Bounds.X+brand.Bounds.W > frostui.RailWidth {
		t.Errorf("Snow Manager brand is missing or clipped over the sidebar: %+v (found %t)", brand, ok)
	}
}

func TestMainAnnouncesEveryPageOnceOnSelection(t *testing.T) {
	m, tt := newTestMain(t)
	tt.UseScreenReader()
	// Start off Overview so Alt+1 also changes the page.
	m.Navigate(navigation.Problems)
	tt.Frame()
	tt.Announcements()
	for _, item := range m.Items {
		mods, key, ok := keyOf(item.Keys)
		if !ok {
			t.Fatalf("%s has no shortcut", item.Title)
		}
		tt.Key(mods, key)
		wantAnnouncements(t, tt, item.Title)
		tt.Key(mods, key)
		m.Env.Changed()
		tt.Frame()
		wantAnnouncements(t, tt)
	}
}

func TestMainStartsWithFocusInOverview(t *testing.T) {
	m, tt := newTestMain(t)
	wantFocused(t, tt, ui.RoleGroup, "Overview content")
	m.Env.Changed()
	tt.Frame()
	wantFocused(t, tt, ui.RoleGroup, "Overview content")
	tt.Key(0, ui.KeyTab)
	wantFocused(t, tt, ui.RoleButton, "Check now")
}

func TestMainPageEntryFocusKeepsHeadingsAtTop(t *testing.T) {
	m, post := newTestMainPost(t)
	source := &tallUpdatesSource{}
	m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{source} }
	tt := ui.NewTester(func() {
		post.bind(ui.Current())
		m.View()
	}, 1280, 640)
	find := func(role ui.AccessRole, name string) ui.AccessInfo {
		t.Helper()
		a, ok := tt.AccessByRole(role, name)
		if !ok {
			t.Fatalf("missing %q (%v)", name, role)
		}
		return a
	}
	wantVisible := func(a ui.AccessInfo) {
		t.Helper()
		if a.Offscreen || a.Bounds.Empty() || a.Bounds != a.UnclippedBounds {
			t.Errorf("%q is not fully visible: bounds %v, unclipped %v", a.Name, a.Bounds, a.UnclippedBounds)
		}
	}
	page := ui.Point{X: 600, Y: 400}
	scrollOverview := func() {
		t.Helper()
		tt.Scroll(page, 0, 2000)
		if !find(ui.RoleHeading, "Overview").Offscreen {
			t.Fatal("scrolling Overview did not hide its heading")
		}
	}
	clickRail := func(title string) {
		t.Helper()
		tt.ClickAt(find(ui.RoleTreeItem, title).Bounds.Center())
	}

	wantFocused(t, tt, ui.RoleGroup, "Overview content")
	overview := find(ui.RoleHeading, "Overview")
	wantVisible(overview)
	// An explicit scroll to the top gives the reference position.
	tt.Scroll(page, 0, -2000)
	if top := find(ui.RoleHeading, "Overview"); overview.Bounds != top.Bounds {
		t.Errorf("Overview heading on startup = %v, at top = %v", overview.Bounds, top.Bounds)
	}
	scrollOverview()
	m.Env.Changed()
	tt.Frame()
	if !find(ui.RoleHeading, "Overview").Offscreen {
		t.Error("redrawing Overview reset its scroll position")
	}
	tt.Key(ui.Alt, ui.Key2)
	wantVisible(wantFocused(t, tt, ui.RoleButton, "Check now"))
	updates := find(ui.RoleHeading, "Updates")
	wantVisible(updates)
	tt.Scroll(page, 0, -2000)
	top := find(ui.RoleHeading, "Updates").Bounds
	if updates.Bounds != top {
		t.Errorf("Updates heading after Alt+2 = %v, at top = %v", updates.Bounds, top)
	}

	clickRail("Overview")
	scrollOverview()
	clickRail("Updates")
	wantVisible(wantFocused(t, tt, ui.RoleTreeItem, "Updates"))
	wantVisible(find(ui.RoleButton, "Check now"))
	updates = find(ui.RoleHeading, "Updates")
	wantVisible(updates)
	if updates.Bounds != top {
		t.Errorf("Updates heading after rail click = %v, at top = %v", updates.Bounds, top)
	}
}

// Keep Updates tall enough that switching pages cannot clamp away an
// unintended scroll offset from Overview.
type tallUpdatesSource struct{ pageProbe }

func (*tallUpdatesSource) Extra() { ui.Box().Style(s.Height(1000)) }

func TestMainRailArrowsKeepFocusInTheRail(t *testing.T) {
	m, tt := newTestMain(t)
	first, ok := tt.AccessByRole(ui.RoleTreeItem, m.Items[0].Title)
	if !ok {
		t.Fatal("no Overview item in the rail")
	}
	tt.ClickAt(first.Bounds.Center())
	wantFocused(t, tt, ui.RoleTreeItem, m.Items[0].Title)
	for _, item := range m.Items[1:] {
		tt.Key(0, ui.KeyDown)
		if got := m.Shell.Selected(); got != item.Name {
			t.Fatalf("Down selected %q, want %q", got, item.Name)
		}
		wantFocused(t, tt, ui.RoleTreeItem, item.Title)
	}
}

func TestMainMovesFocusIntoEveryPageOnShortcut(t *testing.T) {
	m, tt := newTestMain(t)
	m.Navigate(navigation.Problems)
	tt.Frame()
	for _, item := range m.Items {
		mods, key, ok := keyOf(item.Keys)
		if !ok {
			t.Fatalf("%s has no shortcut", item.Title)
		}
		role, name := ui.RoleGroup, item.Title+" content"
		switch item.Name {
		case navigation.Overview, navigation.Updates:
			role, name = ui.RoleButton, "Check now"
		case navigation.Apps:
			role, name = ui.RoleButton, "Open Bazaar"
		case navigation.Problems:
			role, name = ui.RoleButton, "Reload problems"
		}
		tt.Key(mods, key)
		wantFocused(t, tt, role, name)
		// Refreshing or selecting the same page must not take focus away.
		const topBar = "Check app, feature and firmware updates (Ctrl R)"
		if err := tt.Focus(topBar); err != nil {
			t.Fatal(err)
		}
		tt.Key(mods, key)
		m.Env.Changed()
		tt.Frame()
		wantFocused(t, tt, ui.RoleButton, topBar)
	}
}

func wantFocused(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) ui.AccessInfo {
	t.Helper()
	if got, found := tt.AccessByRole(role, name); found && got.Focused {
		return got
	}
	for _, got := range tt.AccessAll() {
		if got.Focused {
			t.Fatalf("focused %q (%v), want %q (%v)", got.Name, got.Role, name, role)
		}
	}
	t.Fatalf("no accessible focus, want %q (%v)", name, role)
	return ui.AccessInfo{}
}

func wantAnnouncements(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	if got := tt.Announcements(); !slices.Equal(got, want) {
		t.Errorf("announcements = %q, want %q", got, want)
	}
}

// TestLauncherActionsOpenTheirPages checks the desktop launcher's actions
// against the visible pages and the Updates page's own check.
func TestLauncherActionsOpenTheirPages(t *testing.T) {
	t.Run("check updates opens Updates and runs Check now", func(t *testing.T) {
		m, post := newTestMainPost(t)
		probe := &checkProbe{status: views.SourceStatus{Available: true}}
		m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
		m.Env.Now = func() time.Time { return time.Date(2026, 12, 24, 13, 30, 0, 0, time.Local) }
		tt := ui.NewTester(func() {
			post.bind(ui.Current())
			m.View()
		}, 1360, 880)
		tt.UseScreenReader()
		tt.Frame()
		m.ApplyLaunch(launchmode.Options{CheckUpdates: true})
		tt.Frame()
		if m.Shell.Selected() != navigation.Updates {
			t.Errorf("selected page = %q, want %q", m.Shell.Selected(), navigation.Updates)
		}
		if probe.refreshed != 1 {
			t.Errorf("checks started = %d, want 1", probe.refreshed)
		}
		if m.Env.Jobs.Busy() || len(m.Env.Jobs.History()) != 0 {
			t.Errorf("Check for updates queued work: busy=%t history=%d", m.Env.Jobs.Busy(), len(m.Env.Jobs.History()))
		}
		wantAnnouncements(t, tt, "Updates", "Checking for updates…")
		m.Env.Post(func() {
			probe.status.Checking = false
			probe.status.CheckedAt = m.Env.Now()
		})
		tt.Frame()
		wantAnnouncements(t, tt, "Everything is up to date · checked today at 13:30")
	})

	t.Run("features opens Features without a check or a job", func(t *testing.T) {
		m, post := newTestMainPost(t)
		probe := &checkProbe{status: views.SourceStatus{Available: true}}
		m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
		tt := ui.NewTester(func() {
			post.bind(ui.Current())
			m.View()
		}, 1360, 880)
		tt.Frame()
		m.ApplyLaunch(launchmode.Options{Features: true})
		tt.Frame()
		if m.Shell.Selected() != navigation.Features {
			t.Errorf("selected page = %q, want %q", m.Shell.Selected(), navigation.Features)
		}
		if probe.refreshed != 0 {
			t.Errorf("Features action started %d update checks, want none", probe.refreshed)
		}
		if m.Env.Jobs.Busy() || len(m.Env.Jobs.History()) != 0 {
			t.Errorf("Features action queued work: busy=%t history=%d", m.Env.Jobs.Busy(), len(m.Env.Jobs.History()))
		}
	})

	t.Run("a hidden page opens the usual window without an error", func(t *testing.T) {
		cfg := &config.Config{
			UpdatesPage: config.PageConfig{
				"bootc_updates_group":    {Enabled: false},
				"firmware_updates_group": {Enabled: false},
				"flatpak_updates_group":  {Enabled: false},
				"brew_updates_group":     {Enabled: false},
				"brew_trust_group":       {Enabled: false},
			},
			FeaturesPage: config.PageConfig{"features_group": {Enabled: false}},
		}
		for _, o := range []launchmode.Options{
			{CheckUpdates: true},
			{Features: true},
		} {
			m, post := newTestMainPostConfig(t, cfg)
			probe := &checkProbe{status: views.SourceStatus{Available: true}}
			m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
			tt := ui.NewTester(func() {
				post.bind(ui.Current())
				m.View()
			}, 1360, 880)
			tt.Frame()
			m.ApplyLaunch(o)
			tt.Frame()
			if m.Shell.Selected() != navigation.Overview {
				t.Errorf("%+v: selected page = %q, want %q", o, m.Shell.Selected(), navigation.Overview)
			}
			if probe.refreshed != 0 {
				t.Errorf("%+v: started %d checks for a hidden page", o, probe.refreshed)
			}
			if toasts := m.Env.TakeToasts(); len(toasts) != 0 {
				t.Errorf("%+v: showed toasts for a hidden page: %+v", o, toasts)
			}
		}
	})
}

// A launcher action that reaches an open window deliberately differs from
// the window's own navigation shortcuts, which leave an open overlay open
// and the page unchanged: when the target page is visible, a dismissible
// overlay closes the normal way first and then the page opens, and a dialog
// waiting for a decision is left exactly as it is.
func TestLauncherActionsRespectOpenOverlays(t *testing.T) {
	t.Run("the command palette closes first, then the page opens", func(t *testing.T) {
		m, post := newTestMainPost(t)
		probe := &checkProbe{status: views.SourceStatus{Available: true}}
		m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
		tt := ui.NewTester(func() {
			post.bind(ui.Current())
			m.View()
		}, 1360, 880)
		t.Cleanup(tt.Close)
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyK)
		tt.Frame()
		if !m.Shell.Palette.Showing() {
			t.Fatal("Ctrl+K did not open the command palette")
		}
		tt.Type("Sea")
		tt.Frame()
		m.ApplyLaunch(launchmode.Options{Features: true})
		tt.Frame()
		if m.Shell.Palette.Showing() {
			t.Error("the command palette is still open")
		}
		if m.Shell.Selected() != navigation.Features {
			t.Errorf("selected page = %q, want %q", m.Shell.Selected(), navigation.Features)
		}
		if probe.refreshed != 0 {
			t.Errorf("Features action started %d update checks, want none", probe.refreshed)
		}
		wantFocused(t, tt, ui.RoleGroup, "Features content")
	})

	for _, overlay := range []struct {
		name string
		open func(*Main)
	}{
		{"Help", (*Main).showHelp},
		{"Keyboard shortcuts", (*Main).showShortcuts},
		{"About", (*Main).showAbout},
	} {
		t.Run(overlay.name+" closes first, then Check now runs", func(t *testing.T) {
			m, post := newTestMainPost(t)
			probe := &checkProbe{status: views.SourceStatus{Available: true}}
			m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
			tt := ui.NewTester(func() {
				post.bind(ui.Current())
				m.View()
			}, 1360, 880)
			t.Cleanup(tt.Close)
			tt.Frame()
			overlay.open(m)
			tt.Frame()
			if !m.Shell.Info.Showing() {
				t.Fatalf("%s did not open", overlay.name)
			}
			m.ApplyLaunch(launchmode.Options{CheckUpdates: true})
			tt.Frame()
			if m.Shell.Info.Showing() {
				t.Errorf("%s is still open", overlay.name)
			}
			if m.Shell.Selected() != navigation.Updates {
				t.Errorf("selected page = %q, want %q", m.Shell.Selected(), navigation.Updates)
			}
			if probe.refreshed != 1 {
				t.Errorf("checks started = %d, want 1", probe.refreshed)
			}
			wantFocused(t, tt, ui.RoleButton, "Check now")
		})
	}

	t.Run("a confirmation is left exactly as it is", func(t *testing.T) {
		m, post := newTestMainPost(t)
		probe := &checkProbe{status: views.SourceStatus{Available: true}}
		m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
		tt := ui.NewTester(func() {
			post.bind(ui.Current())
			m.View()
		}, 1360, 880)
		t.Cleanup(tt.Close)
		tt.Frame()
		confirmed, cancelled := false, false
		m.Env.Dialogs.Ask(frostui.Confirm{
			Title: "Clean up Homebrew?", Action: "Clean",
			OnConfirm: func() { confirmed = true },
			OnCancel:  func() { cancelled = true },
		})
		tt.Frame()
		if !tt.HasText("Clean up Homebrew?") {
			t.Fatalf("the confirmation is not drawn: %q", tt.Texts())
		}
		wantFocused(t, tt, ui.RoleButton, "Clean")
		for _, o := range []launchmode.Options{{CheckUpdates: true}, {Features: true}} {
			m.ApplyLaunch(o)
			tt.Frame()
			if !tt.HasText("Clean up Homebrew?") {
				t.Fatalf("%+v: the confirmation closed: %q", o, tt.Texts())
			}
			if m.Shell.Selected() != navigation.Overview {
				t.Errorf("%+v: selected page = %q, want %q", o, m.Shell.Selected(), navigation.Overview)
			}
			if probe.refreshed != 0 {
				t.Errorf("%+v: started %d update checks, want none", o, probe.refreshed)
			}
			wantFocused(t, tt, ui.RoleButton, "Clean")
		}
		if confirmed || cancelled {
			t.Errorf("the launcher action answered the confirmation: confirmed=%t cancelled=%t", confirmed, cancelled)
		}
	})
}

func TestEveryAdvertisedShortcutWorks(t *testing.T) {
	m, tt := newTestMain(t)
	quit := false
	m.Quit = func() { quit = true }
	for _, s := range navigation.Shortcuts(m.Items) {
		mods, key, ok := keyOf(s.Keys)
		if !ok {
			t.Errorf("shortcut %s (%s) has no key binding", s.Display(), s.Action)
			continue
		}
		tt.Key(mods, key)
		tt.Advance(50 * time.Millisecond)
		switch s.Action {
		case navigation.ActionPalette:
			if !m.Shell.Palette.Showing() {
				t.Errorf("%s did not open the palette", s.Display())
			}
			tt.Key(0, ui.KeyEscape)
		case navigation.ActionConsole:
			if !m.Shell.Console.IsOpen() {
				t.Errorf("%s did not open the console", s.Display())
			}
			tt.Key(ui.Cmd, ui.KeyJ)
			if m.Shell.Console.IsOpen() {
				t.Errorf("%s did not close the console", s.Display())
			}
		case navigation.ActionShortcuts, navigation.ActionHelp:
			if !m.Shell.Info.Showing() {
				t.Errorf("%s did not open its dialog", s.Display())
			}
			tt.Key(0, ui.KeyEscape)
		case navigation.ActionQuit:
			if !quit {
				t.Errorf("%s did not quit", s.Display())
			}
		case navigation.ActionCheck:
			// checks every source; nothing to see with no sources
		default:
			if m.Shell.Selected() != s.Action {
				t.Errorf("%s selected %q, want %q", s.Display(), m.Shell.Selected(), s.Action)
			}
		}
		tt.Frame()
	}
}

func TestConfigurationWarningPersistsAndAnnouncesOnce(t *testing.T) {
	// The app loads the configuration before it opens the window.
	m, post := newTestMainPost(t)
	m.Env.ConfigErr = &config.LoadError{
		Kind:   config.KindSchema,
		Path:   "/etc/chairlift/config.yml",
		Detail: `unknown name "updates_typo" (line 2)`,
	}
	const want = `Configuration error: config schema error: /etc/chairlift/config.yml: unknown name "updates_typo" (line 2). ` +
		"All feature groups are disabled. Fix the configuration file and restart Snow Manager."
	tt := ui.NewTester(func() {
		post.bind(ui.Current())
		m.View()
	}, 1040, 640)
	tt.UseScreenReader()
	if _, ok := tt.AccessByRole(ui.RoleStatus, want); ok {
		t.Error("the warning entered the initial accessibility tree before startup focus settled")
	}
	if got := tt.Announcements(); slices.Contains(got, want) {
		t.Errorf("warning was announced on the opening frame: %q", got)
	}
	tt.SetWindowActive(false)
	tt.Advance(time.Second)
	wantAnnouncements(t, tt)
	tt.SetWindowActive(true)
	tt.Advance(time.Second)
	wantAnnouncements(t, tt, want)
	wantFocused(t, tt, ui.RoleGroup, "Overview content")

	tt.SetWindowActive(false)
	tt.SetWindowActive(true)
	tt.Advance(time.Minute)
	wantAnnouncements(t, tt)
	// Require the text itself, not just an accessible label on the warning.
	if text, ok := tt.AccessByRole(ui.RoleText, want); !ok || text.Offscreen || text.Bounds != text.UnclippedBounds {
		t.Errorf("the full configuration error is missing or clipped after a minute: %+v", text)
	}
	if _, ok := tt.AccessByRole(ui.RoleStatus, want); !ok {
		t.Error("the persistent status does not expose the full configuration error")
	}
	const dismiss = "Dismiss configuration warning"
	if button, ok := tt.AccessByRole(ui.RoleButton, dismiss); !ok || !slices.Contains(button.DescribedBy, want) {
		t.Fatalf("the dismiss button does not identify the configuration warning and expose its message: %+v", button)
	}
	if err := tt.Click(dismiss); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.AccessByRole(ui.RoleStatus, want); ok {
		t.Error("the configuration warning still shows after dismissal")
	}
}

// waitIdle draws frames, which run what the jobs post, until the queue ends.
func waitIdle(t *testing.T, m *Main, tt *ui.Tester) {
	t.Helper()
	for end := time.Now().Add(frostuitest.Timeout); m.Env.Jobs.Busy(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the job queue did not end")
		}
		tt.Frame()
	}
}

func TestCloseRefusedWhileAnUnstoppableJobRuns(t *testing.T) {
	m, tt := newTestMain(t)
	release := make(chan struct{})
	m.Env.Jobs.Enqueue(&frostui.Job{Title: "Installing firmware for Dock", Unstoppable: true,
		Run: func(context.Context, *frostui.Progress) error { <-release; return nil }})
	want := closeRefusedText("Installing firmware for Dock")
	if m.CanClose() {
		t.Error("the window can close while an unstoppable job runs")
	}
	tt.Frame()
	if !tt.HasText(want) {
		t.Errorf("no toast says why the window stayed: %q", tt.Texts())
	}
	close(release)
	waitIdle(t, m, tt)
	if !m.CanClose() {
		t.Error("the close is still refused after the job ended")
	}
}

func TestCloseAllowedWithoutARunningUnstoppableJob(t *testing.T) {
	held := func(ctx context.Context, _ *frostui.Progress) error { <-ctx.Done(); return nil }
	for _, tc := range []struct {
		name string
		jobs []*frostui.Job
	}{
		{"no job", nil},
		{"a stoppable job", []*frostui.Job{{Title: "Cleaning", Run: held}}},
		{"an unstoppable job in the queue", []*frostui.Job{{Title: "Cleaning", Run: held}, {Title: "Staging", Unstoppable: true, Run: held}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, tt := newTestMain(t)
			m.Env.Jobs.Enqueue(tc.jobs...)
			if !m.CanClose() {
				t.Error("the close is refused")
			}
			tt.Frame()
			if tt.HasText("Snow Manager cannot close yet") {
				t.Errorf("a toast refuses a close that went through: %q", tt.Texts())
			}
			m.Env.Jobs.CancelAll()
			waitIdle(t, m, tt)
		})
	}
}

// paletteChoose opens the palette and chooses title. The Tester draws on
// until the view settles, so the command has run, and what it changed is
// drawn, when it returns.
func paletteChoose(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	if err := tt.Click("Search or run a command"); err != nil {
		t.Fatal(err)
	}
	tt.Type(title)
	if err := tt.Click(title); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
}

// checkProbe holds a fake update check open until the test posts its result.
type checkProbe struct {
	pageProbe
	status    views.SourceStatus
	refreshed int
}

func (p *checkProbe) Status() views.SourceStatus { return p.status }
func (p *checkProbe) Refresh() {
	p.refreshed++
	p.status.Checking = true
}

func TestMainAnnouncesUpdateChecksFromEveryAllSourceEntry(t *testing.T) {
	for _, entry := range []struct {
		name   string
		page   string
		button string
		run    func(*testing.T, *ui.Tester)
	}{
		{"Overview", navigation.Overview, "Check now", nil},
		{"Updates", navigation.Updates, "Check now", nil},
		{"header", navigation.Overview, "Check app, feature and firmware updates (Ctrl R)", nil},
		{"shortcut", navigation.Apps, "", func(_ *testing.T, tt *ui.Tester) { tt.Key(ui.Cmd, ui.KeyR) }},
		{"palette", navigation.Maintenance, "", func(t *testing.T, tt *ui.Tester) { paletteChoose(t, tt, "Check app, feature and firmware updates") }},
	} {
		t.Run(entry.name, func(t *testing.T) {
			m, post := newTestMainPost(t)
			probe := &checkProbe{status: views.SourceStatus{Available: true}}
			m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
			m.Env.Now = func() time.Time { return time.Date(2026, 12, 24, 13, 30, 0, 0, time.Local) }
			m.Navigate(entry.page)
			tt := ui.NewTester(func() {
				post.bind(ui.Current())
				m.View() // No test-installed announcer: it must be the window's.
			}, 1360, 880)
			tt.UseScreenReader()
			if entry.button != "" {
				if err := tt.Focus(entry.button); err != nil {
					t.Fatal(err)
				}
				want := views.UpdateCheckDescription(true)
				if entry.name == "header" {
					want = "Ctrl R: " + want
				}
				if got := wantFocused(t, tt, ui.RoleButton, entry.button).Description; got != want {
					t.Errorf("idle description = %q, want %q", got, want)
				}
				tt.Key(0, ui.KeyEnter)
				got := wantFocused(t, tt, ui.RoleButton, entry.button)
				if !got.Busy {
					t.Errorf("%q is not busy during the check", entry.button)
				}
				if entry.page == navigation.Updates {
					want = "A check is running. " + want
				}
				if got.Description != want {
					t.Errorf("busy description = %q, want %q", got.Description, want)
				}
				tt.Key(0, ui.KeyEnter) // Busy prevents duplicate activation.
			} else {
				entry.run(t, tt)
			}
			tt.Frame()
			if probe.refreshed != 1 {
				t.Fatalf("checks started = %d, want 1", probe.refreshed)
			}
			wantAnnouncements(t, tt, "Checking for updates…")
			m.Env.Post(func() {
				probe.status.Checking = false
				probe.status.CheckedAt = m.Env.Now()
			})
			tt.Frame()
			wantAnnouncements(t, tt, "Everything is up to date · checked today at 13:30")
			if entry.button != "" {
				if got := wantFocused(t, tt, ui.RoleButton, entry.button); got.Busy {
					t.Errorf("%q is still busy after the check", entry.button)
				}
			}
		})
	}
}

func TestMainPicksUpSystemCheckResultsWhileOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixtures := t.TempDir()
		t.Setenv("CHAIRLIFT_PROBLEMS_FIXTURES", fixtures)
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		m, tt := newTestMain(t)
		p := m.Store.Problems
		p.Start()
		p.WatchSystemResults(t.Context())
		synctest.Wait()
		tt.Frame()
		if !tt.HasText("no system check results") || tt.HasText("all clear") || tt.HasText("0 problems") {
			t.Fatalf("Overview before the first system check: %q", tt.Texts())
		}
		m.Navigate(navigation.Problems)
		tt.Frame()
		if !tt.HasText("No system check results yet") {
			t.Fatalf("Problems before the first system check: %q", tt.Texts())
		}

		publish := func(contents string) {
			t.Helper()
			tmp := filepath.Join(fixtures, "staged.json")
			if err := os.WriteFile(tmp, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, filepath.Join(fixtures, "problems.json")); err != nil {
				t.Fatal(err)
			}
			// Advance past a poll and let both the stat and the reload publish.
			time.Sleep(6 * time.Second)
			synctest.Wait()
			tt.Frame()
			synctest.Wait()
			tt.Frame()
		}
		publish(`{"format":1,"schema":"frostyard.problem/1","generated":"2026-12-28T04:08:00Z","problems":[
			{"id":"0123456789abcdef","kind":"integrity_error","first_seen":"2026-12-28T04:08:00Z","last_seen":"2026-12-28T04:08:00Z"}
		]}`)
		if !tt.HasText("A storage problem was reported") || tt.HasText("No system check results yet") || !tt.HasText("1 problem") {
			t.Fatalf("Problems after publishing a result: %q", tt.Texts())
		}
		m.Navigate(navigation.Overview)
		tt.Frame()
		if !tt.HasText("1 needs attention") || tt.HasText("no system check results") || tt.HasText("all clear") {
			t.Fatalf("Overview did not update its Problems figure: %q", tt.Texts())
		}

		publish(`{"format":1,"schema":"frostyard.problem/1","generated":"2026-12-28T04:09:00Z","problems":[]}`)
		if !tt.HasText("all clear") || !tt.HasText("0 problems") {
			t.Fatalf("Overview after publishing an empty result: %q", tt.Texts())
		}

		publish(`{}`)
		if !tt.HasText("no system check results") || tt.HasText("all clear") || tt.HasText("0 problems") {
			t.Fatalf("Overview after publishing a malformed result: %q", tt.Texts())
		}
		m.Navigate(navigation.Problems)
		tt.Frame()
		if !tt.HasText("System checks could not be read") {
			t.Fatalf("Problems after publishing a malformed result: %q", tt.Texts())
		}
	})
}

func TestMainAnnouncesProblemReloadFromButtonAndPalette(t *testing.T) {
	fixtures, err := filepath.Abs("../../test/e2e/testdata/problems")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHAIRLIFT_PROBLEMS_FIXTURES", fixtures)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m, tt := newTestMain(t)
	m.Navigate(navigation.Problems)
	m.Store.Problems.Start()
	waitForReload := func() {
		t.Helper()
		for deadline := time.Now().Add(frostuitest.Timeout); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			tt.Frame()
			if b, ok := tt.AccessByRole(ui.RoleButton, "Reload problems"); ok && !b.Busy {
				return
			}
		}
		t.Fatal("Reload problems did not become available")
	}
	waitForReload()
	count := m.Store.Problems.Summary().Count
	if count == 0 {
		t.Fatal("fixture load showed no problems")
	}
	result := fmt.Sprintf("Problems reloaded. %d problems shown.", count)
	tt.UseScreenReader()
	clickMain(t, tt, "Reload problems")
	waitForReload()
	wantAnnouncements(t, tt, "Reloading problems…", result)
	paletteChoose(t, tt, "Reload problems")
	waitForReload()
	wantAnnouncements(t, tt, "Reloading problems…", result)
}

func clickMain(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
}

// pageProbe is an update source that counts the times the Updates page
// makes it: only that page calls Extra.
type pageProbe struct {
	views.UpdateSource
	made int
}

func (p *pageProbe) ID() views.SourceID         { return views.SourceFeatures }
func (p *pageProbe) Title() string              { return "Probe" }
func (p *pageProbe) Icon() string               { return "application-x-addon" }
func (p *pageProbe) Blurb() string              { return "" }
func (p *pageProbe) Status() views.SourceStatus { return views.SourceStatus{Available: true} }
func (p *pageProbe) Items() []views.UpdateItem  { return nil }
func (p *pageProbe) Extra()                     { p.made++ }

// A palette command's page shows when the click that runs it settles,
// with no frame more.
//
// The click runs one frame: the palette posts its command to run after it
// closes, and the frame runs that post, then lays the window out. A
// command that posted again on its way, through the window's post, or a
// page that showed only at a later frame, would show a frame late.
func TestPaletteCommandShowsItsPageWhenItRuns(t *testing.T) {
	m, post := newTestMainPost(t)
	tt := ui.NewTester(func() {
		post.bind(ui.Current())
		m.View()
	}, 1360, 880)
	probe := &pageProbe{}
	m.Store.SourcesOverride = func() []views.UpdateSource { return []views.UpdateSource{probe} }
	tt.Frame()
	if err := tt.Click("Search or run a command"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Go to Updates")
	if probe.made != 0 {
		t.Fatal("the Updates page was made before its command ran")
	}
	before := post.count()
	if err := tt.Click("Go to Updates"); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	if m.Shell.Selected() != navigation.Updates {
		t.Fatalf("selected = %q after the click's frame, want the Updates page", m.Shell.Selected())
	}
	if probe.made == 0 {
		t.Errorf("the Updates page was not made in the frame that ran the command: %q", tt.Texts())
	}
	wantFocused(t, tt, ui.RoleButton, "Check now")
	if n := post.count() - before; n != 0 {
		t.Errorf("going to a page posted %d times through the window's post, want none", n)
	}
}

// Enter runs the palette's top result after typing, with no Down and no
// click, also when more typing leaves the same top result.
func TestPaletteEnterAfterTypingRunsTheTopResult(t *testing.T) {
	m, tt := newTestMain(t)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !m.Shell.Palette.Showing() {
		t.Fatal("Ctrl+K did not open the palette")
	}
	tt.Type("Go to Up")
	tt.Frame()
	tt.Type("dates")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if m.Shell.Palette.Showing() {
		t.Errorf("the palette is still open after Enter: %q", tt.Texts())
		tt.Key(0, ui.KeyEscape)
		tt.Key(0, ui.KeyEscape)
	}
	if m.Shell.Selected() != navigation.Updates {
		t.Errorf("selected = %q after Enter, want the Updates page", m.Shell.Selected())
	}
}

func TestPaletteSearchHomebrewFocusesItsField(t *testing.T) {
	const command = "Search Homebrew…"
	for _, method := range []string{"click", "keyboard"} {
		t.Run(method, func(t *testing.T) {
			post := &testPost{}
			env := views.NewEnv(&config.Config{ApplicationsPage: config.PageConfig{
				"applications_installed_group": {Enabled: true},
				"brew_search_group":            {Enabled: true},
			}}, true, post.Post)
			m := NewMain(env, views.NewStore(env))
			tt := ui.NewTester(func() {
				post.bind(ui.Current())
				m.View()
			}, 1360, 880)
			if method == "click" {
				paletteChoose(t, tt, command)
			} else {
				tt.Frame()
				tt.Key(ui.Cmd, ui.KeyK)
				tt.Type(command)
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
			}
			if m.Shell.Selected() != navigation.Apps || !tt.HasText("Open Bazaar") {
				t.Fatalf("expected the Apps page with its center button: %q", tt.Texts())
			}
			wantFocused(t, tt, ui.RoleTextField, "Search Homebrew")
			tt.Type("ripgrep")
			if got := wantFocused(t, tt, ui.RoleTextField, "Search Homebrew"); got.Value != "ripgrep" {
				t.Fatalf("search field value = %q, want ripgrep", got.Value)
			}
		})
	}
}

// A palette command's toast shows when the click that runs it settles,
// with no frame more.
func TestPaletteCommandToastShowsWhenItRuns(t *testing.T) {
	m, tt := newTestMain(t)
	m.Env.Jobs.Enqueue(
		&frostui.Job{Title: "Cleaning", Run: func(ctx context.Context, _ *frostui.Progress) error { <-ctx.Done(); return nil }},
		&frostui.Job{Title: "Queued", Done: func(error) { m.Env.Toast("The queued job was dropped") }},
	)
	tt.Frame()
	paletteChoose(t, tt, "Stop the running jobs")
	if !tt.HasText("The queued job was dropped") {
		t.Errorf("the command's toast does not show: %q", tt.Texts())
	}
	waitIdle(t, m, tt)
}

func TestPaletteListsEveryVisiblePage(t *testing.T) {
	m, _ := newTestMain(t)
	titles := map[string]bool{}
	ids := map[string]bool{}
	for _, c := range m.Commands() {
		if ids[c.ID] {
			t.Errorf("command ID %q is used twice", c.ID)
		}
		ids[c.ID] = true
		titles[c.Title] = true
	}
	for _, item := range m.Items {
		if !titles["Go to "+item.Title] {
			t.Errorf("palette has no Go to %s", item.Title)
		}
	}
}

func TestLogoMatchesTheInstalledIcon(t *testing.T) {
	installed, err := os.ReadFile(filepath.Join("..", "..", "data", "icons", "hicolor", "symbolic", "apps", "org.frostyard.ChairLift-symbolic.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if string(installed) != string(LogoSVG()) {
		t.Error("internal/window/assets/chairlift-symbolic.svg differs from the installed symbolic icon; copy it again")
	}
}

func TestPageConfirmationsAreDrawn(t *testing.T) {
	m, tt := newTestMain(t)
	confirmed := false
	m.Env.Dialogs.Ask(frostui.Confirm{Title: "Clean up Homebrew?", Action: "Clean", OnConfirm: func() { confirmed = true }})
	tt.Frame()
	if !tt.HasText("Clean up Homebrew?") {
		t.Fatalf("a page's confirmation is not drawn: %q", tt.Texts())
	}
	if err := tt.Click("Clean"); err != nil {
		t.Fatal(err)
	}
	if !confirmed {
		t.Error("confirming did not run the action")
	}
}

// The About dialog's copyright is LICENSE's line, with the sign for "(c)".
func TestAboutShowsBothNamesAndTheLicenseCopyright(t *testing.T) {
	license, err := os.ReadFile(filepath.Join("..", "..", "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	for line := range strings.Lines(string(license)) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Copyright (c) "); ok {
			want = "© " + rest
			break
		}
	}
	if want == "" {
		t.Fatal("LICENSE has no copyright line")
	}
	m, tt := newTestMain(t)
	m.showAbout()
	tt.Frame()
	for _, text := range []string{"About Snow Manager", "ChairLift " + version.Version, want} {
		if !tt.HasExactText(text) {
			t.Errorf("the About dialog does not show %q: %q", text, tt.Texts())
		}
	}
}

// TestPagesReadSignalsOnlyInBindings shows every page, the palette and the
// shortcuts while a job runs: no body reads a signal outside a binding,
// which would draw it once and never again, and nothing writes one while
// drawing. MyGo logs both as "mygo:" warnings; the Tester lists them.
func TestPagesReadSignalsOnlyInBindings(t *testing.T) {
	t.Setenv("CHAIRLIFT_PROBLEMS_FIXTURES", filepath.Join("..", "..", "test", "e2e", "testdata", "problems"))
	m, tt := newTestMain(t)
	release := make(chan struct{})
	m.Env.Jobs.Enqueue(&frostui.Job{Title: "Updating an app", Source: "flatpak",
		Run: func(context.Context, *frostui.Progress) error { <-release; return nil }})
	tt.Frame()
	for _, page := range []string{navigation.Overview, navigation.Updates, navigation.Apps,
		navigation.Features, navigation.Problems, navigation.Maintenance} {
		m.Navigate(page)
		tt.Frame()
		if !tt.HasText("Updating an app") {
			t.Errorf("%s: the running job does not show: %q", page, tt.Texts())
		}
	}
	m.Shell.Palette.Show()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	m.showShortcuts()
	tt.Frame()
	close(release)
	waitIdle(t, m, tt)
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("signals read outside a binding at %q", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("signals written while drawing at %q", got)
	}
}

func TestHelpOffersTheRollbackGuideWithoutConfiguredLinks(t *testing.T) {
	const label = "How to go back after an update"
	m, tt := newTestMain(t)
	t.Cleanup(tt.Close)
	if len(m.help) != 0 {
		t.Fatal("test requires no configured links")
	}
	tt.Key(0, ui.KeyF1)
	if _, ok := tt.AccessByRole(ui.RoleLink, label); !ok {
		t.Fatalf("Help is missing %q", label)
	}
	if !tt.Focused(label) {
		tt.Key(0, ui.KeyTab)
	}
	wantFocused(t, tt, ui.RoleLink, label)
	tt.Key(0, ui.KeyEnter)
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{"https://frostyard.org/docs/images/install-update/#roll-back"}) {
		t.Fatalf("Help opened %q, want the rollback guide", got)
	}
}

func TestPersistentErrorsDoNotCoverTheToolbarOrPage(t *testing.T) {
	m, post := newTestMainPost(t)
	const first = "Could not update Homebrew packages. Try again from Updates."
	const second = "Could not refresh installed apps."
	const third = "Could not check Homebrew taps. Check your connection and try again."
	// One failure predates the first frame, the others happen in the window.
	m.Env.ToastError(first)
	tt := ui.NewTester(func() {
		post.bind(ui.Current())
		m.View()
	}, 1040, 640)
	t.Cleanup(tt.Close)
	tt.UseScreenReader()
	tt.Announcements()
	m.Env.ToastError(second)
	m.Env.ToastError(third)
	tt.Frame()
	wantAnnouncements(t, tt, second, third)
	tt.Advance(time.Minute)
	m.Navigate(navigation.Apps)
	tt.Frame()
	search, foundSearch := tt.AccessByRole(ui.RoleButton, "Search or run a command")
	apps, foundApps := tt.AccessByRole(ui.RoleHeading, "Apps")
	if !foundSearch || !foundApps || search.Offscreen || apps.Offscreen {
		t.Fatalf("search or page heading not visible: search=%+v heading=%+v", search, apps)
	}
	page, ok := tt.AccessByRole(ui.RoleGroup, "Apps content")
	if !ok || page.Bounds.Empty() {
		t.Fatalf("Apps page not visible: %+v", page)
	}
	for _, message := range []string{first, second, third} {
		a, ok := tt.AccessByRole(ui.RoleStatus, message)
		if !ok || a.Offscreen || a.Bounds != a.UnclippedBounds || a.Bounds.Y < page.Bounds.Y+page.Bounds.H {
			t.Errorf("%q is missing or not below the page: %+v", message, a)
		}
	}
	if err := tt.Click("Search or run a command"); err != nil || !m.Shell.Palette.Showing() {
		t.Fatalf("could not open the palette with errors showing: %v", err)
	}
	tt.Key(0, ui.KeyEscape)
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	if tt.HasExactText(third) || !tt.HasExactText(first) || !tt.HasExactText(second) {
		t.Errorf("closing the latest error affected other messages: %q", tt.Texts())
	}
	if err := tt.Focus("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if tt.HasExactText(second) || !tt.HasExactText(first) {
		t.Errorf("Escape on the focused close control did not dismiss only its error: %q", tt.Texts())
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Errorf("unexpected writes while drawing: %v", got)
	}
}

func TestLongPersistentErrorCanBeClosedWithoutScrolling(t *testing.T) {
	m, tt := newTestMain(t)
	t.Cleanup(tt.Close)
	message := "Could not update packages." + strings.Repeat("\nA package could not be downloaded.", 40)
	m.Env.ToastError(message)
	tt.Frame()

	closeButton, ok := tt.AccessByRole(ui.RoleButton, "Close")
	if !ok || closeButton.Offscreen || closeButton.Bounds.Empty() || closeButton.Bounds != closeButton.UnclippedBounds {
		t.Fatalf("Close is not fully visible on arrival: bounds %v, unclipped %v", closeButton.Bounds, closeButton.UnclippedBounds)
	}
	tt.ClickAt(closeButton.Bounds.Center())
	if tt.HasExactText(message) {
		t.Fatal("clicking Close did not dismiss the long error")
	}
}

func TestPersistentErrorsShowWhilePageIsScrolled(t *testing.T) {
	m, post := newTestMainPost(t)
	tt := ui.NewTester(func() {
		post.bind(ui.Current())
		m.View()
	}, 1040, 640)
	t.Cleanup(tt.Close)
	page := ui.Point{X: 600, Y: 300}
	wantPageScrolled := func() {
		t.Helper()
		if a, ok := tt.AccessByRole(ui.RoleHeading, "Overview"); !ok || !a.Offscreen {
			t.Fatalf("Overview heading is not scrolled off screen: %+v", a)
		}
	}
	wantVisibleError := func(message string) ui.Rect {
		t.Helper()
		a, ok := tt.AccessByRole(ui.RoleStatus, message)
		if !ok || a.Offscreen || a.Bounds.Empty() || a.Bounds != a.UnclippedBounds {
			t.Fatalf("%q is not fully visible: bounds %v, unclipped %v", message, a.Bounds, a.UnclippedBounds)
		}
		return a.Bounds
	}

	tt.Scroll(page, 0, 2000)
	wantPageScrolled()
	const first = "Could not refresh installed apps."
	m.Env.ToastError(first)
	tt.Frame()
	wantVisibleError(first)
	wantPageScrolled()

	const latest = "Could not check Homebrew taps."
	for i := range 20 {
		m.Env.ToastError(fmt.Sprintf("Could not refresh package %d.", i+1))
	}
	m.Env.ToastError(latest)
	tt.Frame()
	notice := wantVisibleError(latest)
	wantPageScrolled()
	if a, ok := tt.AccessByRole(ui.RoleGroup, "Overview content"); !ok || a.Bounds.H < 300 || a.Bounds.Y+a.Bounds.H > notice.Y {
		t.Fatalf("errors crowded out or covered the page: page %v, notice %v", a.Bounds, notice)
	}

	tt.Scroll(notice.Center(), 0, 2000)
	wantVisibleError(first)
	wantPageScrolled()
	const next = "Could not install the package."
	m.Env.ToastError(next)
	tt.Frame()
	wantVisibleError(next)
	wantPageScrolled()
}
