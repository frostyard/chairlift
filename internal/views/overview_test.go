package views

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

// ovSource is an update source with the items a test gives it.
type ovSource struct {
	id        SourceID
	title     string
	items     []UpdateItem
	st        SourceStatus
	refreshed int
}

func (s *ovSource) ID() SourceID                       { return s.id }
func (s *ovSource) Title() string                      { return s.title }
func (s *ovSource) Icon() string                       { return "package-x-generic" }
func (s *ovSource) Blurb() string                      { return "" }
func (s *ovSource) Status() SourceStatus               { return s.st }
func (s *ovSource) Items() []UpdateItem                { return s.items }
func (s *ovSource) Refresh()                           { s.refreshed++ }
func (s *ovSource) Jobs(keys ...string) []*frostui.Job { return nil }
func (s *ovSource) Update(key string)                  {}
func (s *ovSource) Extra()                             {}

func ovFake(id SourceID, checked time.Time, items ...UpdateItem) *ovSource {
	return &ovSource{id: id, title: string(id), items: items, st: SourceStatus{Available: true, CheckedAt: checked}}
}

func ovItems(prefix string, n int, mod func(*UpdateItem)) []UpdateItem {
	var out []UpdateItem
	for i := 0; i < n; i++ {
		it := UpdateItem{Key: prefix + string(rune('a'+i)), Title: prefix + " " + string(rune('A'+i)), Action: "Update"}
		if mod != nil {
			mod(&it)
		}
		out = append(out, it)
	}
	return out
}

// ovIcons gives the kit Adwaita's icons and ChairLift's logo, without
// asking the desktop which theme it uses.
func ovIcons(t *testing.T) {
	t.Helper()
	t.Setenv("FROSTUI_ICON_THEME", "Adwaita")
	embedded := map[string][]byte{}
	if data, err := os.ReadFile(filepath.Join("..", "..", "data", "icons", "hicolor", "symbolic", "apps", "org.frostyard.ChairLift-symbolic.svg")); err == nil {
		embedded["org.frostyard.ChairLift-symbolic"] = data
	}
	frostui.SetIcons(frostui.NewIcons(embedded))
}

// ovStore is a Store whose System reads the fake, loaded.
func ovStore(t *testing.T, cfg *config.Config, dryRun bool, f *sysFake) (*Store, *overviewPage, *sysPosts) {
	t.Helper()
	ovIcons(t)
	env, q := sysEnv(t, cfg, dryRun)
	s := NewStore(env)
	f.install(s.System)
	s.System.Start(t.Context())
	q.until(t, "the system load", func() bool { return s.System.loaded && !s.System.checking })
	p := s.Page(navigation.Overview).(*overviewPage)
	p.launch = func(string) error { return errors.New("no launch in tests") }
	return s, p, q
}

// ovView draws the Overview as the shell's content area does.
func ovView(p Page) func() {
	return pageView(p.(*overviewPage).s.Env, p)
}

// ovAddReady adds a source with one update to the store's system image.
func ovAddReady(s *Store) {
	s.SourcesOverride = func() []UpdateSource {
		return []UpdateSource{s.System.Source(), ovFake(SourceFlatpak, sysFixedNow, ovItems("app", 1, nil)...)}
	}
}

func ovBootc(staged string) *sysFake {
	f := newSysFake()
	f.bootcHost, f.bootcScript = true, true
	f.status = sysBootcStatus("20261105101952", staged, "20261029101952")
	return f
}

func ovFillLive(l *Live) {
	l.history = true
	for i := 0; i < liveHistory; i++ {
		cpu := 18 + 6*math.Sin(float64(i)/4) + 3*math.Sin(float64(i)*1.7)
		if i > 50 {
			cpu += float64(i-50) * 3
		}
		used := uint64(8_200_000_000 + 150_000_000*math.Sin(float64(i)/9))
		l.apply(sysinfo.Sample{
			CPU:    cpu,
			Memory: sysinfo.Memory{Total: 16_000_000_000, Available: 16_000_000_000 - used},
			Disk:   sysinfo.Disk{Path: "/var/home/frosty", Free: 288_400_000_000, Total: 511_900_000_000},
		})
	}
}

func ovActivity(t *testing.T, env *Env) {
	t.Helper()
	entries := []activity.Entry{
		{At: sysFixedNow.AddDate(0, 0, -7), Source: "features", Title: "Turned on Developer tools", Detail: "devtools"},
		{At: sysFixedNow.AddDate(0, 0, -1).Add(-2 * time.Hour), Source: "image", Title: "Staged Snow Linux 2026.11.05", Detail: "ghcr.io/frostyard/snow:stable"},
		{At: sysFixedNow.AddDate(0, 0, -1), Source: "firmware", Title: "Updated System Firmware", Detail: "UEFI 1.38 on the system board"},
		{At: sysFixedNow.Add(-3 * time.Hour), Source: "brew", Title: "Upgraded 6 Homebrew packages", Detail: "gh, starship, fzf and 3 more"},
	}
	path := filepath.Join(t.TempDir(), "activity.jsonl")
	var b strings.Builder
	for _, e := range entries {
		line, _ := json.Marshal(e)
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	log, err := activity.Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	env.Activity = log
}

func ovHas(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	for _, w := range want {
		if !tt.HasText(w) {
			t.Errorf("missing %q in %q", w, tt.Texts())
		}
	}
}

func ovHasNot(t *testing.T, tt *ui.Tester, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if tt.HasText(w) {
			t.Errorf("shows %q", w)
		}
	}
}

