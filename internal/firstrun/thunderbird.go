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
	thunderbirdLegacy     = "org.mozilla.Thunderbird"
	thunderbirdESR        = "org.mozilla.thunderbird_esr"
	inventoryCheckTimeout = 5 * time.Second
)

func isThunderbird(id string) bool {
	return id == thunderbirdLegacy || id == thunderbirdESR
}

// DefaultAppInstalled matches IDs for default-app offers only. Either
// Thunderbird ID satisfies the offer; the actual installed and configured
// IDs stay intact and no replacement is requested.
func DefaultAppInstalled(apps []flatpak.Application, id string) bool {
	return slices.ContainsFunc(apps, func(a flatpak.Application) bool {
		return a.ApplicationID == id || (isThunderbird(id) && isThunderbird(a.ApplicationID))
	})
}

// HideUnverifiedThunderbird handles an unreadable scope. A positive find in
// either scope keeps the row; otherwise drop it and any category it empties.
// A nil result means the wizard can skip Apps.
func HideUnverifiedThunderbird(apps *AppList, installed []flatpak.Application) *AppList {
	if apps == nil || DefaultAppInstalled(installed, thunderbirdESR) {
		return apps
	}
	filtered := &AppList{}
	for _, c := range apps.Categories {
		c.Apps = slices.DeleteFunc(slices.Clone(c.Apps), func(a App) bool { return isThunderbird(a.ID) })
		if len(c.Apps) > 0 {
			filtered.Categories = append(filtered.Categories, c)
		}
	}
	if len(filtered.Categories) == 0 {
		return nil
	}
	return filtered
}

// CheckInstalledApps reads both Flatpak scopes once, within a shared timeout.
// Every positive find is reported even when another scope could not be read.
// The returned error identifies unreadable scopes so the wizard can hide
// unknown Thunderbird offers while retaining known installed apps.
func CheckInstalledApps(ctx context.Context, list func(context.Context, bool) ([]flatpak.Application, error)) ([]flatpak.Application, error) {
	ctx, cancel := context.WithTimeout(ctx, inventoryCheckTimeout)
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
