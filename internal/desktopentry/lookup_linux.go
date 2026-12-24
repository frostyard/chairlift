// Package desktopentry checks whether the host can resolve a desktop ID
// without launching anything or filtering out entries hidden from menus.
package desktopentry

import (
	"errors"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

type gioLookup struct {
	newInfo func(string) uintptr
	unref   func(uintptr)
}

// Resolve the same ID through GIO as frostui.LaunchDesktopApp, but without
// launching. Keep the library loaded for the process once it is bound.
var bindLookup = sync.OnceValues(func() (gioLookup, error) {
	var lookup gioLookup
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return lookup, err
	}
	for _, symbol := range []struct {
		name string
		out  any
	}{{"g_desktop_app_info_new", &lookup.newInfo}, {"g_object_unref", &lookup.unref}} {
		addr, err := purego.Dlsym(lib, symbol.name)
		if err != nil {
			_ = purego.Dlclose(lib)
			return gioLookup{}, err
		}
		purego.RegisterFunc(symbol.out, addr)
	}
	return lookup, nil
})

// Lookup reports whether GIO can resolve id, with or without .desktop.
// An error means the result is unknown. Call on a worker: it may read disk.
func Lookup(id string) (bool, error) {
	if id == "" || strings.ContainsRune(id, '\x00') {
		return false, errors.New("invalid desktop application ID")
	}
	lookup, err := bindLookup()
	if err != nil {
		return false, err
	}
	info := lookup.newInfo(strings.TrimSuffix(id, ".desktop") + ".desktop")
	if info == 0 {
		return false, nil
	}
	lookup.unref(info)
	return true, nil
}
