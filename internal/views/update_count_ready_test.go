package views

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/navigation"
	"github.com/frostyard/frostui"
)

func TestOverviewUpdatesFigureWhenImageReady(t *testing.T) {
	staged := func(s string) *sysFake { return ovBootc(s) }
	at := sysFixedNow.Add(-12 * time.Minute)
	apps := func(n int) []UpdateItem { return ovItems("app", n, nil) }
	for _, tc := range []struct {
		name      string
		stage     string
		srcs      []UpdateSource
		wantValue string
		wantNote  string
		wantTone  frostui.Tone
	}{
		{name: "nothing waiting", srcs: []UpdateSource{ovFake(SourceFlatpak, at)},
			wantValue: "0", wantNote: "up to date", wantTone: frostui.Success},
		{name: "ready only", stage: "2026.11.08", srcs: []UpdateSource{ovFake(SourceFlatpak, at)},
			wantValue: "Ready", wantNote: "restart to finish", wantTone: frostui.Accent},
		{name: "preparing stays", stage: "2026.11.08", srcs: []UpdateSource{func() UpdateSource {
			s := ovFake(SourceImage, at)
			s.st.Running = true
			return s
		}()},
			wantValue: "0", wantNote: "preparing an update", wantTone: frostui.Neutral},
		{name: "ready plus apps", stage: "2026.11.08",
			srcs:      []UpdateSource{ovFake(SourceFlatpak, at, apps(2)...)},
			wantValue: "2", wantNote: "1 source · OS restart", wantTone: frostui.Accent},
		{name: "failed source", srcs: []UpdateSource{ovFail(SourceFlatpak, at)},
			wantValue: "0", wantNote: "could not check", wantTone: frostui.Warning},
		{name: "failed source beside ready", stage: "2026.11.08",
			srcs:      []UpdateSource{ovFail(SourceFlatpak, at)},
			wantValue: "Ready", wantNote: "restart to finish", wantTone: frostui.Warning},
		{name: "not checked", srcs: []UpdateSource{func() UpdateSource {
			s := ovFake(SourceFlatpak, time.Time{})
			s.st.Unknown, s.st.NotChecked = true, true
			return s
		}()},
			wantValue: "0", wantNote: "not checked yet", wantTone: frostui.Neutral},
		{name: "not checked beside ready", stage: "2026.11.08",
			srcs: []UpdateSource{func() UpdateSource {
				s := ovFake(SourceFlatpak, time.Time{})
				s.st.Unknown, s.st.NotChecked = true, true
				return s
			}()},
			wantValue: "Ready", wantNote: "restart to finish", wantTone: frostui.Neutral},
		{name: "ready plus apps and untrusted tap", stage: "2026.11.08",
			srcs: []UpdateSource{func() UpdateSource {
				s := ovFake(SourceFlatpak, at, apps(2)...)
				s.st.BrewUntrustedTaps = []string{"example/tap"}
				return s
			}()},
			wantValue: "2", wantNote: "1 untrusted tap · OS restart", wantTone: frostui.Neutral},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, staged(tc.stage))
			p.sources = func() []UpdateSource { return tc.srcs }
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
			tt := ui.NewTester(ovView(p), 1360, 1500)
			t.Cleanup(tt.Close)
			if !tt.HasText(fig.Note) {
				t.Errorf("Overview does not show %q: %q", fig.Note, tt.Texts())
			}
		})
	}
	// The ready tile still opens Updates, with "Ready" in its accessible name.
	_, p, _ := ovStore(t, sysConfig(sysAllGroups...), false, staged("2026.11.08"))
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
