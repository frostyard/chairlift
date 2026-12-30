package app

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

// rehearsalLaunch saves the only environment variable ChairLift changes for
// rehearsal. MyGo's link opener and frostui's desktop launcher don't accept
// a launch context from the caller. Use GIO with an explicit context instead
// of changing the process environment around concurrent launches.
// D-Bus activation uses the bus's own activation environment, unchanged here.
type rehearsalLaunch struct {
	cacheHome string
	cacheSet  bool
}

func (r rehearsalLaunch) childEnv() []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, cacheHomeKey+"=")
	})
	if r.cacheSet {
		env = append(env, cacheHomeKey+"="+r.cacheHome)
	}
	return env
}

func (r rehearsalLaunch) openURI(uri string) error {
	return r.withContext(func(g launchGIO, ctx uintptr, failure **launchError) bool {
		return g.openURI(uri, ctx, failure)
	})
}

func (r rehearsalLaunch) desktopApp(id string) error {
	trace := cmdlog.Launch(id)
	if id == "" || strings.ContainsRune(id, '\x00') {
		err := fmt.Errorf("invalid desktop application ID %q", id)
		trace.End(err)
		return err
	}
	err := r.withContext(func(g launchGIO, ctx uintptr, failure **launchError) bool {
		info := g.desktopInfo(strings.TrimSuffix(id, ".desktop") + ".desktop")
		if info == 0 {
			return false
		}
		defer g.unref(info)
		// Search PATH and discard stdout and stderr, as frostui does.
		const flags = 1<<2 | 1<<3 | 1<<4
		return g.launch(info, 0, ctx, flags, 0, 0, 0, 0, failure)
	})
	trace.End(err)
	return err
}

func (r rehearsalLaunch) withContext(launch func(launchGIO, uintptr, **launchError) bool) error {
	g, err := loadLaunchGIO()
	if err != nil {
		return err
	}
	ctx := g.newContext()
	defer g.unref(ctx)
	if r.cacheSet {
		g.setenv(ctx, cacheHomeKey, r.cacheHome)
	} else {
		g.unsetenv(ctx, cacheHomeKey)
	}
	var failure *launchError
	if launch(g, ctx, &failure) {
		return nil
	}
	if failure == nil {
		return fs.ErrNotExist
	}
	defer g.freeError(failure)
	var text []byte
	for p := failure.message; p != nil && *p != 0; p = (*byte)(unsafe.Add(unsafe.Pointer(p), 1)) {
		text = append(text, *p)
	}
	return fmt.Errorf("GIO launch: %s", text)
}

type launchError struct {
	_       uint32 // domain
	_       int32  // code
	message *byte
}

type launchGIO struct {
	newContext  func() uintptr
	setenv      func(uintptr, string, string)
	unsetenv    func(uintptr, string)
	desktopInfo func(string) uintptr
	openURI     func(string, uintptr, **launchError) bool
	launch      func(uintptr, uintptr, uintptr, uint32, uintptr, uintptr, uintptr, uintptr, **launchError) bool
	unref       func(uintptr)
	freeError   func(*launchError)
}

var loadLaunchGIO = sync.OnceValues(func() (launchGIO, error) {
	var g launchGIO
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return g, err
	}
	for _, sym := range []struct {
		name string
		out  any
	}{
		{"g_app_launch_context_new", &g.newContext},
		{"g_app_launch_context_setenv", &g.setenv},
		{"g_app_launch_context_unsetenv", &g.unsetenv},
		{"g_desktop_app_info_new", &g.desktopInfo},
		{"g_app_info_launch_default_for_uri", &g.openURI},
		{"g_desktop_app_info_launch_uris_as_manager", &g.launch},
		{"g_object_unref", &g.unref},
		{"g_error_free", &g.freeError},
	} {
		addr, err := purego.Dlsym(lib, sym.name)
		if err != nil {
			_ = purego.Dlclose(lib)
			return launchGIO{}, err
		}
		purego.RegisterFunc(sym.out, addr)
	}
	return g, nil
})
