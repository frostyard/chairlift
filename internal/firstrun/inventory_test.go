package firstrun

import (
	"context"
	"errors"
	"testing"

	"github.com/frostyard/chairlift/internal/flatpak"
)

func TestDefaultAppInstalledCountsBothThunderbirdIDs(t *testing.T) {
	for _, installed := range []string{"org.mozilla.Thunderbird", "org.mozilla.thunderbird_esr"} {
		for _, suggested := range []string{"org.mozilla.Thunderbird", "org.mozilla.thunderbird_esr"} {
			if !DefaultAppInstalled([]flatpak.Application{{ApplicationID: installed}}, suggested) {
				t.Errorf("DefaultAppInstalled(%q, %q) = false, want true", installed, suggested)
			}
		}
	}
}

func TestCheckInstalledAppsUsesBothScopes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		user      []flatpak.Application
		system    []flatpak.Application
		userErr   error
		systemErr error
		want      []string
		wantErr   bool
	}{
		{name: "system positive", system: []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, want: []string{"org.mozilla.firefox"}},
		{name: "user positive", user: []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, want: []string{"org.mozilla.firefox"}},
		{name: "positive despite other failure", user: []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, systemErr: errors.New("system unreadable"), want: []string{"org.mozilla.firefox"}, wantErr: true},
		{name: "empty readable inventories", wantErr: false},
		{name: "both unreadable", userErr: errors.New("user unreadable"), systemErr: errors.New("system unreadable"), wantErr: true},
		{name: "only one unreadable without positive", userErr: errors.New("user unreadable"), wantErr: true},
		{name: "duplicate positive", user: []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, system: []flatpak.Application{{ApplicationID: "org.mozilla.firefox"}}, want: []string{"org.mozilla.firefox"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CheckInstalledApps(context.Background(), func(_ context.Context, user bool) ([]flatpak.Application, error) {
				if user {
					return tc.user, tc.userErr
				}
				return tc.system, tc.systemErr
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("CheckInstalledApps() error = %v, wantErr %v", err, tc.wantErr)
			}
			var ids []string
			for _, app := range got {
				ids = append(ids, app.ApplicationID)
			}
			if len(ids) != len(tc.want) {
				t.Fatalf("CheckInstalledApps() ids = %v, want %v", ids, tc.want)
			}
			for i := range tc.want {
				if ids[i] != tc.want[i] {
					t.Errorf("CheckInstalledApps() ids = %v, want %v", ids, tc.want)
					break
				}
			}
		})
	}
}
