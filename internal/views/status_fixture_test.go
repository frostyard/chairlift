package views

import (
	"testing"
	"time"

	"github.com/frostyard/chairlift/internal/sysinfo"
)

// StatusWindowFixture supplies facts and sampler posts for the external
// Main.View test without starting host readers or adding production seams.
func StatusWindowFixture(t *testing.T, post func(func()), clock func() time.Time) (*Store, func(sysinfo.Sample)) {
	t.Helper()
	ovIcons(t)
	env := NewEnv(sysConfig("updates_page/bootc_updates_group", "system_page/health_group"), false, post)
	env.Now = clock
	store := NewStore(env)
	store.SourcesOverride = func() []UpdateSource { return nil }
	store.System.applyFacts(hostFacts{uptime: 10 * time.Minute, uptimeOK: true})
	store.System.info.Staged = Deployment{Version: "next", Present: true}
	store.Live.history = true
	return store, store.Live.sampler().publish
}
