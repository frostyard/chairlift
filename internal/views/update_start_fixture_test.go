package views

import (
	"testing"
	"time"

	"github.com/frostyard/chairlift/internal/sysinfo"
	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/frostui"
)

// UpdateWindow drives a features update in the window of the external test.
type UpdateWindow struct {
	Store *Store
	// Publish posts a live sample.
	Publish func(sysinfo.Sample)
	// Finish ends the update; err is the service's answer.
	Finish func(err error)
	// Elapse lets updateStartDelay pass for every wait begun so far.
	Elapse func()
	// Updating reports whether the service has the call.
	Updating func() bool
	// Pass moves the clock, which the shown uptime follows.
	Pass func(time.Duration)
}

// UpdateWindowFixture is a Store with one feature update to install, a
// booted and a staged image, and an update that waits for Finish.
func UpdateWindowFixture(t *testing.T, post func(func()), settle func()) *UpdateWindow {
	t.Helper()
	ovIcons(t)
	cfg := sysConfig("updates_page/bootc_updates_group", "system_page/health_group", "features_page/features_group")
	env := NewEnv(cfg, false, post)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	env.Now = func() time.Time { return now }
	store := NewStore(env)
	store.SourcesOverride = func() []UpdateSource { return nil }
	store.System.applyFacts(hostFacts{uptime: 5 * time.Minute, uptimeOK: true})
	store.System.info.Booted = Deployment{Version: "20261223164626", Present: true}
	store.System.info.Staged = Deployment{Version: "next", Present: true}
	store.Live.history = true

	hold := make(chan struct{})
	fake := &fakeUpdex{features: snowFeatures(), checks: snowChecks(), hold: hold, results: []updex.FeatureUpdate{{
		Feature: "docker", Results: []updex.TransferUpdate{{Component: "docker", Downloaded: true, Installed: true, Linked: true}},
	}}}
	fake.install(store.Features)
	var waits []func()
	store.Features.started.after = func(_ time.Duration, fn func()) { waits = append(waits, fn) }
	store.Features.Start()
	settle()

	ended := false
	finish := func(err error) {
		if !ended {
			ended = true
			fake.set(func(f *fakeUpdex) { f.updateErr = err })
			close(hold)
		}
	}
	t.Cleanup(func() { finish(nil) })
	return &UpdateWindow{
		Store:   store,
		Publish: store.Live.sampler().publish,
		Finish:  finish,
		Pass:    func(d time.Duration) { now = now.Add(d) },
		Updating: func() bool {
			job := env.Jobs.Current()
			return job != nil && job.State == frostui.JobRunning && fake.count("update") == 1
		},
		Elapse: func() {
			due := waits
			waits = nil
			for _, fn := range due {
				env.Post(fn)
			}
		},
	}
}
