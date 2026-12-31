package app

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo"

	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/fwupd"
	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

type fakeWindow struct {
	mu sync.Mutex
}

func (f *fakeWindow) Update(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func TestPosterKeepsWhatArrivesBeforeTheWindow(t *testing.T) {
	p := &poster{}
	w := &fakeWindow{}
	var got []string
	p.post(func() { got = append(got, "early") })
	p.attach(w)
	p.post(func() { got = append(got, "late") })
	if len(got) != 2 || got[0] != "early" || got[1] != "late" {
		t.Errorf("ran %v, want early then late", got)
	}
}

func TestPosterIsSafeFromGoroutines(t *testing.T) {
	p := &poster{}
	w := &fakeWindow{}
	var mu sync.Mutex
	n := 0
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.post(func() { mu.Lock(); n++; mu.Unlock() })
		}()
		if i == 25 {
			p.attach(w)
		}
	}
	wg.Wait()
	if n != 50 {
		t.Errorf("ran %d of 50 posts", n)
	}
}

// closableWindow is a window that keeps the close listener it is given.
type closableWindow struct {
	fakeWindow
	onClose func(*mygo.CloseEvent)
	onFocus func()
}

func (w *closableWindow) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.onClose = fn
	return func() {}
}

func (w *closableWindow) OnFocus(fn func()) func() {
	w.onFocus = fn
	return func() {}
}

func TestMainWindowCloseGuard(t *testing.T) {
	held := func(release <-chan struct{}) func(context.Context, *frostui.Progress) error {
		return func(ctx context.Context, _ *frostui.Progress) error {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		}
	}
	for _, tc := range []struct {
		name    string
		jobs    func(release <-chan struct{}) []*frostui.Job
		refused bool
	}{
		{"no job", func(<-chan struct{}) []*frostui.Job { return nil }, false},
		{"a stoppable job runs", func(r <-chan struct{}) []*frostui.Job {
			return []*frostui.Job{{Title: "Cleaning", Run: held(r)}}
		}, false},
		{"an unstoppable job only waits", func(r <-chan struct{}) []*frostui.Job {
			return []*frostui.Job{{Title: "Cleaning", Run: held(r)}, {Title: "Staging", Unstoppable: true, Run: held(r)}}
		}, false},
		{"an unstoppable job runs", func(r <-chan struct{}) []*frostui.Job {
			return []*frostui.Job{{Title: "Staging", Unstoppable: true, Run: held(r)}}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loop := frostuitest.NewLoop()
			env := views.NewEnv(&config.Config{}, true, loop.Post)
			m := window.NewMain(env, views.NewStore(env))
			w := &closableWindow{}
			attachMain(w, &poster{}, m)
			if w.onClose == nil || w.onFocus == nil {
				t.Fatal("attachMain did not wire close and focus events")
			}
			release := make(chan struct{})
			env.Jobs.Enqueue(tc.jobs(release)...)

			e := &mygo.CloseEvent{}
			w.onClose(e)
			if e.DefaultPrevented() != tc.refused {
				t.Errorf("close refused = %v, want %v", e.DefaultPrevented(), tc.refused)
			}
			close(release)
			loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })

			after := &mygo.CloseEvent{}
			w.onClose(after)
			if after.DefaultPrevented() {
				t.Error("the close is still refused after the queue ended")
			}
		})
	}
}

// openMain needs a real window, so its source shows that it wires the guard.
func TestOpenMainGuardsTheClose(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "app.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "openMain" {
			continue
		}
		found := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "attachMain" {
					found = true
				}
			}
			return true
		})
		if !found {
			t.Error("openMain does not call attachMain: the main window has no close guard")
		}
		return
	}
	t.Fatal("app.go has no openMain")
}

// openMain needs a real window; pin the store wiring before it constructs the views.
func TestOpenMainWiresUpdateAttempts(t *testing.T) {
	src, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	positions := token.NewFileSet()
	f, err := parser.ParseFile(positions, "app.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "openMain" {
			continue
		}
		for _, stmt := range fn.Body.List {
			start, end := positions.Position(stmt.Pos()).Offset, positions.Position(stmt.End()).Offset
			switch string(src[start:end]) {
			case "env.UpdateAttempts = updateattempt.New(os.Getenv, o.DryRun)":
				return
			case "store := views.NewStore(env)":
				t.Fatal("openMain builds the views before wiring the update receipt store")
			}
		}
	}
	t.Fatal("app.go has no update receipt wiring in openMain")
}

