package views

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/frostyard/chairlift/internal/flatpak"
)

const (
	presentationID        = "org.example.Paint"
	presentationSVG       = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#eb1b75"/></svg>`
	presentationDir       = "exports/share/applications/"
	presentationPNG       = flatpakIconTheme + "/128x128/apps/paint-icon.png"
	presentationVEC       = flatpakIconTheme + "/scalable/apps/" + presentationID + ".svg"
	presentationAppstream = "appstream/flathub/aarch64"
	presentationCache     = presentationAppstream + "/commit-hash/icons/"
)

var presentationColor = color.RGBA{R: 235, G: 27, B: 117, A: 255}

func putFlatpakAsset(t *testing.T, root, name string, data []byte) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func presentationPNGData(t *testing.T, size int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestFlatpakPresentationLooksUpScopedExports(t *testing.T) {
	userData, system := t.TempDir(), t.TempDir()
	user := filepath.Join(userData, "flatpak")
	t.Setenv("XDG_DATA_HOME", userData)
	t.Setenv("FLATPAK_USER_DIR", "")
	t.Setenv("FLATPAK_SYSTEM_DIR", system)
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "")
	putFlatpakAsset(t, user, presentationDir+presentationID+".desktop", []byte(
		"[Desktop Entry]\nName=Paint\nName[de]=Mein\\sMalprogramm\nIcon=paint-icon\n"+
			"NoDisplay=true\n[Desktop Action New]\nName[de]=New window\nIcon=another-icon\n"))
	putFlatpakAsset(t, user, presentationPNG, presentationPNGData(t, 96, presentationColor))
	putFlatpakAsset(t, user, presentationVEC, []byte(presentationSVG))
	putFlatpakAsset(t, system, "app/paint/paint.desktop", []byte("[Desktop Entry]\r\nName=System Paint\r\n"))
	if err := os.MkdirAll(filepath.Join(system, presentationDir), 0o755); err != nil {
		t.Fatal(err)
	}
	// Flatpak's exports are relative symlinks into the same installation.
	if err := os.Symlink("../../../app/paint/paint.desktop", filepath.Join(system, presentationDir, presentationID+".desktop")); err != nil {
		t.Fatal(err)
	}
	putFlatpakAsset(t, system, presentationVEC, []byte(presentationSVG))
	app := flatpak.Application{ApplicationID: presentationID, Name: presentationID, Branch: "stable"}
	for _, tc := range []struct {
		name string
		user bool
		want string
		side int
	}{
		{name: "user", user: true, want: "Mein Malprogramm", side: 96},
		{name: "system", want: "System Paint", side: 128},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := loadFlatpakPresentation(tc.user, []flatpak.Application{app})[fpKey(tc.user, presentationID, "stable")]
			if got.name != tc.want || got.icon == nil {
				t.Fatalf("presentation = %q, icon present %v, want %q and icon", got.name, got.icon != nil, tc.want)
			}
			if w, h := got.icon.Size(); w != tc.side || h != tc.side {
				t.Errorf("icon size = %d×%d, want %d×%d", w, h, tc.side, tc.side)
			}
		})
	}
}

