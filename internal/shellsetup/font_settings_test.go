package shellsetup

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/frostyard/chairlift/internal/desktopentry"
)

func TestTerminalFontLookupWithForkyLaunchers(t *testing.T) {
	// GIO caches XDG data directories for the lifetime of the process.
	const isolated = "CHAIRLIFT_TEST_FORKY_LAUNCHERS"
	if os.Getenv(isolated) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTerminalFontLookupWithForkyLaunchers$")
		cmd.Env = append(os.Environ(), isolated+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated launcher test: %v\n%s", err, out)
		}
		return
	}
	// Mirror snosi's shared/suite/forky/igloo-terminal.py: Ptyxis is the
	// visible alias and Igloo's real entry is NoDisplay, not absent.
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	apps := filepath.Join(data, "applications")
	put(t, filepath.Join(apps, "org.gnome.Ptyxis.desktop"), "[Desktop Entry]\nType=Application\nName=Terminal\nExec=/bin/true\nDBusActivatable=false\nStartupWMClass=org.frostyard.Igloo\n")
	put(t, filepath.Join(apps, "org.frostyard.Igloo.desktop"), "[Desktop Entry]\nType=Application\nName=Terminal\nExec=/bin/true\nDBusActivatable=true\nNoDisplay=true\n")
	for _, id := range terminalSchemas {
		if found, err := desktopentry.Lookup(id); !found || err != nil {
			t.Fatalf("desktopentry.Lookup(%q) = %t, %v", id, found, err)
		}
	}
	for _, tc := range []struct {
		name          string
		ptyxis, igloo uintptr // 0: no schema, 1: off, 2: on, 3: missing key
		want          bool
	}{
		{"Forky alias does not veto Igloo", 0, 2, true},
		{"Igloo with its own font", 0, 1, false},
		{"launcher exports without host schemas", 0, 0, false},
		{"schema exists but key is unknown", 3, 2, false},
		{"both readable and one is off", 2, 1, false},
		{"both readable and on", 2, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fontSettings{
				source: func() uintptr { return 1 },
				lookup: func(_ uintptr, id string, _ int32) uintptr {
					if id == "org.gnome.Ptyxis" {
						return tc.ptyxis
					}
					return tc.igloo
				},
				schemaHas:   func(def uintptr, _ string) int32 { return boolToInt(def != 3) },
				schemaUnref: func(uintptr) {},
				newSettings: func(def, _, _ uintptr) uintptr { return def },
				unref:       func(uintptr) {},
				boolean:     func(obj uintptr, _ string) int32 { return boolToInt(obj == 2) },
			}
			if got := g.followsDesktop(); got != tc.want {
				t.Fatalf("followsDesktop = %t; want %t", got, tc.want)
			}
		})
	}
}

func boolToInt(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func TestPersonalStarshipConfig(t *testing.T) {
	home := t.TempDir()
	s := At(home, "", "", "", t.TempDir())
	t.Setenv("__SNOW_STARSHIP_FALLBACK", "1")
	for _, config := range []string{assetPath + "/starship.toml", assetPath + "/starship-icons.toml"} {
		t.Setenv("STARSHIP_CONFIG", config)
		if s.personalStarship() {
			t.Fatalf("inherited Snow fallback %q counted as personal", config)
		}
	}
	t.Setenv("STARSHIP_CONFIG", "/tmp/personal.toml")
	if !s.personalStarship() {
		t.Fatal("an inherited marker must not hide a different env path")
	}
	t.Setenv("STARSHIP_CONFIG", assetPath+"/starship.toml")
	put(t, filepath.Join(home, ".config", "starship.toml"), "personal")
	if !s.personalStarship() {
		t.Fatal("a personal file must still take precedence over a Snow export")
	}
	if err := os.Remove(filepath.Join(home, ".config", "starship.toml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("__SNOW_STARSHIP_FALLBACK", "")
	if !s.personalStarship() {
		t.Fatal("an explicit untagged choice must not be overridden")
	}
}
