// Package app starts ChairLift's MyGo application: the main command-center
// window, or the first-run window with `--first-run` (ADR-0014). It sets
// the app ID the desktop matches to the .desktop file, keeps one instance
// per ID for live runs, sets every backend's dry-run flag, and wires the console to the
// commands the backends run and to the log.
package app

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/cmdlog"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/fwupd"
	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/i18n"
	"github.com/frostyard/chairlift/internal/launchmode"
	"github.com/frostyard/chairlift/internal/selfreport"
	"github.com/frostyard/chairlift/internal/sessioninhibit"
	"github.com/frostyard/chairlift/internal/updateattempt"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/chairlift/internal/views"
	"github.com/frostyard/chairlift/internal/window"
	"github.com/frostyard/frostui"
)

// The desktop identities and launch switches for both ChairLift modes.
const (
	AppID            = launchmode.AppID
	FirstRunAppID    = launchmode.FirstRunAppID
	FlagDryRun       = launchmode.FlagDryRun
	FlagDryRunShort  = launchmode.FlagDryRunShort
	FlagFirstRun     = launchmode.FlagFirstRun
	FlagCheckUpdates = launchmode.FlagCheckUpdates
	FlagFeatures     = launchmode.FlagFeatures
)

// Options are the parsed command line.
type Options = launchmode.Options

// ParseArgs reads the window's switches from args (os.Args[1:]).
func ParseArgs(args []string) Options {
	return launchmode.ParseArgs(args)
}

// SetDryRun puts every backend in dry-run mode (ADR-0009).
func SetDryRun() {
	log.Println("Running in dry-run mode")
	flatpak.SetDryRun(true)
	fwupd.SetDryRun(true)
	homebrew.SetDryRun(true)
	bootc.SetDryRun(true)
	updex.SetDryRun(true)
	firstrun.SetDryRun(true)
}

// Run runs the application until its last window closes.
func Run(o Options) error {
	var launch *rehearsalLaunch
	if o.DryRun {
		saved, cleanup, err := rehearsalCache()
		if err != nil {
			return err
		}
		launch = saved
		defer cleanRehearsalCache(cleanup)
		SetDryRun()
	}
	displayName := launchmode.DisplayName
	if o.FirstRun {
		displayName = i18n.T(i18n.MsgWelcomeTitle)
		log.Println("Running in first-run mode")
	}
	if err := frostui.SetAppID(o.ID(), displayName); err != nil {
		log.Printf("app: cannot set the app ID: %v", err)
	}
	mygo.App.SetName(o.ID())
	// Do not hand a rehearsal launch to a live window or leave MyGo's
	// lock files behind. Keep the window's desktop identity in either mode.
	if !o.DryRun && !mygo.App.RequestSingleInstanceLock() {
		log.Printf("app: %s already runs; it was asked to show its window", o.ID())
		return nil
	}
	frostui.SetIcons(frostui.NewIcons(map[string][]byte{"org.frostyard.ChairLift-symbolic": window.LogoSVG()}))

	var win *mygo.Window
	handoff := &launchHandoff{}
	if !o.DryRun {
		mygo.App.OnSecondInstance(func(args []string, _ string) {
			handoff.second(launchmode.ParseArgs(args))
			if win != nil {
				win.Show()
				win.Focus()
			}
		})
	}
	mygo.App.WhenReady(func() {
		start := time.Now()
		if o.FirstRun {
			log.Println("ChairLift first run activated")
			win = openFirstRun(launch, displayName)
			return
		}
		log.Println("ChairLift activated")
		var main *window.Main
		win, main = openMain(o, launch)
		handoff.ready(main, o)
		window.Ready(start)
	})
	return mygo.App.Run()
}

// launchHandoff passes the first instance's own launch switches, and those
// of later live launches MyGo's single-instance lock forwards, to the main
// window. A launch that arrives before the window exists waits for it, so its
// switch is not lost. It belongs to the UI thread.
type launchHandoff struct {
	main  *window.Main
	early []launchmode.Options
}

// ready attaches the main window and applies the first instance's own
// switches, then those of any launch that arrived before the window existed.
func (h *launchHandoff) ready(m *window.Main, cold launchmode.Options) {
	h.main = m
	m.ApplyLaunch(cold)
	for _, o := range h.early {
		m.ApplyLaunch(o)
	}
	h.early = nil
}

