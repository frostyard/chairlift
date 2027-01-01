package views

import (
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/activity"
	"github.com/frostyard/chairlift/internal/config"
	"github.com/frostyard/chairlift/internal/firstrun"
	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/frostui"
	"github.com/frostyard/frostui/frostuitest"
)

// fpConfig enables exactly the Flatpak groups asked for, and turns the
// Homebrew groups off.
func fpConfig(user, system, updates bool) *config.Config {
	return &config.Config{
		ApplicationsPage: config.PageConfig{
			"flatpak_user_group":           {Enabled: user},
			"flatpak_system_group":         {Enabled: system},
			"applications_installed_group": {Enabled: false},
			"brew_group":                   {Enabled: false},
			"brew_search_group":            {Enabled: false},
			"brew_bundles_group":           {Enabled: false},
		},
		UpdatesPage: config.PageConfig{
			"flatpak_updates_group": {Enabled: updates},
			"brew_updates_group":    {Enabled: false},
		},
	}
}

// fpFake is a Flatpak backend in memory. Every call is counted; the lists
// may block on a gate to order overlapping loads.
type fpFake struct {
	mu              sync.Mutex
	present         bool
	probeErr        error // when set, the probe could not tell
	probes          int
	user            []flatpak.Application
	system          []flatpak.Application
	userUpd         []flatpak.UpdateInfo
	systemUpd       []flatpak.UpdateInfo
	userErr         error
	systemErr       error
	updUserErr      error
	updSysErr       error
	updateErr       error
	updateUnchanged bool
	removeErr       error
	launchErr       error

	appLists, updateLists int
	updated, removed      []string
	launched              []string
	order                 uint64        // the probe outcomes' order numbers
	gate                  chan struct{} // when set, an update check waits on it
	waiting               chan struct{} // the check says here that it waits
	// launchGate, when set, holds a launch until it is closed (or for
	// frostuitest.Timeout at most, so a launch on the test's UI thread
	// fails the test instead of hanging it); a held launch first sends its
	// ID on launching.
	launchGate chan struct{}
	launching  chan string
	// mutationHold, when set, keeps an update or an uninstall running,
	// after it is recorded, until it is closed.
	mutationHold chan struct{}
}

