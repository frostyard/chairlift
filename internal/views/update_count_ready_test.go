package views

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/frostui"
)

func TestOverviewUpdatesFigureWhenImageReady(t *testing.T) {
	const staged = "2026.11.08"
	at := sysFixedNow.Add(-12 * time.Minute)
	apps := ovItems("app", 2, nil)
	unchecked := ovFake(SourceFlatpak, time.Time{})
	unchecked.st.Unknown, unchecked.st.NotChecked = true, true
	tap := ovFake(SourceBrew, at)
	tap.st.BrewUntrustedTaps = []string{"example/tap"}
	shutdown := ovFake(SourceFirmware, at)
	shutdown.st.Shutdown = true
	preparing := ovFake(SourceImage, at)
	preparing.st.Running = true
	for _, tc := range []struct {
		name      string
		stage     string
		srcs      []UpdateSource
		wantValue string
		wantNote  string
		wantTone  frostui.Tone
		wantHero  string
	}{
		{name: "nothing waiting", srcs: []UpdateSource{ovFake(SourceFlatpak, at)},
			wantValue: "0", wantNote: "up to date", wantTone: frostui.Success},
		{name: "ready only", stage: staged, srcs: []UpdateSource{ovFake(SourceFlatpak, at)},
			wantValue: "Ready", wantNote: "restart to finish", wantTone: frostui.Accent},
		{name: "preparing without a stage", srcs: []UpdateSource{preparing},
			wantValue: "0", wantNote: "preparing an update", wantTone: frostui.Neutral},
		{name: "preparing beside ready", stage: staged, srcs: []UpdateSource{preparing},
			wantValue: "Ready", wantNote: "preparing an update", wantTone: frostui.Accent},
		{name: "ready plus apps", stage: staged,
			srcs:      []UpdateSource{ovFake(SourceFlatpak, at, apps...)},
			wantValue: "2", wantNote: "across 1 source", wantTone: frostui.Accent},
		{name: "failed source", srcs: []UpdateSource{ovFail(SourceFlatpak, at)},
			wantValue: "0", wantNote: "could not check", wantTone: frostui.Warning},
		{name: "failed source beside ready", stage: staged,
			srcs:      []UpdateSource{ovFail(SourceFlatpak, at)},
			wantValue: "Ready", wantNote: "restart to finish", wantTone: frostui.Warning, wantHero: "could not check flatpak"},
		{name: "not checked", srcs: []UpdateSource{unchecked},
			wantValue: "0", wantNote: "not checked yet", wantTone: frostui.Neutral},
		{name: "not checked beside ready", stage: staged, srcs: []UpdateSource{unchecked},
			wantValue: "Ready", wantNote: "restart to finish", wantTone: frostui.Neutral, wantHero: "not checked yet"},
		{name: "untrusted tap beside ready", stage: staged, srcs: []UpdateSource{tap},
			wantValue: "Ready", wantNote: "1 untrusted tap", wantTone: frostui.Neutral},
		{name: "ready plus apps and untrusted tap", stage: staged,
			srcs:      []UpdateSource{ovFake(SourceFlatpak, at, apps...), tap},
			wantValue: "2", wantNote: "1 untrusted tap", wantTone: frostui.Neutral},
		{name: "checking beside ready", stage: staged, srcs: []UpdateSource{ovChecking(SourceFlatpak, at)},
			wantValue: "Ready", wantNote: "checking…", wantTone: frostui.Neutral},
		{name: "shutdown beside ready", stage: staged, srcs: []UpdateSource{shutdown},
			wantValue: "Ready", wantNote: "shut down to finish", wantTone: frostui.Neutral, wantHero: "Shut down to finish"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			groups := append([]string{"features_page/features_group", "problems_page/problems_system_group"}, sysAllGroups...)
			store, p, _ := ovStore(t, sysConfig(groups...), false, ovBootc(tc.stage))
			p.sources = func() []UpdateSource { return tc.srcs }
			ovFillLive(store.Live) // Use the full figure strip, including free space.
			store.Problems.loaded = true
			store.Features.probed, store.Features.loaded = true, true
			store.Features.features = []featureRow{{Name: "docker"}}
			tally := tallyUpdates(tc.srcs)
			tally.facts = p.s.Env.pageFacts(tc.srcs)
			var fig frostui.Figure
			for _, f := range p.figures(tally) {
				if f.Label == "Updates" {
					fig = f
				}
			}
			if fig.Value != tc.wantValue || fig.Note != tc.wantNote || fig.Tone != tc.wantTone {
				t.Errorf("Updates figure = %q %q (%v), want %q %q (%v)",
					fig.Value, fig.Note, fig.Tone, tc.wantValue, tc.wantNote, tc.wantTone)
			}
			shell := ovShell(store, p)
			var naturalWidth, lineHeight float32
			tt := ui.NewTester(func() {
				shell()
				// Measure in the same theme at the note size used by frostui.Figures.
				layout := ui.ShapeText(fig.Note, s.FontSize(frostui.TextSize(12)), 0)
				naturalWidth, lineHeight = layout.Width, layout.Height
			}, 1040, 840)
			t.Cleanup(tt.Close)
			ovHas(t, tt, "Features on", "Problems", "Free space")
			assertUpdateFigureNoteFits(t, tt, fig, naturalWidth, lineHeight)
			if tc.wantHero != "" {
				ovHas(t, tt, tc.wantHero)
			}
		})
	}
	// The ready tile still opens Updates, with "Ready" in its accessible name.
	_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, ovBootc(staged))
	p.sources = func() []UpdateSource { return []UpdateSource{ovFake(SourceFlatpak, at)} }
	var went string
	p.s.Env.SetNavigate(func(page string) { went = page })
	tt := ui.NewTester(ovView(p), 1360, 1500)
	t.Cleanup(tt.Close)
	if err := tt.Click("Updates: Ready"); err != nil {
		t.Fatal(err)
	}
	if went != navigation.Updates {
		t.Errorf("the Updates figure went to %q", went)
	}
}

// The Tester returns the full string even when its paint is ellipsized. Check
// its box in the actual strip against the width of the unabridged text.
func assertUpdateFigureNoteFits(t *testing.T, tt *ui.Tester, fig frostui.Figure, width, height float32) {
	t.Helper()
	button, ok := tt.AccessByRole(ui.RoleButton, "Updates: "+fig.Value)
	if !ok || button.Offscreen {
		t.Fatalf("Updates figure is not visible: %+v", button)
	}
	note, ok := tt.Find(fig.Note)
	if !ok || note.Empty() || !button.Bounds.Contains(note.Center()) {
		t.Fatalf("Updates figure does not show note %q inside %v: %v", fig.Note, button.Bounds, note)
	}
	if note.W < width || note.H > height+1 {
		t.Errorf("Updates note %q at 1040 px has %v; want one line with room for %gx%g", fig.Note, note, width, height)
	}
}
