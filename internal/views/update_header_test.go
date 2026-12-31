package views

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/chairlift/internal/sysupdate"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/frostui"
)

// TestUpdateHeaderSaysEveryTruePartInOrder is the header's word table.
func TestUpdateHeaderSaysEveryTruePartInOrder(t *testing.T) {
	now := time.Date(2026, 11, 10, 13, 40, 0, 0, time.Local)
	at := time.Date(2026, 11, 10, 10, 12, 0, 0, time.Local)
	src := func(id SourceID, mod func(*ovSource), items ...UpdateItem) UpdateSource {
		s := ovFake(id, at, items...)
		if mod != nil {
			mod(s)
		}
		return s
	}
	ready := ovItems("app", 3, nil)
	held := ovItems("pkg", 1, func(it *UpdateItem) { it.Held = true })
	look := ovItems("image", 1, func(it *UpdateItem) { it.Look = true })
	for _, c := range []struct {
		name string
		srcs []UpdateSource
		want string
	}{
		{"nothing to do", []UpdateSource{src("a", nil), src("b", nil)}, "Everything is up to date · checked today at 10:12"},
		{"ready", []UpdateSource{src("a", nil, ready...)}, "3 ready · checked today at 10:12"},
		{"held", []UpdateSource{src("a", nil, held...)}, "1 held · checked today at 10:12"},
		{"waiting", []UpdateSource{src("a", func(s *ovSource) { s.st.Waiting = 1 })}, "1 waiting · checked today at 10:12"},
		{"restart", []UpdateSource{src("a", func(s *ovSource) { s.st.Restart = true })}, "Restart to finish · checked today at 10:12"},
		{"shut down", []UpdateSource{src("a", func(s *ovSource) { s.st.Restart, s.st.Shutdown = true, true })}, "Shut down to finish · checked today at 10:12"},
		{"a look for an update is none", []UpdateSource{src("a", nil, look...)}, "Everything is up to date · checked today at 10:12"},
		{"failed", []UpdateSource{src("a", nil), src("b", func(s *ovSource) { s.st.Err = "offline" })}, "Could not check b · checked today at 10:12"},
		{"an offer older than the failed check", []UpdateSource{src("a", nil), src("b", func(s *ovSource) { s.st.Err = "offline" }, ready...)}, "3 ready · could not check b"},
		{"an offer of a source that never answered whole", []UpdateSource{src("a", nil), src("b", func(s *ovSource) {
			s.st.CheckedAt, s.st.Unanswered = time.Time{}, []string{"x"}
		}, ready...)}, "3 ready · could not check b (x)"},
		{"cannot tell", []UpdateSource{src("a", func(s *ovSource) { s.st.Unknown = true })}, "Could not check a"},
		{"never checked", []UpdateSource{src("a", func(s *ovSource) { s.st.CheckedAt = time.Time{} })}, "Could not check a"},
		{"not checked alongside a failed source", []UpdateSource{
			src(SourceImage, func(s *ovSource) {
				s.title = "System image"
				s.st = SourceStatus{Available: true, Unknown: true, NotChecked: true}
			}),
			src("a", func(s *ovSource) { s.st.Err = "offline" }),
		}, "Could not check a · not checked yet: System image"},
		{"in part", []UpdateSource{src("a", func(s *ovSource) { s.st.Unanswered = []string{"x", "y"} })}, "Could not check a (x, y) · checked today at 10:12"},
		{"checking hides what the last check missed", []UpdateSource{src("a", func(s *ovSource) {
			s.st.Checking, s.st.Err, s.st.Unanswered = true, "offline", []string{"x"}
		}, ready...)}, "Checking… · 3 ready"},
		{"everything at once", []UpdateSource{
			src("a", func(s *ovSource) { s.st.Checking = true }),
			src("b", func(s *ovSource) { s.st.Restart, s.st.Waiting, s.st.Held = true, 2, 1 }, ready...),
			src("c", nil, held...),
			src("d", func(s *ovSource) { s.st.Err = "offline" }),
		}, "Checking… · restart to finish · 3 ready · 2 held · 2 waiting · could not check d"},
		{"scheduled update put off", []UpdateSource{src("a", func(s *ovSource) { s.st.Deferred = true })}, "Scheduled update put off · checked today at 10:12"},
		{"restart wins over put off", []UpdateSource{src("a", func(s *ovSource) { s.st.Restart, s.st.Deferred = true, true })}, "Restart to finish · checked today at 10:12"},
		{"queued return wins over put off", []UpdateSource{src("a", func(s *ovSource) { s.st.RollbackQueued, s.st.Deferred = true, true })}, "Restart to finish"},
		{"no source applies", []UpdateSource{src("a", func(s *ovSource) { s.st.Available = false })}, "No update source applies to this computer"},
	} {
		if got := updateHeader(c.srcs, now); got != c.want {
			t.Errorf("%s: header = %q, want %q", c.name, got, c.want)
		}
	}
}

