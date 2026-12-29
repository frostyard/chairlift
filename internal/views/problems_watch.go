package views

import (
	"context"
	"os"
	"time"

	"github.com/frostyard/chairlift/internal/problems"
)

const systemResultsPoll = 5 * time.Second

// systemResultStamp tracks the snosi-health results file without parsing it
// or running commands on every poll. snosi-health publishes by rename.
type systemResultStamp struct {
	info    os.FileInfo
	missing bool
}

func statSystemResults(path string) systemResultStamp {
	info, err := os.Stat(path)
	return systemResultStamp{info: info, missing: os.IsNotExist(err)}
}

func (s systemResultStamp) same(other systemResultStamp) bool {
	if s.info == nil || other.info == nil {
		return s.info == nil && other.info == nil && s.missing == other.missing
	}
	return os.SameFile(s.info, other.info) && s.info.ModTime().Equal(other.info.ModTime()) &&
		s.info.Size() == other.info.Size() && s.info.Mode() == other.info.Mode()
}

// WatchSystemResults begins polling while the main window is open. It runs
// after Start, on the UI thread, and stops when the window cancels ctx.
func (p *Problems) WatchSystemResults(ctx context.Context) {
	if !p.systemOn {
		return
	}
	path := problems.DecideFixtures(p.getenv(problems.FixturesEnv), p.env.DryRun).SystemPath()
	post := p.env.postUI
	go func() {
		tick := time.NewTicker(systemResultsPoll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				stamp := statSystemResults(path)
				// Compare against the last load, not the last poll. A poll that
				// overlaps a load can skip it; the next poll checks again.
				post(func() {
					if ctx.Err() == nil && p.loaded && !p.loading && !p.systemStamp.same(stamp) {
						p.loadProblems(problemsSystemRefresh)
					}
				})
			}
		}
	}()
}
