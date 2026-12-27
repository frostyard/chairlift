package views

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/frostyard/chairlift/internal/updex"
	"github.com/frostyard/frostui"
)

// UpdateWindow drives a features update in the window of the external test.
type UpdateWindow struct {
	Store *Store
	// Finish ends the update; err is the service's answer.
	Finish func(err error)
	// Elapse lets d pass for the waits of the spoken start.
	Elapse func(d time.Duration)
	// Updating reports whether the service has the call.
	Updating func() bool
}

// UpdateWindowFixture is a Store with one feature update to install, and an
// update that waits for Finish.
func UpdateWindowFixture(t *testing.T, post func(func()), settle func()) *UpdateWindow {
	t.Helper()
	ovIcons(t)
	env := NewEnv(sysConfig("features_page/features_group"), false, post)
	store := NewStore(env)

	hold := make(chan struct{})
	fake := &fakeUpdex{features: snowFeatures(), checks: snowChecks(), hold: hold, results: []updex.FeatureUpdate{{
		Feature: "docker", Results: []updex.TransferUpdate{{Component: "docker", Downloaded: true, Installed: true, Linked: true}},
	}}}
	fake.install(store.Features)
	var elapsed time.Duration
	type wait struct {
		due time.Duration
		fn  func()
	}
	var waits []wait
	store.Features.started.after = func(d time.Duration, fn func()) {
		waits = append(waits, wait{elapsed + d, fn})
	}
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
		Store:  store,
		Finish: finish,
		Elapse: func(d time.Duration) {
			elapsed += d
			for len(waits) > 0 && waits[0].due <= elapsed {
				env.Post(waits[0].fn)
				waits = waits[1:]
			}
		},
		Updating: func() bool {
			job := env.Jobs.Current()
			return job != nil && job.State == frostui.JobRunning && fake.count("update") == 1
		},
	}
}

// The window tests replace the timer; this is the real one.
func TestUpdateStartTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		posts := make(chan func(), 1)
		env := NewEnv(sysConfig(), false, func(fn func()) { posts <- fn })
		var spoken []string
		env.SetAnnouncer(func(text string) { spoken = append(spoken, text) })
		began := time.Now()
		newUpdateStart(env).setRunning(true)
		(<-posts)()
		if waited := time.Since(began); waited != updateStartDelay || len(spoken) != 1 {
			t.Errorf("after %v: spoken = %q, want the start after %v", waited, spoken, updateStartDelay)
		}
	})
}