// featureSays returns the header of the Features card, after checking that
// Updates and the Overview say the same.
func featureSays(t *testing.T, h *featuresHarness) string {
	t.Helper()
	srcs := func() []UpdateSource { return []UpdateSource{h.f.Source()} }
	card := h.f.groupDescription()
	if got := (&updatesPage{env: h.env, sources: srcs}).subtitle(srcs()); got != card {
		t.Errorf("Updates says %q, the Features card %q", got, card)
	}
	lead, rest := tallyUpdates(srcs()).facts.words(h.env.Now())
	if rest != "" {
		lead += " · " + rest
	}
	if lead != card {
		t.Errorf("the Overview says %q, the Features card %q", lead, card)
	}
	return card
}

func TestFeaturesHeaderNamesWhatDidNotAnswer(t *testing.T) {
	const at = " · checked today at 09:30"
	current := func(name string) updex.FeatureCheck {
		return updex.FeatureCheck{Feature: name, Results: []updex.CheckResult{{Component: name, CurrentVersion: "1", NewestVersion: "1"}}}
	}
	with := func(name string, mod func(*updex.CheckResult)) updex.FeatureCheck {
		c := current(name)
		mod(&c.Results[0])
		return c
	}
	for _, c := range []struct {
		name   string
		checks []updex.FeatureCheck
		want   string
	}{
		{"every feature answered", []updex.FeatureCheck{current("docker"), current("dev")}, "Everything is up to date" + at},
		{"one is left out", []updex.FeatureCheck{current("dev")}, "Could not check Features (docker)"},
		{"one has no result", []updex.FeatureCheck{{Feature: "docker"}, current("dev")}, "Could not check Features (docker)"},
		{"left out beside an update", []updex.FeatureCheck{snowChecks()[0]}, "1 ready · could not check Features (dev)"},
		{"an inactive component is an answer", []updex.FeatureCheck{current("docker"),
			{Feature: "dev", Inactive: []updex.InactiveTransfer{{Component: "dev"}}}}, "Everything is up to date" + at},
		{"needs a newer system", []updex.FeatureCheck{current("docker"),
			with("dev", func(r *updex.CheckResult) { r.NeedsImage = "needs image >= 9" })}, "1 waiting" + at},
		{"a held one that also waits for the restart", []updex.FeatureCheck{current("docker"),
			with("dev", func(r *updex.CheckResult) { r.PendingReboot, r.RollbackRejected = true, "2" })}, "Restart to finish · 1 held" + at},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: c.checks})
			h.start(t)
			if got := featureSays(t, h); got != c.want {
				t.Errorf("header = %q, want %q", got, c.want)
			}
		})
	}
}

