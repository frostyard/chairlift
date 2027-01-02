package views

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/fwupd"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

// The helpers of updates_test.go and firmware_test.go start with "upd" and
// "fw" so that they cannot clash with other test files of the package.
// Their posts run on a frostuitest.Loop, the test's UI thread.

// updEnv returns an Env whose updates_page enables groups, with an
// in-memory activity log, and the queue its posts go to.
func updEnv(t *testing.T, dryRun bool, groups ...string) (*Env, *frostuitest.Loop) {
	t.Helper()
	pc := config.PageConfig{}
	for _, g := range groups {
		pc[g] = config.GroupConfig{Enabled: true}
	}
	q := frostuitest.NewLoop()
	env := NewEnv(&config.Config{UpdatesPage: pc}, dryRun, q.Post)
	env.Activity, _ = activity.Open("", dryRun)
	return env, q
}

// updFake is an update source with fixed items. Its jobs end at once,
// unless hold has a channel for the item, and drop their item when they
// work, as the real sources do.
type updFake struct {
	env                *Env
	id                 SourceID
	title, icon, blurb string
	status             SourceStatus
	items              []UpdateItem
	hold               map[string]chan struct{}
	fail               map[string]error
	banner             string

	refreshed int
	asked     []string
}

func (s *updFake) ID() SourceID  { return s.id }
func (s *updFake) Title() string { return s.title }
func (s *updFake) Icon() string  { return s.icon }
func (s *updFake) Blurb() string { return s.blurb }
func (s *updFake) Status() SourceStatus {
	st := s.status
	st.Available = true
	return st
}
func (s *updFake) Items() []UpdateItem { return s.items }
func (s *updFake) Refresh()            { s.refreshed++ }

func (s *updFake) Jobs(keys ...string) []*frostui.Job {
	var out []*frostui.Job
	for _, it := range s.items {
		if len(keys) == 0 && (it.Held || it.Confirm) {
			continue
		}
		if len(keys) > 0 && !slices.Contains(keys, it.Key) {
			continue
		}
		out = append(out, s.job(it))
	}
	return out
}