func (k *fpFake) wire(f *Flatpak, dryRun bool) {
	f.appPresentation = nil
	f.lookupCenter = nil // no desktop libraries or host settings in the fake
	f.defaults.loadCore = func() ([]firstrun.App, error) { return nil, nil }
	f.probe = func() (flatpak.ProbeStatus, uint64, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.probes++
		k.order++
		switch {
		case k.probeErr != nil:
			return flatpak.ProbeFailed, k.order, k.probeErr
		case k.present:
			return flatpak.ProbePresent, k.order, nil
		}
		return flatpak.ProbeMissing, k.order, nil
	}
	f.listApps = func(user bool) ([]flatpak.Application, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.appLists++
		if user {
			return slices.Clone(k.user), k.userErr
		}
		return slices.Clone(k.system), k.systemErr
	}
	f.listUpdates = func(user bool) ([]flatpak.UpdateInfo, error) {
		// An update check lists the user installation first: only that
		// list waits, so each check waits once, at the gate set when it
		// began, and two checks can wait at different gates.
		if user {
			k.mu.Lock()
			gate, waiting := k.gate, k.waiting
			k.mu.Unlock()
			if gate != nil {
				if waiting != nil {
					waiting <- struct{}{}
				}
				<-gate
			}
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		if user {
			k.updateLists++
			return slices.Clone(k.userUpd), k.updUserErr
		}
		return slices.Clone(k.systemUpd), k.updSysErr
	}
	f.update = func(appID, branch string, user bool) (bool, error) {
		k.mu.Lock()
		k.updated = append(k.updated, fpWhere(user)+":"+appID+"//"+branch)
		hold := k.mutationHold
		k.mu.Unlock()
		if hold != nil {
			<-hold
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		return !k.updateUnchanged, k.updateErr
	}
	f.uninstall = func(appID, branch string, user bool) error {
		k.mu.Lock()
		k.removed = append(k.removed, fpWhere(user)+":"+appID+"//"+branch)
		hold := k.mutationHold
		k.mu.Unlock()
		if hold != nil {
			<-hold
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.removeErr
	}
	f.launch = func(appID string) error {
		k.mu.Lock()
		gate, launching := k.launchGate, k.launching
		k.mu.Unlock()
		if gate != nil {
			launching <- appID
			select {
			case <-gate:
			case <-time.After(frostuitest.Timeout):
			}
		}
		k.mu.Lock()
		defer k.mu.Unlock()
		k.launched = append(k.launched, appID)
		return k.launchErr
	}
	f.dryRun = func() bool { return dryRun }
}

func (k *fpFake) set(fn func(k *fpFake)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	fn(k)
}

// launches returns the IDs launched so far.
func (k *fpFake) launches() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.launched)
}

func (k *fpFake) counts() (apps, updates int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.appLists, k.updateLists
}

func fpWhere(user bool) string {
	if user {
		return "user"
	}
	return "system"
}

func fpApp(name, id, version, origin string, user bool) flatpak.Application {
	return flatpak.Application{Name: name, ApplicationID: id, Version: version, Branch: "stable", Origin: origin, Installation: fpWhere(user)}
}

func fpUpd(name, id, version string, user bool) flatpak.UpdateInfo {
	return flatpak.UpdateInfo{Name: name, ApplicationID: id, NewVersion: version, Branch: "stable", Origin: "flathub", Installation: fpWhere(user)}
}

// fpSample is a machine with three system apps, one of the user's, and two
// updates.
func fpSample() *fpFake {
	return &fpFake{
		present: true,
		system: []flatpak.Application{
			fpApp("Firefox", "org.mozilla.firefox", "144.0", "flathub", false),
			fpApp("Bazaar", "io.github.kolunmi.Bazaar", "0.6.1", "flathub", false),
			fpApp("Flatseal", "com.github.tchx84.Flatseal", "2.3.1", "flathub", false),
		},
		user: []flatpak.Application{
			fpApp("Blender", "org.blender.Blender", "4.5.3", "flathub", true),
		},
		systemUpd: []flatpak.UpdateInfo{
			fpUpd("Firefox", "org.mozilla.firefox", "144.0.2", false),
			fpUpd("Bazaar", "io.github.kolunmi.Bazaar", "0.6.2", false),
		},
	}
}

// fpStarted returns a Flatpak on fake whose first loads have published.
func fpStarted(t *testing.T, fake *fpFake, cfg *config.Config, dryRun bool) (*Flatpak, *Env, *frostuitest.Loop) {
	t.Helper()
	p := frostuitest.NewLoop()
	env := NewEnv(cfg, dryRun, p.Post)
	f := NewFlatpak(env)
	fake.wire(f, dryRun)
	f.Start()
	p.RunUntil(t, func() bool { return !f.appsLoading && !f.updatesChecking })
	return f, env, p
}

func fpToasts(env *Env) []string {
	var out []string
	for _, t := range env.TakeToasts() {
		out = append(out, t.Title)
	}
	return out
}

func fpItemKeys(items []UpdateItem) []string {
	var keys []string
	for _, it := range items {
		keys = append(keys, it.Key)
	}
	return keys
}

func fpItemVersions(items []UpdateItem) map[string]string {
	versions := make(map[string]string, len(items))
	for _, it := range items {
		versions[it.Key] = it.To
	}
	return versions
}

func TestFlatpakLoadsAppsAndUpdates(t *testing.T) {
	f, _, _ := fpStarted(t, fpSample(), fpConfig(true, true, true), false)

	apps := f.Apps()
	var keys []string
	for _, e := range apps {
		keys = append(keys, e.Key)
	}
	want := []string{
		"flatpak:system:org.mozilla.firefox", "flatpak:system:io.github.kolunmi.Bazaar",
		"flatpak:system:com.github.tchx84.Flatseal", "flatpak:user:org.blender.Blender",
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
	firefox := apps[0]
	if firefox.Kind != AppFlatpakSystem || firefox.Name != "Firefox" || firefox.Version != "144.0" ||
		firefox.Origin != "flathub" || firefox.Update != "144.0.2" {
		t.Errorf("firefox = %+v", firefox)
	}
	if !slices.Equal(firefox.Actions, []AppAction{ActUpdate, ActOpen, ActUninstall}) {
		t.Errorf("firefox actions = %v", firefox.Actions)
	}
	if blender := apps[3]; blender.Kind != AppFlatpakUser || blender.Update != "" ||
		!slices.Equal(blender.Actions, []AppAction{ActOpen, ActUninstall}) {
		t.Errorf("blender = %+v", blender)
	}

	st := f.AppsStatus()
	if !st.Available || st.Loading || st.Err != "" {
		t.Errorf("apps status = %+v", st)
	}

	src := f.Source()
	if src == nil || src.ID() != SourceFlatpak {
		t.Fatalf("source = %v", src)
	}
	ss := src.Status()
	if !ss.Available || ss.Checking || ss.Err != "" || ss.Note != "2 updates available" || ss.CheckedAt.IsZero() {
		t.Errorf("source status = %+v", ss)
	}
	items := src.Items()
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	if it := items[0]; it.Key != "flatpak:system:org.mozilla.firefox" || it.Title != "Firefox" ||
		it.Detail != "org.mozilla.firefox // stable" || it.From != "144.0" || it.To != "144.0.2" || it.Action != "Update" || it.Held || it.Confirm {
		t.Errorf("item = %+v", it)
	}
	if jobs := src.Jobs(); len(jobs) != 2 || jobs[0].Source != "flatpak" || jobs[0].Title != "Updating Firefox" {
		t.Errorf("everything jobs = %+v", jobs)
	}
	if jobs := src.Jobs("flatpak:system:io.github.kolunmi.Bazaar"); len(jobs) != 1 || jobs[0].Key != "flatpak:system:io.github.kolunmi.Bazaar" {
		t.Errorf("one job = %+v", jobs)
	}
}

func TestFlatpakUserUpdateDetailAndBranchKeys(t *testing.T) {
	fake := fpSample()
	fake.userUpd = []flatpak.UpdateInfo{fpUpd("Blender", "org.blender.Blender", "", true)}
	fake.user = append(fake.user, flatpak.Application{Name: "Blender", ApplicationID: "org.blender.Blender", Branch: "beta", Installation: "user"})
	f, _, _ := fpStarted(t, fake, fpConfig(true, true, true), false)

	items := f.Source().Items()
	if items[0].Key != "flatpak:user:org.blender.Blender" || items[0].Detail != "org.blender.Blender // stable (user)" || items[0].To != "" {
		t.Errorf("user item = %+v", items[0])
	}
	var blender []AppEntry
	for _, e := range f.Apps() {
		if e.ID == "org.blender.Blender" {
			blender = append(blender, e)
		}
	}
	if len(blender) != 2 || blender[0].Key != "flatpak:user:org.blender.Blender" || blender[1].Key != "flatpak:user:org.blender.Blender//beta" {
		t.Fatalf("blender entries = %+v", blender)
	}
	// An update without a version still offers the update.
	if blender[0].Update != "latest" || blender[1].Update != "" {
		t.Errorf("updates = %q %q", blender[0].Update, blender[1].Update)
	}
}

// The same ID in several rows must reach the backend with the branch and
// installation of the selected row, not those of the first matching ID.
func TestFlatpakRowActionsKeepBranchAndInstallation(t *testing.T) {
	const id = "org.example.App"
	const betaKey = "flatpak:user:" + id + "//beta"
	stable := fpApp("Example", id, "1", "flathub", true)
	beta := stable
	beta.Branch = "beta"
	system := beta
	system.Installation = "system"
	betaUpdate := fpUpd("Example", id, "2", true)
	betaUpdate.Branch = "beta"
	systemUpdate := betaUpdate
	systemUpdate.Installation = "system"
	fake := &fpFake{
		present: true,
		user:    []flatpak.Application{stable, beta}, system: []flatpak.Application{system},
		userUpd: []flatpak.UpdateInfo{fpUpd("Example", id, "2", true), betaUpdate}, systemUpd: []flatpak.UpdateInfo{systemUpdate},
	}
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	f.Act(betaKey, ActUpdate)
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.appsLoading && !f.updatesChecking })
	if want := []string{"user:" + id + "//beta"}; !slices.Equal(fake.updated, want) {
		t.Errorf("updated = %v, want %v", fake.updated, want)
	}

	f.Act(betaKey, ActUninstall)
	dialog := ui.NewTester(env.Dialogs.View, 900, 700)
	dialog.Frame()
	if text := dialog.Texts(); !slices.Contains(text, "Branch") || !slices.Contains(text, "beta") {
		t.Errorf("uninstall confirmation does not identify the branch: %v", text)
	}
	fpConfirm(t, env, "Uninstall")
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.appsLoading })
	if want := []string{"user:" + id + "//beta"}; !slices.Equal(fake.removed, want) {
		t.Errorf("removed = %v, want %v", fake.removed, want)
	}
	if keys := fpItemKeys(f.Source().Items()); !slices.Equal(keys, []string{"flatpak:user:" + id, "flatpak:system:" + id + "//beta"}) {
		t.Errorf("pending update rows after uninstall = %v, want user stable and system beta", keys)
	}
}