func TestHeroStateOrder(t *testing.T) {
	cases := []struct {
		name                  string
		updates, busy, staged bool
		tally                 updateTally
		want                  heroState
	}{
		{"jobs run", true, true, true, updateTally{runnable: 3}, heroWorking},
		{"jobs run without update sources", false, true, false, updateTally{}, heroWorking},
		{"updates ready", true, false, false, updateTally{runnable: 2, confirm: 1}, heroUpdate},
		{"updates beat a staged image", true, false, true, updateTally{runnable: 1}, heroUpdate},
		{"staged", true, false, true, updateTally{confirm: 2}, heroRestart},
		{"staged without update sources", false, false, true, updateTally{}, heroRestart},
		{"firmware only", true, false, false, updateTally{confirm: 2}, heroReview},
		{"held only", true, false, false, updateTally{held: 1}, heroReview},
		{"nothing", true, false, false, updateTally{}, heroUpToDate},
		{"no update sources", false, false, false, updateTally{runnable: 4}, heroNone},
	}
	for _, c := range cases {
		if got := heroStateOf(c.updates, c.busy, c.staged, c.tally); got != c.want {
			t.Errorf("%s: heroStateOf = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTallyCountsHeldAndConfirmApart(t *testing.T) {
	old, recent := sysFixedNow.Add(-time.Hour), sysFixedNow.Add(-time.Minute)
	busy := ovFake(SourceFlatpak, time.Time{}, ovItems("app", 3, nil)...)
	busy.st.Checking = true
	got := tallyUpdates([]UpdateSource{
		busy,
		ovFake(SourceBrew, recent, ovItems("pkg", 2, func(it *UpdateItem) { it.Held = true })...),
		ovFake(SourceFirmware, old, ovItems("dev", 1, func(it *UpdateItem) { it.Confirm = true })...),
		ovFake(SourceFeatures, recent),
	})
	want := updateTally{items: 6, sources: 3, runnable: 3, confirm: 1, held: 2,
		facts: updateFacts{sources: 4, checking: true, ready: 4, held: 2, checkedAt: old, undated: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tally = %+v, want %+v", got, want)
	}
}

func TestOverviewDeploymentsReadFailure(t *testing.T) {
	f := ovBootc("")
	f.statusErr = errors.New("bootc status timed out")
	_, p, _ := ovStore(t, sysConfig("system_page/bootc_status_group"), false, f)
	tt := ui.NewTester(ovView(p), 1360, 900)
	t.Cleanup(tt.Close)
	ovHas(t, tt, "Error: bootc status timed out")
	ovHasNot(t, tt, "Deployments", "No previous version", "Snow Manager can't tell yet which earlier Snow is kept.")
}

func TestOverviewHeroRunsUpdateEverything(t *testing.T) {
	f := ovBootc("")
	f.stageLines = []string{"Pulling the image"}
	f.after = sysBootcStatus("20261105101952", "2026.11.08", "20261029101952")
	s, p, q := ovStore(t, sysConfig(sysAllGroups...), false, f)
	// The look for a system image is no reason to offer the run, but is part
	// of one.
	if state := heroStateOf(true, false, false, tallyUpdates(s.Sources())); state != heroUpToDate {
		t.Errorf("hero state with only the look = %v", state)
	}
	ovAddReady(s)
	tt := ui.NewTester(ovView(p), 1360, 1500)

	ovHas(t, tt, "Overview", "frosty-x1 · Snow Linux, stable channel", "Snow Linux", "stable", "Secure Boot",
		"ghcr.io/frostyard/snow:stable · bootc · kernel 6.17.7-amd64", "You can go back to Snow of October 29", "20261105101952", "nothing yet",
		"1 ready", "Update everything", "Check now")
	if _, ok := tt.AccessNamed("Pinned in the boot menu"); !ok {
		t.Error("the pinned deployment is not named so")
	}

	if err := tt.Click("Update everything"); err != nil {
		t.Fatal(err)
	}
	if !s.Env.Jobs.Busy() {
		t.Fatal("Update everything queued nothing")
	}
	tt.Frame()
	ovHas(t, tt, "Working", "Checking for a newer Snow Linux image")
	ovHasNot(t, tt, "Update everything")

	q.until(t, "the stage", func() bool { return !s.Env.Jobs.Busy() })
	tt.Frame()
	ovHas(t, tt, "Restart to finish", "2026.11.08")
	// ChairLift never restarts the computer.
	if _, ok := tt.AccessByRole(ui.RoleButton, "Restart…"); ok {
		t.Error("the hero offers a restart")
	}
	ovHasNot(t, tt, "Restart…", "Restart now", "nothing yet")
}

// TestOverviewFollowsTheTextSize changes the desktop's text size under an
// open Overview, with no other change of state: the header, the hero's
// headline and the deployment chain all grow at once, not at the next
// Env.Changed.
func TestOverviewFollowsTheTextSize(t *testing.T) {
	_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc(""))
	view := ovView(p)
	var c *ui.Context
	tt := ui.NewTester(func() { c = ui.Current(); view() }, 1360, 1500)
	tt.Frame()
	texts := []string{"Overview", "Not checked yet", "nothing yet"}
	before := map[string]ui.Rect{}
	for _, text := range texts {
		r, ok := tt.Find(text)
		if !ok {
			t.Fatalf("no %q in %q", text, tt.Texts())
		}
		before[text] = r
	}
	big := *c.Theme()
	big.FontSize *= 1.5
	c.SetTheme(&big)
	tt.Frame()
	for _, text := range texts {
		r, ok := tt.Find(text)
		if !ok {
			t.Fatalf("no %q at 150%% text size in %q", text, tt.Texts())
		}
		if r.H < before[text].H*1.3 {
			t.Errorf("%q is %v high at 150%% text size, %v before", text, r.H, before[text].H)
		}
	}
}

func TestOverviewCheckNowRefreshes(t *testing.T) {
	s, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc(""))
	tt := ui.NewTester(ovView(p), 1360, 1500)
	if err := tt.Click("Check now"); err != nil {
		t.Fatal(err)
	}
	if !s.System.checking {
		t.Error("Check now did not refresh the image source")
	}
	tt.Frame()
	if info, ok := tt.AccessByRole(ui.RoleButton, "Check now"); !ok || !info.Busy {
		t.Errorf("Check now is not busy while checking: %+v", info)
	}
}

func TestOverviewReviewFirmware(t *testing.T) {
	_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, newSysFake())
	fw := ovFake(SourceFirmware, sysFixedNow.Add(-12*time.Minute), ovItems("dev", 1, func(it *UpdateItem) { it.Confirm = true })...)
	p.sources = func() []UpdateSource { return []UpdateSource{fw} }
	var went string
	p.s.Env.SetNavigate(func(page string) { went = page })
	tt := ui.NewTester(ovView(p), 1360, 1500)
	ovHas(t, tt, "1 ready", "Review firmware")
	ovHasNot(t, tt, "Update everything")
	if err := tt.Click("Review firmware"); err != nil {
		t.Fatal(err)
	}
	if went != navigation.Updates {
		t.Errorf("Review firmware went to %q", went)
	}
}

func TestOverviewRestartWithFirmwareWaiting(t *testing.T) {
	_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc("2026.11.08"))
	fw := ovFake(SourceFirmware, sysFixedNow, ovItems("dev", 2, func(it *UpdateItem) { it.Confirm = true })...)
	p.sources = func() []UpdateSource { return []UpdateSource{p.s.System.Source(), fw} }
	tt := ui.NewTester(ovView(p), 1360, 1500)
	ovHas(t, tt, "Restart to finish", "Review firmware")
}

