package pageview

import (
	"slices"
	"testing"

	"github.com/frostyard/chairlift/internal/problems"
)

const routineDiskUnlockDetail = `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":2}`

func parsedDiskUnlockItem(t *testing.T, detail string) problems.Item {
	t.Helper()
	doc := `{"format":1,"schema":"frostyard.problem/1","problems":[` +
		`{"id":"955a8fafd851cd82","kind":"tpm_unlock","detail":` + detail +
		`,"first_seen":"2026-11-05T02:56:37Z","last_seen":"2026-11-05T02:56:37Z"}]}`
	file := problems.ParseSystem([]byte(doc))
	if file.Outcome != problems.SourceOK || len(file.Items) != 1 {
		t.Fatalf("ParseSystem() = outcome %s, %d items, error %v", file.Outcome, len(file.Items), file.Err)
	}
	return file.Items[0]
}

func TestFilterRoutineDiskUnlocks(t *testing.T) {
	tests := []struct {
		name      string
		detail    string
		wantShown bool
	}{
		{
			name:   "zero retries",
			detail: `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":0}`,
		},
		{
			name:   "one retry",
			detail: `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":1}`,
		},
		{
			name:   "two retries",
			detail: routineDiskUnlockDetail,
		},
		{
			name:   "nine retries",
			detail: `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":9}`,
		},
		{
			name:      "ten retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":10}`,
			wantShown: true,
		},
		{
			name:      "eleven retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":11}`,
			wantShown: true,
		},
		{
			name:      "passphrase",
			detail:    `{"outcome":"passphrase","tpm_rc":"PCR_CHANGED","retries":2}`,
			wantShown: true,
		},
		{
			name:      "recovery key",
			detail:    `{"outcome":"recovery_key","tpm_rc":"PCR_CHANGED","retries":2}`,
			wantShown: true,
		},
		{
			name:      "another outcome",
			detail:    `{"outcome":"other","tpm_rc":"PCR_CHANGED","retries":2}`,
			wantShown: true,
		},
		{
			name:      "policy failure",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"POLICY_FAIL","retries":2}`,
			wantShown: true,
		},
		{
			name:      "lockout",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"LOCKOUT","retries":2}`,
			wantShown: true,
		},
		{
			name:      "another TPM result",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"other","retries":2}`,
			wantShown: true,
		},
		{
			name:      "missing retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED"}`,
			wantShown: true,
		},
		{
			name:      "text retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":"2"}`,
			wantShown: true,
		},
		{
			name:      "fractional retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":2.5}`,
			wantShown: true,
		},
		{
			name:      "boolean retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":true}`,
			wantShown: true,
		},
		{
			name:      "null retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":null}`,
			wantShown: true,
		},
		{
			name:      "negative retries",
			detail:    `{"outcome":"ok_after_retry","tpm_rc":"PCR_CHANGED","retries":-1}`,
			wantShown: true,
		},
		{
			name:      "missing outcome",
			detail:    `{"tpm_rc":"PCR_CHANGED","retries":2}`,
			wantShown: true,
		},
		{
			name:      "missing TPM result",
			detail:    `{"outcome":"ok_after_retry","retries":2}`,
			wantShown: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := parsedDiskUnlockItem(t, tt.detail)
			got := FilterRoutineDiskUnlocks([]problems.Item{item})
			if shown := len(got) == 1; shown != tt.wantShown {
				t.Fatalf("shown = %t, want %t", shown, tt.wantShown)
			}
		})
	}

	other := parsedDiskUnlockItem(t, routineDiskUnlockDetail)
	other.Kind = problems.KindUnitFailed
	if got := FilterRoutineDiskUnlocks([]problems.Item{other}); len(got) != 1 {
		t.Fatal("a different problem kind was filtered")
	}
	other.Kind = problems.KindTPMUnlock
	other.KnownKind = false
	if got := FilterRoutineDiskUnlocks([]problems.Item{other}); len(got) != 1 {
		t.Fatal("an unknown problem kind was filtered")
	}
}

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
