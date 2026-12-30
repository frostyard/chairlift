package views

import (
	"context"
	"log"
	"time"

	"github.com/frostyard/chairlift/internal/bootc"
)

const (
	imageRunningText = "An update is running"
	imageRuntimePoll = 2 * time.Second
)

// RefreshImageOnFocus looks for changes made outside the window. Let any
// in-flight observation or ordinary check finish. A local job owns its errors;
// an unanswered request can still reconcile with fresh deployment evidence.
func (s *System) RefreshImageOnFocus() {
	ctx := s.windowCtx
	if ctx == nil || ctx.Err() != nil || s.checking || s.stopImageObservation != nil ||
		(s.stageErr != "" && !s.deps.unansweredRequest) || s.env.Jobs.Pending(string(SourceImage), imageItemKey) ||
		s.env.Jobs.Pending(maintSource, snowRollbackKey) {
		return
	}
	s.observeImage(ctx)
}

// observeImage reads local status without requesting an update. It follows
// only a run already found; there is no polling for new runs.
func (s *System) observeImage(ctx context.Context) {
	if !s.wantsDeployments() {
		return
	}
	ctx, s.stopImageObservation = context.WithCancel(ctx)
	s.checking = true
	// A running stager is not an answer to the request that lost its
	// reply. Its status must not suppress that request's warning.
	follow := s.stageErr == ""
	discardedStage := s.discardedStage
	go func() {
		// Sample the lock before deployments, so an already released lock
		// cannot leave us showing a deployment snapshot from before release.
		running, err := s.stagerRunning()
		if err != nil {
			log.Printf("system update lock status: %v", err)
		}
		read := func() deployments {
			readCtx, cancel := context.WithTimeout(ctx, bootc.DefaultTimeout)
			defer cancel()
			return s.readImage(readCtx, discardedStage)
		}
		d := read()
		running = follow && running && d.kind == KindBootc
		s.postObservedImage(ctx, d, running)
		if !running {
			return
		}

		tick := time.NewTicker(imageRuntimePoll)
		defer tick.Stop()
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				running, err := s.stagerRunning()
				if err == nil && !running && ctx.Err() == nil {
					s.postObservedImage(ctx, read(), false)
					return
				}
			}
		}
	}()
}

func (s *System) postObservedImage(ctx context.Context, d deployments, running bool) {
	s.env.postUI(func() {
		// Also reject results already posted when the request was submitted.
		if ctx.Err() != nil {
			return
		}
		s.checking, s.imageRunning = false, running
		if !running {
			s.endImageObservation()
		}
		s.applyDeployments(d)
		s.env.Changed()
	})
}

// endImageObservation hands ownership to the normal request path. The job's
// reply and the ordinary deployment reads are now the only sources of state.
func (s *System) endImageObservation() {
	if s.stopImageObservation == nil {
		return
	}
	s.stopImageObservation()
	s.stopImageObservation = nil
	s.checking, s.imageRunning = false, false
}