func TestOverviewUpToDate(t *testing.T) {
	_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, newSysFake())
	p.sources = func() []UpdateSource { return []UpdateSource{ovFake(SourceFlatpak, sysFixedNow.Add(-12*time.Minute))} }
	tt := ui.NewTester(ovView(p), 1360, 1500)
	ovHas(t, tt, "Everything is up to date", "Check now", "0", "up to date")
	ovHasNot(t, tt, "Update everything", "Review firmware")
}

func TestOverviewFiguresAndCards(t *testing.T) {
	s, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc(""))
	ovFillLive(s.Live)
	ovActivity(t, s.Env)
	checked := sysFixedNow.Add(-12 * time.Minute)
	p.sources = func() []UpdateSource {
		return []UpdateSource{
			s.System.Source(),
			ovFake(SourceFeatures, checked, ovItems("feature", 2, nil)...),
			ovFake(SourceFlatpak, checked, ovItems("app", 5, nil)...),
			ovFake(SourceBrew, checked, ovItems("pkg", 2, func(it *UpdateItem) { it.Held = it.Key == "pkga" })...),
			ovFake(SourceFirmware, checked, ovItems("dev", 2, func(it *UpdateItem) { it.Confirm = true })...),
		}
	}
	tt := ui.NewTester(ovView(p), 1360, 1600)
	ovHas(t, tt,
		"Updates", "11", "across 4 sources", "Free space", "288 GB", "of 512 GB on /var/home/frosty",
		"10 ready",
		"Right now", "Processor and memory, last 60 seconds", "live", "Open System Monitor",
		"Disk", "224 GB used of 512 GB", "288 GB free",
		"System details", "Host name", "frosty-x1", "ThinkPad X1 Carbon Gen 12", "Website", "Report a bug",
		"Built", overviewBuilt("2026-11-05T10:19:52Z"), "Digest", "sha256:dd7104356c7b...",
		"Recent activity", "Upgraded 6 Homebrew packages", "3 h ago", "Yesterday",
	)
	// Pages whose summaries are not known show no figure.
	if _, ok := tt.AccessNamed("Problems: 0"); ok {
		t.Error("a Problems figure shows before the page loaded")
	}
	var went string
	s.Env.SetNavigate(func(page string) { went = page })
	if err := tt.Click("Updates: 11"); err != nil {
		t.Fatal(err)
	}
	if went != navigation.Updates {
		t.Errorf("the Updates figure went to %q", went)
	}
}

func TestOverviewGatesItsGroups(t *testing.T) {
	t.Run("nothing enabled", func(t *testing.T) {
		s, p, _ := ovStore(t, sysConfig(), false, ovBootc(""))
		tt := ui.NewTester(ovView(p), 1360, 1200)
		ovHas(t, tt, "Overview", "Recent activity", "Nothing yet")
		ovHasNot(t, tt, "Right now", "System details", "Update everything", "Check now", "Deployments", "Not checked yet")
		if cmds := p.Commands(); len(cmds) != 0 {
			t.Errorf("commands without groups: %+v", cmds)
		}
		if s.System.depsLoaded {
			t.Error("the deployments were read with every group off")
		}
	})
	t.Run("updates without the hero", func(t *testing.T) {
		_, p, _ := ovStore(t, sysConfig("updates_page/bootc_updates_group"), false, ovBootc(""))
		tt := ui.NewTester(ovView(p), 1360, 1200)
		// The hero's actions move to the page header.
		ovHas(t, tt, "Check now")
		ovHasNot(t, tt, "Update everything", "Deployments", "Right now", "System details", "1 update ready")
	})
	t.Run("hero and details without the health group", func(t *testing.T) {
		_, p, _ := ovStore(t, sysConfig("system_page/bootc_status_group", "system_page/system_info_group"), false, ovBootc(""))
		tt := ui.NewTester(ovView(p), 1360, 1400)
		ovHas(t, tt, "Snow Linux", "20261105101952", "System details")
		ovHasNot(t, tt, "Right now", "Open System Monitor", "Update everything", "Check now")
		for _, cmd := range p.Commands() {
			if cmd.ID == "open-health-app" || cmd.ID == "update-everything" || cmd.ID == "stage-system-image" {
				t.Errorf("command %q without its group", cmd.ID)
			}
		}
	})
}

// ovLaunch is one launch a test holds: the fake returns what result gets.
type ovLaunch struct {
	id     string
	result chan error
}

func TestOverviewFindsPreferredMonitor(t *testing.T) {
	for _, tc := range []struct {
		name             string
		apps             []mygo.InstalledApp
		wantID, wantName string
	}{
		{"prefers first", []mygo.InstalledApp{{ID: "org.kde.plasma-systemmonitor.desktop", Name: "KDE Monitor"}, {ID: "org.gnome.SystemMonitor.desktop", Name: "System Monitor"}}, "org.gnome.SystemMonitor", "System Monitor"},
		{"uses fallback", []mygo.InstalledApp{{ID: "org.kde.plasma-systemmonitor.desktop", Name: "System Monitor"}}, "org.kde.plasma-systemmonitor", "System Monitor"},
		{"none installed", nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := sysConfig(sysAllGroups...)
			cfg.SystemPage["health_group"] = config.GroupConfig{Enabled: true, AppIDs: []string{"org.gnome.SystemMonitor", "org.kde.plasma-systemmonitor"}}
			s, p, q := ovStore(t, cfg, false, newSysFake())
			s.Env.DesktopApps = func() ([]mygo.InstalledApp, error) { return tc.apps, nil }
			p.loadHealthApp()
			q.until(t, "desktop lookup", func() bool { return !p.healthLoading })
			id, name := p.healthApp()
			if id != tc.wantID || name != tc.wantName {
				t.Fatalf("got %q, %q", id, name)
			}
			tt := ui.NewTester(ovView(p), 1360, 1500)
			foundCommand := false
			for _, cmd := range p.Commands() {
				if cmd.ID == "open-health-app" {
					foundCommand = true
					if cmd.Title != "Open "+tc.wantName {
						t.Errorf("palette title = %q, want %q", cmd.Title, "Open "+tc.wantName)
					}
				}
			}
			if foundCommand != (tc.wantID != "") {
				t.Errorf("monitor palette command present = %t, want %t", foundCommand, tc.wantID != "")
			}
			if tc.wantID != "" {
				if !tt.HasText("Open " + tc.wantName) {
					t.Errorf("button does not show desktop name %q", tc.wantName)
				}
			} else if tt.HasText("Open System Monitor") {
				t.Error("monitor button remains when none is installed")
			}
		})
	}
}

