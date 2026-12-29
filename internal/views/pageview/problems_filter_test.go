package pageview

import (
	"slices"
	"testing"

	"github.com/frostyard/chairlift/internal/problems"
)

func TestFilterProblemsUsesNamesKindsAndDetails(t *testing.T) {
	items := []problems.Item{
		{ID: "crash", Kind: problems.KindCrash, KnownKind: true, Local: problems.Local{ExePath: "/build-42/Sidecar"},
			Fields: []problems.Field{{Name: "signal", Display: "SIGABRT", Valid: true}}},
		{ID: "app", Kind: problems.KindAppProblem, KnownKind: true, Local: problems.Local{Message: "Lost connection"},
			Fields: []problems.Field{{Name: "app_id", Value: "org.frostyard.Frostmail", Display: "org.frostyard.Frostmail", Valid: true}}},
		{ID: "unknown", Kind: "new_system_kind"},
	}
	for _, tt := range []struct {
		query string
		want  []string
	}{
		{"  SIDECAR  sigabrt ", []string{"crash"}},
		{"build-42", []string{"crash"}},
		{"FROSTMAIL connection", []string{"app"}},
		{"app_problem", []string{"app"}},
		{"new system kind", []string{"unknown"}},
		{"sidecar connection", nil},
		{" \t ", []string{"crash", "app", "unknown"}},
	} {
		t.Run(tt.query, func(t *testing.T) {
			var ids []string
			for _, it := range FilterProblems(items, tt.query) {
				ids = append(ids, it.ID)
			}
			if !slices.Equal(ids, tt.want) {
				t.Fatalf("matched %v, want %v", ids, tt.want)
			}
		})
	}
}
