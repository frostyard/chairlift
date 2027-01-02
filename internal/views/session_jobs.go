package views

import (
	"context"

	"github.com/frostyard/frostui"
)

// sessionJobs adds an optional session inhibitor to the existing serial
// queue. The queue still owns scheduling, cancellation and completion.
// Queue methods (including onIdle) run on the UI thread.
type sessionJobs struct {
	*frostui.Jobs
	inhibit        func() func()
	onImageRequest func()
	batch          *sessionBatch
	closing        <-chan struct{}
	lastBatch      []*frostui.Job
}

// sessionBatch is shared by the workers of one serial batch. Each worker
// finishes before the queue starts the next worker or calls onIdle.
type sessionBatch struct {
	closing   <-chan struct{}
	attempted bool
	release   func()
}

// SetJobInhibitor installs the live session hook before submitting jobs.
func (e *Env) SetJobInhibitor(inhibit func() func()) {
	if !e.DryRun {
		e.Jobs.inhibit = inhibit
	}
}

func (q *sessionJobs) Enqueue(jobs ...*frostui.Job) { q.enqueue(false, jobs...) }

// enqueueSoftwareChange covers the software install and update paths, not firmware,
// maintenance, app removal or other edits to the package managers' settings.
func (e *Env) enqueueSoftwareChange(jobs ...*frostui.Job) { e.Jobs.enqueue(true, jobs...) }

func (q *sessionJobs) enqueue(installing bool, jobs ...*frostui.Job) {
	for _, j := range jobs {
		if j.Source == string(SourceImage) && q.onImageRequest != nil {
			q.onImageRequest()
			break
		}
	}
	if q.inhibit != nil && len(jobs) > 0 {
		if q.batch == nil {
			q.batch = &sessionBatch{closing: q.closing}
		}
		batch, inhibit := q.batch, q.inhibit
		for _, j := range jobs {
			run := j.Run
			protect := installing && j.Source != string(SourceFirmware)
			j.Run = func(ctx context.Context, p *frostui.Progress) error {
				if protect {
					// An immediately preceding batch may still be releasing on
					// its worker. Never have two inhibitors at once.
					if batch.closing != nil {
						<-batch.closing
						batch.closing = nil
					}
					if !batch.attempted {
						batch.attempted = true
						batch.release = inhibit()
					}
				} else {
					batch.stop() // a different kind of job follows the installs
				}
				if run != nil {
					return run(ctx, p)
				}
				return nil
			}
		}
	}
	q.Jobs.Enqueue(jobs...)
}

func (b *sessionBatch) stop() {
	if b.release != nil {
		b.release()
		b.release = nil
	}
	b.attempted = false
}

// latestBatch supplies Updates with the newest batch, even one that finished
// before the page opened.
func (q *sessionJobs) latestBatch() []*frostui.Job {
	if batch := q.BatchJobs(); len(batch) > 0 {
		return batch
	}
	return q.lastBatch
}

// DisplayFraction is the batch bar's value, or -1 while the running job
// has not reported a measurement. The count of finished jobs is no estimate
// of how far an unmeasured job has got.
func (q *sessionJobs) DisplayFraction() float64 {
	if j := q.Current(); j != nil && j.Fraction < 0 {
		return -1
	}
	return q.BatchFraction()
}

func (q *sessionJobs) currentImage() *frostui.Job {
	if j := q.Current(); j != nil && isImageStageJob(j) {
		return j
	}
	return nil
}

func isImageStageJob(j *frostui.Job) bool {
	return j.Source == string(SourceImage) && j.Key == imageItemKey
}

func (q *sessionJobs) onIdle(jobs []*frostui.Job) {
	q.lastBatch = jobs
	batch := q.batch
	q.batch = nil
	if batch == nil || batch.release == nil {
		return
	}
	closed := make(chan struct{})
	q.closing = closed
	go func() {
		defer close(closed)
		batch.stop()
	}()
}
