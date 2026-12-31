package flatpakstatus

import (
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/frostyard/chairlift/internal/flatpak"
)

func recUpdate(id, origin, installation, version string) flatpak.UpdateInfo {
	return flatpak.UpdateInfo{ApplicationID: id, Origin: origin, Installation: installation, NewVersion: version}
}

func recVersions(rows []flatpak.UpdateInfo) map[string]string {
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.Installation+"/"+row.ApplicationID] = row.NewVersion
	}
	return out
}

func TestReconcileUpdatesQueryCoverage(t *testing.T) {
	current := []flatpak.UpdateInfo{
		recUpdate("user-old", "flathub", "user", "1"),
		recUpdate("system-old", "flathub", "system", "1"),
	}
	userNew := recUpdate("user-new", "flathub", "user", "2")
	systemNew := recUpdate("system-new", "flathub", "system", "2")
	for _, tc := range []struct {
		name               string
		discovered         []flatpak.UpdateInfo
		userErr, systemErr error
		want               map[string]string
		wantLearned        bool
	}{
		{
			name:        "fully good check replaces everything",
			discovered:  []flatpak.UpdateInfo{userNew},
			want:        map[string]string{"user/user-new": "2"},
			wantLearned: true,
		},
		{
			name:        "fully good empty check removes every stale row",
			want:        map[string]string{},
			wantLearned: true,
		},
		{
			name:        "user failure keeps user rows and refreshes system",
			discovered:  []flatpak.UpdateInfo{systemNew},
			userErr:     errors.New("user down"),
			want:        map[string]string{"user/user-old": "1", "system/system-new": "2"},
			wantLearned: true,
		},
		{
			name:        "system failure keeps system rows and refreshes user",
			discovered:  []flatpak.UpdateInfo{userNew},
			systemErr:   errors.New("system down"),
			want:        map[string]string{"user/user-new": "2", "system/system-old": "1"},
			wantLearned: true,
		},
		{
			name:        "two whole query failures learn nothing",
			userErr:     errors.New("user down"),
			systemErr:   errors.New("system down"),
			want:        map[string]string{"user/user-old": "1", "system/system-old": "1"},
			wantLearned: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, status := ReconcileUpdates(
				current,
				tc.discovered,
				tc.userErr,
				tc.systemErr,
			)
			if got := recVersions(rows); !maps.Equal(got, tc.want) {
				t.Errorf("rows = %v, want %v", got, tc.want)
			}
			if status.Authoritative != tc.wantLearned {
				t.Errorf("Authoritative = %t, want %t", status.Authoritative, tc.wantLearned)
			}
		})
	}
}

func TestReconcileUpdatesRemoteCoverage(t *testing.T) {
	current := []flatpak.UpdateInfo{
		recUpdate("nightly", "nightly", "system", "1"),
		recUpdate("healthy", "flathub", "system", "1"),
		recUpdate("unknown", "", "system", "1"),
		recUpdate("second", "second", "system", "1"),
	}
	remoteErr := &flatpak.RemoteError{Remote: "nightly", Installation: "system", Err: errors.New("unreachable")}
	joinedErr := errors.Join(fmt.Errorf("query: %w", remoteErr), errors.New("origins unavailable"))

	t.Run("healthy rows refresh and failed or unknown rows stay", func(t *testing.T) {
		discovered := []flatpak.UpdateInfo{
			recUpdate("healthy", "flathub", "system", "2"),
			recUpdate("new", "flathub", "system", "1"),
		}
		rows, status := ReconcileUpdates(
			current,
			discovered,
			nil,
			joinedErr,
		)
		want := map[string]string{
			"system/nightly": "1",
			"system/healthy": "2",
			"system/unknown": "1",
			"system/new":     "1",
		}
		if got := recVersions(rows); !maps.Equal(got, want) {
			t.Errorf("rows = %v, want %v", got, want)
		}
		if !status.Authoritative {
			t.Error("a partial remote answer was not authoritative")
		}
	})

	t.Run("empty healthy answer removes healthy rows", func(t *testing.T) {
		rows, status := ReconcileUpdates(
			current,
			nil,
			nil,
			joinedErr,
		)
		want := map[string]string{"system/nightly": "1", "system/unknown": "1"}
		if got := recVersions(rows); !maps.Equal(got, want) {
			t.Errorf("rows = %v, want %v", got, want)
		}
		if !status.Authoritative {
			t.Error("an empty partial remote answer was not authoritative")
		}
	})

	t.Run("every joined failed remote stays", func(t *testing.T) {
		secondErr := &flatpak.RemoteError{Remote: "second", Installation: "system", Err: errors.New("also unreachable")}
		rows, status := ReconcileUpdates(
			current,
			nil,
			nil,
			errors.Join(remoteErr, secondErr),
		)
		want := map[string]string{
			"system/nightly": "1",
			"system/unknown": "1",
			"system/second":  "1",
		}
		if got := recVersions(rows); !maps.Equal(got, want) {
			t.Errorf("rows = %v, want %v", got, want)
		}
		if !status.Authoritative {
			t.Error("joined partial remote answers were not authoritative")
		}
	})
}
