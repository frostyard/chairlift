package views

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/frostyard/frostui"
)

func TestUpdatesKeepsCompletedBatchProgress(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source SourceID
		key    string
	}{
		{"Flatpak only", SourceFlatpak, fpKey(true, "firefox", "stable")},
		{"image after apps", SourceImage, imageItemKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, q, page, _, _, _, _ := updSetup(t)
			hold := make(chan struct{})
			defer close(hold)
			last := &frostui.Job{Source: string(tc.source), Key: tc.key, Run: func(context.Context, *frostui.Progress) error {
				<-hold
				return nil
			}}
			env.Jobs.Enqueue(
				&frostui.Job{Source: string(SourceFlatpak), Key: fpKey(true, "first", "stable")},
				&frostui.Job{Source: string(SourceFlatpak), Key: fpKey(true, "second", "stable")},
				&frostui.Job{Source: string(SourceFlatpak), Key: fpKey(true, "third", "stable")},
				last,
			)
			q.RunUntil(t, func() bool { return env.Jobs.Current() == last })
			tt := ui.NewTester(pageView(env, page), 1040, 720)
			defer tt.Close()
			ovHas(t, tt, "Job 4 of 4", "75%")
			bar, ok := tt.AccessByRole(ui.RoleProgress, "Update run progress")
			if !ok || bar.Now != 0.75 || env.Jobs.DisplayFraction() != 0.75 {
				t.Errorf("want batch progress of 75%%, got %+v, shared progress %v", bar, env.Jobs.DisplayFraction())
			}
		})
	}
}

func TestUpdatesCheckingOnlyHidesThePreviousImageNote(t *testing.T) {
	_, image, features, view := updEmptyPage(t, SourceStatus{Checking: true}, SourceStatus{Checking: true})
	image.status.Note = "Earlier system image result"
	features.status.Note = "Prior features note"
	tt := view()
	ovHas(t, tt, features.status.Note)
	ovHasNot(t, tt, image.status.Note)
}

func TestUpdatesUnrelatedBatchFinishedOffPage(t *testing.T) {
	env, q := updEnv(t, false)
	brew := &updFake{env: env, id: SourceBrew, title: "Homebrew", status: SourceStatus{CheckedAt: env.Now()}}
	page := newUpdatesPage(env, func() []UpdateSource { return []UpdateSource{brew} })
	env.Jobs.Enqueue(&frostui.Job{Source: string(SourceBrew), Key: brewKey("formula", "gh"), Title: "Uninstalling gh"})
	q.RunUntil(t, func() bool { return !env.Jobs.Busy() })
	tt := ui.NewTester(pageView(env, page), 1040, 720)
	defer tt.Close()
	ovHasNot(t, tt, "Update run", "Last run:")
}