func TestFlatpakActionMessagesUseAppNames(t *testing.T) {
	app := func(name, id, branch, installation string) flatpak.Application {
		return flatpak.Application{Name: name, ApplicationID: id, Branch: branch, Installation: installation}
	}
	tests := []struct {
		name      string
		apps      []flatpak.Application
		wantNames []string
	}{
		{
			name:      "single copy",
			apps:      []flatpak.Application{app("Calculator", "org.example.Calculator", "stable", "user")},
			wantNames: []string{"Calculator"},
		},
		{
			name:      "missing name",
			apps:      []flatpak.Application{app("", "org.example.Calculator", "stable", "user")},
			wantNames: []string{"org.example.Calculator"},
		},
		{
			name: "two scopes",
			apps: []flatpak.Application{
				app("Calculator", "org.example.Calculator", "stable", "user"),
				app("Calculator", "org.example.Calculator", "stable", "system"),
			},
			wantNames: []string{"Calculator (your account)", "Calculator (system installation)"},
		},
		{
			name: "two branches",
			apps: []flatpak.Application{
				app("Calculator", "org.example.Calculator", "stable", "user"),
				app("Calculator", "org.example.Calculator", "beta", "user"),
			},
			wantNames: []string{"Calculator (stable)", "Calculator (beta)"},
		},
		{
			name: "two apps with the same name",
			apps: []flatpak.Application{
				app("Calculator", "org.example.One", "stable", "user"),
				app("Calculator", "org.example.Two", "stable", "user"),
			},
			wantNames: []string{"Calculator (org.example.One)", "Calculator (org.example.Two)"},
		},
	}
	actions := []struct {
		name      string
		uninstall bool
	}{
		{name: "update"},
		{name: "uninstall", uninstall: true},
	}
	modes := []struct {
		name   string
		dryRun bool
	}{
		{name: "live"},
		{name: "dry run", dryRun: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, action := range actions {
				for _, mode := range modes {
					t.Run(action.name+"/"+mode.name, func(t *testing.T) {
						fake := &fpFake{present: true}
						keys := make([]string, 0, len(tc.apps))
						for _, a := range tc.apps {
							keys = append(keys, fpKey(a.Installation == "user", a.ApplicationID, a.Branch))
							u := flatpak.UpdateInfo{
								Name: a.Name, ApplicationID: a.ApplicationID, NewVersion: "2",
								Branch: a.Branch, Installation: a.Installation,
							}
							if a.Installation == "user" {
								fake.user = append(fake.user, a)
								fake.userUpd = append(fake.userUpd, u)
							} else {
								fake.system = append(fake.system, a)
								fake.systemUpd = append(fake.systemUpd, u)
							}
						}
						f, env, loop := fpStarted(t, fake, fpConfig(true, true, true), mode.dryRun)
						fake.set(func(k *fpFake) { k.userUpd, k.systemUpd = nil, nil })

						if action.uninstall {
							for _, key := range keys {
								f.Act(key, ActUninstall)
								fpConfirm(t, env, "Uninstall")
								loop.RunUntil(t, func() bool {
									return !env.Jobs.Busy() && !f.appsLoading && !f.updatesChecking
								})
							}
						} else {
							jobs := f.Source().Jobs(keys...)
							if len(jobs) != len(keys) {
								t.Fatalf("jobs = %d, want %d", len(jobs), len(keys))
							}
							env.enqueueSoftwareChange(jobs...)
							loop.RunUntil(t, func() bool {
								return !env.Jobs.Busy() && !f.appsLoading && !f.updatesChecking
							})
						}

						past, preview := "updated", "would be updated"
						if action.uninstall {
							past, preview = "uninstalled", "would be uninstalled"
						}
						want := make([]string, 0, len(tc.wantNames))
						for _, name := range tc.wantNames {
							if mode.dryRun {
								want = append(want, "[DRY-RUN] Preview: "+name+" "+preview+" — no changes made")
							} else {
								want = append(want, name+" "+past)
							}
						}
						if got := fpToasts(env); !slices.Equal(got, want) {
							t.Errorf("toasts = %q, want %q", got, want)
						}
					})
				}
			}
		})
	}
}

func TestFlatpakUpdateMessageKnowsAnInstalledCopyWithoutAnUpdate(t *testing.T) {
	const id = "org.example.Calculator"
	user := fpApp("Calculator", id, "1", "flathub", true)
	system := fpApp("Calculator", id, "1", "flathub", false)
	fake := &fpFake{
		present: true,
		user:    []flatpak.Application{user},
		system:  []flatpak.Application{system},
		userUpd: []flatpak.UpdateInfo{fpUpd("Calculator", id, "2", true)},
	}
	f, env, loop := fpStarted(t, fake, fpConfig(true, true, true), false)
	fake.set(func(k *fpFake) { k.userUpd = nil })

	f.Source().Update(fpKey(true, id, "stable"))
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.appsLoading && !f.updatesChecking })
	want := []string{"Calculator (your account) updated"}
	if got := fpToasts(env); !slices.Equal(got, want) {
		t.Errorf("toasts = %q, want %q", got, want)
	}
}

func TestFlatpakPartialFailureKeepsHealthyRows(t *testing.T) {
	fake := fpSample()
	fake.updUserErr = &flatpak.RemoteError{Remote: "gnome-nightly", Installation: "user", Err: errors.New("unreachable")}
	f, _, _ := fpStarted(t, fake, fpConfig(true, true, true), false)

	ss := f.Source().Status()
	if !strings.Contains(ss.Err, "the user installation could not be checked") || ss.Note != "" {
		t.Errorf("status = %+v", ss)
	}
	// The system installation answered: its rows are authoritative.
	if got := len(f.Source().Items()); got != 2 {
		t.Errorf("items = %d", got)
	}
}

func TestFlatpakRemoteFailureRefreshesOnlyHealthyRemotes(t *testing.T) {
	firefox := fpUpd("Firefox", "org.mozilla.firefox", "144.0.2", false)
	nightly := fpUpd("Bazaar", "io.github.kolunmi.Bazaar", "0.6.2", false)
	nightly.Origin = "nightly"
	gone := fpUpd("Flatseal", "com.github.tchx84.Flatseal", "2.3.2", false)
	fake := &fpFake{present: true, systemUpd: []flatpak.UpdateInfo{firefox, nightly, gone}}
	f, _, p := fpStarted(t, fake, fpConfig(false, false, true), false)

	refreshed := fpUpd("Firefox", "org.mozilla.firefox", "145", false)
	fake.set(func(k *fpFake) {
		k.systemUpd = []flatpak.UpdateInfo{refreshed} // Flatseal is really gone.
		k.updSysErr = &flatpak.RemoteError{Remote: "nightly", Installation: "system", Err: errors.New("unreachable")}
	})
	f.Source().Refresh()
	p.RunUntil(t, func() bool { return !f.updatesChecking })

	want := map[string]string{
		"flatpak:system:org.mozilla.firefox":      "145",
		"flatpak:system:io.github.kolunmi.Bazaar": "0.6.2",
	}
	if got := fpItemVersions(f.Source().Items()); !maps.Equal(got, want) {
		t.Errorf("rows after a remote failure = %v, want %v", got, want)
	}
	if ss := f.Source().Status(); !strings.Contains(ss.Err, "the system installation could not be checked") {
		t.Errorf("status = %+v, want the incomplete check to remain visible", ss)
	}
}