func TestFlatpakPresentationIconFallback(t *testing.T) {
	app := flatpak.Application{
		ApplicationID: presentationID, Name: presentationID, Branch: "stable", Origin: "flathub",
		Ref: presentationID + "/aarch64/stable",
	}
	tooSmall := presentationPNGData(t, 48, presentationColor)
	tooWide := presentationPNGData(t, flatpakMaxPNGSide+1, presentationColor)
	goodPNG := presentationPNGData(t, 64, presentationColor)
	blankPNG := presentationPNGData(t, 128, color.Transparent)
	for _, tc := range []struct {
		name                        string
		exported, largeCache, cache []byte
		svg                         string
		want                        int
	}{
		{name: "export beats AppStream", exported: presentationPNGData(t, 80, presentationColor), cache: goodPNG, svg: presentationSVG, want: 80},
		{name: "small export loses to AppStream", exported: tooSmall, cache: goodPNG, svg: presentationSVG, want: 64},
		{name: "larger cache preferred", largeCache: presentationPNGData(t, 128, presentationColor), cache: goodPNG, want: 128},
		{name: "broken large cache falls through", largeCache: []byte("truncated"), cache: goodPNG, want: 64},
		{name: "transparent export and cache fall through", exported: blankPNG, largeCache: blankPNG, cache: goodPNG, want: 64},
		{name: "transparent PNG alone leaves the letter", exported: blankPNG},
		{name: "broken export loses to SVG", exported: []byte("truncated"), svg: presentationSVG, want: 128},
		{name: "oversized PNG dimensions lose to SVG", exported: tooWide, svg: presentationSVG, want: 128},
		{name: "oversized PNG file loses to SVG", exported: append(bytes.Clone(goodPNG), make([]byte, flatpakIconLimit)...), svg: presentationSVG, want: 128},
		{name: "missing assets"},
		{name: "broken SVG", svg: "not SVG"},
		{name: "unpainted SVG", svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"/>`},
		{name: "oversized SVG", svg: presentationSVG + strings.Repeat(" ", flatpakSVGLimit)},
		{name: "too many SVG nodes", svg: strings.Replace(presentationSVG, "</svg>", strings.Repeat("<g/>", 512)+"</svg>", 1)},
		{name: "nested masks", svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
			<defs><mask id="a"><rect width="64" height="64" fill="white"/></mask>
			<mask id="b"><rect width="64" height="64" fill="white" mask="url(#a)"/></mask></defs>
			<rect width="64" height="64" fill="red" mask="url(#b)"/></svg>`},
		{name: "namespaced marker", svg: `<svg xmlns="http://www.w3.org/2000/svg" xmlns:s="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
			<defs><s:marker id="m"><circle r="1"/></s:marker></defs>
			<path d="M4 4L60 60" stroke="red" marker-end="url(#m)"/></svg>`},
		{name: "use reference", svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
			<defs><rect id="r" width="64" height="64"/></defs><use href="#r"/></svg>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("FLATPAK_USER_DIR", root)
			cache := filepath.Join(root, presentationAppstream)
			if err := os.MkdirAll(cache, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("commit-hash", filepath.Join(cache, "active")); err != nil {
				t.Fatal(err)
			}
			for path, data := range map[string][]byte{
				flatpakIconTheme + "/128x128/apps/" + presentationID + ".png": tc.exported,
				presentationCache + "128x128/" + presentationID + ".png":      tc.largeCache,
				presentationCache + "64x64/" + presentationID + ".png":        tc.cache,
				presentationVEC: []byte(tc.svg),
			} {
				if len(data) > 0 {
					putFlatpakAsset(t, root, path, data)
				}
			}
			got := loadFlatpakPresentation(true, []flatpak.Application{app})[fpKey(true, presentationID, "stable")]
			if got.name != "" {
				t.Errorf("invented desktop name %q", got.name)
			}
			if tc.want == 0 {
				if got.icon != nil {
					t.Error("an unusable icon displaced the letter fallback")
				}
			} else if got.icon == nil {
				t.Error("no icon loaded")
			} else if w, h := got.icon.Size(); w != tc.want || h != tc.want {
				t.Errorf("icon = %d×%d, want %d×%d", w, h, tc.want, tc.want)
			}
		})
	}
}

func TestFlatpakPresentationRejectsOutsideSymlinks(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	t.Setenv("FLATPAK_SYSTEM_DIR", root)
	desktop := presentationDir + presentationID + ".desktop"
	putFlatpakAsset(t, other, desktop, []byte("[Desktop Entry]\nName=Wrong installation\n"))
	putFlatpakAsset(t, other, presentationVEC, []byte(presentationSVG))
	for _, path := range []string{desktop, presentationVEC} {
		dst := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(other, path), dst); err != nil {
			t.Fatal(err)
		}
	}
	app := flatpak.Application{ApplicationID: presentationID, Branch: "stable"}
	got := loadFlatpakPresentation(false, []flatpak.Application{app})[fpKey(false, presentationID, "stable")]
	if got.name != "" || got.icon != nil {
		t.Error("read artwork or name from outside the installation")
	}
}