// A feature turned on outside ChairLift counts from the next check on.
func TestFeaturesCheckListsAgainFirst(t *testing.T) {
	h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{features: snowFeatures(), checks: snowChecks()})
	h.start(t)
	h.fake.set(func(f *fakeUpdex) {
		f.features = snowFeatures()
		f.features[2] = fakeFeature("incus", "Incus", true, "6")
	})
	before := len(h.fake.Calls())
	h.f.Refresh()
	h.ui.settle(t)
	if calls := h.fake.Calls()[before:]; strings.Join(calls, " ") != "list check" {
		t.Errorf("Check now ran %v, want list, then check", calls)
	}
	if row, _ := h.f.row("incus"); !row.On {
		t.Error("incus is still listed as off")
	}
	if got, want := featureSays(t, h), "1 ready · could not check Features (incus) · checked today at 09:30"; got != want {
		t.Errorf("header = %q, want %q", got, want)
	}

	// A listing that fails hides neither the offer nor what the check finds.
	h.fake.set(func(f *fakeUpdex) { f.listErr = errors.New("boom") })
	h.f.Refresh()
	h.ui.settle(t)
	if len(h.f.updatable()) != 1 {
		t.Error("a failed listing hides docker's update")
	}
	if got, want := featureSays(t, h), "1 ready · could not check Features"; got != want {
		t.Errorf("header = %q, want %q", got, want)
	}
}

func TestBrewTapStatusIsSeparateFromCheckFailures(t *testing.T) {
	const untrusted = "Homebrew: frostyard/tap is not trusted"
	tap := homebrew.UntrustedTap{Name: "frostyard/tap", Casks: []string{"frostyard/tap/chairlift"}}
	boom := errors.New("boom")
	for _, c := range []struct {
		name, header, short, count, figure string
		tone                               frostui.Tone
		set                                func(*fakeBrew)
		groupOff                           bool
	}{
		{"untrusted only", untrusted, "1 untrusted tap", "0", "1 untrusted tap", frostui.Neutral, nil, false},
		{"held package", "1 held · " + untrusted, "1 held", "1", "1 untrusted tap", frostui.Neutral, func(f *fakeBrew) {
			f.outdated = []homebrew.Package{{Name: "chairlift", Version: "1"}}
		}, false},
		{"ready package", "1 ready · " + untrusted, "1 ready", "1", "1 untrusted tap", frostui.Neutral, func(f *fakeBrew) {
			f.outdated = []homebrew.Package{{Name: "gh", Version: "1"}}
		}, false},
		{"failure only", "Could not check Homebrew (taps)", "could not check", "0", "could not check", frostui.Warning, func(f *fakeBrew) {
			f.taps, f.tapsErr = nil, boom
		}, false},
		{"outdated check failed with untrusted tap", "Could not check Homebrew · " + untrusted, "could not check", "0", "could not check", frostui.Warning, func(f *fakeBrew) {
			f.outdatedErr = boom
		}, false},
		{"several taps", "2 Homebrew taps are not trusted", "2 untrusted taps", "0", "2 untrusted taps", frostui.Neutral, func(f *fakeBrew) {
			f.taps = append(f.taps, homebrew.UntrustedTap{Name: "other/tap", Formulae: []string{"other/tap/tool"}})
		}, false},
		{"group off", "Homebrew tap checks are off; run brew trust --help in a terminal", "tap checks off", "0", "tap checks off", frostui.Neutral, nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeBrew()
			f.outdated, f.taps = nil, []homebrew.UntrustedTap{tap}
			if c.set != nil {
				c.set(f)
			}
			groups := []string{groupBrewUpdates}
			if !c.groupOff {
				groups = append(groups, groupBrewTrust)
			}
			h := startBrew(t, f, groups...)
			h.env.Config.SystemPage = config.PageConfig{"bootc_status_group": {Enabled: true}}
			s := NewStore(h.env)
			s.Brew = h.b
			s.SourcesOverride = func() []UpdateSource { return []UpdateSource{h.b.Source()} }
			srcs := s.Sources()
			tally := tallyUpdates(srcs)
			if tally.facts.current() || tally.facts.short() != c.short {
				t.Errorf("current = %t, short = %q, want false and %q", tally.facts.current(), tally.facts.short(), c.short)
			}
			updates := s.Page(navigation.Updates).(*updatesPage)
			if got := updates.subtitle(srcs); got != c.header {
				t.Errorf("Updates says %q, want %q", got, c.header)
			}
			upd := ui.NewTester(pageView(h.env, updates), 1360, 900)
			ovHas(t, upd, c.header)
			ovHasNot(t, upd, "Everything is up to date", "Up to date")
			p := s.Page(navigation.Overview).(*overviewPage)
			fig := p.figures(tally)[0]
			if fig.Value != c.count || fig.Note != c.figure || fig.Tone != c.tone {
				t.Errorf("Updates figure = %q %q (%v), want %s %q (%v)", fig.Value, fig.Note, fig.Tone, c.count, c.figure, c.tone)
			}
			ov := ui.NewTester(ovView(p), 1360, 900)
			lead, rest := tally.facts.words(h.env.Now())
			ovHas(t, ov, lead)
			if rest != "" {
				ovHas(t, ov, rest)
			}
			ovHasNot(t, ov, "Everything is up to date", "up to date")
			if c.groupOff {
				ovHasNot(t, ov, "Review Homebrew taps")
				ovHasNot(t, upd, "Trust chairlift")
			}
			var spoken string
			h.env.SetAnnouncer(func(text string) { spoken = text })
			s.CheckAll()
			h.idle()
			if spoken != c.header {
				t.Errorf("spoken %q, want %q", spoken, c.header)
			}
		})
	}
}