func TestFlatpakRemoteFailuresWithoutHealthyRowsRefreshHealthyRemotes(t *testing.T) {
	userNightly := fpUpd("User nightly", "org.example.UserNightly", "2", true)
	userNightly.Origin = "nightly"
	userHealthy := fpUpd("User healthy", "org.example.UserHealthy", "2", true)
	systemNightly := fpUpd("System nightly", "org.example.SystemNightly", "2", false)
	systemNightly.Origin = "nightly"
	systemHealthy := fpUpd("System healthy", "org.example.SystemHealthy", "2", false)
	fake := &fpFake{
		present:   true,
		userUpd:   []flatpak.UpdateInfo{userNightly, userHealthy},
		systemUpd: []flatpak.UpdateInfo{systemNightly, systemHealthy},
	}
	f, _, p := fpStarted(t, fake, fpConfig(false, false, true), false)

	fake.set(func(k *fpFake) {
		k.userUpd, k.systemUpd = nil, nil
		k.updUserErr = &flatpak.RemoteError{Remote: "nightly", Installation: "user", Err: errors.New("user unreachable")}
		k.updSysErr = &flatpak.RemoteError{Remote: "nightly", Installation: "system", Err: errors.New("system unreachable")}
	})
	f.Source().Refresh()
	p.RunUntil(t, func() bool { return !f.updatesChecking })

	want := map[string]string{
		"flatpak:user:org.example.UserNightly":     "2",
		"flatpak:system:org.example.SystemNightly": "2",
	}
	if got := fpItemVersions(f.Source().Items()); !maps.Equal(got, want) {
		t.Errorf("rows after empty healthy answers = %v, want only the failed remote's rows %v", got, want)
	}
	if ss := f.Source().Status(); !strings.Contains(ss.Err, "could not be fully checked") {
		t.Errorf("status = %+v, want the incomplete check to remain visible", ss)
	}
}

func TestFlatpakFailedInstallationKeepsRowsWhileTheOtherRefreshes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failUser   bool
		failedText string
		want       map[string]string
	}{
		{
			name:       "user query fails",
			failUser:   true,
			failedText: "the user installation could not be checked",
			want: map[string]string{
				"flatpak:user:org.blender.Blender":   "4.5.4",
				"flatpak:system:org.mozilla.firefox": "145",
			},
		},
		{
			name:       "system query fails",
			failedText: "the system installation could not be checked",
			want: map[string]string{
				"flatpak:user:org.blender.Blender":        "4.5.5",
				"flatpak:system:org.mozilla.firefox":      "144.0.2",
				"flatpak:system:io.github.kolunmi.Bazaar": "0.6.2",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fpFake{
				present: true,
				userUpd: []flatpak.UpdateInfo{
					fpUpd("Blender", "org.blender.Blender", "4.5.4", true),
				},
				systemUpd: []flatpak.UpdateInfo{
					fpUpd("Firefox", "org.mozilla.firefox", "144.0.2", false),
					fpUpd("Bazaar", "io.github.kolunmi.Bazaar", "0.6.2", false),
				},
			}
			f, _, p := fpStarted(t, fake, fpConfig(false, false, true), false)
			fake.set(func(k *fpFake) {
				if tc.failUser {
					k.userUpd, k.updUserErr = nil, errors.New("user down")
					k.systemUpd = []flatpak.UpdateInfo{fpUpd("Firefox", "org.mozilla.firefox", "145", false)}
					return
				}
				k.systemUpd, k.updSysErr = nil, errors.New("system down")
				k.userUpd = []flatpak.UpdateInfo{fpUpd("Blender", "org.blender.Blender", "4.5.5", true)}
			})
			f.Source().Refresh()
			p.RunUntil(t, func() bool { return !f.updatesChecking })

			if got := fpItemVersions(f.Source().Items()); !maps.Equal(got, tc.want) {
				t.Errorf("rows = %v, want %v", got, tc.want)
			}
			if ss := f.Source().Status(); !strings.Contains(ss.Err, tc.failedText) {
				t.Errorf("status = %+v, want it to name the failed installation", ss)
			}
		})
	}
}

func TestFlatpakGoodCheckReplacesRetainedRows(t *testing.T) {
	fake := &fpFake{
		present: true,
		userUpd: []flatpak.UpdateInfo{
			fpUpd("Blender", "org.blender.Blender", "4.5.4", true),
		},
		systemUpd: []flatpak.UpdateInfo{
			fpUpd("Firefox", "org.mozilla.firefox", "144.0.2", false),
		},
	}
	f, _, p := fpStarted(t, fake, fpConfig(false, false, true), false)
	fake.set(func(k *fpFake) {
		k.userUpd, k.updUserErr = nil, errors.New("user down")
		k.systemUpd = nil
	})
	f.Source().Refresh()
	p.RunUntil(t, func() bool { return !f.updatesChecking })

	fake.set(func(k *fpFake) {
		k.updUserErr, k.updSysErr = nil, nil
		k.systemUpd = []flatpak.UpdateInfo{fpUpd("Bazaar", "io.github.kolunmi.Bazaar", "0.6.3", false)}
	})
	f.Source().Refresh()
	p.RunUntil(t, func() bool { return !f.updatesChecking })

	want := map[string]string{"flatpak:system:io.github.kolunmi.Bazaar": "0.6.3"}
	if got := fpItemVersions(f.Source().Items()); !maps.Equal(got, want) {
		t.Errorf("rows after a fully good check = %v, want %v", got, want)
	}
	if ss := f.Source().Status(); ss.Err != "" || ss.Note != "1 update available" {
		t.Errorf("status = %+v", ss)
	}
}

func TestFlatpakInstalledRowStaysRetiredOnPartialReload(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(false, false, true), false)
	const installedKey = "flatpak:system:org.mozilla.firefox"
	fake.set(func(k *fpFake) {
		k.systemUpd = nil
		k.updSysErr = &flatpak.RemoteError{Remote: "flathub", Installation: "system", Err: errors.New("unreachable")}
	})

	f.Source().Update(installedKey)
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.updatesChecking })

	want := map[string]string{"flatpak:system:io.github.kolunmi.Bazaar": "0.6.2"}
	if got := fpItemVersions(f.Source().Items()); !maps.Equal(got, want) {
		t.Errorf("rows after the installed app's partial reload = %v, want only %v", got, want)
	}
	if slices.Contains(fpItemKeys(f.Source().Items()), installedKey) {
		t.Error("the just-installed update came back")
	}
}

func TestFlatpakNonAuthoritativeReloadKeepsKnownRows(t *testing.T) {
	fake := fpSample()
	f, _, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	before := fpItemKeys(f.Source().Items())

	fake.set(func(k *fpFake) {
		k.userUpd, k.systemUpd = nil, nil
		k.updUserErr, k.updSysErr = errors.New("user down"), errors.New("system down")
	})
	f.Source().Refresh()
	if !f.Source().Status().Checking {
		t.Fatal("Refresh did not start a check")
	}
	p.RunUntil(t, func() bool { return !f.updatesChecking })

	if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, before) {
		t.Errorf("a load that learned nothing replaced the rows: %v, want %v", got, before)
	}
	if ss := f.Source().Status(); ss.Err != "Could not check for updates" {
		t.Errorf("status = %+v", ss)
	}
	// The Apps table still offers the known updates.
	if f.Apps()[0].Update != "144.0.2" {
		t.Error("the known update left the Apps table")
	}

	// A check that works again replaces them.
	fake.set(func(k *fpFake) { k.updUserErr, k.updSysErr = nil, nil })
	f.Source().Refresh()
	p.RunUntil(t, func() bool { return !f.updatesChecking })
	if n := len(f.Source().Items()); n != 0 {
		t.Errorf("authoritative empty load kept %d rows", n)
	}
	if ss := f.Source().Status(); ss.Note != "All applications are up to date" || ss.Err != "" {
		t.Errorf("status = %+v", ss)
	}
}

