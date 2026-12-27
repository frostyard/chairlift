package firstrun

import (
	"context"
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

// FilterThunderbird keeps the wizard's list unchanged unless it offers
// Thunderbird and either ID is installed, or installation could not be
// verified. In those cases it returns a copy without the Thunderbird rows
// (nil if none remain). It never changes any other offer.
func FilterThunderbird(ctx context.Context, apps *AppList, list func(context.Context, bool) ([]flatpak.Application, error)) (*AppList, error) {
	if apps == nil || !slices.ContainsFunc(apps.Categories, func(c Category) bool {
		return slices.ContainsFunc(c.Apps, func(a App) bool { return isThunderbird(a.ID) })
	}) {
		return apps, nil
	}

	installed, err := checkThunderbird(ctx, list)
	if !installed && err == nil {
		return apps, nil
	}
	filtered := &AppList{}
	for _, c := range apps.Categories {
		c.Apps = slices.DeleteFunc(slices.Clone(c.Apps), func(a App) bool { return isThunderbird(a.ID) })
		if len(c.Apps) > 0 {
			filtered.Categories = append(filtered.Categories, c)
		}
	}
	if len(filtered.Categories) == 0 {
		return nil, err
	}
	return filtered, err
}

func checkThunderbird(ctx context.Context, list func(context.Context, bool) ([]flatpak.Application, error)) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, thunderbirdCheckTimeout)
	defer cancel()
	for _, scope := range []struct {
		name string
		user bool
	}{{"user", true}, {"system", false}} {
		apps, err := list(ctx, scope.user)
		if err != nil {
			return false, fmt.Errorf("check %s Flatpak applications: %w", scope.name, err)
		}
		if DefaultAppInstalled(apps, thunderbirdESR) {
			return true, nil
		}
	}
	return false, nil
}
