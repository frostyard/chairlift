package shellsetup

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego"

	"github.com/frostyard/chairlift/internal/desktopentry"
)

const (
	desktopSchema   = "org.gnome.desktop.interface"
	fontKey         = "monospace-font-name"
	terminalFontKey = "use-system-font"
)

var terminalSchemas = [...]string{"org.gnome.Ptyxis", "org.frostyard.Igloo"}

type fontSettings struct {
	source        func() uintptr
	lookup        func(uintptr, string, int32) uintptr
	schemaHas     func(uintptr, string) int32
	schemaUnref   func(uintptr)
	newSettings   func(uintptr, uintptr, uintptr) uintptr
	unref         func(uintptr)
	userValue     func(uintptr, string) uintptr
	value         func(uintptr, string) uintptr
	boolean       func(uintptr, string) int32
	writable      func(uintptr, string) int32
	variantString func(uintptr, uintptr) string
	unrefVariant  func(uintptr)
	setString     func(uintptr, string, string) int32
	reset         func(uintptr, string)
	sync          func()
}

// Keep the handle alive after binding. Loading the package never loads GIO.
var bindFontSettings = sync.OnceValues(func() (fontSettings, error) {
	var g fontSettings
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return g, err
	}
	for _, sym := range []struct {
		name string
		out  any
	}{
		{"g_settings_schema_source_get_default", &g.source},
		{"g_settings_schema_source_lookup", &g.lookup},
		{"g_settings_schema_has_key", &g.schemaHas},
		{"g_settings_schema_unref", &g.schemaUnref},
		{"g_settings_new_full", &g.newSettings},
		{"g_object_unref", &g.unref},
		{"g_settings_get_user_value", &g.userValue},
		{"g_settings_get_value", &g.value},
		{"g_settings_get_boolean", &g.boolean},
		{"g_settings_is_writable", &g.writable},
		{"g_variant_get_string", &g.variantString},
		{"g_variant_unref", &g.unrefVariant},
		{"g_settings_set_string", &g.setString},
		{"g_settings_reset", &g.reset},
		{"g_settings_sync", &g.sync},
	} {
		addr, err := purego.Dlsym(lib, sym.name)
		if err != nil {
			_ = purego.Dlclose(lib)
			return fontSettings{}, err
		}
		purego.RegisterFunc(sym.out, addr)
	}
	return g, nil
})

func (g fontSettings) open(schema, key string) uintptr {
	source := g.source()
	if source == 0 {
		return 0
	}
	def := g.lookup(source, schema, 1)
	if def == 0 {
		return 0
	}
	defer g.schemaUnref(def)
	return g.openKey(def, key)
}

func (g fontSettings) openKey(def uintptr, key string) uintptr {
	if g.schemaHas(def, key) == 0 {
		return 0
	}
	return g.newSettings(def, 0, 0)
}

func (g fontSettings) monospace() (fontKeyAccess, error) {
	obj := g.open(desktopSchema, fontKey)
	if obj == 0 {
		return fontKeyAccess{}, errors.New("desktop monospace setting is unavailable")
	}
	read := func(value uintptr) *string {
		if value == 0 {
			return nil
		}
		defer g.unrefVariant(value)
		text := g.variantString(value, 0)
		return &text
	}
	return fontKeyAccess{
		user: func() *string { return read(g.userValue(obj, fontKey)) },
		effective: func() string {
			if v := read(g.value(obj, fontKey)); v != nil {
				return *v
			}
			return ""
		},
		writable: func() bool { return g.writable(obj, fontKey) != 0 },
		write: func(value *string) error {
			if !g.writableKey(obj, value) {
				return errors.New("desktop monospace setting is not writable")
			}
			g.sync()
			if !sameFontValue(read(g.userValue(obj, fontKey)), value) {
				return errors.New("desktop monospace setting didn't keep the requested value")
			}
			return nil
		},
		close: func() { g.unref(obj) },
	}, nil
}

func (g fontSettings) writableKey(obj uintptr, value *string) bool {
	if g.writable(obj, fontKey) == 0 {
		return false
	}
	if value != nil {
		return g.setString(obj, fontKey, *value) != 0
	}
	g.reset(obj, fontKey)
	return true
}

// A desktop entry alone doesn't prove that a terminal follows the setting.
// Be conservative if both supported terminals are installed.
func (g fontSettings) followsDesktop() bool {
	source := g.source()
	if source == 0 {
		return false
	}
	found := false
	for _, schema := range terminalSchemas {
		installed, err := desktopentry.Lookup(schema)
		if err != nil {
			return false
		}
		if !installed {
			continue
		}
		// A launcher may be an alias (Forky) or an exported Flatpak entry
		// whose schema cannot be read from the host. Neither proves a setting.
		def := g.lookup(source, schema, 1)
		if def == 0 {
			continue
		}
		obj := g.openKey(def, terminalFontKey)
		g.schemaUnref(def)
		if obj == 0 {
			return false
		}
		follows := g.boolean(obj, terminalFontKey) != 0
		g.unref(obj)
		if !follows {
			return false
		}
		found = true
	}
	return found
}