func TestFlatpakLiveUpdateRemovesRowBeforeTheReload(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	apps0, upd0 := fake.counts()

	// The reload after the update waits, so the row's state is seen
	// before it publishes.
	gate := make(chan struct{})
	fake.set(func(k *fpFake) {
		k.gate = gate
		k.systemUpd = k.systemUpd[1:] // the server no longer offers Firefox
		k.system[0].Version = "144.0.2"
	})
	const key = "flatpak:system:org.mozilla.firefox"
	f.Source().Update(key)
	if !env.Jobs.Pending("flatpak", key) {
		t.Fatal("Update queued no job")
	}
	if e := f.Apps()[0]; !e.Busy {
		t.Error("the Apps row is not busy while its job runs")
	}
	f.Source().Update(key) // a second click while it runs queues nothing
	if q := env.Jobs.Queued(); len(q) != 0 {
		t.Errorf("a second update was queued: %v", q)
	}
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() })

	if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, []string{"flatpak:system:io.github.kolunmi.Bazaar"}) {
		t.Errorf("rows after the update = %v", got)
	}
	if !f.updatesChecking {
		t.Error("a live success did not reload")
	}
	if !slices.Equal(fake.updated, []string{"system:org.mozilla.firefox//stable"}) {
		t.Errorf("updated = %v", fake.updated)
	}
	if toasts := fpToasts(env); !slices.Equal(toasts, []string{"Firefox updated"}) {
		t.Errorf("toasts = %v", toasts)
	}

	// The reload fails everywhere: it learned nothing, so the rows stay as
	// the update left them, without Firefox.
	fake.set(func(k *fpFake) { k.updUserErr, k.updSysErr, k.systemUpd = errors.New("x"), errors.New("y"), nil })
	close(gate)
	p.RunUntil(t, func() bool { return !f.updatesChecking && !f.appsLoading })
	if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, []string{"flatpak:system:io.github.kolunmi.Bazaar"}) {
		t.Errorf("rows after a failed reload = %v", got)
	}
	apps1, upd1 := fake.counts()
	if upd1 != upd0+1 || apps1 != apps0+2 {
		t.Errorf("reloads: updates %d→%d, apps %d→%d", upd0, upd1, apps0, apps1)
	}
	if v := f.Apps()[0].Version; v != "144.0.2" {
		t.Errorf("the Apps table shows version %q after the update", v)
	}
}

func TestFlatpakFailedOrDryRunUpdateRestores(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dryRun bool
		err    error
		toast  string
	}{
		{"failure", false, errors.New("boom"), "Update failed: boom"},
		{"dry run", true, nil, "[DRY-RUN] Preview: Firefox would be updated — no changes made"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fpSample()
			fake.updateErr = tc.err
			f, env, p := fpStarted(t, fake, fpConfig(true, true, true), tc.dryRun)
			before := fpItemKeys(f.Source().Items())
			_, upd0 := fake.counts()

			const key = "flatpak:system:org.mozilla.firefox"
			f.Act(key, ActUpdate)
			p.RunUntil(t, func() bool { return !env.Jobs.Busy() })

			if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, before) {
				t.Errorf("rows = %v, want %v", got, before)
			}
			if f.updatesChecking || f.appsLoading {
				t.Error("a failure or a dry run reloaded")
			}
			if _, upd1 := fake.counts(); upd1 != upd0 {
				t.Error("the update list was queried again")
			}
			if env.Jobs.Pending("flatpak", key) || f.Apps()[0].Busy {
				t.Error("the row's control did not come back")
			}
			if jobs := f.Source().Jobs(key); len(jobs) != 1 {
				t.Error("the row cannot be updated again")
			}
			if toasts := fpToasts(env); !slices.Equal(toasts, []string{tc.toast}) {
				t.Errorf("toasts = %q", toasts)
			}
		})
	}
}

func TestFlatpakUnknownUpdateOutcomeKeepsRow(t *testing.T) {
	const id = "org.example.Calculator"
	for _, tc := range []struct {
		name          string
		installations []string
		target        string
		wantName      string
	}{
		{name: "single copy", installations: []string{"system"}, target: "system", wantName: "Calculator"},
		{name: "duplicate copies", installations: []string{"user", "system"}, target: "user", wantName: "Calculator (your account)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fpFake{present: true}
			for _, installation := range tc.installations {
				user := installation == "user"
				if user {
					fake.user = append(fake.user, fpApp("Calculator", id, "1", "flathub", true))
					if installation == tc.target {
						fake.userUpd = append(fake.userUpd, fpUpd("Calculator", id, "2", true))
					}
				} else {
					fake.system = append(fake.system, fpApp("Calculator", id, "1", "flathub", false))
					if installation == tc.target {
						fake.systemUpd = append(fake.systemUpd, fpUpd("Calculator", id, "2", false))
					}
				}
			}
			fake.updateErr = &flatpak.OutcomeUnknownError{AppID: id, Err: errors.New("info failed")}
			f, env, loop := fpStarted(t, fake, fpConfig(true, true, true), false)
			env.Activity, _ = activity.Open("", false)
			var logs strings.Builder
			previousLog := log.Writer()
			log.SetOutput(&logs)
			t.Cleanup(func() { log.SetOutput(previousLog) })
			before := fpItemKeys(f.Source().Items())
			apps0, updates0 := fake.counts()

			f.Source().Update(fpKey(tc.target == "user", id, "stable"))
			loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })

			if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, before) {
				t.Errorf("rows = %v, want %v", got, before)
			}
			wantMessage := "Could not confirm whether " + tc.wantName + " was updated: info failed"
			if got := fpToasts(env); !slices.Equal(got, []string{wantMessage}) {
				t.Errorf("toasts = %q, want %q", got, wantMessage)
			}
			history := env.Jobs.History()
			if len(history) != 1 || history[0].State != frostui.JobFailed || history[0].Err == nil || history[0].Err.Error() != wantMessage {
				t.Errorf("job history = %+v, want one failed job with error %q", history, wantMessage)
			}
			diagnostic := "Could not confirm whether " + id + " was updated: info failed"
			if !strings.Contains(logs.String(), diagnostic) {
				t.Errorf("diagnostic log = %q, want it to keep %q", logs.String(), diagnostic)
			}
			var console strings.Builder
			for _, line := range env.Console.Lines(nil, "") {
				console.WriteString(line.Text + "\n")
			}
			wantConsole := "Updating " + tc.wantName + " failed: " + diagnostic
			if !strings.Contains(console.String(), wantConsole) {
				t.Errorf("console = %q, want it to keep %q", console.String(), wantConsole)
			}
			if entries := env.Activity.Recent(10); len(entries) != 0 {
				t.Errorf("an unknown outcome recorded activity: %+v", entries)
			}
			if apps1, updates1 := fake.counts(); apps1 != apps0 || updates1 != updates0 {
				t.Errorf("an unknown outcome reloaded: apps %d→%d, updates %d→%d", apps0, apps1, updates0, updates1)
			}
		})
	}
}

