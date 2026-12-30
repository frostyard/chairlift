// Package sessioninhibit asks GNOME to name Snow Manager in its logout and
// restart confirmations while a software change is running.
package sessioninhibit

import (
	"os"
	"sync"
	"time"

	"github.com/ebitengine/purego"

	"github.com/frostyard/chairlift/internal/launchmode"
)

const (
	manager = "org.gnome.SessionManager"
	path    = "/org/gnome/SessionManager"
	logout  = uint32(1) // also used by GNOME's end-session dialog for restart

	noAutoStart = int32(1)     // G_DBUS_CALL_FLAGS_NO_AUTO_START
	timeoutMS   = int32(1000)  // GDBus method deadline; also bound the connection handshake
	busFlags    = int32(1 | 8) // AUTHENTICATION_CLIENT | MESSAGE_BUS_CONNECTION
)

// Hold returns a release function on success (nil without a session manager).
// Both operations run on a worker, and failures must not prevent software
// changes. Use a private connection: GNOME drops all of its inhibitors when
// it disconnects, even if the reply or Uninhibit call is lost.
func Hold(reason string) (release func()) {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" {
		return nil // do not start a session bus
	}
	gio, err := loadGIO()
	if err != nil {
		return nil
	}
	return gio.hold(address, reason)
}

type gioBus struct {
	connect   func(string, int32, uintptr, uintptr, uintptr) uintptr
	call      func(uintptr, string, string, string, string, uintptr, string, int32, int32, uintptr, uintptr) uintptr
	close     func(uintptr, uintptr, uintptr) int32
	newCancel func() uintptr
	cancel    func(uintptr)
	unref     func(uintptr)
	str       func(string) uintptr
	u32       func(uint32) uintptr
	tuple     func(*uintptr, uintptr) uintptr
	child     func(uintptr, uintptr) uintptr
	getU32    func(uintptr) uint32
	unrefVar  func(uintptr)
}

// Lazy GIO bindings, following the same purego pattern as the desktop
// lookup and frostui's existing session D-Bus code. No GTK or cgo required.
var loadGIO = sync.OnceValues(func() (gioBus, error) {
	var g gioBus
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return g, err
	}
	for _, sym := range []struct {
		name string
		out  any
	}{
		{"g_dbus_connection_new_for_address_sync", &g.connect},
		{"g_dbus_connection_call_sync", &g.call},
		{"g_dbus_connection_close_sync", &g.close},
		{"g_cancellable_new", &g.newCancel},
		{"g_cancellable_cancel", &g.cancel},
		{"g_object_unref", &g.unref},
		{"g_variant_new_string", &g.str},
		{"g_variant_new_uint32", &g.u32},
		{"g_variant_new_tuple", &g.tuple},
		{"g_variant_get_child_value", &g.child},
		{"g_variant_get_uint32", &g.getU32},
		{"g_variant_unref", &g.unrefVar},
	} {
		addr, err := purego.Dlsym(lib, sym.name)
		if err != nil {
			_ = purego.Dlclose(lib)
			return gioBus{}, err
		}
		purego.RegisterFunc(sym.out, addr)
	}
	return g, nil
})

// Connect and close are synchronous GIO operations with no timeout parameter.
func (g gioBus) bounded(f func(cancellable uintptr)) {
	cancellable := g.newCancel()
	defer g.unref(cancellable)
	done := make(chan struct{})
	timer := time.AfterFunc(time.Duration(timeoutMS)*time.Millisecond, func() {
		g.cancel(cancellable)
		close(done)
	})
	f(cancellable)
	if !timer.Stop() {
		<-done // keep the GObject alive until the timer finishes using it
	}
}

func (g gioBus) hold(address, reason string) func() {
	var conn uintptr
	g.bounded(func(cancellable uintptr) {
		conn = g.connect(address, busFlags, 0, cancellable, 0)
	})
	if conn == 0 {
		return nil
	}
	disconnect := func() {
		g.bounded(func(cancellable uintptr) { g.close(conn, cancellable, 0) })
		g.unref(conn)
	}

	// Use the installed desktop entry's ID in both modes, so the dialog
	// names Snow Manager. The X11 window ID is unused (also works on Wayland).
	args := [...]uintptr{g.str(launchmode.AppID), g.u32(0), g.str(reason), g.u32(logout)}
	// GVariant tuples take the floating children, and the calls take the
	// floating tuples. The reply and the cookie value need explicit unrefs.
	result := g.invoke(conn, "Inhibit", "(u)", args[:])
	if result == 0 {
		disconnect()
		return nil
	}
	value := g.child(result, 0)
	cookie := g.getU32(value)
	g.unrefVar(value)
	g.unrefVar(result)

	return sync.OnceFunc(func() {
		defer disconnect()
		if result := g.invoke(conn, "Uninhibit", "()", []uintptr{g.u32(cookie)}); result != 0 {
			g.unrefVar(result)
		}
	})
}

func (g gioBus) invoke(conn uintptr, method, reply string, args []uintptr) uintptr {
	return g.call(conn, manager, path, manager, method, g.tuple(&args[0], uintptr(len(args))), reply, noAutoStart, timeoutMS, 0, 0)
}