func TestOverviewMonitorLookupCases(t *testing.T) {
	for _, tc := range []struct {
		name   string
		group  config.GroupConfig
		err    error
		want   string
		called bool
	}{
		{"scalar override", config.GroupConfig{Enabled: true, AppID: "org.kde.plasma-systemmonitor"}, nil, "org.kde.plasma-systemmonitor", true},
		{"empty list uses defaults", config.GroupConfig{Enabled: true, AppIDs: []string{}}, nil, "org.kde.plasma-systemmonitor", true},
		{"empty scalar uses defaults", config.GroupConfig{Enabled: true, AppIDs: []string{""}}, nil, "org.kde.plasma-systemmonitor", true},
		{"lookup failed", config.GroupConfig{Enabled: true}, errors.New("lookup failed"), "", true},
		{"disabled", config.GroupConfig{Enabled: false}, nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := sysConfig(sysAllGroups...)
			cfg.SystemPage["health_group"] = tc.group
			s, p, q := ovStore(t, cfg, false, newSysFake())
			called := make(chan struct{}, 1)
			s.Env.DesktopApps = func() ([]mygo.InstalledApp, error) {
				called <- struct{}{}
				return []mygo.InstalledApp{{ID: "org.kde.plasma-systemmonitor.desktop", Name: "System Monitor"}}, tc.err
			}
			p.loadHealthApp()
			if !tc.called {
				select {
				case <-called:
					t.Fatal("disabled group called lookup")
				default:
				}
				return
			}
			q.until(t, "desktop lookup", func() bool { return !p.healthLoading })
			if id, _ := p.healthApp(); id != tc.want {
				t.Fatalf("ID = %q, want %q", id, tc.want)
			}
			if tc.want == "" {
				for _, cmd := range p.Commands() {
					if cmd.ID == "open-health-app" {
						t.Fatal("missing monitor has palette command")
					}
				}
			}
		})
	}
}

// TestOverviewDefaultMonitorOrder: with no app_id configured, the lookup
// tries GNOME System Monitor first, then KDE System Monitor, and never
// picks Mission Center, which is no longer a default candidate.
func TestOverviewDefaultMonitorOrder(t *testing.T) {
	mission := mygo.InstalledApp{ID: "io.missioncenter.MissionCenter.desktop", Name: "Mission Center"}
	gnome := mygo.InstalledApp{ID: "org.gnome.SystemMonitor.desktop", Name: "System Monitor"}
	kde := mygo.InstalledApp{ID: "org.kde.plasma-systemmonitor.desktop", Name: "KDE System Monitor"}
	for _, tc := range []struct {
		name             string
		apps             []mygo.InstalledApp
		wantID, wantName string
	}{
		{"gnome first", []mygo.InstalledApp{mission, kde, gnome}, "org.gnome.SystemMonitor", "System Monitor"},
		{"kde second", []mygo.InstalledApp{mission, kde}, "org.kde.plasma-systemmonitor", "KDE System Monitor"},
		{"mission center alone", []mygo.InstalledApp{mission}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := sysConfig(sysAllGroups...)
			cfg.SystemPage["health_group"] = config.GroupConfig{Enabled: true}
			s, p, q := ovStore(t, cfg, false, newSysFake())
			if id, name := p.healthApp(); id != "org.gnome.SystemMonitor" || name != "System Monitor" {
				t.Fatalf("before the lookup: got %q, %q", id, name)
			}
			s.Env.DesktopApps = func() ([]mygo.InstalledApp, error) { return tc.apps, nil }
			p.loadHealthApp()
			q.until(t, "desktop lookup", func() bool { return !p.healthLoading })
			if id, name := p.healthApp(); id != tc.wantID || name != tc.wantName {
				t.Fatalf("got %q, %q; want %q, %q", id, name, tc.wantID, tc.wantName)
			}
		})
	}
}

// TestOverviewOpensTheHealthApp: the button and the palette command launch
// the configured monitor on a goroutine, since GIO's lookup and launch may
// block. The click returns while the fake holds the launch, and a failure
// shows only when the UI thread runs the posted result. A launch on the UI
// thread would hold the click until the fake's timeout and toast early.
func TestOverviewOpensTheHealthApp(t *testing.T) {
	cfg := sysConfig(sysAllGroups...)
	cfg.SystemPage["health_group"] = config.GroupConfig{Enabled: true, AppID: "org.gnome.SystemMonitor"}
	s, p, q := ovStore(t, cfg, false, newSysFake())
	launches := make(chan ovLaunch, 2)
	p.launch = func(id string) error {
		l := ovLaunch{id: id, result: make(chan error, 1)}
		launches <- l
		select {
		case err := <-l.result:
			return err
		case <-time.After(frostuitest.Timeout):
			return errors.New("the launch was held on the UI thread")
		}
	}
	held := func() ovLaunch {
		t.Helper()
		select {
		case l := <-launches:
			return l
		case <-time.After(frostuitest.Timeout):
			t.Fatal("no launch started")
		}
		return ovLaunch{}
	}
	tt := ui.NewTester(ovView(p), 1360, 1500)
	if err := tt.Click("Open System Monitor"); err != nil {
		t.Fatal(err)
	}
	first := held()
	if first.id != "org.gnome.SystemMonitor" {
		t.Errorf("launched %q", first.id)
	}
	first.result <- nil

	var open *frostui.Command
	for _, cmd := range p.Commands() {
		if cmd.ID == "open-health-app" {
			open = &cmd
		}
	}
	if open == nil || open.Title != "Open System Monitor" {
		t.Fatalf("no palette command opens the monitor: %+v", open)
	}
	open.Run()
	second := held()
	q.drain()
	if toasts := s.Env.TakeToasts(); len(toasts) != 0 {
		t.Errorf("toasts while the launch runs: %+v", toasts)
	}
	second.result <- errors.New(`frostui: desktop application "org.gnome.SystemMonitor" not found or not launchable`)
	var toasts []ui.Toast
	q.until(t, "the failed launch's toast", func() bool {
		toasts = append(toasts, s.Env.TakeToasts()...)
		return len(toasts) > 0
	})
	if len(toasts) != 1 || toasts[0].Title != "Failed to launch org.gnome.SystemMonitor" || toasts[0].Type != "error" {
		t.Errorf("toasts after a launch and a failed launch = %+v", toasts)
	}
}