func TestFlatpakNoOpUpdateKeepsRowsForEveryEntryPoint(t *testing.T) {
	for _, tc := range []struct {
		name       string
		run        func(*Flatpak, *updatesPage, string)
		wantToasts []string
	}{
		{
			name: "single update",
			run: func(f *Flatpak, _ *updatesPage, key string) {
				f.Source().Update(key)
			},
			wantToasts: []string{"Firefox was not updated"},
		},
		{
			name: "update all",
			run: func(f *Flatpak, page *updatesPage, _ string) {
				page.updateSource(f.Source())
			},
			wantToasts: []string{
				"Firefox was not updated",
				"Bazaar was not updated",
			},
		},
		{
			name: "update everything",
			run: func(_ *Flatpak, page *updatesPage, _ string) {
				page.updateEverything()
			},
			wantToasts: []string{
				"Firefox was not updated",
				"Bazaar was not updated",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fpSample()
			fake.updateUnchanged = true // the backend exits zero but changes no commit
			f, env, loop := fpStarted(t, fake, fpConfig(true, true, true), false)
			env.Activity, _ = activity.Open("", false)
			page := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{f.Source()} })
			before := fpItemKeys(f.Source().Items())
			apps0, updates0 := fake.counts()
			const key = "flatpak:system:org.mozilla.firefox"

			tc.run(f, page, key)
			loop.RunUntil(t, func() bool { return !env.Jobs.Busy() })

			if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, before) {
				t.Errorf("rows after a no-op update = %v, want %v", got, before)
			}
			if got := fpToasts(env); !slices.Equal(got, tc.wantToasts) {
				t.Errorf("toasts = %q, want %q", got, tc.wantToasts)
			}
			if entries := env.Activity.Recent(10); len(entries) != 0 {
				t.Errorf("a no-op update recorded activity: %+v", entries)
			}
			if apps1, updates1 := fake.counts(); apps1 != apps0 || updates1 != updates0 {
				t.Errorf("a no-op update reloaded: apps %d→%d, updates %d→%d", apps0, apps1, updates0, updates1)
			}
			history := env.Jobs.History()
			if len(history) != len(tc.wantToasts) {
				t.Fatalf("jobs = %d, want %d", len(history), len(tc.wantToasts))
			}
			for _, job := range history {
				if job.State != frostui.JobFailed || job.Err == nil || !strings.HasSuffix(job.Err.Error(), " was not updated") {
					t.Errorf("no-op job = state %v, error %v; want a plain not-updated result", job.State, job.Err)
				}
			}
		})
	}
}

func TestFlatpakSameVersionNewCommitIsAnUpdate(t *testing.T) {
	fake := fpSample()
	fake.systemUpd = fake.systemUpd[:1]
	fake.system[0].Version = fake.systemUpd[0].NewVersion // a rebuild keeps the version
	f, env, loop := fpStarted(t, fake, fpConfig(true, true, true), false)
	env.Activity, _ = activity.Open("", false)
	fake.set(func(k *fpFake) { k.systemUpd = nil }) // the new commit is no longer offered

	f.Source().Update("flatpak:system:org.mozilla.firefox")
	loop.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.updatesChecking && !f.appsLoading })

	if got := fpItemKeys(f.Source().Items()); len(got) != 0 {
		t.Errorf("rows after a new commit with the same version = %v, want none", got)
	}
	if got := fpToasts(env); !slices.Equal(got, []string{"Firefox updated"}) {
		t.Errorf("toasts = %q", got)
	}
	entries := env.Activity.Recent(10)
	if len(entries) != 1 || entries[0].Title != "Updated Firefox" ||
		entries[0].Detail != "org.mozilla.firefox → 144.0.2" {
		t.Errorf("activity = %+v, want one real update with its ID and version", entries)
	}
}

func TestFlatpakStaleGenerationsArePassedOver(t *testing.T) {
	f, _, _ := fpStarted(t, fpSample(), fpConfig(true, true, true), false)

	older := f.flatpakUpdatesRefresh.Begin()
	newer := f.flatpakUpdatesRefresh.Begin()
	f.applyUpdates(newer, fpUpdatesResult{present: true, updates: nil})
	f.applyUpdates(older, fpUpdatesResult{present: true,
		updates: []flatpak.UpdateInfo{fpUpd("Firefox", "org.mozilla.firefox", "145", false)}})
	if n := len(f.Source().Items()); n != 0 {
		t.Errorf("a stale update load published %d rows", n)
	}

	olderApps := f.appsRefresh.Begin()
	newerApps := f.appsRefresh.Begin()
	f.applyApps(newerApps, fpAppsResult{present: true, system: []flatpak.Application{fpApp("Firefox", "org.mozilla.firefox", "145", "flathub", false)}})
	f.applyApps(olderApps, fpAppsResult{present: true})
	if apps := f.Apps(); len(apps) != 1 || apps[0].Version != "145" {
		t.Errorf("a stale apps load published: %+v", apps)
	}
}

func TestFlatpakOverlappingReloadsKeepTheNewest(t *testing.T) {
	fake := fpSample()
	f, _, p := fpStarted(t, fake, fpConfig(false, false, true), false)

	gate, waiting := make(chan struct{}), make(chan struct{}, 1)
	fake.set(func(k *fpFake) { k.gate, k.waiting = gate, waiting })
	f.loadUpdates() // the older load waits at the gate with the old list
	<-waiting
	fake.set(func(k *fpFake) { k.gate, k.waiting = nil, nil; k.systemUpd = nil })
	f.loadUpdates() // the newer one finds nothing to update
	p.RunUntil(t, func() bool { return !f.updatesChecking })
	if n := len(f.Source().Items()); n != 0 {
		t.Fatalf("newest load left %d rows", n)
	}
	ran := p.Ran()
	fake.set(func(k *fpFake) {
		k.systemUpd = []flatpak.UpdateInfo{fpUpd("Firefox", "org.mozilla.firefox", "999", false)}
	})
	close(gate)
	p.RunUntil(t, func() bool { return p.Ran() > ran })
	if n := len(f.Source().Items()); n != 0 {
		t.Errorf("the overtaken load brought back %d rows", n)
	}
}

func TestFlatpakGroupsGateEveryLoad(t *testing.T) {
	fake := fpSample()
	f, _, _ := fpStarted(t, fake, fpConfig(false, false, false), false)
	if apps, upd := fake.counts(); apps != 0 || upd != 0 {
		t.Errorf("disabled groups loaded: apps %d, updates %d", apps, upd)
	}
	if f.Source() != nil || f.AppsStatus().Available || len(f.Apps()) != 0 {
		t.Error("disabled groups show")
	}
	f.RefreshApps()
	if f.appsLoading {
		t.Error("RefreshApps loaded with its groups off")
	}

	// Only the user installation: the system one is never listed.
	fake = fpSample()
	f, _, _ = fpStarted(t, fake, fpConfig(true, false, false), false)
	if apps := f.Apps(); len(apps) != 1 || apps[0].Kind != AppFlatpakUser {
		t.Errorf("user-only apps = %+v", apps)
	}
	if apps, _ := fake.counts(); apps != 1 {
		t.Errorf("listed %d installations", apps)
	}
}