func (s *updFake) job(it UpdateItem) *frostui.Job {
	key, block, err := it.Key, s.hold[it.Key], s.fail[it.Key]
	return &frostui.Job{
		Title: "Updating " + it.Title, Source: string(s.id), Key: it.jobKey(),
		Run: func(ctx context.Context, _ *frostui.Progress) error {
			if block != nil {
				select {
				case <-block:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return err
		},
		Done: func(err error) {
			if err == nil {
				s.items = slices.DeleteFunc(slices.Clone(s.items), func(it UpdateItem) bool { return it.Key == key })
			}
		},
	}
}

func (s *updFake) Update(key string) {
	s.asked = append(s.asked, key)
	s.env.Jobs.Enqueue(s.Jobs(key)...)
}

func (s *updFake) Extra() {
	if s.banner != "" {
		frostui.Banner(frostui.Warning, "changes-prevent", s.banner, "Trust bluefin-cli", nil, func() {})
	}
}

// updFakes returns the four sources other files own, with the mockup's
// items, checked five minutes ago.
func updFakes(env *Env) (image, features, flat, brew *updFake) {
	checked := time.Now().Add(-5 * time.Minute)
	image = &updFake{env: env, id: SourceImage, title: "System image", icon: "drive-harddisk-system",
		blurb:  "Downloaded and staged with bootc. It applies on restart; this version stays as the rollback.",
		status: SourceStatus{CheckedAt: checked},
		items:  []UpdateItem{{Key: "snow", Title: "Snow Linux", Detail: "ghcr.io/frostyard/snow:stable", From: "2026.11.05", To: "2026.11.08", Action: "Stage"}}}
	features = &updFake{env: env, id: SourceFeatures, title: "Features", icon: "application-x-addon",
		blurb:  "System extensions, updated with updex and merged without a restart.",
		status: SourceStatus{CheckedAt: checked},
		items: []UpdateItem{
			{Key: "docker", Title: "docker", Detail: "Docker Engine", From: "28.5.1", To: "28.5.2", Action: "Update"},
			{Key: "devtools", Title: "devtools", Detail: "Developer tools", From: "2026.10", To: "2026.11", Action: "Update"},
		}}
	flat = &updFake{env: env, id: SourceFlatpak, title: "Flatpak", icon: "package-x-generic",
		blurb:  "Apps and runtimes from Flathub, for you and for everyone on this computer.",
		status: SourceStatus{CheckedAt: checked},
		items: []UpdateItem{
			{Key: "firefox", Title: "Firefox", Detail: "org.mozilla.firefox", From: "144.0", To: "144.0.2", Action: "Update"},
			{Key: "bazaar", Title: "Bazaar", Detail: "io.github.kolunmi.Bazaar", From: "0.6.1", To: "0.6.3", Action: "Update"},
			{Key: "platform", Title: "GNOME Platform", Detail: "org.gnome.Platform//49", From: "49.1", To: "49.2", Action: "Update"},
		}}
	brew = &updFake{env: env, id: SourceBrew, title: "Homebrew", icon: "utilities-terminal",
		blurb:  "Formulae and casks in /home/linuxbrew. Pinned formulae are left alone.",
		status: SourceStatus{CheckedAt: checked},
		banner: "Homebrew skips bluefin-cli because ublue-os/tap is not trusted.",
		items: []UpdateItem{
			{Key: "neovim", Title: "neovim", Detail: "homebrew/core", From: "0.11.4", To: "0.11.5", Action: "Update"},
			{Key: "gh", Title: "gh", Detail: "homebrew/core", From: "2.82.0", To: "2.83.1", Action: "Update"},
			{Key: "ripgrep", Title: "ripgrep", Detail: "homebrew/core", From: "14.1.1", To: "15.0.0", Action: "Update"},
			{Key: "starship", Title: "starship", Detail: "homebrew/core", From: "1.23.0", To: "1.24.0", Action: "Update"},
			{Key: "bluefin-cli", Title: "bluefin-cli", Detail: "ublue-os/tap", From: "0.4.1", To: "0.5.0", Action: "Update", Held: true, HeldWhy: "Untrusted tap"},
		}}
	for i := range flat.items {
		flat.items[i].JobKey = fpKey(true, flat.items[i].Key, "stable")
	}
	for i := range brew.items {
		brew.items[i].JobKey = brewUpgradeKeyPrefix + brew.items[i].Key
	}
	return image, features, flat, brew
}

// updSetup returns a page over the four fakes and a real firmware source
// over fake fwupd functions, loaded.
func updSetup(t *testing.T) (env *Env, q *frostuitest.Loop, p *updatesPage, srcs []UpdateSource, fakes []*updFake, fw *Firmware, ff *fwFake) {
	t.Helper()
	env, q = updEnv(t, false, "firmware_updates_group")
	image, features, flat, brew := updFakes(env)
	fw, ff = fwLoaded(t, env, q, fwDbx, fwDock, fwEC)
	srcs = []UpdateSource{image, features, flat, brew, fw.Source()}
	p = newUpdatesPage(env, func() []UpdateSource { return srcs })
	return env, q, p, srcs, []*updFake{image, features, flat, brew}, fw, ff
}

func updIcons(t *testing.T) {
	t.Helper()
	t.Setenv("FROSTUI_ICON_THEME", "Adwaita")
	frostui.SetIcons(frostui.NewIcons(nil))
}

// updKeys lists jobs as "source/key".
func updKeys(jobs []*frostui.Job) []string {
	out := make([]string, len(jobs))
	for i, j := range jobs {
		out[i] = j.Source + "/" + j.Key
	}
	return out
}

func updSteps(p *updatesPage, srcs []UpdateSource) map[string]frostui.StepState {
	out := map[string]frostui.StepState{}
	for _, src := range srcs {
		st, _, _ := p.stage(src, time.Now())
		for _, s := range st.Steps {
			out[s.Title] = s.State
		}
	}
	return out
}

func TestUpdateEverythingQueuesDefaultJobsInSourceOrder(t *testing.T) {
	env, q, p, _, fakes, _, ff := updSetup(t)
	release := make(chan struct{})
	fakes[0].hold = map[string]chan struct{}{"snow": release}
	p.updateEverything()
	want := []string{"image/snow", "features/docker", "features/devtools", "flatpak/flatpak:user:firefox", "flatpak/flatpak:user:bazaar",
		"flatpak/flatpak:user:platform", "brew/upgrade:neovim", "brew/upgrade:gh", "brew/upgrade:ripgrep", "brew/upgrade:starship"}
	if got := updKeys(env.Jobs.BatchJobs()); !slices.Equal(got, want) {
		t.Errorf("queued %v\nwant  %v", got, want)
	}
	// While it runs, a second click queues nothing.
	p.updateEverything()
	if _, total := env.Jobs.Batch(); total != len(want) {
		t.Errorf("a second Update everything queued more: %d jobs", total)
	}
	if toasts := env.TakeToasts(); len(toasts) != 1 || toasts[0].Title != "Wait for the running job to finish" {
		t.Errorf("toasts = %+v", toasts)
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	if len(ff.installs()) != 0 {
		t.Errorf("Update everything installed firmware: %v", ff.installs())
	}
	if items := fakes[3].Items(); len(items) != 1 || items[0].Key != "bluefin-cli" {
		t.Errorf("Homebrew left %v, want only the held bluefin-cli", items)
	}
	// Nothing default is left: firmware and the held formula stay.
	p.updateEverything()
	if toasts := env.TakeToasts(); len(toasts) != 1 || toasts[0].Title != "Nothing to update" {
		t.Errorf("toasts = %+v", toasts)
	}
}

// frostui names a Pipeline "Pipeline"; ChairLift's run keeps its own name
// for screen readers.
func TestUpdatesPipelineIsNamedForScreenReaders(t *testing.T) {
	env, _, p, _, _, _, _ := updSetup(t)
	tt := ui.NewTester(pageView(env, p), 1128, 3000)
	if _, ok := tt.AccessByRole(ui.RoleList, "Update run"); !ok {
		t.Errorf("no list named Update run on the page: %q", tt.Texts())
	}
}

func TestUpdatesPipelineFollowsTheJobs(t *testing.T) {
	env, q, p, srcs, fakes, _, _ := updSetup(t)
	flat := fakes[2]
	release := make(chan struct{})
	flat.hold = map[string]chan struct{}{"firefox": release}
	p.track(srcs) // the view tracks each time it is made, from the start
	p.updateEverything()
	q.RunUntil(t, func() bool {
		cur := env.Jobs.Current()
		return cur != nil && cur.Key == fpKey(true, "firefox", "stable")
	})
	p.track(srcs)
	want := map[string]frostui.StepState{
		"Snow Linux": frostui.StepDone, "docker": frostui.StepDone, "devtools": frostui.StepDone,
		"Firefox": frostui.StepRunning, "Bazaar": frostui.StepQueued, "neovim": frostui.StepQueued,
		"bluefin-cli": frostui.StepHeld, "UEFI dbx": frostui.StepHeld, "Thunderbolt 4 Dock": frostui.StepHeld,
		"Embedded Controller": frostui.StepHeld,
	}
	got := updSteps(p, srcs)
	for title, state := range want {
		if got[title] != state {
			t.Errorf("step %s = %v, want %v", title, got[title], state)
		}
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	p.track(srcs)
	// The sources dropped what they updated; the run still shows it.
	got = updSteps(p, srcs)
	for _, title := range []string{"Snow Linux", "Firefox", "GNOME Platform", "starship"} {
		if got[title] != frostui.StepDone {
			t.Errorf("after the run, step %s = %v, want done", title, got[title])
		}
	}
	if got["bluefin-cli"] != frostui.StepHeld {
		t.Errorf("held step = %v", got["bluefin-cli"])
	}
	if s := frostui.RunSummary(p.run); s != "10 done" {
		t.Errorf("summary = %q", s)
	}
	// Check now forgets the run.
	p.checkNow()
	p.track(srcs)
	if _, ok := updSteps(p, srcs)["Firefox"]; ok {
		t.Error("Check now kept the finished run's steps")
	}
	for _, f := range fakes {
		if f.refreshed != 1 {
			t.Errorf("%s refreshed %d times", f.id, f.refreshed)
		}
	}
}

func TestUpdatesPipelineShowsAFailure(t *testing.T) {
	env, q, p, srcs, fakes, _, _ := updSetup(t)
	fakes[1].fail = map[string]error{"docker": errors.New("signature mismatch")}
	p.track(srcs)
	p.updateEverything()
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	p.track(srcs)
	steps := updSteps(p, srcs)
	if steps["docker"] != frostui.StepFailed || steps["devtools"] != frostui.StepDone {
		t.Errorf("docker = %v, devtools = %v", steps["docker"], steps["devtools"])
	}
	if s := frostui.RunSummary(p.run); s != "9 done · 1 failed" {
		t.Errorf("summary = %q", s)
	}
	// Another page's job is not part of the Updates page's run.
	release := make(chan struct{})
	env.Jobs.Enqueue(&frostui.Job{Title: "Cleaning up", Source: "maintenance", Key: "cleanup",
		Run: func(context.Context, *frostui.Progress) error { <-release; return nil }})
	p.track(srcs)
	if len(p.run) != 0 {
		t.Errorf("the run kept another page's job: %v", updKeys(p.run))
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
}

func TestUpdatesRetainsFinishedBatchUntilANewOneEvenOffPage(t *testing.T) {
	env, q := updEnv(t, false)
	features := &updFake{
		env: env, id: SourceFeatures, title: "Features", status: SourceStatus{CheckedAt: env.Now()},
		items: []UpdateItem{{Key: "feature", Title: "Feature", Action: "Update"}},
	}
	p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{features} })
	p.updateEverything()
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	features.status.Err = "The next check failed"
	// No render took place while the batch ran. Retirement removed its item,
	// not the result of the run.
	tt := ui.NewTester(pageView(env, p), 1040, 720)
	t.Cleanup(tt.Close)
	ovHas(t, tt, "Last run: 1 done", features.status.Err)

	// The switch starts and ends before another Updates frame. A lost reply
	// on a switch must not show an update failure or keep the older summary.
	env.Jobs.Enqueue(&frostui.Job{
		Source: string(SourceFeatures), Key: featureToggleKey + "feature",
		Run: func(context.Context, *frostui.Progress) error { return errors.New("reply lost") },
	})
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	ovHasNot(t, tt, "Last run:", "Update run", "Job 1 of 1")
}

func TestUpdatesUsesReportedPercentageWhenKnown(t *testing.T) {
	env, q, p, _, _, _, _ := updSetup(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release); q.RunUntil(t, func() bool { return !env.Jobs.Busy() }) })
	env.Jobs.Enqueue(&frostui.Job{
		Source: string(SourceFlatpak), Key: fpKey(true, "firefox", "stable"),
		Run: func(_ context.Context, p *frostui.Progress) error {
			p.Set(0.5, "Updating Firefox")
			<-release
			return nil
		},
	})
	q.RunUntil(t, func() bool { return env.Jobs.Current().Status != "" })
	tt := ui.NewTester(pageView(env, p), 1040, 720)
	t.Cleanup(tt.Close)
	ovHas(t, tt, "Job 1 of 1", "50%")
	bar, ok := tt.AccessByRole(ui.RoleProgress, "Update run progress")
	if !ok || bar.Now != 0.5 {
		t.Errorf("want measured progress of 50%%, got %+v", bar)
	}
}

func TestUpdatesWords(t *testing.T) {
	for action, want := range map[string][2]string{
		"Update": {"Updating", "Updated"}, "Stage": {"Updating", "Ready"}, "Install…": {"Installing", "Installed"},
		"Restart required": {"Updating", "Restart required"},
	} {
		if got := [2]string{updatesDoing(action), updatesDone(action)}; got != want {
			t.Errorf("%q: %v, want %v", action, got, want)
		}
	}
}

func TestUpdatesMergeKeepsPlaces(t *testing.T) {
	a, b, c, d := UpdateItem{Key: "a"}, UpdateItem{Key: "b", Title: "old"}, UpdateItem{Key: "c"}, UpdateItem{Key: "d"}
	b2 := UpdateItem{Key: "b", Title: "new"}
	got := updatesMerge([]UpdateItem{a, b, c}, []UpdateItem{d, b2}, func(it UpdateItem) bool { return it.Key == "a" })
	keys := []string{}
	for _, it := range got {
		keys = append(keys, it.Key+it.Title)
	}
	// a stays (the run updated it), b is replaced in place, c left, d is new.
	if want := []string{"a", "bnew", "d"}; !slices.Equal(keys, want) {
		t.Errorf("merge = %v, want %v", keys, want)
	}
}

func TestUpdatesRowsAndButtons(t *testing.T) {
	updIcons(t)
	env, q, p, _, fakes, _, _ := updSetup(t)
	brew := fakes[3]
	release := make(chan struct{})
	brew.hold = map[string]chan struct{}{"gh": release}
	tt := ui.NewTester(pageView(env, p), 1128, 3000)
	for _, want := range []string{"Updates", "Update run", "System image", "Snow Linux", "2026.11.05", "2026.11.08",
		"Firefox", "bluefin-cli", "Thunderbolt 4 Dock", "Needs attention: lid-is-closed", brew.banner} {
		if !tt.HasText(want) {
			t.Errorf("missing %q", want)
		}
	}
	if b, ok := tt.AccessByRole(ui.RoleButton, "Update bluefin-cli"); !ok || !b.Disabled {
		t.Errorf("held row button = %+v, %v; want disabled", b, ok)
	}
	if b, ok := tt.AccessByRole(ui.RoleButton, "Install Embedded Controller"); !ok || !b.Disabled {
		t.Errorf("blocked firmware button = %+v, %v; want disabled", b, ok)
	}
	if err := tt.Click("Update gh"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(brew.asked, []string{"gh"}) {
		t.Errorf("asked = %v", brew.asked)
	}
	q.Flush()
	tt.Frame()
	if !tt.HasText("Updating") {
		t.Errorf("the running row shows no progress: %q", tt.Texts())
	}
	if b, ok := tt.AccessByRole(ui.RoleButton, "Update everything"); !ok || !b.Disabled {
		t.Errorf("Update everything while busy = %+v, %v; want disabled", b, ok)
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if !tt.HasText("Updated") {
		t.Errorf("the updated row shows no Updated pill: %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Update gh"); ok {
		t.Error("the updated row still offers Update")
	}
}

func TestUpdatesEmptyFirmwareCheckDoesNotClaimUpToDate(t *testing.T) {
	updIcons(t)
	env, q := updEnv(t, false, "firmware_updates_group")
	fw, _ := fwLoaded(t, env, q)
	// Render all five stages, with other sources' updates keeping the run visible.
	image, features, flat, brew := updFakes(env)
	p := newUpdatesPage(env, func() []UpdateSource {
		return []UpdateSource{image, features, flat, brew, fw.Source()}
	})
	tt := ui.NewTester(pageView(env, p), 1128, 3000)
	tt.Frame()
	texts := tt.Texts()
	if run, card := slices.Index(texts, "None found"), slices.Index(texts, "No firmware updates found"); run < 0 || card <= run {
		t.Errorf("want short firmware text in the run and full text on the card: %q", texts)
	}
	if tt.HasText("Up to date") || tt.HasText("Firmware is up to date") {
		t.Errorf("empty firmware check must not claim devices are up to date: %q", texts)
	}
}

func TestUpdatesFirmwareRowAsksFirst(t *testing.T) {
	updIcons(t)
	env, q, p, _, _, _, ff := updSetup(t)
	ff.setReport(fwupd.InstallReport{Result: fwupd.InstallFlashed, Updates: []fwupd.Update{fwDbx, fwEC}})
	tt := ui.NewTester(pageView(env, p), 1128, 3000)
	if err := tt.Click("Install Thunderbolt 4 Dock"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Install firmware for Thunderbolt 4 Dock?") || env.Jobs.Busy() {
		t.Fatalf("no confirmation before the install: busy %v, %q", env.Jobs.Busy(), tt.Texts())
	}
	if err := tt.Click("Install"); err != nil {
		t.Fatal(err)
	}
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if got := ff.installs(); !slices.Equal(got, []string{fwDock.DeviceID}) {
		t.Errorf("installs = %v", got)
	}
	if !tt.HasText("Installed") {
		t.Errorf("the installed row shows no Installed pill: %q", tt.Texts())
	}
}

func TestUpdatesCheckNow(t *testing.T) {
	updIcons(t)
	env, q, p, _, fakes, _, ff := updSetup(t)
	tt := ui.NewTester(pageView(env, p), 1128, 3000)
	const help = "Checks for app, feature and firmware updates and reads the last system image result. It does not download updates."
	if b, ok := tt.AccessByRole(ui.RoleButton, "Check now"); !ok || b.Description != help {
		t.Errorf("idle Check now description = %q (found=%v), want %q", b.Description, ok, help)
	}
	calls := ff.listCount()
	if err := tt.Click("Check now"); err != nil {
		t.Fatal(err)
	}
	for _, f := range fakes {
		if f.refreshed != 1 {
			t.Errorf("%s refreshed %d times", f.id, f.refreshed)
		}
	}
	q.RunUntil(t, func() bool { return ff.listCount() == calls+1 })
	q.RunUntil(t, func() bool { return !p.sources()[4].Status().Checking })
	// While a source checks, Check now is busy.
	fakes[2].status.Checking = true
	env.Changed()
	tt.Frame()
	if b, ok := tt.AccessByRole(ui.RoleButton, "Check now"); !ok || !b.Busy {
		t.Errorf("Check now while checking = %+v, %v; want busy", b, ok)
	} else if want := "A check is running. " + help; b.Description != want {
		t.Errorf("busy Check now description = %q, want %q", b.Description, want)
	}
	if !tt.HasText("Checking for updates…") {
		t.Errorf("the checking source says nothing: %q", tt.Texts())
	}
}

// checkingSource starts a check synchronously; the test posts its result
// later, just as the real sources do.
type checkingSource struct{ *updFake }

func (s checkingSource) Refresh() {
	s.updFake.Refresh()
	s.status.Checking = true
}

func TestUpdatesCheckAnnouncesStartAndFinishedHeader(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "success"
		if failed {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			updIcons(t)
			env, q := updEnv(t, false)
			env.Now = func() time.Time { return time.Date(2026, 12, 24, 13, 30, 0, 0, time.Local) }
			a := checkingSource{&updFake{id: SourceFeatures, title: "Features"}}
			b := checkingSource{&updFake{id: SourceFlatpak, title: "Flatpak"}}
			p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{a, b} })
			view := pageView(env, p)
			visible := ui.NewSignal(true)
			tt := ui.NewTester(func() {
				env.SetAnnouncer(ui.Current().Announce)
				ui.Show(visible, view)
			}, 1128, 800)
			tt.UseScreenReader()
			// Startup and unrelated redraws are not a requested check.
			env.Changed()
			tt.Frame()
			wantViewAnnouncements(t, tt)
			if err := tt.Click("Check now"); err != nil {
				t.Fatal(err)
			}
			wantViewAnnouncements(t, tt, "Checking for updates…")
			finish := func(s checkingSource) {
				env.Post(func() {
					s.status.Checking = false
					if failed {
						s.status.Err = "a backend error that should not be read aloud"
					} else {
						s.status.CheckedAt = env.Now()
					}
				})
				q.RunUntil(t, func() bool { return !s.status.Checking })
				tt.Frame()
			}
			finish(a)
			wantViewAnnouncements(t, tt)
			// Leaving Updates before the last result must not silence it.
			visible.Set(false)
			tt.Frame()
			finish(b)
			want := "Everything is up to date · checked today at 13:30"
			if failed {
				want = "Could not check Features, Flatpak"
			}
			wantViewAnnouncements(t, tt, want)
			visible.Set(true)
			tt.Frame()
			if !tt.HasText(want) {
				t.Fatalf("finished header does not show %q: %q", want, tt.Texts())
			}
			env.Changed()
			tt.Frame()
			wantViewAnnouncements(t, tt)
		})
	}
}