func TestOverviewCommands(t *testing.T) {
	f := ovBootc("")
	// The run's own fresh current record is what makes "nothing newer"
	// known; a silent no-op would not (see system_outcome_test.go).
	f.suAfter = sysRecord(sysRecCurrent2)
	s, p, q := ovStore(t, sysConfig(sysAllGroups...), false, f)
	find := func(id string) *frostui.Command {
		for _, cmd := range p.Commands() {
			if cmd.ID == id {
				return &cmd
			}
		}
		return nil
	}
	if cmd := find("update-everything"); cmd == nil || !cmd.Disabled {
		t.Errorf("update-everything with only a look for an image = %+v", cmd)
	}
	ovAddReady(s)
	if cmd := find("update-everything"); cmd == nil || cmd.Disabled {
		t.Errorf("update-everything = %+v", cmd)
	}
	s.SourcesOverride = nil
	stage := find("stage-system-image")
	if stage == nil || stage.Disabled {
		t.Fatalf("stage-system-image = %+v", stage)
	}
	if got, want := stage.Hint, "bootc image upgrade"; got != want {
		t.Errorf("stage-system-image hint = %q, want %q", got, want)
	}
	stage.Run()
	if cur := s.Env.Jobs.Current(); cur == nil || cur.Key != imageItemKey {
		t.Fatalf("the stage command queued %+v", cur)
	}
	if cmd := find("update-everything"); cmd == nil || !cmd.Disabled || cmd.Reason != "a job is running" {
		t.Errorf("update-everything while busy = %+v", cmd)
	}
	q.until(t, "the stage", func() bool { return !s.Env.Jobs.Busy() })
	// The stage found nothing newer: nothing is left to update or stage.
	if cmd := find("update-everything"); cmd == nil || !cmd.Disabled || cmd.Reason != "nothing to update" {
		t.Errorf("update-everything with nothing to do = %+v", cmd)
	}
	if cmd := find("stage-system-image"); cmd != nil {
		t.Errorf("stage-system-image without an item = %+v", cmd)
	}
	if label, tone := p.Badge(); label != "" || tone != frostui.Neutral {
		t.Errorf("Badge() = %q, %v", label, tone)
	}
}

func TestOverviewDrawsBeforeAnythingLoads(t *testing.T) {
	ovIcons(t)
	env := NewEnv(&config.Config{}, true, func(fn func()) { fn() })
	s := NewStore(env)
	tt := ui.NewTester(ovView(s.Page(navigation.Overview)), 1360, 1200)
	ovHas(t, tt, "Overview", "This computer", "Recent activity")
	// With every group on, Homebrew's source counts finding brew as a
	// check, so the hero says it checks.
	ovHas(t, tt, "Checking…")
	ovHasNot(t, tt, "Everything is up to date")
}

func TestOverviewShowsOSReleaseFailure(t *testing.T) {
	f := newSysFake()
	delete(f.files, sysOSReleasePath)
	_, p, _ := ovStore(t, sysConfig("system_page/system_info_group"), false, f)
	tt := ui.NewTester(ovView(p), 1360, 1200)
	ovHas(t, tt, "System details", "Not available", "frosty-x1")
}

// ovShell draws the page in the frostui shell as the window does, for the
// snapshots.
func ovShell(store *Store, page Page) func() {
	var sh frostui.Shell
	sh.Brand = frostui.Brand{Name: "Snow Manager", Logo: frostui.IconSVG("org.frostyard.ChairLift-symbolic")}
	return func() {
		env := store.Env
		sh.Select(navigation.Overview)
		nav := func() []frostui.NavSection {
			env.Version()
			var nav frostui.NavSection
			nav.Title = "System"
			for _, item := range navigation.VisibleItems(env.Enabled, false) {
				ni := frostui.NavItem{ID: item.Name, Title: item.Title, Icon: item.Icon}
				if item.Name == navigation.Updates {
					if n, _ := store.UpdateCount(); n > 0 {
						ni.Badge = "12"
					}
				}
				nav.Items = append(nav.Items, ni)
			}
			return []frostui.NavSection{nav}
		}
		status := func() []frostui.StatusItem {
			env.Version()
			info := store.System.Info()
			status := []frostui.StatusItem{
				{Icon: "security-high", Text: info.OSName + " " + info.Booted.Version, Progress: -1},
				{Icon: "media-playlist-shuffle", Text: info.Channel, Progress: -1},
				{Icon: "preferences-system-time", Text: info.Uptime, Progress: -1},
			}
			if info.Staged.Present {
				status = append(status, frostui.StatusItem{Icon: "system-reboot", Text: info.Staged.Version + " staged", Tone: frostui.Accent, Progress: -1})
			}
			return status
		}
		end := func() []frostui.StatusItem {
			env.Version()
			var end []frostui.StatusItem
			if cur := env.Jobs.Current(); cur != nil {
				end = append(end, frostui.StatusItem{Text: cur.Title, Progress: max(env.Jobs.BatchFraction(), 0.01)})
			}
			return append(end, frostui.StatusItem{Icon: "drive-harddisk", Text: sysinfo.FormatBytes(store.Live.Disk().Free) + " free", Progress: -1})
		}
		sh.View(frostui.Frame{
			Nav:     nav,
			Content: func() { ui.Dynamic(func() { env.Version(); page.View(nil) }) },
			RailFooter: func() {
				frostui.JobCard(env.Jobs.Jobs)
				ui.Dynamic(func() {
					env.Version()
					info := store.System.Info()
					ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
						ui.Avatar(info.Hostname, nil).Style(s.Size(32, 32))
						ui.Column().Children(func() {
							frostui.Strong(info.Hostname)
							frostui.Caption(info.Model)
						})
					})
				})
			},
			Status: status, StatusEnd: end, ConsoleData: env.Console,
		})
	}
}

