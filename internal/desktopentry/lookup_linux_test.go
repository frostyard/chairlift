package desktopentry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookupKeepsNoDisplayEntry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	apps := filepath.Join(home, "applications")
	if err := os.Mkdir(apps, 0o700); err != nil {
		t.Fatal(err)
	}
	id := "org.example.HiddenStore"
	entry := "[Desktop Entry]\nType=Application\nName=Hidden store\nExec=/bin/true\nNoDisplay=true\n"
	if err := os.WriteFile(filepath.Join(apps, id+".desktop"), []byte(entry), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{id, id + ".desktop"} {
		if found, err := Lookup(name); !found || err != nil {
			t.Fatalf("Lookup(%q) = %t, %v; want found", name, found, err)
		}
	}
	if found, err := Lookup("org.example.MissingStore"); found || err != nil {
		t.Fatalf("missing lookup = %t, %v; want known absence", found, err)
	}
	if found, err := Lookup("org.example\x00.Store"); found || err == nil {
		t.Fatalf("invalid lookup = %t, %v; want unknown", found, err)
	}
}