func TestUpdateCheckScopesBothAnnounceWhenTheyOverlap(t *testing.T) {
	env, _ := updEnv(t, false)
	env.Now = func() time.Time { return time.Date(2026, 12, 24, 13, 30, 0, 0, time.Local) }
	var said []string
	env.SetAnnouncer(func(text string) { said = append(said, text) })
	features := checkingSource{&updFake{id: SourceFeatures, title: "Features"}}
	flatpak := checkingSource{&updFake{id: SourceFlatpak, title: "Flatpak"}}
	env.checkUpdates(func() []UpdateSource { return []UpdateSource{features, flatpak} })
	// Features finishes first. The user retries it while Flatpak still
	// checks; the retry must not replace the pending all-source result.
	features.status.Checking = false
	env.Changed()
	env.startUpdateCheck(updateCheck{
		id:      SourceFeatures,
		start:   "Checking features for updates…",
		sources: func() []UpdateSource { return []UpdateSource{features} },
		result:  func([]UpdateSource) string { return "2 waiting · checked today at 13:30" },
	})
	features.status = SourceStatus{CheckedAt: env.Now()}
	env.Changed()
	flatpak.status = SourceStatus{CheckedAt: env.Now()}
	env.Changed()
	env.Changed()
	want := []string{"Checking for updates…", "Checking features for updates…",
		"2 waiting · checked today at 13:30", "Everything is up to date · checked today at 13:30"}
	if !slices.Equal(said, want) {
		t.Errorf("announcements = %q, want %q", said, want)
	}
}