func TestParseArgs(t *testing.T) {
	o := ParseArgs([]string{"-d", "--first-run"})
	if !o.DryRun || !o.FirstRun || o.ID() != FirstRunAppID {
		t.Errorf("ParseArgs = %+v, ID %s", o, o.ID())
	}
	if o := ParseArgs(nil); o.DryRun || o.FirstRun || o.ID() != AppID {
		t.Errorf("ParseArgs(nil) = %+v", o)
	}
	if !ParseArgs([]string{"--dry-run"}).DryRun {
		t.Error("--dry-run not parsed")
	}
	if o := ParseArgs([]string{"--check-updates"}); !o.CheckUpdates || o.Features {
		t.Errorf("--check-updates = %+v", o)
	}
	if o := ParseArgs([]string{"--features"}); !o.Features || o.CheckUpdates {
		t.Errorf("--features = %+v", o)
	}
}

// A live launch's switches reach the main window whether they arrive with
// it, through MyGo's single-instance lock while it runs, or before it
// exists.
func TestLaunchSwitchesReachTheWindowBeforeOrAfterItExists(t *testing.T) {
	newMain := func() *window.Main {
		env := views.NewEnv(&config.Config{}, true, func(fn func()) { fn() })
		store := views.NewStore(env)
		store.SourcesOverride = func() []views.UpdateSource { return nil }
		return window.NewMain(env, store)
	}
	t.Run("a switch that arrives before the window is kept", func(t *testing.T) {
		var h launchHandoff
		h.second(launchmode.Options{Features: true})
		m := newMain()
		if m.Shell.Selected() == navigation.Features {
			t.Fatal("the switch applied before the window existed")
		}
		h.ready(m, launchmode.Options{})
		if m.Shell.Selected() != navigation.Features {
			t.Errorf("selected = %q, want %q", m.Shell.Selected(), navigation.Features)
		}
	})
	t.Run("the first instance's own switch applies as the window opens", func(t *testing.T) {
		var h launchHandoff
		m := newMain()
		h.ready(m, launchmode.Options{Features: true})
		if m.Shell.Selected() != navigation.Features {
			t.Errorf("selected = %q, want %q", m.Shell.Selected(), navigation.Features)
		}
	})
	t.Run("a later launch applies to the open window at once", func(t *testing.T) {
		var h launchHandoff
		m := newMain()
		h.ready(m, launchmode.Options{})
		h.second(launchmode.Options{CheckUpdates: true})
		if m.Shell.Selected() != navigation.Updates {
			t.Errorf("selected = %q, want %q", m.Shell.Selected(), navigation.Updates)
		}
	})
}

func TestSourceOfNamesTheTool(t *testing.T) {
	cases := map[string][]string{
		"brew":               {"brew", "upgrade", "gh"},
		"bootc-update-stage": {"/usr/bin/pkexec", "/usr/libexec/bootc-update-stage"},
		"fwupdmgr":           {"/usr/bin/fwupdmgr", "get-updates"},
		"":                   nil,
	}
	for want, argv := range cases {
		if got := sourceOf(argv); got != want {
			t.Errorf("sourceOf(%v) = %q, want %q", argv, got, want)
		}
	}
}