func TestSnapshotOverview(t *testing.T) {
	if os.Getenv("CHAIRLIFT_SNAPSHOT_DIR") == "" {
		t.Skip("CHAIRLIFT_SNAPSHOT_DIR is not set")
	}
	// Every group is on, as in a stock Snow Linux configuration, so the
	// rail shows all six pages. Only the System domain loads.
	var every []string
	for _, item := range navigation.Items() {
		for _, g := range item.Groups {
			every = append(every, item.ConfigPage+"/"+g)
		}
	}
	build := func(t *testing.T, staged string) (*Store, *overviewPage, *sysPosts) {
		f := ovBootc(staged)
		s, p, q := ovStore(t, sysConfig(every...), false, f)
		ovFillLive(s.Live)
		ovActivity(t, s.Env)
		checked := sysFixedNow.Add(-12 * time.Minute)
		features := ovFake(SourceFeatures, checked, ovItems("feature", 2, nil)...)
		flatpak := ovFake(SourceFlatpak, checked, ovItems("app", 5, nil)...)
		brew := ovFake(SourceBrew, checked, ovItems("pkg", 2, func(it *UpdateItem) { it.Held = it.Key == "pkga" })...)
		firmware := ovFake(SourceFirmware, checked, ovItems("dev", 2, func(it *UpdateItem) { it.Confirm = true })...)
		p.sources = func() []UpdateSource {
			if staged != "" {
				return []UpdateSource{s.System.Source(), firmware}
			}
			return []UpdateSource{s.System.Source(), features, flatpak, brew, firmware}
		}
		return s, p, q
	}
	for _, dark := range []bool{true, false} {
		suffix := "-light"
		if dark {
			suffix = "-dark"
		}
		t.Run("full"+suffix, func(t *testing.T) {
			s, p, _ := build(t, "")
			tt := ui.NewTesterWith(ovShell(s, p), 1360, 1140, ui.TesterOptions{Dark: dark})
			snapshot(t, tt, "overview-full"+suffix)
		})
		t.Run("running"+suffix, func(t *testing.T) {
			s, p, q := build(t, "")
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			quick := func(title string) *frostui.Job {
				return &frostui.Job{Source: "flatpak", Key: title, Title: title, Run: func(context.Context, *frostui.Progress) error { return nil }}
			}
			s.Env.Jobs.Enqueue(quick("Updating Firefox"), quick("Updating Builder"))
			s.Env.Jobs.Enqueue(&frostui.Job{Source: "features", Key: "devtools", Title: "Updating devtools",
				Run: func(ctx context.Context, _ *frostui.Progress) error {
					select {
					case <-release:
					case <-ctx.Done():
					}
					return nil
				}})
			for i := 0; i < 7; i++ {
				s.Env.Jobs.Enqueue(quick("queued " + string(rune('a'+i))))
			}
			q.until(t, "the third job", func() bool { cur := s.Env.Jobs.Current(); return cur != nil && cur.Key == "devtools" })
			s.Env.Jobs.Current().Fraction = 0.7
			s.Env.Jobs.Current().Status = "Downloading devtools_2026.11_x86-64.raw (118 MB)"
			tt := ui.NewTesterWith(ovShell(s, p), 1440, 1000, ui.TesterOptions{Dark: dark})
			snapshot(t, tt, "overview-running"+suffix)
		})
		t.Run("done"+suffix, func(t *testing.T) {
			s, p, _ := build(t, "2026.11.08")
			tt := ui.NewTesterWith(ovShell(s, p), 1440, 1000, ui.TesterOptions{Dark: dark})
			snapshot(t, tt, "overview-done"+suffix)
		})
	}
	t.Run("narrow", func(t *testing.T) {
		s, p, _ := build(t, "")
		tt := ui.NewTesterWith(ovShell(s, p), 1024, 1300, ui.TesterOptions{Dark: true})
		snapshot(t, tt, "overview-narrow-dark")
	})
}

// TestOverviewTextFollowsTheDesktopTextSize draws the Overview at the
// usual text size and at 1.5 times it: the Overview's own sizes (the hero's
// headline, the deployments, the chart's scale, the free space, the System
// details' values) must grow with it, as the kit's text styles do
// (frostui.TextSize).
func TestOverviewTextFollowsTheDesktopTextSize(t *testing.T) {
	heights := func(scale float32) map[string]float32 {
		s, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc(""))
		ovFillLive(s.Live)
		checked := sysFixedNow.Add(-12 * time.Minute)
		p.sources = func() []UpdateSource {
			return []UpdateSource{s.System.Source(), ovFake(SourceFlatpak, checked, ovItems("app", 3, nil)...)}
		}
		tt := ui.NewTesterWith(ovView(p), 1360, 2400, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
		got := map[string]float32{}
		for _, text := range []string{"3 ready", "20261105101952", "You can go back to Snow of October 29", "100%", "288 GB free", "Website", "ThinkPad X1 Carbon Gen 12"} {
			r, ok := tt.Find(text)
			if !ok {
				t.Fatalf("scale %v: no %q in %q", scale, text, tt.Texts())
			}
			got[text] = r.H
		}
		return got
	}
	usual, large := heights(1), heights(1.5)
	for text, h := range usual {
		if ratio := large[text] / h; ratio < 1.3 {
			t.Errorf("%q is %v tall at the usual text size and %v at 1.5 times it (ratio %.2f): it does not follow the text size",
				text, h, large[text], ratio)
		}
	}
}