func wantViewAnnouncements(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	if got := tt.Announcements(); !slices.Equal(got, want) {
		t.Errorf("announcements = %q, want %q", got, want)
	}
}

func TestUpdatesBadge(t *testing.T) {
	env, _, p, _, fakes, _, _ := updSetup(t)
	// 1 + 2 + 3 + 5 + 3 firmware devices, held ones included.
	if text, tone := p.Badge(); text != "14" || tone != frostui.Accent {
		t.Errorf("Badge = %q %v", text, tone)
	}
	one := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{fakes[0]} })
	// A look for a system image is no update: no badge, and alone no reason
	// for Update everything.
	fakes[0].items[0].Look = true
	if text, _ := one.Badge(); text != "" || one.everythingReason(one.sources()) != "Nothing to update" {
		t.Errorf("a look alone: Badge = %q, reason = %q", text, one.everythingReason(one.sources()))
	}
	if reason := p.everythingReason(p.sources()); reason != "" {
		t.Errorf("Update everything beside a look: %q", reason)
	}
	fakes[0].items = nil
	if text, _ := one.Badge(); text != "" {
		t.Errorf("Badge with nothing = %q", text)
	}
}

func TestUpdatesSubtitle(t *testing.T) {
	_, _, p, srcs, fakes, fw, _ := updSetup(t)
	now := time.Date(2026, 11, 10, 15, 30, 0, 0, time.Local)
	p.env.Now = func() time.Time { return now }
	for _, f := range fakes {
		f.status.CheckedAt = now.Add(-10 * time.Minute)
	}
	// The firmware source loaded with the real clock: pin its check too, or
	// the subtitle follows the wall clock once it passes 15:20.
	fw.checkedAt = now.Add(-30 * time.Minute)
	// The oldest check's time holds for every source.
	want := "12 ready · 2 held · checked today at 15:00"
	if got := p.subtitle(srcs); got != want {
		t.Errorf("subtitle = %q\nwant       %q", got, want)
	}
	fakes[1].status.Checking = true
	if got := p.subtitle(srcs); !strings.HasPrefix(got, "Checking… · 12 ready") {
		t.Errorf("subtitle while checking = %q", got)
	}
	if got := p.subtitle(srcs[1:2]); got != "Checking… · 2 ready" {
		t.Errorf("subtitle of features alone = %q", got)
	}
}

