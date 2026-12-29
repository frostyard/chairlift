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

// observeImageOnOpen reads local status without requesting an update. Only
// follow a run found on opening; an idle window has no background polling.
func (s *System) observeImageOnOpen(ctx context.Context) {
	if !s.wantsDeployments() {
		return
	}
	ctx, s.stopImageObservation = context.WithCancel(ctx)
	s.checking = true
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
			return s.readDeployments(readCtx)
		}
		d := read()
		running = running && d.kind == KindBootc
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