func TestFailedBrewTrustRecheckWithdrawsWarnings(t *testing.T) {
	const tap = "frostyard/tap"
	f := newFakeBrew()
	f.outdated = nil
	f.taps = []homebrew.UntrustedTap{{Name: tap,
		Formulae: []string{tap + "/nsl"}, Casks: []string{tap + "/chairlift"}}}
	h := startBrew(t, f, groupBrewUpdates, groupBrewTrust)
	s := NewStore(h.env)
	s.Brew = h.b
	s.SourcesOverride = func() []UpdateSource { return []UpdateSource{h.b.Source()} }
	updates := ui.NewTester(pageView(h.env, s.Page(navigation.Updates)), 1360, 900)
	overview := ui.NewTester(ovView(s.Page(navigation.Overview).(*overviewPage)), 1360, 900)
	const warning = "Homebrew skips nsl and chairlift because frostyard/tap is not trusted."
	ovHas(t, updates, warning, "Trust 2 packages")
	ovHas(t, overview, "Review Homebrew taps")

	// Even if a check supplies candidates with its error, don't offer them.
	f.set(func(f *fakeBrew) { f.tapsErr = errors.New("unknown option: --json=v1") })
	s.CheckAll()
	h.idle()
	updates.Frame()
	overview.Frame()
	const failed = "Could not check Homebrew (taps)"
	ovHas(t, updates, failed)
	ovHas(t, overview, failed)
	ovHasNot(t, updates, warning, "Trust 2 packages", "Homebrew: frostyard/tap is not trusted", "Up to date", "Everything is up to date")
	ovHasNot(t, overview, "Review Homebrew taps", "Everything is up to date")
	for _, command := range h.b.Commands() {
		if command.ID == "brew.trust."+tap {
			t.Errorf("failed check still offers %q in the palette", command.Title)
		}
	}

	// A subsequent successful check can offer just the remaining package.
	f.set(func(f *fakeBrew) { f.tapsErr, f.taps[0].Formulae = nil, nil })
	s.CheckAll()
	h.idle()
	updates.Frame()
	ovHas(t, updates, "Trust chairlift")
	ovHasNot(t, updates, failed, "Trust 2 packages")
	if err := updates.Click("Trust chairlift"); err != nil {
		t.Fatal(err)
	}
	h.confirm("Trust")
	h.jobsDone()
	h.idle()
	if got := f.count("trust frostyard/tap frostyard/tap/chairlift"); got != 1 {
		t.Errorf("trust calls for the listed cask = %d, want 1", got)
	}
}