func TestOverviewHeroShowsTheSnowflake(t *testing.T) {
	bmp := overviewSnowflake()
	if bmp == nil {
		t.Fatal("the embedded snowflake does not decode")
	}
	if w, h := ui.ImageSize(bmp); w != 256 || h != 256 {
		t.Errorf("snowflake is %vx%v, want 256x256", w, h)
	}
	ovIcons(t)
	env := NewEnv(&config.Config{}, true, func(fn func()) { fn() })
	s := NewStore(env)
	tt := ui.NewTester(ovView(s.Page(navigation.Overview)), 1360, 1200)
	if _, ok := tt.Find("Snowflake"); !ok {
		t.Errorf("the hero does not draw the snowflake: %q", tt.Texts())
	}
}

// ovFail, ovChecking and ovNever make sources in the states of a check.
func ovFail(id SourceID, at time.Time) *ovSource {
	src := ovFake(id, at)
	src.st.Err = "offline"
	return src
}

func ovChecking(id SourceID, at time.Time) *ovSource {
	src := ovFake(id, at)
	src.st.Checking = true
	return src
}

func TestOverviewNeverClaimsCurrentWithoutCompleteChecks(t *testing.T) {
	at := sysFixedNow.Add(-12 * time.Minute)
	cases := []struct {
		name    string
		sources []UpdateSource
		hero    string // the hero's headline
		note    string // the Updates figure's note
		tone    frostui.Tone
		current bool // "Everything is up to date" and "up to date" may show
	}{
		{"all success", []UpdateSource{ovFake(SourceFlatpak, at), ovFake(SourceBrew, at)}, "Everything is up to date", "up to date", frostui.Success, true},
		{"mixed checked and never checked", []UpdateSource{ovFake(SourceFlatpak, at), ovFake(SourceBrew, time.Time{})},
			"Could not check brew", "could not check", frostui.Warning, false},
		{"all failed", []UpdateSource{ovFail(SourceFlatpak, at), ovFail(SourceBrew, time.Time{})},
			"Could not check flatpak, brew", "could not check", frostui.Warning, false},
		{"partial failure", []UpdateSource{ovFake(SourceFlatpak, at), ovFail(SourceBrew, at)},
			"Could not check brew", "could not check", frostui.Warning, false},
		{"checking", []UpdateSource{ovFake(SourceFlatpak, at), ovChecking(SourceBrew, at)},
			"Checking…", "checking…", frostui.Neutral, false},
		{"no sources", nil, "No update source applies to this computer", "no update sources", frostui.Neutral, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, newSysFake())
			p.sources = func() []UpdateSource { return c.sources }
			var fig frostui.Figure
			for _, f := range p.figures(tallyUpdates(c.sources)) {
				if f.Label == "Updates" {
					fig = f
				}
			}
			if fig.Note != c.note || fig.Tone != c.tone || fig.Value != "0" {
				t.Errorf("figure = %q %q tone %v, want 0 %q tone %v", fig.Value, fig.Note, fig.Tone, c.note, c.tone)
			}
			tt := ui.NewTester(ovView(p), 1360, 1500)
			ovHas(t, tt, c.hero, c.note)
			if !c.current {
				ovHasNot(t, tt, "Everything is up to date", "up to date")
			}
		})
	}
}

func TestOverviewTallyKeepsOldestCompletedCheck(t *testing.T) {
	old, recent := sysFixedNow.Add(-3*time.Hour), sysFixedNow.Add(-time.Minute)
	got := tallyUpdates([]UpdateSource{ovFake(SourceFlatpak, recent), ovFake(SourceBrew, old), ovFake(SourceFirmware, time.Time{})})
	if !got.facts.checkedAt.Equal(old) || !slices.Equal(got.facts.unanswered, []string{"firmware"}) {
		t.Errorf("tally = %+v", got)
	}
	// A source that does not apply is neither unchecked nor counted.
	off := ovFake(SourceFirmware, time.Time{})
	off.st.Available = false
	if got := tallyUpdates([]UpdateSource{ovFake(SourceFlatpak, recent), off}); got.facts.sources != 1 || len(got.facts.unanswered) != 0 {
		t.Errorf("tally with an unavailable source = %+v", got)
	}
}

func TestOverviewPositiveCountsKeepTheirNoteWhenUnchecked(t *testing.T) {
	_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, newSysFake())
	srcs := []UpdateSource{ovFake(SourceFlatpak, sysFixedNow, ovItems("app", 2, nil)...), ovFake(SourceBrew, time.Time{})}
	for _, f := range p.figures(tallyUpdates(srcs)) {
		if f.Label == "Updates" && (f.Note != "across 1 source" || f.Tone != frostui.Accent || f.Value != "2") {
			t.Errorf("figure = %+v", f)
		}
	}
}

// Focus alone is not enough: MyGo can move focus to a replacement button
// at the old position. The element ID must survive each real sampler post.
func TestOverviewSamplesKeepFocusedButton(t *testing.T) {
	s, p, posts := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc(""))
	p.sources = func() []UpdateSource { return []UpdateSource{ovFake(SourceFlatpak, sysFixedNow)} }
	live := s.Live
	live.history = true
	fake := &liveFake{disk: liveDisk}
	live.next = fake.next
	sampler := live.sampler()
	var last sysinfo.Disk
	postSample := func() {
		t.Helper()
		sampler.sample(true, &last)
		posts.drain()
	}
	postSample()
	tt := ui.NewTester(ovShell(s, p), 1360, 1500)
	t.Cleanup(tt.Close)
	if err := tt.Focus("Check now"); err != nil {
		t.Fatal(err)
	}
	id := p.checkNow.ID()
	if id == 0 {
		t.Fatal("Check now has no mounted element ID")
	}
	const chart = "Processor and memory over the last minute"
	bounds, ok := tt.Find(chart)
	if !ok || bounds.W <= 0 || bounds.H <= 0 {
		t.Fatalf("live chart is not visible: %+v", bounds)
	}
	chartRect := image.Rect(int(bounds.X), int(bounds.Y), int(bounds.X+bounds.W), int(bounds.Y+bounds.H))
	chartPixels := func() []byte {
		crop := image.NewRGBA(chartRect)
		draw.Draw(crop, chartRect, tt.Image(), chartRect.Min, draw.Src)
		return crop.Pix
	}
	before := chartPixels()
	for i := range 3 {
		if i == 1 {
			fake.setDisk(sysinfo.Disk{Path: liveDisk.Path, Free: 250_000_000_000, Total: liveDisk.Total})
		}
		postSample()
		tt.Frame()
		if got := p.checkNow.ID(); got != id {
			t.Fatalf("sample %d replaced Check now (element ID %d -> %d)", i+2, id, got)
		}
		if control, ok := tt.AccessByRole(ui.RoleButton, "Check now"); !ok || !control.Focused {
			t.Fatalf("sample %d moved accessible focus away from Check now", i+2)
		}
	}
	if bytes.Equal(before, chartPixels()) {
		t.Error("live chart did not repaint with new sample history")
	}
	ovHas(t, tt, "CPU 4%", "Memory 25%", "250 GB free", "262 GB used of 512 GB")
	if !tt.HasExactText("250 GB") {
		t.Error("free-space figure did not update")
	}
}

