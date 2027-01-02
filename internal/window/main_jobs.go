package window

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
)

// railJobCard uses the kit's card except during an image request with
// nothing measurable to show. The kit's empty track would look stuck then.
func (m *Main) railJobCard() {
	jobs := m.Env.Jobs
	ui.DynamicOn(func() bool { return jobs.DisplayFraction() < 0 }, func(unmeasuredImage bool) {
		if !unmeasuredImage {
			frostui.JobCard(jobs.Jobs)
			return
		}
		job := ui.Untrack(jobs.Current)
		frostui.Card().Role(ui.RoleStatus).Label(job.Title).
			Style(s.Gap(frostui.SpaceS), s.Padding(frostui.SpaceS, frostui.SpaceM)).Children(func() {
			ui.Row().Style(s.Gap(frostui.SpaceS), s.Align(s.Center)).Children(func() {
				ui.Spinner().Label("Working")
				frostui.Muted(job.Title).Style(s.TextColor(s.Palette.Text), s.FontWeight(s.Bold), s.Grow(1), s.Wrap(true))
				ui.DynamicOn(jobs.Stopping, func(stopping bool) {
					if !stopping {
						stop := "Stop: drop the queued jobs; this one cannot be stopped and finishes first"
						frostui.IconButton("process-stop", stop).OnClick(jobs.CancelAll)
					}
				})
			})
			ui.ProgressBar(-1.0).Label("Progress")
			frostui.Caption(func() string {
				if jobs.Stopping() {
					return "Finishing; the queued jobs were dropped"
				}
				if cur := jobs.Current(); cur != nil && cur.Status != "" {
					return cur.Status
				}
				done, total := jobs.Batch()
				return fmt.Sprintf("Job %d of %d", min(done+1, total), total)
			}).Style(s.Wrap(true))
		})
	})
}