func TestBrewHeaderWhenOutdatedCheckIsOff(t *testing.T) {
	f := newFakeBrew()
	f.taps = nil
	h := startBrew(t, f, groupBrewTrust)
	if got := updateHeader([]UpdateSource{h.b.Source()}, time.Now()); got != "Could not check Homebrew" {
		t.Errorf("header = %q", got)
	}
}

// A staged image outlives a later check: only the stager's record says how that
// one ended, and when.
func TestStagedSystemHeaderNeedsTheStagersAnswer(t *testing.T) {
	// The stager's own time, in the fixed clock's zone.
	at := func(record string) string {
		when := recordedAt(sysupdate.ParseUpdateCheck([]byte(record)).CheckedAt)
		_, rest := updateFacts{sources: 1, checkedAt: when}.words(sysFixedNow)
		return "Restart to finish · " + rest
	}
	const unknown = "Restart to finish · could not check System image"
	for _, c := range []struct{ name, record, want string }{
		{"staged, then nothing newer", sysRecCurrent1, at(sysRecCurrent1)},
		{"staged, then a failed check", sysRecFailed, unknown},
		{"staged, no record of a check", "", unknown},
		{"staged, a record without a time", sysRecBadTime, unknown},
	} {
		for i, path := range sysPaths {
			t.Run(c.name+"/"+path.name, func(t *testing.T) {
				env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
				f := newSysFake()
				path.setup(f, sysRecord(c.record), true)
				if i == 1 {
					f.suStatus = *sysRecordStaged(c.record)
					if c.record == "" {
						f.suStatus.Check = nil
					}
				}
				s := sysStart(t, env, q, f)
				if got := updateHeader([]UpdateSource{s.Source()}, env.Now()); got != c.want {
					t.Errorf("header = %q, want %q", got, c.want)
				}
			})
		}
	}
}

// Only the stager's own record says that the system is current, with its time.
func TestSystemHeaderNeedsTheStagersAnswer(t *testing.T) {
	const image = "image=ghcr.io/frostyard/snow:stable\nrunning_version=1\nremote_version=\n"
	for _, c := range []struct{ name, record, want string }{
		{"current", "outcome=current\nchecked_at=2026-11-10T11:00:57-05:00\n" + image, "Everything is up to date · "},
		{"current without a time", "outcome=current\nchecked_at=\n" + image, "Could not check System image"},
		{"no record", "", "Not checked yet"},
		{"failed", "outcome=failed\nchecked_at=2026-11-10T11:00:57-05:00\n" + image, "Could not check System image"},
		{"held", sysRecHeld, "1 held · "},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, _, _, s := sysSetup(t, sysPaths[1], c.record, false)
			srcs := []UpdateSource{s.Source()}
			got := updateHeader(srcs, env.Now())
			if !strings.HasPrefix(got, c.want) || strings.Contains(got, "ready") {
				t.Errorf("header = %q, want %q", got, c.want)
			}
			if c.want == "Everything is up to date · " {
				if st := srcs[0].Status(); !st.CheckedAt.Equal(time.Date(2026, 11, 10, 16, 0, 57, 0, time.UTC)) {
					t.Errorf("CheckedAt = %v, want the stager's own time", st.CheckedAt)
				}
				return
			}
			if n := knownUpdates(srcs[0].Items()); (c.name == "held") != (n == 1) {
				t.Errorf("counts as %d updates", n)
			}
			if c.name == "held" || c.name == "current without a time" {
				return // Its button is below the row, as before.
			}
			// What cannot be checked can still be run, along with an update.
			if len(srcs[0].Jobs()) != 1 || len(srcs[0].Items()) != 1 || tallyUpdates(srcs).runnable != 0 {
				t.Error("want a stage job for Update everything that does not enable it")
			}
		})
	}
}