func TestUpdatesEmptyStates(t *testing.T) {
	updIcons(t)
	env, _ := updEnv(t, false)
	none := newUpdatesPage(env, func() []UpdateSource { return nil })
	tt := ui.NewTester(pageView(env, none), 1128, 800)
	if !tt.HasText("No update source applies here") {
		t.Errorf("no empty state: %q", tt.Texts())
	}
	if text, _ := none.Badge(); text != "" {
		t.Errorf("Badge = %q", text)
	}

	image, features, _, _ := updFakes(env)
	image.items, features.items = nil, nil
	current := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{image, features} })
	tt = ui.NewTester(pageView(env, current), 1128, 800)
	if !tt.HasText("Up to date") || tt.HasText("Update run") {
		t.Errorf("up-to-date page: %q", tt.Texts())
	}
	if b, ok := tt.AccessByRole(ui.RoleButton, "Update everything"); !ok || !b.Disabled {
		t.Errorf("Update everything with nothing to do = %+v, %v; want disabled", b, ok)
	}
	if !strings.HasPrefix(current.subtitle(current.sources()), "Everything is up to date") {
		t.Errorf("subtitle = %q", current.subtitle(current.sources()))
	}
}

func TestUpdatesCommands(t *testing.T) {
	updIcons(t)
	env, q, p, _, fakes, _, _ := updSetup(t)
	byTitle := map[string]frostui.Command{}
	for _, c := range p.Commands() {
		if _, dup := byTitle[c.Title]; dup {
			t.Errorf("duplicate command %q", c.Title)
		}
		byTitle[c.Title] = c
		if len(c.Keys) != 0 {
			t.Errorf("%q binds keys %v", c.Title, c.Keys)
		}
	}
	for _, want := range []string{"Update everything", "Update features", "Update Flatpak apps",
		"Update Homebrew packages", "Install firmware for UEFI dbx", "Install firmware for Thunderbolt 4 Dock"} {
		if _, ok := byTitle[want]; !ok {
			t.Errorf("no command %q", want)
		}
	}
	if _, ok := byTitle["Install firmware for Embedded Controller"]; ok {
		t.Error("a blocked device has an install command")
	}
	// A firmware command asks first.
	byTitle["Install firmware for UEFI dbx"].Run()
	if !env.Dialogs.Showing() || env.Jobs.Busy() {
		t.Errorf("firmware command: dialog %v, busy %v", env.Dialogs.Showing(), env.Jobs.Busy())
	}
	// A source command queues that source's default jobs only.
	release := make(chan struct{})
	fakes[3].hold = map[string]chan struct{}{"neovim": release}
	byTitle["Update Homebrew packages"].Run()
	if got := updKeys(env.Jobs.BatchJobs()); !slices.Equal(got, []string{"brew/upgrade:neovim", "brew/upgrade:gh", "brew/upgrade:ripgrep", "brew/upgrade:starship"}) {
		t.Errorf("Homebrew command queued %v", got)
	}
	for _, c := range p.Commands() {
		if c.Title == "Update everything" && !c.Disabled {
			t.Error("Update everything is enabled while jobs run")
		}
		if c.Title == "Update Homebrew packages" && !c.Disabled {
			t.Error("the Homebrew command is enabled while its jobs run")
		}
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
}

func TestUpdateCardsSayTheyAreCurrentOnce(t *testing.T) {
	updIcons(t)
	for _, c := range []struct {
		id   SourceID
		note string
	}{
		{SourceBrew, "Up to date"},
		{SourceFlatpak, "All applications are up to date"},
	} {
		t.Run(string(c.id), func(t *testing.T) {
			env, _, p, _, _, _, _ := updSetup(t)
			src := ovFake(c.id, env.Now())
			src.st.Note = c.note
			p.sources = func() []UpdateSource { return []UpdateSource{src} }
			tt := ui.NewTester(pageView(env, p), 1040, 720)
			t.Cleanup(tt.Close)
			if n := countText(tt, c.note); n != 1 || (c.note != "Up to date" && tt.HasExactText("Up to date")) {
				t.Errorf("want only %q in the source card: %q", c.note, tt.Texts())
			}
		})
	}
}

// TestSnapshotUpdates draws the page idle, running and done, light and
// dark, into $CHAIRLIFT_SNAPSHOT_DIR.
func TestSnapshotUpdates(t *testing.T) {
	updIcons(t)
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		env, q, p, _, fakes, _, _ := updSetup(t)
		release := make(chan struct{})
		fakes[2].hold = map[string]chan struct{}{"bazaar": release}
		tt := ui.NewTesterWith(pageView(env, p), 1128, 1780, ui.TesterOptions{Dark: dark})
		snapshot(t, tt, "updates-idle-"+theme)

		if err := tt.Click("Install UEFI dbx"); err != nil {
			t.Fatal(err)
		}
		snapshot(t, tt, "updates-firmware-confirm-"+theme)
		if err := tt.Click("Cancel"); err != nil {
			t.Fatal(err)
		}

		if err := tt.Click("Update everything"); err != nil {
			t.Fatal(err)
		}
		q.RunUntil(t, func() bool {
			cur := env.Jobs.Current()
			return cur != nil && cur.Key == fpKey(true, "bazaar", "stable")
		})
		updAge(env.Jobs.BatchJobs())
		env.Changed()
		tt.Frame()
		if !tt.HasText("Job 5 of 10") {
			t.Errorf("no batch progress: %q", tt.Texts())
		}
		snapshot(t, tt, "updates-running-"+theme)

		close(release)
		q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
		tt.Frame() // the page keeps the finished batch
		updAge(p.run)
		env.Changed()
		tt.Frame()
		if !tt.HasText("Last run: 10 done") {
			t.Errorf("no run summary: %q", tt.Texts())
		}
		snapshot(t, tt, "updates-done-"+theme)
	}
}

