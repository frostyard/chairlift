package sysupdate

import "testing"

func TestRollbackCandidateRule(t *testing.T) {
	tests := []struct {
		name           string
		other, running string
		want           string
		wantOK         bool
	}{
		{
			name:  "older other slot is a rollback candidate",
			other: "20260801000000", running: "20260810191856",
			want: "20260801000000", wantOK: true,
		},
		{
			// After a stage the inactive slot holds the newer pending
			// version; that is not a rollback target.
			name:  "newer other slot is pending not rollback",
			other: "20260811000000", running: "20260810191856",
			wantOK: false,
		},
		{
			name:  "equal versions never qualify",
			other: "20260810191856", running: "20260810191856",
			wantOK: false,
		},
		{
			name:  "invalid other version",
			other: "", running: "20260810191856",
			wantOK: false,
		},
		{
			name:  "invalid running version",
			other: "20260801000000", running: "",
			wantOK: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := RollbackCandidate(tt.other, tt.running)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("RollbackCandidate(%q, %q) = (%q, %v), want (%q, %v)",
					tt.other, tt.running, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