// The Updates page draws the header's words.
func TestUpdatesPageDrawsTheHeader(t *testing.T) {
	ovIcons(t)
	env := NewEnv(&config.Config{}, true, func(fn func()) { fn() })
	part := ovFake(SourceFeatures, time.Now())
	part.st.Unanswered = []string{"docker"}
	p := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{part} })
	tt := ui.NewTester(pageView(env, p), 1360, 1000)
	if tt.HasText("Up to date") || !tt.HasText(updateHeader([]UpdateSource{part}, env.Now())) {
		t.Errorf("the page says %q", tt.Texts())
	}
}

// A source whose first load still runs may have an update, so nothing is "up
// to date" yet. When that load finds that the source does not apply, it goes.
func TestHeaderWaitsForTheFirstLoads(t *testing.T) {
	check := func(t *testing.T, src UpdateSource, finish func()) {
		t.Helper()
		now := time.Now()
		srcs := []UpdateSource{ovFake(SourceFlatpak, now), src}
		if got := updateHeader(srcs, now); got != "Checking…" {
			t.Errorf("header during the first load = %q", got)
		}
		if len(src.Items()) != 0 {
			t.Error("a source offers something before its first load ended")
		}
		finish()
		if got := updateHeader(srcs, now); !strings.HasPrefix(got, "Everything is up to date") {
			t.Errorf("header without the source = %q", got)
		}
	}
	t.Run("features", func(t *testing.T) {
		h := newFeaturesHarness(t, enabledFeatures(), false, &fakeUpdex{missing: true})
		h.f.Start()
		check(t, h.f.Source(), func() { h.ui.settle(t) })
	})
	t.Run("firmware", func(t *testing.T) {
		env, q := updEnv(t, false, "firmware_updates_group")
		fw := NewFirmware(env)
		(&fwFake{}).wire(fw)
		fw.Start()
		check(t, fw.Source(), func() { q.RunUntil(t, func() bool { return fw.loads == 0 }) })
	})
	t.Run("system image", func(t *testing.T) {
		env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
		s := NewSystem(env)
		newSysFake().install(s)
		s.Start(t.Context())
		check(t, s.Source(), func() { q.until(t, "the first load", func() bool { return !s.checking }) })
	})
}

// A staged image waits for a restart also when system updates are off: the
// Overview and the Updates page say so alike, and speak it after a check.
func TestOverviewAndUpdatesNameTheStagedImageWithItsSourceOff(t *testing.T) {
	s, overview, _ := ovStore(t, sysConfig("system_page/bootc_status_group"), false, ovBootc("2026.11.08"))
	flatpak := ovFake(SourceFlatpak, sysFixedNow)
	s.SourcesOverride = func() []UpdateSource { return []UpdateSource{flatpak} }
	if s.System.Source() != nil {
		t.Fatal("the system image source is on")
	}
	var said []string
	s.Env.SetAnnouncer(func(text string) { said = append(said, text) })
	updates := s.Page(navigation.Updates).(*updatesPage)

	_, rest := updateFacts{sources: 1, checkedAt: sysFixedNow}.words(sysFixedNow)
	want := "Restart to finish · " + rest
	if got := updates.subtitle(s.Sources()); got != want {
		t.Errorf("Updates says %q, want %q", got, want)
	}
	ovHas(t, ui.NewTester(ovView(overview), 1360, 1500), "Restart to finish", rest)
	ovHas(t, ui.NewTester(pageView(s.Env, updates), 1360, 1500), want)
	s.CheckAll()
	if len(said) == 0 || said[len(said)-1] != want {
		t.Errorf("spoken %q, want %q", said, want)
	}
}