// updJobTime is a plausible time for a job, for the snapshots.
func updJobTime(key string) time.Duration {
	key = strings.TrimPrefix(strings.TrimPrefix(key, brewUpgradeKeyPrefix), "flatpak:user:")
	return map[string]time.Duration{
		"snow": 63 * time.Second, "docker": 23 * time.Second, "devtools": 27 * time.Second, "firefox": 25 * time.Second,
		"bazaar": 14 * time.Second, "platform": 29 * time.Second, "neovim": 16 * time.Second, "gh": 13 * time.Second,
		"ripgrep": 11 * time.Second, "starship": 11 * time.Second,
	}[key]
}

// updAge backdates jobs so the snapshot shows plausible times. It runs on
// the test goroutine, the UI thread, where the queue writes these fields.
func updAge(jobs []*frostui.Job) {
	for _, j := range jobs {
		switch {
		case j.State.Ended():
			j.Started = j.Ended.Add(-updJobTime(j.Key))
		case j.State == frostui.JobRunning:
			j.Started = time.Now().Add(-9 * time.Second)
		}
	}
}

func TestUpdatesSubtitleNeverCallsAFailedCheckUpToDate(t *testing.T) {
	_, _, p, _, fakes, _, _ := updSetup(t)
	now := time.Date(2026, 11, 10, 15, 30, 0, 0, time.Local)
	p.env.Now = func() time.Time { return now }
	srcs := []UpdateSource{fakes[0], fakes[1], fakes[2], fakes[3]}
	for _, f := range fakes {
		f.items = nil
		f.status.CheckedAt = now.Add(-time.Minute)
		f.status.Err = "Error: network is unreachable"
	}
	if got := p.subtitle(srcs); strings.Contains(got, "up to date") || !strings.Contains(got, "Could not check System image, Features, Flatpak, Homebrew") {
		t.Errorf("all failed (offline): subtitle = %q", got)
	}
	fakes[0].status.Err, fakes[1].status.Err = "", ""
	got := p.subtitle(srcs)
	if strings.Contains(got, "up to date") || !strings.Contains(got, "Could not check "+fakes[2].Title()+", "+fakes[3].Title()) {
		t.Errorf("some failed: subtitle = %q", got)
	}
	fakes[2].status.Err, fakes[3].status.Err = "", ""
	if got := p.subtitle(srcs); !strings.HasPrefix(got, "Everything is up to date") {
		t.Errorf("none failed: subtitle = %q", got)
	}
}