func TestOverviewFiguresKeepFocusWhenDiskChanges(t *testing.T) {
	ovIcons(t)
	q := frostuitest.NewLoop()
	env := NewEnv(sysConfig("updates_page/bootc_updates_group", "maintenance_page/maintenance_cleanup_group"), false, q.Post)
	store := NewStore(env)
	p := store.Page(navigation.Overview).(*overviewPage)
	publish := store.Live.sampler().publish
	tt := ui.NewTester(func() { p.figuresStrip(updateTally{}) }, 800, 160)
	t.Cleanup(tt.Close)

	focus := func(label string) {
		t.Helper()
		if err := tt.Focus(label); err != nil {
			t.Fatal(err)
		}
	}
	stillFocused := func(label string) {
		t.Helper()
		a, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok || !a.Focused {
			t.Fatalf("%q lost accessible focus", label)
		}
	}
	changeDisk := func(free uint64) {
		t.Helper()
		d := liveDisk
		d.Free = free
		publish(sysinfo.Sample{Disk: d})
		if n := q.Flush(); n != 1 {
			t.Fatalf("changed disk sample posted %d times, want 1", n)
		}
		tt.Frame()
	}
	unchangedElements := func(since int) {
		t.Helper()
		for _, r := range tt.Remakes()[since:] {
			if r.Remade() {
				t.Fatalf("a shown disk change replaced figure elements: %+v", r)
			}
		}
	}

	focus("Updates: 0")
	changeDisk(288_000_000_000) // Add the disk cell to the existing strip.
	stillFocused("Updates: 0")
	since := len(tt.Remakes())
	changeDisk(250_000_000_000)
	stillFocused("Updates: 0")
	unchangedElements(since) // A replacement can retain focus but change identity.

	focus("Free space: 250 GB")
	since = len(tt.Remakes())
	changeDisk(200_000_000_000)
	stillFocused("Free space: 200 GB")
	unchangedElements(since)
	if !tt.HasExactText("200 GB") {
		t.Error("disk figure text did not update")
	}
}

// An explicit review opens the existing banners even after dismissal, and
// scrolls to them when other sources put Homebrew below the fold.
func TestOverviewReviewRevealsBrewTrustBanner(t *testing.T) {
	for _, hero := range []bool{true, false} {
		t.Run(strconv.FormatBool(hero), func(t *testing.T) {
			f := newFakeBrew()
			f.outdated = nil
			h := startBrew(t, f, groupBrewUpdates, groupBrewTrust)
			h.env.Config.SystemPage = config.PageConfig{"bootc_status_group": {Enabled: hero}}
			h.b.updates.dismissed[f.taps[0].Name] = true
			store := NewStore(h.env)
			store.Brew = h.b
			store.SourcesOverride = func() []UpdateSource { return []UpdateSource{h.b.Source()} }
			selected := ui.NewSignal(navigation.Overview)
			h.env.SetNavigate(func(page string) { selected.Set(page) })
			tt := ui.NewTester(func() {
				ui.ScrollView().Style(s.Height(470), s.Width(s.Fill)).Children(func() {
					ui.DynamicOn(selected.Get, func(page string) {
						if page == navigation.Updates {
							ui.Box().Style(s.Height(900), s.Shrink(0)) // other sources
						}
						store.Page(page).View(nil)
					})
				})
			}, 1200, 500)
			if err := tt.Click("Review Homebrew taps"); err != nil {
				t.Fatal(err)
			}
			if selected.Peek() != navigation.Updates {
				t.Fatalf("review opened %q", selected.Peek())
			}
			banner, ok := tt.AccessByRole(ui.RoleButton, "Trust bbrew")
			if !ok || banner.Offscreen || banner.Bounds.Empty() || banner.Bounds != banner.UnclippedBounds {
				t.Fatalf("Trust bbrew not fully visible after review: %+v", banner)
			}
			if h.b.updates.revealTaps || h.env.Dialogs.Showing() {
				t.Fatal("review left a pending scroll or opened a confirmation")
			}
		})
	}
}

func TestOverviewWrapsJobProgress(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width float32
	}{{name: "stacked", width: 1040}, {name: "wide", width: 1360}} {
		t.Run(tc.name, func(t *testing.T) {
			store, page, post := ovStore(t, sysConfig("system_page/bootc_status_group"), false, ovBootc(""))
			const message = "Preparing to check for a system update. The existing system stays available during this check."
			messages := make(chan string, 1)
			done := make(chan struct{})
			t.Cleanup(func() { close(done) })
			job := &frostui.Job{Title: "Checking for updates", Status: "Preparing", Run: func(_ context.Context, progress *frostui.Progress) error {
				select {
				case msg := <-messages:
					progress.Set(-1, msg)
					<-done
				case <-done:
				}
				return nil
			}}
			store.Env.Jobs.Enqueue(job)
			tt := ui.NewTester(ovView(page), tc.width, 750)
			t.Cleanup(tt.Close)
			tt.SetPreferences(ui.Preferences{TextScale: 2})
			tt.Frame()
			short, ok := tt.Find("Preparing")
			if !ok {
				t.Fatal("initial progress line missing")
			}
			messages <- message
			post.until(t, "long progress text", func() bool { return job.Status == message })
			tt.Frame()
			long, ok := tt.Find(message)
			if !ok || long.H <= short.H || long.X < 0 || long.X+long.W > tc.width || long.Y+long.H > 750 {
				t.Errorf("progress = %+v, want all of a multiline message visible (short line height %v)", long, short.H)
			}
		})
	}
}