func TestFlatpakMissingToolIsUnavailable(t *testing.T) {
	fake := fpSample()
	fake.present = false
	f, _, _ := fpStarted(t, fake, fpConfig(true, true, true), false)
	if apps, upd := fake.counts(); apps != 0 || upd != 0 {
		t.Errorf("listed without flatpak: %d %d", apps, upd)
	}
	if f.AppsStatus().Available || len(f.Apps()) != 0 {
		t.Error("apps are available without flatpak")
	}
	if ss := f.Source().Status(); ss.Available || len(f.Source().Items()) != 0 {
		t.Errorf("source = %+v", ss)
	}
}

func TestFlatpakListFailureKeepsItsInstallationRows(t *testing.T) {
	fake := fpSample()
	f, _, p := fpStarted(t, fake, fpConfig(true, true, false), false)
	fake.set(func(k *fpFake) { k.systemErr = errors.New("system list broke"); k.system = nil })
	f.RefreshApps()
	p.RunUntil(t, func() bool { return !f.appsLoading })
	if n := len(f.Apps()); n != 4 {
		t.Errorf("a failed list dropped rows: %d left", n)
	}
	if st := f.AppsStatus(); st.Err != "system installation: system list broke" {
		t.Errorf("err = %q", st.Err)
	}
}

// fpConfirm answers the confirmation on screen by clicking label.
func fpConfirm(t *testing.T, env *Env, label string) {
	t.Helper()
	if !env.Dialogs.Showing() {
		t.Fatal("no confirmation is up")
	}
	tt := ui.NewTester(env.Dialogs.View, 900, 700)
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v in %q", label, err, tt.Texts())
	}
	tt.Frame()
}

func TestFlatpakUninstallAsksThenRemoves(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	env.Activity, _ = activity.Open("", false)
	apps0, _ := fake.counts()
	const key = "flatpak:system:org.mozilla.firefox"

	f.Act(key, ActUninstall)
	if len(fake.removed) != 0 || env.Jobs.Busy() {
		t.Fatal("uninstall ran before the confirmation")
	}
	fpConfirm(t, env, "Cancel")
	if env.Dialogs.Showing() || env.Jobs.Busy() {
		t.Fatal("Cancel still uninstalled")
	}

	f.Act(key, ActUninstall)
	fpConfirm(t, env, "Uninstall")
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.appsLoading })
	if !slices.Equal(fake.removed, []string{"system:org.mozilla.firefox//stable"}) {
		t.Errorf("removed = %v", fake.removed)
	}
	if toasts := fpToasts(env); !slices.Equal(toasts, []string{"Firefox uninstalled"}) {
		t.Errorf("toasts = %v", toasts)
	}
	if apps1, _ := fake.counts(); apps1 != apps0+2 {
		t.Error("a live uninstall did not reload the apps")
	}
	if got := fpItemKeys(f.Source().Items()); slices.Contains(got, key) {
		t.Error("the uninstalled app still offers an update")
	}
	entries := env.Activity.Recent(10)
	if len(entries) != 1 || entries[0].Title != "Uninstalled Firefox" || entries[0].Detail != "org.mozilla.firefox" {
		t.Errorf("activity = %+v, want one removal with its ID", entries)
	}
}

// TestFlatpakUninstallRetiresAnUpdateCheckInFlight: an update check that
// began before a live uninstall still lists the app; it must not bring the
// removed row back. The check the uninstall starts decides.
func TestFlatpakUninstallRetiresAnUpdateCheckInFlight(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	const key = "flatpak:system:org.mozilla.firefox"

	// The older check waits at its gate; it reads the lists, Firefox's
	// update included, once the gate opens.
	older, olderWaiting := make(chan struct{}), make(chan struct{}, 1)
	fake.set(func(k *fpFake) { k.gate, k.waiting = older, olderWaiting })
	f.Source().Refresh()
	<-olderWaiting
	// Any later check waits at its own gate.
	newer, newerWaiting := make(chan struct{}), make(chan struct{}, 1)
	fake.set(func(k *fpFake) { k.gate, k.waiting = newer, newerWaiting })

	f.Act(key, ActUninstall)
	fpConfirm(t, env, "Uninstall")
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	if got := fpItemKeys(f.Source().Items()); slices.Contains(got, key) {
		t.Fatalf("the uninstalled app still offers an update: %v", got)
	}
	p.RunUntil(t, func() bool { return !f.appsLoading })

	// The older check answers with Firefox's update. It is the only worker
	// left that can post (a newer check waits at its own gate), so the next
	// post is its result: it publishes nothing.
	ran := p.Ran()
	close(older)
	p.RunUntil(t, func() bool { return p.Ran() > ran })
	if got := fpItemKeys(f.Source().Items()); slices.Contains(got, key) {
		t.Fatalf("the check that began before the uninstall brought its row back: %v", got)
	}
	select {
	case <-newerWaiting:
	case <-time.After(frostuitest.Timeout):
		t.Fatal("the live uninstall did not start a newer update check")
	}
	if !f.updatesChecking {
		t.Error("the overtaken check ended the newer one's check")
	}

	// The newer check began after the uninstall: it decides.
	fake.set(func(k *fpFake) { k.systemUpd = k.systemUpd[1:] })
	close(newer)
	p.RunUntil(t, func() bool { return !f.updatesChecking })
	if got := fpItemKeys(f.Source().Items()); !slices.Equal(got, []string{"flatpak:system:io.github.kolunmi.Bazaar"}) {
		t.Errorf("rows after the newer check = %v", got)
	}
	if ss := f.Source().Status(); ss.Note != "1 update available" {
		t.Errorf("status = %+v", ss)
	}
}

// TestFlatpakUninstallWithoutACheckInFlightDoesNotCheck: with no update
// check running, a live uninstall only drops the row; it starts no check.
func TestFlatpakUninstallWithoutACheckInFlightDoesNotCheck(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	_, upd0 := fake.counts()
	f.Act("flatpak:system:org.mozilla.firefox", ActUninstall)
	fpConfirm(t, env, "Uninstall")
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.appsLoading })
	if _, upd1 := fake.counts(); upd1 != upd0 || f.updatesChecking {
		t.Errorf("a live uninstall checked for updates: %d→%d, checking %t", upd0, upd1, f.updatesChecking)
	}
}