func TestUpdateItemsShowTheirSharedJob(t *testing.T) {
	env, q, p, _, fakes, _, _ := updSetup(t)
	features := fakes[1]
	for i := range features.items {
		features.items[i].JobKey = "/update" // one service call updates every feature
	}
	srcs := []UpdateSource{features}
	release := make(chan struct{})
	env.Jobs.Enqueue(&frostui.Job{Source: string(features.ID()), Key: "/update", Title: "Updating features",
		Run: func(context.Context, *frostui.Progress) error { <-release; return nil }})
	q.Flush()
	p.track(srcs)
	steps := updSteps(p, srcs)
	for _, it := range features.items {
		if steps[it.Title] != frostui.StepRunning {
			t.Errorf("%s: step %v while the shared job runs, want running", it.Title, steps[it.Title])
		}
	}
	if !p.sourcePending(features) {
		t.Error("the source is not pending while its shared job runs")
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
}

func TestUpdateStageCountsASharedJobOnce(t *testing.T) {
	env, q, p, _, fakes, _, _ := updSetup(t)
	features := fakes[1]
	features.items = []UpdateItem{
		{Key: "a", Title: "a", JobKey: "/update"},
		{Key: "b", Title: "b", JobKey: "/update"},
		{Key: "c", Title: "c", JobKey: "/update"},
	}
	srcs := []UpdateSource{features}
	release := make(chan struct{})
	job := &frostui.Job{Source: string(features.ID()), Key: "/update", Title: "Updating features",
		Run: func(context.Context, *frostui.Progress) error { <-release; return nil }}
	env.Jobs.Enqueue(job)
	p.track(srcs)
	now := job.Started.Add(time.Minute)
	st, _, running := p.stage(features, now)
	if !running || len(st.Steps) != 3 {
		t.Fatalf("running = %v, steps = %+v", running, st.Steps)
	}
	for _, step := range st.Steps {
		if step.Note != "1m 00s" {
			t.Errorf("%s: note = %q, want the job's own time", step.Title, step.Note)
		}
	}
	if st.Note != "1m 00s" {
		t.Errorf("stage note = %q: 3 items on 1 job took 1 minute", st.Note)
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
}

func TestUpdateStageAddsDifferentJobs(t *testing.T) {
	env, q, p, _, fakes, _, _ := updSetup(t)
	features := fakes[1]
	features.items = []UpdateItem{{Key: "a", Title: "a"}, {Key: "b", Title: "b"}}
	srcs := []UpdateSource{features}
	release := make(chan struct{})
	first := &frostui.Job{Source: string(features.ID()), Key: "a", Title: "First"}
	second := &frostui.Job{Source: string(features.ID()), Key: "b", Title: "Second",
		Run: func(context.Context, *frostui.Progress) error { <-release; return nil }}
	env.Jobs.Enqueue(first, second)
	q.RunUntil(t, func() bool { return second.State == frostui.JobRunning })
	p.track(srcs)
	now := second.Started.Add(2 * time.Minute)
	first.Started, first.Ended = now.Add(-time.Minute), now
	if st, _, _ := p.stage(features, now); st.Note != "3m 00s" {
		t.Errorf("stage note = %q, want both jobs' time", st.Note)
	}
	close(release)
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
}

func TestUpdatesDryRunRowSaysPreviewed(t *testing.T) {
	updIcons(t)
	env, q, p, _, _, _, _ := updSetup(t)
	env.DryRun = true
	tt := ui.NewTester(pageView(env, p), 1128, 3000)
	if err := tt.Click("Update gh"); err != nil {
		t.Fatal(err)
	}
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt.Frame()
	if !tt.HasText("Previewed") || tt.HasText("Updated") {
		t.Errorf("a dry run's row must say Previewed, not Updated: %q", tt.Texts())
	}
}

// updEmptyPage returns a page over two sources with no items, a tester of
// its page, and the sources.
func updEmptyPage(t *testing.T, a, b SourceStatus) (*updatesPage, *updFake, *updFake, func() *ui.Tester) {
	t.Helper()
	updIcons(t)
	env, _ := updEnv(t, false)
	image, features, _, _ := updFakes(env)
	image.items, features.items = nil, nil
	image.status, features.status = a, b
	p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{image, features} })
	return p, image, features, func() *ui.Tester { return ui.NewTester(pageView(env, p), 1128, 800) }
}

func TestUpdatesNeverCheckedIsNotUpToDate(t *testing.T) {
	p, image, _, view := updEmptyPage(t, SourceStatus{}, SourceStatus{})
	got := p.subtitle(p.sources())
	if got != "Could not check System image, Features" {
		t.Errorf("subtitle = %q", got)
	}
	tt := view()
	if !tt.HasText("Not checked yet · use Check and download") ||
		!tt.HasText("Not checked yet · Check now looks for updates") || tt.HasText("Up to date") {
		t.Errorf("never checked page: %q", tt.Texts())
	}
	if st, _, _ := p.stage(image, time.Now()); st.Empty != "Not checked yet" {
		t.Errorf("stage empty = %q", st.Empty)
	}
}