// second applies a later live launch's switches to the open window, or keeps
// them until the window exists.
func (h *launchHandoff) second(o launchmode.Options) {
	if h.main == nil {
		h.early = append(h.early, o)
		return
	}
	h.main.ApplyLaunch(o)
}

// poster hands functions to a window's UI thread. It is safe from any
// goroutine, and keeps what is posted before the window exists until
// attach, so an early result is never lost.
type poster struct {
	mu      sync.Mutex
	win     updater
	pending []func()
}

// updater is the part of *mygo.Window a poster uses.
type updater interface{ Update(fn func()) }

func (p *poster) post(fn func()) {
	p.mu.Lock()
	if p.win == nil {
		p.pending = append(p.pending, fn)
		p.mu.Unlock()
		return
	}
	w := p.win
	p.mu.Unlock()
	w.Update(fn)
}

func (p *poster) attach(w updater) {
	p.mu.Lock()
	p.win = w
	pending := p.pending
	p.pending = nil
	p.mu.Unlock()
	for _, fn := range pending {
		w.Update(fn)
	}
}

func openMain(o Options, launch *rehearsalLaunch) (*mygo.Window, *window.Main) {
	cfg, cfgErr := config.Load()
	if cfgErr != nil {
		selfreport.Error(selfreport.CodeConfigLoadFailed, cfgErr)
	}
	p := &poster{}
	post := p.post
	env := views.NewEnv(cfg, o.DryRun, post)
	env.UpdateAttempts = updateattempt.New(os.Getenv, o.DryRun)
	if launch != nil {
		env.OpenURI = launch.openURI
		env.LaunchDesktopApp = launch.desktopApp
	}
	env.SetJobInhibitor(func() func() { return sessioninhibit.Hold("Installing or updating software") })
	env.DesktopApps = mygo.Shell.InstalledApps
	if cfgErr != nil {
		env.ConfigErr = cfgErr
	}
	wireConsole(env.Console)
	if path, err := activity.DefaultPath(os.Getenv); err == nil {
		l, err := activity.Open(path, o.DryRun)
		if err != nil {
			log.Printf("activity: %v", err)
		}
		env.Activity = l
	}
	store := views.NewStore(env)
	store.System.LoadImageNotes(os.DirFS("/"))
	main := window.NewMain(env, store)
	main.Quit = mygo.App.Quit
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: launchmode.DisplayName, Width: 1360, Height: 880, MinWidth: 1040, MinHeight: 640,
		TitleBarStyle: mygo.TitleBarHidden,
		Content:       ui.View(main.View),
	})
	attachMain(win, p, main)
	log.Printf("window: built (%s)", main.Describe())
	ctx, stop := context.WithCancel(context.Background())
	win.OnClosed(stop)
	store.Start(ctx)
	store.Problems.WatchSystemResults(ctx)
	return win, main
}

// mainWindow is the part of *mygo.Window attachMain uses.
type mainWindow interface {
	updater
	OnClose(fn func(e *mygo.CloseEvent)) (off func())
	OnFocus(fn func()) (off func())
}

// attachMain gives the poster its window and guards the window's close.
// MyGo fires OnClose for the close button, Window.Close and every window
// App.Quit closes, which SIGINT and SIGTERM call, so this one guard covers
// them all.
func attachMain(w mainWindow, p *poster, m *window.Main) {
	p.attach(w)
	// Use the native focus event, not the coalesced active appearance of
	// the UI, for data that may have changed in another app.
	w.OnFocus(m.WindowFocused)
	w.OnClose(func(e *mygo.CloseEvent) {
		if !m.CanClose() {
			e.PreventDefault()
		}
	})
}

func openFirstRun(launch *rehearsalLaunch, title string) *mygo.Window {
	p := &poster{}
	fr := window.NewFirstRun(p.post)
	if launch != nil {
		fr.SetExternalLaunchers(launch.openURI, func(panel firstrun.SettingsPanel) error {
			return firstrun.LaunchSettingsWithEnv(panel, launch.childEnv())
		})
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: title, Width: 760, Height: 680, MinWidth: 640, MinHeight: 560,
		Content: ui.View(fr.View),
	})
	p.attach(win)
	win.OnClose(func(e *mygo.CloseEvent) {
		// While the first run's actions run, a close would end the app and
		// lose the completion markers: keep the window.
		if !fr.CanClose() {
			e.PreventDefault()
		}
	})
	fr.Presented()
	return win
}

