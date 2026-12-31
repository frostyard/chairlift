package sysupdate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseUpdateCheckOutcomes(t *testing.T) {
	tests := []struct {
		name string
		data string
		want UpdateCheck
	}{
		{
			name: "current",
			data: "outcome=current\nchecked_at=2026-08-10T20:08:01-06:00\nimage=snow-ab\nrunning_version=20260810191856\nremote_version=\n",
			want: UpdateCheck{
				Outcome:        OutcomeCurrent,
				CheckedAt:      "2026-08-10T20:08:01-06:00",
				Image:          "snow-ab",
				RunningVersion: "20260810191856",
			},
		},
		{
			name: "staged",
			data: "outcome=staged\nchecked_at=2026-08-10T20:08:01-06:00\nimage=snow-ab\nrunning_version=20260810191856\nremote_version=20260810200801\n",
			want: UpdateCheck{
				Outcome:        OutcomeStaged,
				CheckedAt:      "2026-08-10T20:08:01-06:00",
				Image:          "snow-ab",
				RunningVersion: "20260810191856",
				RemoteVersion:  "20260810200801",
			},
		},
		{
			name: "failed",
			data: "outcome=failed\nchecked_at=2026-08-10T20:08:01-06:00\nimage=snow-ab\nrunning_version=20260810191856\nremote_version=\n",
			want: UpdateCheck{
				Outcome:        OutcomeFailed,
				CheckedAt:      "2026-08-10T20:08:01-06:00",
				Image:          "snow-ab",
				RunningVersion: "20260810191856",
			},
		},
		{
			// held-rollback is its own bootc outcome: it is neither
			// current nor unknown (the stager staged nothing because the
			// published digest equals the rollback deployment).
			name: "held-rollback",
			data: "outcome=held-rollback\nchecked_at=t\nimage=i\nrunning_version=\nremote_version=\n",
			want: UpdateCheck{Outcome: OutcomeHeldRollback, CheckedAt: "t", Image: "i"},
		},
		{
			name: "unknown outcome value",
			data: "outcome=from-the-future\nchecked_at=t\nimage=i\n",
			want: UpdateCheck{Outcome: OutcomeUnknown, CheckedAt: "t", Image: "i"},
		},
		{
			name: "locked stage after a failure",
			data: "outcome=failed\nstaged_locked=true\nrollback_queued=false\n",
			want: UpdateCheck{Outcome: OutcomeFailed, StagedLocked: true},
		},
		{
			name: "queued rollback flag",
			data: "outcome=failed\nstaged_locked=false\nrollback_queued=true\n",
			want: UpdateCheck{Outcome: OutcomeFailed, RollbackQueued: true},
		},
		{
			name: "queued rollback outcome without flags",
			data: "outcome=rollback-queued\n",
			want: UpdateCheck{Outcome: OutcomeUnknown, RollbackQueued: true},
		},
		{
			name: "empty data",
			data: "",
			want: UpdateCheck{Outcome: OutcomeUnknown},
		},
		{
			name: "unknown keys and blank lines ignored, first occurrence wins",
			data: "\nfuture_field=x\noutcome=current\noutcome=failed\n\n",
			want: UpdateCheck{Outcome: OutcomeCurrent},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseUpdateCheck([]byte(tt.data)); got != tt.want {
				t.Errorf("ParseUpdateCheck = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseStagedUpdateTransportShapes(t *testing.T) {
	tests := []struct {
		name        string
		data        string
		want        StagedUpdate
		wantDisplay string
	}{
		{
			name:        "native version shape",
			data:        "image=snow-ab\nversion=20260810200801\nstaged_at=2026-08-10T20:08:01-06:00\n",
			want:        StagedUpdate{Image: "snow-ab", Version: "20260810200801", StagedAt: "2026-08-10T20:08:01-06:00"},
			wantDisplay: "20260810200801",
		},
		{
			name:        "bootc digest shape",
			data:        "image=ghcr.io/frostyard/snow:latest\ndigest=sha256:0123456789abcdef0123\nstaged_at=t\n",
			want:        StagedUpdate{Image: "ghcr.io/frostyard/snow:latest", Digest: "sha256:0123456789abcdef0123", StagedAt: "t"},
			wantDisplay: "0123456789ab",
		},
		{
			name:        "empty file",
			data:        "",
			want:        StagedUpdate{},
			wantDisplay: "",
		},
		{
			name:        "malformed version falls back to empty display",
			data:        "image=snow-ab\nversion=not-a-version\n",
			want:        StagedUpdate{Image: "snow-ab", Version: "not-a-version"},
			wantDisplay: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseStagedUpdate([]byte(tt.data))
			if got != tt.want {
				t.Errorf("ParseStagedUpdate = %+v, want %+v", got, tt.want)
			}
			if display := got.DisplayVersion(); display != tt.wantDisplay {
				t.Errorf("DisplayVersion = %q, want %q", display, tt.wantDisplay)
			}
		})
	}
}

func TestValidVersionGrammar(t *testing.T) {
	valid := []string{"20260810200801", "00000000000000"}
	invalid := []string{"", "2026081020080", "202608102008011", "2026081020080a", "sha256:abc", "20260810 20080"}
	for _, v := range valid {
		if !ValidVersion(v) {
			t.Errorf("ValidVersion(%q) = false, want true", v)
		}
	}
	for _, v := range invalid {
		if ValidVersion(v) {
			t.Errorf("ValidVersion(%q) = true, want false", v)
		}
	}
}

func TestStatusPresentationDecisionTable(t *testing.T) {
	check := func(outcome CheckOutcome, remote string) *UpdateCheck {
		return &UpdateCheck{Outcome: outcome, CheckedAt: "2026-08-10T20:08:01-06:00", RemoteVersion: remote}
	}
	staged := &StagedUpdate{Image: "snow-ab", Version: "20260810200801"}

	tests := []struct {
		name                         string
		status                       Status
		wantOutcome, wantVer, wantAt string
		wantStaged                   bool
	}{
		{
			name:        "semaphore present wins",
			status:      Status{Check: check(OutcomeCurrent, ""), Staged: staged},
			wantOutcome: "staged", wantVer: "20260810200801", wantStaged: true,
		},
		{
			name:        "semaphore only",
			status:      Status{Staged: staged},
			wantOutcome: "staged", wantVer: "20260810200801", wantStaged: true,
		},
		{
			name:        "outcome staged without semaphore uses remote version",
			status:      Status{Check: check(OutcomeStaged, "20260810200801")},
			wantOutcome: "staged", wantVer: "20260810200801", wantStaged: true,
		},
		{
			name:        "current",
			status:      Status{Check: check(OutcomeCurrent, "")},
			wantOutcome: "current", wantAt: "2026-08-10T20:08:01-06:00",
		},
		{
			name:        "failed",
			status:      Status{Check: check(OutcomeFailed, "")},
			wantOutcome: "failed", wantAt: "2026-08-10T20:08:01-06:00",
		},
		{
			name:   "both files absent is idle",
			status: Status{},
		},
		{
			name:   "unknown outcome is idle",
			status: Status{Check: check(OutcomeUnknown, "")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcome, version, checkedAt := tt.status.Presentation()
			if outcome != tt.wantOutcome || version != tt.wantVer || checkedAt != tt.wantAt {
				t.Errorf("Presentation() = (%q, %q, %q), want (%q, %q, %q)",
					outcome, version, checkedAt, tt.wantOutcome, tt.wantVer, tt.wantAt)
			}
			if got := tt.status.IsStaged(); got != tt.wantStaged {
				t.Errorf("IsStaged() = %v, want %v", got, tt.wantStaged)
			}
		})
	}
}

func TestReadUpdateCheckFromMissingFileIsNotAnError(t *testing.T) {
	check, err := readUpdateCheckFrom(filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatalf("readUpdateCheckFrom(absent) error = %v, want nil", err)
	}
	if check != nil {
		t.Errorf("readUpdateCheckFrom(absent) = %+v, want nil", check)
	}
}

func TestReadStagedUpdateFromMissingFileIsNotAnError(t *testing.T) {
	staged, err := readStagedUpdateFrom(filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatalf("readStagedUpdateFrom(absent) error = %v, want nil", err)
	}
	if staged != nil {
		t.Errorf("readStagedUpdateFrom(absent) = %+v, want nil", staged)
	}
}

func TestReadUpdateCheckFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-check")
	data := "outcome=staged\nchecked_at=t\nimage=snow-ab\nrunning_version=20260810191856\nremote_version=20260810200801\nrollback_version=20260809191856\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	check, err := readUpdateCheckFrom(path)
	if err != nil {
		t.Fatalf("readUpdateCheckFrom: %v", err)
	}
	if check == nil || check.Outcome != OutcomeStaged || check.RemoteVersion != "20260810200801" || check.RollbackVersion != "20260809191856" {
		t.Errorf("readUpdateCheckFrom = %+v", check)
	}
}

func TestReadUpdateCheckFromUnreadableFile(t *testing.T) {
	// A directory fails the read without depending on the runner's uid.
	if check, err := readUpdateCheckFrom(t.TempDir()); check != nil || err == nil {
		t.Fatalf("readUpdateCheckFrom(directory) = %+v, %v; want nil and a read error", check, err)
	}
}

func TestPresentationHeldRollback(t *testing.T) {
	held := &UpdateCheck{Outcome: OutcomeHeldRollback, CheckedAt: "2026-11-10T11:00:57-05:00"}
	outcome, version, at := Status{Check: held}.Presentation()
	if outcome != "held-rollback" || version != "" || at != held.CheckedAt {
		t.Errorf("Presentation() = %q %q %q", outcome, version, at)
	}
	// Staged evidence wins over a hold.
	staged := &StagedUpdate{Digest: "sha256:fd9d0a3d966db12fe9f66c6e6f6c4e88075d858a81d1771a1c4edaddde7bb0a9"}
	if outcome, _, _ := (Status{Check: held, Staged: staged}).Presentation(); outcome != "staged" {
		t.Errorf("staged over hold = %q", outcome)
	}
	if (Status{Check: held}).IsStaged() {
		t.Error("a hold is not a staged update")
	}
}

func TestFreshSince(t *testing.T) {
	old := &UpdateCheck{Outcome: OutcomeCurrent, CheckedAt: "2026-11-10T11:00:57-05:00"}
	newer := &UpdateCheck{Outcome: OutcomeCurrent, CheckedAt: "2026-11-10T12:00:57-05:00"}
	same := *old
	for name, tt := range map[string]struct {
		c, before *UpdateCheck
		want      bool
	}{
		"no record":                {nil, old, false},
		"unchanged old record":     {&same, old, false},
		"malformed time":           {&UpdateCheck{Outcome: OutcomeCurrent, CheckedAt: "yesterday"}, old, false},
		"empty time":               {&UpdateCheck{Outcome: OutcomeCurrent}, nil, false},
		"first record":             {newer, nil, true},
		"newer record":             {newer, old, true},
		"same time, other outcome": {&UpdateCheck{Outcome: OutcomeFailed, CheckedAt: old.CheckedAt}, old, true},
	} {
		if got := tt.c.FreshSince(tt.before); got != tt.want {
			t.Errorf("%s: FreshSince = %v, want %v", name, got, tt.want)
		}
	}
}

func TestReadDeferredFromPresenceMarker(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "absent")
	if readDeferredFrom(missing, nil) {
		t.Error("missing marker counted as present")
	}
	marker := filepath.Join(dir, "deferred")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !readDeferredFrom(marker, nil) {
		t.Error("present readable marker counted as absent")
	}
	if readDeferredFrom(dir, nil) {
		t.Error("a directory counted as a presence marker")
	}
	unreadable := filepath.Join(dir, "unreadable")
	if err := os.WriteFile(unreadable, nil, 0o000); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 && readDeferredFrom(unreadable, nil) {
		t.Error("unreadable marker counted as present")
	}
}

func TestGetStatusFromOrdersMarkerAgainstCheck(t *testing.T) {
	const stamp = "2026-08-10T20:08:01-06:00"
	checked := time.Date(2026, 8, 11, 2, 8, 1, 0, time.UTC)
	for _, tc := range []struct {
		name, record string
		modified     time.Time
		wantDeferred bool
	}{
		{"no marker", "outcome=current\nchecked_at=" + stamp, time.Time{}, false},
		{"no check record", "", checked, true},
		{"check without time", "outcome=current", checked, true},
		{"check with invalid time", "outcome=current\nchecked_at=invalid", checked, true},
		{"current check after marker", "outcome=current\nchecked_at=" + stamp, checked.Add(-time.Minute), false},
		{"current check at marker time", "outcome=current\nchecked_at=" + stamp, checked, false},
		{"current check before marker", "outcome=current\nchecked_at=" + stamp, checked.Add(time.Minute), true},
		{"failed check after marker", "outcome=failed\nchecked_at=" + stamp, checked.Add(-time.Minute), false},
		{"failed check before marker", "outcome=failed\nchecked_at=" + stamp, checked.Add(time.Minute), true},
		{"hold after marker", "outcome=held-rollback\nchecked_at=" + stamp, checked.Add(-time.Minute), false},
		{"stage after marker", "outcome=staged\nchecked_at=" + stamp, checked.Add(-time.Minute), false},
		{"queued return after marker", "outcome=rollback-queued\nchecked_at=" + stamp, checked.Add(-time.Minute), false},
		{"unknown outcome after marker", "outcome=future\nchecked_at=" + stamp, checked.Add(-time.Minute), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			checkPath := filepath.Join(dir, "update-check")
			stagedPath := filepath.Join(dir, "update-staged")
			marker := filepath.Join(dir, "deferred")
			if tc.record != "" {
				if err := os.WriteFile(checkPath, []byte(tc.record+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.modified.IsZero() {
				if err := os.WriteFile(marker, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(marker, tc.modified, tc.modified); err != nil {
					t.Fatal(err)
				}
			}
			got := getStatusFrom(checkPath, stagedPath, marker)
			if got.Deferred != tc.wantDeferred || (got.Check != nil) != (tc.record != "") || got.Staged != nil {
				t.Errorf("status = %+v, want deferred = %t with check record %q and no stage", got, tc.wantDeferred, tc.record)
			}
		})
	}
}