func TestFlatpakUninstallRefreshesCardStatusWithoutChecking(t *testing.T) {
	updIcons(t)
	for _, tc := range []struct {
		name   string
		err    error
		before string
		after  string
	}{
		{"complete check", nil, "1 update available", "All applications are up to date"},
		{"partial check", errors.New("user installation unavailable"),
			"1 update available; the user installation could not be checked",
			"No updates found in the system installation; the user installation could not be checked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fpSample()
			fake.systemUpd = fake.systemUpd[:1]
			fake.updUserErr = tc.err
			f, env, loop := fpStarted(t, fake, fpConfig(true, true, true), false)
			page := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{f.Source()} })
			tt := ui.NewTester(pageView(env, page), 1040, 720)
			t.Cleanup(tt.Close)
			if !tt.HasExactText(tc.before) {
				t.Fatalf("initial card is missing %q: %q", tc.before, tt.Texts())
			}
			_, checks := fake.counts()

			f.Act("flatpak:system:org.mozilla.firefox", ActUninstall)
			fpConfirm(t, env, "Uninstall")
			tt.Frame() // render while the uninstall is still in the job queue
			if jobs := f.Source().Jobs(); len(jobs) != 0 {
				t.Fatal("an app could still be queued for an update during its uninstall")
			}
			loop.RunUntil(t, func() bool { return !env.Jobs.Busy() && !f.appsLoading })
			if _, got := fake.counts(); got != checks || f.updatesChecking {
				t.Fatalf("uninstall started an update check: %d→%d, checking %t", checks, got, f.updatesChecking)
			}
			tt.Frame()
			if countText(tt, tc.after) != 1 || tt.HasExactText(tc.before) || tt.HasExactText("Up to date") {
				t.Errorf("want only %q in the card after uninstall: %q", tc.after, tt.Texts())
			}
			if tt.HasExactText("Firefox") {
				t.Errorf("the card kept the uninstalled app as an update: %q", tt.Texts())
			}
		})
	}
}

func TestFlatpakUninstallDryRunAndFailureChangeNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dryRun bool
		err    error
		toast  string
	}{
		{"dry run", true, nil, "[DRY-RUN] Preview: Blender would be uninstalled — no changes made"},
		{"failure", false, errors.New("in use"), "Uninstall failed: in use"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := fpSample()
			fake.removeErr = tc.err
			f, env, p := fpStarted(t, fake, fpConfig(true, true, true), tc.dryRun)
			apps0, upd0 := fake.counts()
			f.Act("flatpak:user:org.blender.Blender", ActUninstall)
			fpConfirm(t, env, "Uninstall")
			p.RunUntil(t, func() bool { return !env.Jobs.Busy() })
			if !slices.Equal(fake.removed, []string{"user:org.blender.Blender//stable"}) {
				t.Errorf("removed = %v", fake.removed)
			}
			if apps1, upd1 := fake.counts(); apps1 != apps0 || upd1 != upd0 || f.appsLoading {
				t.Error("reloaded after a dry run or a failure")
			}
			if n := len(f.Apps()); n != 4 {
				t.Errorf("rows = %d", n)
			}
			if toasts := fpToasts(env); !slices.Equal(toasts, []string{tc.toast}) {
				t.Errorf("toasts = %q", toasts)
			}
		})
	}
}

func TestFlatpakOpenLaunchesTheApp(t *testing.T) {
	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, false), true)
	f.Act("flatpak:user:org.blender.Blender", ActOpen)
	p.RunUntil(t, func() bool { return len(fake.launches()) == 1 })
	p.Settle(10 * time.Millisecond)
	if got := fake.launches(); !slices.Equal(got, []string{"org.blender.Blender"}) {
		t.Errorf("launched = %v", got)
	}
	if env.Jobs.Busy() {
		t.Error("Open queued a job")
	}
	if toasts := fpToasts(env); len(toasts) != 0 {
		t.Errorf("toasts after a launch = %v", toasts)
	}
	fake.set(func(k *fpFake) { k.launchErr = errors.New("desktop application not found") })
	f.Act("flatpak:user:org.blender.Blender", ActOpen)
	var toasts []string
	p.RunUntil(t, func() bool { toasts = append(toasts, fpToasts(env)...); return len(toasts) > 0 })
	if !slices.Equal(toasts, []string{"Failed to launch org.blender.Blender"}) {
		t.Errorf("toasts = %v", toasts)
	}
	// An unknown key does nothing.
	f.Act("flatpak:user:nope", ActOpen)
	p.Settle(10 * time.Millisecond)
	if got := fake.launches(); len(got) != 2 {
		t.Errorf("launched = %v", got)
	}
}

// TestFlatpakLaunchRunsOffTheUIThread: GIO's lookup and launch may block,
// so Open returns while the launch still runs on its goroutine, and only
// the UI thread's run of the posted result shows a failure, with GIO's
// reason in the log. The test goroutine is the UI thread (the loop runs
// posts on it): a launch that ran on it would hold Open until the fake's
// timeout and then be found finished while held.
func TestFlatpakLaunchRunsOffTheUIThread(t *testing.T) {
	logs := &syncBuffer{}
	prevOut := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	fake := fpSample()
	f, env, p := fpStarted(t, fake, fpConfig(true, true, false), false)
	gate := make(chan struct{})
	launching := make(chan string, 1)
	fake.set(func(k *fpFake) {
		k.launchGate, k.launching = gate, launching
		k.launchErr = errors.New(`frostui: desktop application "org.blender.Blender" not found or not launchable`)
	})

	f.Act("flatpak:user:org.blender.Blender", ActOpen)
	select {
	case id := <-launching:
		if id != "org.blender.Blender" {
			t.Errorf("launching %q", id)
		}
	case <-time.After(frostuitest.Timeout):
		t.Fatal("Open returned but no launch started")
	}
	// The launch is held: Open has returned and nothing came back yet.
	p.Flush()
	if toasts := fpToasts(env); len(toasts) != 0 {
		t.Errorf("toasts before the launch returned = %v", toasts)
	}
	if got := fake.launches(); len(got) != 0 {
		t.Errorf("launch finished while held: %v", got)
	}
	if env.Jobs.Busy() {
		t.Error("a launch queued a job")
	}

	close(gate)
	var toasts []string
	p.RunUntil(t, func() bool { toasts = append(toasts, fpToasts(env)...); return len(toasts) > 0 })
	if !slices.Equal(toasts, []string{"Failed to launch org.blender.Blender"}) {
		t.Errorf("toasts = %v", toasts)
	}
	if !strings.Contains(logs.String(), `Failed to launch app org.blender.Blender: frostui: desktop application "org.blender.Blender" not found or not launchable`) {
		t.Errorf("the log lacks the launch's reason:\n%s", logs.String())
	}
}

func TestFlatpakKeys(t *testing.T) {
	for _, tc := range []struct {
		user           bool
		id, branch, to string
	}{
		{false, "org.a.B", "stable", "flatpak:system:org.a.B"},
		{true, "org.a.B", "", "flatpak:user:org.a.B"},
		{true, "org.a.B", "beta", "flatpak:user:org.a.B//beta"},
	} {
		if got := fpKey(tc.user, tc.id, tc.branch); got != tc.to {
			t.Errorf("fpKey(%v, %q, %q) = %q, want %q", tc.user, tc.id, tc.branch, got, tc.to)
		}
	}
}

func TestFlatpakSystemUninstallExplainsAdministratorDenial(t *testing.T) {
	fake := fpSample()
	fake.removeErr = flatpak.ErrAdministratorRequired
	f, env, p := fpStarted(t, fake, fpConfig(true, true, true), false)
	f.Act("flatpak:system:org.mozilla.firefox", ActUninstall)
	fpConfirm(t, env, "Uninstall")
	p.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	if got := fpToasts(env); !slices.Equal(got, []string{"An administrator has to remove system apps."}) {
		t.Errorf("toasts = %q", got)
	}
}