// wireConsole sends every command the backends run, every in-process
// desktop launch, and every log line, to the console. The console tells
// the window of new lines itself, one post at a time (frostui.NewJobs
// gives it the window's post).
func wireConsole(con *frostui.Console) {
	// Commands run side by side (status reads beside a job): each output
	// and end line carries its command's tool as its source.
	var mu sync.Mutex
	sources := map[uint64]string{}
	sourceFor := func(id uint64) string {
		mu.Lock()
		defer mu.Unlock()
		return sources[id]
	}
	cmdlog.SetSink(func(e cmdlog.Event) {
		switch e.Kind {
		case cmdlog.KindStart:
			src, text := sourceOf(e.Argv), strings.Join(e.Argv, " ")
			if e.Call {
				// No command runs: a system service does the work.
				src, text = callSource, "Varlink call to "+text
			}
			if e.Launch {
				// No command runs: GIO starts the app in process.
				src, text = launchSource, "in-process launch of "+text+" (GIO)"
			}
			mu.Lock()
			sources[e.ID] = src
			mu.Unlock()
			con.Add(frostui.LevelCommand, src, text)
		case cmdlog.KindLine:
			// stdout and stderr are both the command's output
			con.Add(frostui.LevelOutput, sourceFor(e.ID), e.Text)
		case cmdlog.KindDryRun:
			if e.Call {
				con.Add(frostui.LevelDryRun, callSource, "would call: "+strings.Join(e.Argv, " "))
				return
			}
			con.Add(frostui.LevelDryRun, sourceOf(e.Argv), "would run: "+strings.Join(e.Argv, " "))
		case cmdlog.KindEnd:
			src := sourceFor(e.ID)
			mu.Lock()
			delete(sources, e.ID)
			mu.Unlock()
			// A launch ends when GIO returns; the app goes on running.
			switch elapsed := e.Elapsed.Round(time.Millisecond); {
			case e.Launch && e.Err != nil:
				con.Addf(frostui.LevelWarn, src, "launch failed after %s: %v", elapsed, e.Err)
			case e.Launch:
				con.Addf(frostui.LevelDebug, src, "launched after %s", elapsed)
			case e.Call && e.Err != nil:
				con.Addf(frostui.LevelWarn, src, "call ended after %s: %v", elapsed, e.Err)
			case e.Call:
				con.Addf(frostui.LevelDebug, src, "answered after %s", elapsed)
			case e.Err != nil:
				con.Addf(frostui.LevelWarn, src, "exited after %s: %v", elapsed, e.Err)
			default:
				con.Addf(frostui.LevelDebug, src, "exited after %s", elapsed)
			}
		}
	})
	w := con.Writer(frostui.LevelDebug, "log")
	w.Classify = func(text string) frostui.Level {
		switch {
		case strings.Contains(text, "[DRY-RUN]"):
			return frostui.LevelDryRun
		case strings.Contains(strings.ToLower(text), "error"), strings.Contains(strings.ToLower(text), "failed"):
			return frostui.LevelWarn
		}
		return frostui.LevelDebug
	}
	log.SetOutput(io.MultiWriter(os.Stderr, stripTimestamp{w}))
}

// launchSource is the console source of an in-process desktop launch
// (cmdlog.Launch).
const launchSource = "launch"

// callSource is the console source of a Varlink call to a system service
// (cmdlog.Call).
const callSource = "varlink"

func sourceOf(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	name := argv[0]
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if name == "pkexec" && len(argv) > 1 {
		return sourceOf(argv[1:])
	}
	return name
}

// stripTimestamp drops the standard logger's date and time, which the
// console shows itself.
type stripTimestamp struct{ w io.Writer }

func (s stripTimestamp) Write(p []byte) (int, error) {
	text := string(p)
	// "2026/11/10 10:50:19 file.go:12: message"
	if len(text) > 20 && text[4] == '/' && text[7] == '/' && text[13] == ':' {
		text = text[20:]
	}
	if _, err := s.w.Write([]byte(text)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// ErrNoDisplay is returned when no display is open.
var ErrNoDisplay = errors.New("cannot open a display")