func TestUpdatesMixedCheckedAndUncheckedIsNotUpToDate(t *testing.T) {
	checked := SourceStatus{CheckedAt: time.Now().Add(-time.Minute)}
	p, image, features, view := updEmptyPage(t, checked, SourceStatus{})
	got := p.subtitle(p.sources())
	if !strings.HasPrefix(got, "Could not check Features · checked ") {
		t.Errorf("mixed subtitle = %q", got)
	}
	tt := view()
	if !tt.HasText("Not checked yet · Check now looks for updates") || !tt.HasText("Up to date") {
		t.Errorf("mixed page: %q", tt.Texts())
	}
	if st, _, _ := p.stage(image, time.Now()); st.Empty != "Up to date" {
		t.Errorf("checked stage empty = %q", st.Empty)
	}
	if st, _, _ := p.stage(features, time.Now()); st.Empty != "Not checked yet" {
		t.Errorf("unchecked stage empty = %q", st.Empty)
	}
	// A first check running next to a checked source is no proof either.
	features.status.Checking = true
	got = p.subtitle(p.sources())
	if strings.Contains(got, "up to date") || !strings.HasPrefix(got, "Checking…") {
		t.Errorf("first check running subtitle = %q", got)
	}
	if st, _, _ := p.stage(features, time.Now()); st.Empty != "Checking…" {
		t.Errorf("checking stage empty = %q", st.Empty)
	}
	// A retry that still holds its error has no completed check either.
	features.status = SourceStatus{Checking: true, Err: "offline"}
	got = p.subtitle(p.sources())
	if strings.Contains(got, "up to date") || !strings.HasPrefix(got, "Checking…") {
		t.Errorf("retry with retained error subtitle = %q", got)
	}
}

func TestUpdatesCheckingAndFailureKeepPrecedence(t *testing.T) {
	p, image, features, view := updEmptyPage(t, SourceStatus{Checking: true}, SourceStatus{Checking: true})
	// The image source may still have its note from the previous read.
	image.status.Note = "Not checked yet"
	if got := p.subtitle(p.sources()); got != "Checking…" {
		t.Errorf("checking subtitle = %q", got)
	}
	if tt := view(); tt.HasText("Not checked yet") || tt.HasText("Up to date") {
		t.Errorf("checking page: %q", tt.Texts())
	}
	image.status = SourceStatus{Err: "offline"}
	features.status = SourceStatus{Err: "offline"}
	if got := p.subtitle(p.sources()); got != "Could not check System image, Features" {
		t.Errorf("all failed subtitle = %q", got)
	}
	features.status = SourceStatus{}
	got := p.subtitle(p.sources())
	if !strings.Contains(got, "Could not check "+image.Title()) {
		t.Errorf("partial failure subtitle = %q", got)
	}
	if st, _, _ := p.stage(image, time.Now()); st.Empty != "Check failed" {
		t.Errorf("failed stage empty = %q", st.Empty)
	}
	if tt := view(); tt.HasText("Up to date") {
		t.Errorf("failure page: %q", tt.Texts())
	}
}

func TestUpdatesAllCheckedStillUpToDate(t *testing.T) {
	checked := SourceStatus{CheckedAt: time.Now().Add(-time.Minute)}
	p, image, _, view := updEmptyPage(t, checked, checked)
	if got := p.subtitle(p.sources()); !strings.HasPrefix(got, "Everything is up to date") || strings.Contains(got, "Not checked") {
		t.Errorf("subtitle = %q", got)
	}
	if tt := view(); !tt.HasText("Up to date") || tt.HasText("Not checked yet") {
		t.Errorf("page: %q", tt.Texts())
	}
	if st, _, _ := p.stage(image, time.Now()); st.Empty != "Up to date" {
		t.Errorf("stage empty = %q", st.Empty)
	}
}

func TestUpdatesCheckingNeverClaimsUpToDate(t *testing.T) {
	old := time.Now().Add(-time.Minute)
	// Retrying a failed check: CheckedAt is retained and so is the error.
	p, _, features, _ := updEmptyPage(t, SourceStatus{CheckedAt: old}, SourceStatus{CheckedAt: old})
	features.status = SourceStatus{CheckedAt: old, Err: "offline", Checking: true}
	if got := p.subtitle(p.sources()); strings.Contains(got, "up to date") || !strings.HasPrefix(got, "Checking…") {
		t.Errorf("retry with retained timestamp subtitle = %q", got)
	}
	// Retry whose error was cleared at start.
	features.status = SourceStatus{CheckedAt: old, Checking: true}
	if got := p.subtitle(p.sources()); strings.Contains(got, "up to date") || !strings.HasPrefix(got, "Checking…") {
		t.Errorf("retry with cleared error subtitle = %q", got)
	}
	// Checking beside previously completed sources.
	p, image, _, _ := updEmptyPage(t, SourceStatus{CheckedAt: old}, SourceStatus{CheckedAt: old})
	image.status.Checking = true
	if got := p.subtitle(p.sources()); strings.Contains(got, "up to date") || !strings.HasPrefix(got, "Checking…") {
		t.Errorf("checking beside completed subtitle = %q", got)
	}
}

func TestUpdatesSkipsNonUpdateJobs(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   SourceID
		key  string
	}{
		{"uninstall", SourceBrew, brewKey("formula", "gh")},
		{"install", SourceBrew, brewKey("cask", "firefox")},
		{"pin or unpin", SourceBrew, brewKey("formula", "neovim")},
		{"export", SourceBrew, "brewfile"},
		{"tap trust", SourceBrew, "tap:example/tap"},
		{"bundle", SourceBrew, "bundle:/path/to/Brewfile"},
		{"metadata", SourceBrew, "metadata"},
		{"default apps", SourceFlatpak, defaultAppsJobKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, q := updEnv(t, false)
			src := &updFake{env: env, id: tc.id, title: string(tc.id), status: SourceStatus{CheckedAt: env.Now()}}
			p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{src} })
			env.Jobs.Enqueue(&frostui.Job{Source: string(tc.id), Key: tc.key})
			q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
			// The first render is after the off-page job finished.
			tt := ui.NewTester(pageView(env, p), 1040, 720)
			defer tt.Close()
			ovHasNot(t, tt, "Update run", "Last run:")
		})
	}
}
