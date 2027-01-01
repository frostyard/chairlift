package shellsetup

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFontReceiptRestoresOnlyOwnedValue(t *testing.T) {
	for _, tt := range []struct{ name, earlier, later string }{
		{name: "unset"}, {name: "set", earlier: "Personal Mono 14"},
		{name: "restore prior Nerd Font weight", earlier: "FiraCode Nerd Font Mono Semi-Bold 14"},
		{name: "preserve later Nerd Font weight", earlier: "Personal Mono 14", later: "FiraCode Nerd Font Mono Bold 14"},
		{name: "later change", earlier: "Personal Mono 14", later: "Another Mono 18"},
		{name: "later reset", earlier: "Personal Mono 14", later: "reset"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := t.TempDir()
			var current *string
			if tt.earlier != "" {
				current = &tt.earlier
			}
			effective := func() string {
				if current != nil {
					return *current
				}
				return "Image Default 12"
			}
			writes := 0
			key := fontKeyAccess{user: func() *string { return current }, effective: effective, write: func(value *string) error { current = value; writes++; return nil }}
			change := func(family string) error {
				// Reopen the directory as a fresh GUI would.
				dir, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = dir.Close() }()
				return setFont(int(dir.Fd()), key, family)
			}
			if err := change("FiraCode Nerd Font Mono"); err != nil {
				t.Fatal(err)
			}
			size := "14"
			if tt.earlier == "" {
				size = "12"
			}
			if current == nil || *current != "FiraCode Nerd Font Mono "+size {
				t.Fatalf("what was written: %v", effective())
			}
			if err := change("Different Nerd Font"); err == nil {
				t.Fatal("overwrote the sole restoration receipt")
			}
			if tt.later == "reset" {
				current = nil
			} else if tt.later != "" {
				current = &tt.later
			}
			want := current
			if tt.later == "" {
				want = nil
				if tt.earlier != "" {
					want = &tt.earlier
				}
			}
			if err := change(""); err != nil {
				t.Fatal(err)
			}
			if !sameFontValue(current, want) {
				t.Fatalf("Off left %q", effective())
			}
			if tt.later != "" && writes != 1 {
				t.Fatalf("Off wrote over a later change (%d writes)", writes)
			}
			if _, err := os.Stat(filepath.Join(path, fontStateFile)); !os.IsNotExist(err) {
				t.Fatalf("receipt still present: %v", err)
			}
		})
	}
}

func TestFontReceiptRefusesForeignLink(t *testing.T) {
	path := t.TempDir()
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if err := os.Symlink("elsewhere", filepath.Join(path, fontStateFile)); err != nil {
		t.Fatal(err)
	}
	if err := setFont(int(dir.Fd()), fontKeyAccess{}, "FiraCode Nerd Font Mono"); err == nil {
		t.Fatal("replaced foreign link")
	}
}

func TestNerdFontChoicesFromFontsBundle(t *testing.T) {
	// Sorted output of fc-list --format='%{family}\n' ':spacing=100' (Fontconfig 2.15.0)
	// with only the 3.5.1 0xProto, CaskaydiaMono and FiraCode cask font files.
	data, err := os.ReadFile("testdata/fonts-bundle-fc-list.txt")
	if err != nil {
		t.Fatal(err)
	}
	fonts := nerdFamilies(string(data))
	want := []string{
		"0xProto Nerd Font", "0xProto Nerd Font Mono",
		"CaskaydiaMono Nerd Font", "CaskaydiaMono Nerd Font Mono",
		"FiraCode Nerd Font", "FiraCode Nerd Font Mono",
	}
	if !slices.Equal(fonts.families, want) {
		t.Fatalf("offered families = %q; want %q", fonts.families, want)
	}
	for _, tt := range []struct{ name, setting string }{
		{name: "fractional size", setting: "FiraCode Nerd Font Mono 13.5"},
		{name: "Fontconfig abbreviation", setting: "FiraCode Nerd Font Mono SemBd 14"},
		{name: "Fontconfig Retina name", setting: "FiraCode Nerd Font Mono Ret 14"},
		{name: "Pango Semi-Bold", setting: "FiraCode Nerd Font Mono Semi-Bold 11"},
		{name: "Pango Bold", setting: "FiraCode Nerd Font Mono Bold 11"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := fonts.currentFamily(tt.setting), "FiraCode Nerd Font Mono"; got != want {
				t.Errorf("current family for %q = %q; want %q", tt.setting, got, want)
			}
		})
	}
}

func TestCurrentFontUsesLongestOfferedFamily(t *testing.T) {
	fonts := nerdFamilies("X Nerd Font\nX Nerd Font Mono,Other Nerd Font\n")
	for _, tt := range []struct{ name, setting, want string }{
		{name: "shorter exact family", setting: "X Nerd Font 11", want: "X Nerd Font"},
		{name: "longer exact family", setting: "X Nerd Font Mono 11", want: "X Nerd Font Mono"},
		{name: "longer family with suffix", setting: "X Nerd Font Mono Bold 11", want: "X Nerd Font Mono"},
		{name: "space required after prefix", setting: "X Nerd Fonts Bold 11"},
		{name: "name not offered", setting: "Other Nerd Font 11"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := fonts.currentFamily(tt.setting); got != tt.want {
				t.Errorf("current family for %q = %q; want %q", tt.setting, got, tt.want)
			}
		})
	}
}

func TestNerdFontChoiceSkipsLeadingShortName(t *testing.T) {
	fonts := nerdFamilies("CaskaydiaMono NFM,CaskaydiaMono Nerd Font Mono,CaskaydiaMono NFM SemiBold\nOther Font\n")
	if want := []string{"CaskaydiaMono Nerd Font Mono"}; !slices.Equal(fonts.families, want) {
		t.Fatalf("offered families = %q; want %q", fonts.families, want)
	}
}

func TestFontReceiptUsesStandardSnowConfig(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("font setup is available only in a user session")
	}
	home := t.TempDir()
	custom := filepath.Join(home, "xdg")
	s := At(home, custom, "", "", t.TempDir())
	dir, err := s.fontDir(true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if want := filepath.Join(home, ".config", "snow", "fonts"); dir.Name() != want {
		t.Fatalf("font receipt directory = %q; want %q", dir.Name(), want)
	}
	if _, err := os.Lstat(custom); !os.IsNotExist(err) {
		t.Fatalf("custom config directory was touched: %v", err)
	}
}
