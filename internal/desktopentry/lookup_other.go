//go:build !linux

package desktopentry

import "errors"

// Lookup reports that desktop ID resolution is unknown outside Linux.
func Lookup(string) (bool, error) {
	return false, errors.New("desktop entry lookup is unavailable")
}
