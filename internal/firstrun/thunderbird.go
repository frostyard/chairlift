package firstrun

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/frostyard/chairlift/internal/flatpak"
)

const (
	thunderbirdLegacy       = "org.mozilla.Thunderbird"
	thunderbirdESR          = "org.mozilla.thunderbird_esr"
	thunderbirdCheckTimeout = 5 * time.Second
)

// IsThunderbird reports whether id is one of the two Thunderbird Flatpak IDs.
func IsThunderbird(id string) bool {
	return id == thunderbirdLegacy || id == thunderbirdESR
}

// DefaultAppInstalled matches IDs for default-app offers only. Either
// Thunderbird ID satisfies the offer; the actual installed and configured
// IDs stay intact and no replacement is requested.
func DefaultAppInstalled(apps []flatpak.Application, id string) bool {
	return slices.ContainsFunc(apps, func(a flatpak.Application) bool {
		return a.ApplicationID == id || (IsThunderbird(id) && IsThunderbird(a.ApplicationID))
	})
}

// CheckInstalledApps reads both Flatpak scopes once, within a shared timeout.
// Every positive find is reported even when another scope could not be read.
// The returned error identifies unreadable scopes so the wizard can hide
// unknown Thunderbird offers while retaining known installed apps.
func CheckInstalledApps(ctx context.Context, list func(context.Context, bool) ([]flatpak.Application, error)) ([]flatpak.Application, error) {
	ctx, cancel := context.WithTimeout(ctx, thunderbirdCheckTimeout)
	defer cancel()

	var installed []flatpak.Application
	var inventoryErrors []error
	for _, scope := range []struct {
		name string
		user bool
	}{{"user", true}, {"system", false}} {
		apps, err := list(ctx, scope.user)
		if err != nil {
			inventoryErrors = append(inventoryErrors, fmt.Errorf("check %s Flatpak applications: %w", scope.name, err))
			continue
		}
		for _, app := range apps {
			if !slices.ContainsFunc(installed, func(existing flatpak.Application) bool {
				return existing.ApplicationID == app.ApplicationID
			}) {
				installed = append(installed, app)
			}
		}
	}
	if len(inventoryErrors) > 0 {
		return installed, errors.Join(inventoryErrors...)
	}
	return installed, nil
}