func TestStripTimestamp(t *testing.T) {
	var got []byte
	w := stripTimestamp{writerFunc(func(p []byte) (int, error) { got = append(got, p...); return len(p), nil })}
	_, _ = w.Write([]byte("2026/11/10 10:50:19 file.go:12: message\n"))
	if string(got) != "file.go:12: message\n" {
		t.Errorf("got %q", got)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestWireConsoleShowsCommandsAndTheLog(t *testing.T) {
	con := frostui.NewConsole(64)
	wireConsole(con)
	t.Cleanup(func() {
		cmdlog.SetSink(nil)
		log.SetOutput(os.Stderr)
	})

	run := cmdlog.Start("/usr/bin/pkexec", "/usr/libexec/bootc-update-stage")
	w := run.Stdout(nil)
	_, _ = w.Write([]byte("Staged the image\n"))
	run.End(nil)
	failed := cmdlog.Start("brew", "upgrade", "gh")
	failed.End(errors.New("exit status 1"))
	cmdlog.DryRun("flatpak", "update", "org.mozilla.firefox")
	const method = "org.frostyard.Updex.UpdateFeatures"
	cmdlog.Call(method).End(nil)
	cmdlog.Call(method).End(errors.New("connection lost"))
	cmdlog.DryRunCall(method)
	cmdlog.Launch("org.gnome.SystemMonitor").End(nil)
	cmdlog.Launch("org.gnome.Software").End(errors.New("not found"))
	log.Print("[DRY-RUN] would dismiss problem p1")
	log.Print("homebrew: list failed")
	log.Print("window: built")

	type want struct {
		level  frostui.Level
		source string
		text   string
	}
	for _, w := range []want{
		{frostui.LevelCommand, "bootc-update-stage", "/usr/bin/pkexec /usr/libexec/bootc-update-stage"},
		{frostui.LevelOutput, "bootc-update-stage", "Staged the image"},
		{frostui.LevelDebug, "bootc-update-stage", "exited after"},
		{frostui.LevelWarn, "brew", "exit status 1"},
		{frostui.LevelDryRun, "flatpak", "would run: flatpak update org.mozilla.firefox"},
		{frostui.LevelCommand, "varlink", "Varlink call to org.frostyard.Updex.UpdateFeatures"},
		{frostui.LevelDebug, "varlink", "answered after"},
		{frostui.LevelWarn, "varlink", "call ended after"},
		{frostui.LevelWarn, "varlink", "connection lost"},
		{frostui.LevelDryRun, "varlink", "would call: org.frostyard.Updex.UpdateFeatures"},
		{frostui.LevelCommand, "launch", "in-process launch of org.gnome.SystemMonitor (GIO)"},
		{frostui.LevelDebug, "launch", "launched after"},
		{frostui.LevelWarn, "launch", "launch failed after"},
		{frostui.LevelWarn, "launch", "not found"},
		{frostui.LevelDryRun, "log", "[DRY-RUN] would dismiss problem p1"},
		{frostui.LevelWarn, "log", "homebrew: list failed"},
		{frostui.LevelDebug, "log", "window: built"},
	} {
		found := false
		for _, l := range con.Lines(nil, "") {
			if l.Level == w.level && l.Source == w.source && strings.Contains(l.Text, w.text) {
				found = true
			}
		}
		if !found {
			t.Errorf("no %s line from %q with %q in %+v", frostui.LevelNames[w.level], w.source, w.text, con.Lines(nil, ""))
		}
	}
	for _, l := range con.Lines(nil, "") {
		if (l.Source == "launch" || l.Source == "varlink") && strings.Contains(l.Text, "exited") {
			t.Errorf("a launch or a call is reported as an exited command: %q", l.Text)
		}
	}
	for _, l := range con.Lines(nil, "log") {
		if strings.HasPrefix(l.Text, "20") {
			t.Errorf("a log line kept its timestamp: %q", l.Text)
		}
	}
}

// TestConsoleBurstWakesTheWindowAFewTimes builds the console the way
// openMain does (NewEnv gives the console the window's post through
// NewJobs, then wireConsole), and checks that a burst of commands and log
// lines wakes the window a few times, not once a line.
func TestConsoleBurstWakesTheWindowAFewTimes(t *testing.T) {
	var mu sync.Mutex
	var queued []func()
	posts := 0
	post := func(fn func()) {
		mu.Lock()
		posts++
		queued = append(queued, fn)
		mu.Unlock()
	}
	env := views.NewEnv(&config.Config{}, true, post)
	wireConsole(env.Console)
	t.Cleanup(func() {
		cmdlog.SetSink(nil)
		log.SetOutput(os.Stderr)
	})
	burst := func() {
		for range 20 {
			run := cmdlog.Start("flatpak", "update", "--noninteractive")
			_, _ = run.Stdout(nil).Write([]byte("Updating org.mozilla.firefox\n"))
			run.End(nil)
			log.Print("flatpak: updated")
		}
	}
	// drain runs what the window would run on its UI thread and returns
	// the posts so far.
	drain := func() int {
		mu.Lock()
		fns, n := queued, posts
		queued = nil
		mu.Unlock()
		for _, fn := range fns {
			fn()
		}
		return n
	}

	burst()
	if n := drain(); n == 0 || n > 3 {
		t.Fatalf("the console woke the window %d times for a burst of 80 lines, want a few", n)
	}
	// Once the window has run the waiting post, the next burst wakes it again.
	burst()
	if n := drain(); n < 2 || n > 6 {
		t.Errorf("the console woke the window %d times in all for two bursts, want a few for each", n)
	}
	if got := len(env.Console.Lines(nil, "")); got < 160 {
		t.Errorf("the console holds %d lines after two bursts, want at least 160", got)
	}
}

func TestSetDryRunReachesEveryBackend(t *testing.T) {
	t.Cleanup(func() {
		for _, set := range []func(bool){flatpak.SetDryRun, fwupd.SetDryRun, homebrew.SetDryRun, bootc.SetDryRun, updex.SetDryRun, firstrun.SetDryRun} {
			set(false)
		}
	})
	SetDryRun()
	for name, on := range map[string]bool{
		"flatpak": flatpak.IsDryRun(), "fwupd": fwupd.IsDryRun(), "homebrew": homebrew.IsDryRun(),
		"bootc": bootc.IsDryRun(), "updex": updex.IsDryRun(), "firstrun": firstrun.IsDryRun(),
	} {
		if !on {
			t.Errorf("%s is not in dry-run mode", name)
		}
	}
}
