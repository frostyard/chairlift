package views

import "testing"

func TestSystemFocusFindsAnUpdateStartedAfterOpening(t *testing.T) {
	env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
	f := newSysFake()
	f.bootcHost, f.bootcScript = true, true
	f.status = sysBootcStatus("2026.11.05", "", "")
	s := sysStart(t, env, q, f)
	src := s.Source()

	// The window opened while idle. An external update takes the lock
	// while the user is away, without any request from this window.
	f.mu.Lock()
	f.stagerActive = true
	f.mu.Unlock()
	if src.Status().Running {
		t.Fatal("the opening read reported an update before it started")
	}
	s.RefreshImageOnFocus()
	q.until(t, "the focus read to find the running update", func() bool { return src.Status().Running })
	if len(src.Jobs(imageItemKey)) != 0 {
		t.Fatal("the window offers to start a second update")
	}

	// The existing observer follows a known run until release.
	f.mu.Lock()
	f.status = sysBootcStatus("2026.11.05", "2026.11.08", "")
	f.stagerActive = false
	f.mu.Unlock()
	q.until(t, "the update to finish", func() bool { return !src.Status().Running })
	if st := src.Status(); !st.Restart || st.Err != "" {
		t.Fatalf("after the external update: %+v; want ready for restart", st)
	}
	if _, stages := f.counts(); stages != 0 {
		t.Fatalf("the observer started %d updates, want none", stages)
	}
}

func TestSystemFocusShowsAnUpdateFinishedWhileAway(t *testing.T) {
	env, q := sysEnv(t, sysConfig(sysAllGroups...), false)
	f := newSysFake()
	f.bootcHost, f.bootcScript = true, true
	f.status = sysBootcStatus("2026.11.05", "", "")
	s := sysStart(t, env, q, f)

	f.mu.Lock()
	f.status = sysBootcStatus("2026.11.05", "2026.11.08", "")
	f.mu.Unlock()
	s.RefreshImageOnFocus()
	s.RefreshImageOnFocus() // Coalesce a return while the first read is pending.
	q.until(t, "the focus read to finish", func() bool { return !s.checking })
	if st := s.Source().Status(); !st.Restart || st.Running || st.Err != "" {
		t.Fatalf("after returning: %+v; want ready for restart", st)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lockReads != 2 || f.statusReads != 2 || f.stages != 0 || s.stopImageObservation != nil {
		t.Fatalf("lock reads=%d, status reads=%d, requests=%d, observing=%v; want one read at opening and one on focus, no request or follow-up",
			f.lockReads, f.statusReads, f.stages, s.stopImageObservation != nil)
	}
}
