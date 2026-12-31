package views

import (
	"bytes"
	"encoding/xml"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/flatpak"
	"github.com/frostyard/chairlift/internal/i18n"
)

const (
	flatpakDesktopLimit = 64 << 10
	flatpakIconLimit    = 512 << 10
	flatpakMinPNGSide   = 64
	flatpakMaxPNGSide   = 512
	flatpakSVGSide      = 128
	flatpakSVGLimit     = 64 << 10
	flatpakIconTheme    = "exports/share/icons/hicolor"
)

type fpPresentation struct {
	name string
	icon *ui.Bitmap
}

// loadFlatpakPresentation reads and decodes on an Apps worker after the
// inventory is published. Missing metadata is not an inventory error.
func loadFlatpakPresentation(user bool, apps []flatpak.Application) map[string]fpPresentation {
	if len(apps) == 0 {
		return nil
	}
	dir := os.Getenv("FLATPAK_SYSTEM_DIR")
	if dir == "" {
		dir = "/var/lib/flatpak"
	}
	if user {
		dir = os.Getenv("FLATPAK_USER_DIR")
		if dir == "" {
			data := os.Getenv("XDG_DATA_HOME")
			if !filepath.IsAbs(data) {
				home, err := os.UserHomeDir()
				if err != nil {
					return nil
				}
				data = filepath.Join(home, ".local", "share")
			}
			dir = filepath.Join(data, "flatpak")
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	locales := i18n.Candidates(os.Getenv)
	pngDirs := flatpakPNGDirs(root)
	out := make(map[string]fpPresentation, len(apps))
	for _, a := range apps {
		if !flatpakPathComponent(a.ApplicationID) {
			continue
		}
		key := fpKey(user, a.ApplicationID, a.Branch)
		if _, ok := out[key]; ok {
			continue
		}
		desktop := filepath.Join("exports/share/applications", a.ApplicationID+".desktop")
		name, iconName := flatpakDesktopFields(readFlatpakAsset(root, desktop, flatpakDesktopLimit), locales)
		out[key] = fpPresentation{name: name, icon: flatpakAppIcon(root, pngDirs, a, iconName)}
	}
	return out
}

func flatpakPathComponent(s string) bool {
	return filepath.IsLocal(s) && filepath.Base(s) == s && s != "." && !strings.ContainsRune(s, 0)
}

// The entry's action sections have their own Name and Icon. Read only the
// main group, without executing or resolving any of its other fields.
func flatpakDesktopFields(data []byte, locales []string) (name, icon string) {
	fields := map[string]string{}
	inEntry := false
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			if inEntry {
				break
			}
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key != "Name" && key != "Icon" && !strings.HasPrefix(key, "Name[") {
			continue
		}
		value = strings.TrimSpace(flatpakDesktopEscapes.Replace(strings.TrimSpace(value)))
		if len(value) <= 1024 && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0 {
			fields[key] = value
		}
	}
	name = fields["Name"]
	for _, locale := range locales {
		if localized := fields["Name["+locale+"]"]; localized != "" {
			name = localized
			break
		}
	}
	return name, fields["Icon"]
}

var flatpakDesktopEscapes = strings.NewReplacer(`\\`, `\`, `\s`, " ", `\n`, "\n", `\r`, "\r", `\t`, "\t")

// Enumerate exported hicolor size directories once per scope; the PNG
// header, not its parent directory's name, determines its real size.
func flatpakPNGDirs(root *os.Root) []string {
	dir, err := root.OpenFile(flatpakIconTheme, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = dir.Close() }()
	entries, _ := dir.ReadDir(128)
	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Name() != "scalable" && (entry.IsDir() || entry.Type()&os.ModeSymlink != 0) {
			dirs = append(dirs, filepath.Join(flatpakIconTheme, entry.Name(), "apps"))
		}
	}
	slices.Sort(dirs)
	return dirs
}

func flatpakAppIcon(root *os.Root, pngDirs []string, a flatpak.Application, iconName string) *ui.Bitmap {
	id := a.ApplicationID
	names := []string{id}
	if flatpakPathComponent(iconName) {
		name := strings.TrimSuffix(strings.TrimSuffix(iconName, ".png"), ".svg")
		if name != "" && name != id {
			names = []string{name, id}
		}
	}
	for _, name := range names {
		for _, dir := range pngDirs {
			if icon := decodeFlatpakPNG(root, filepath.Join(dir, name+".png")); icon != nil {
				return icon
			}
		}
	}
	// --columns=ref prints ID/arch/branch (some producers include app/).
	idRef, archBranch, _ := strings.Cut(strings.TrimPrefix(a.Ref, "app/"), "/")
	arch, _, hasBranch := strings.Cut(archBranch, "/")
	if idRef == id && hasBranch && flatpakPathComponent(arch) && flatpakPathComponent(a.Origin) {
		cache := filepath.Join("appstream", a.Origin, arch, "active", "icons")
		for _, size := range []string{"128x128", "64x64"} {
			if icon := decodeFlatpakPNG(root, filepath.Join(cache, size, id+".png")); icon != nil {
				return icon
			}
		}
	}
	scalable := filepath.Join(flatpakIconTheme, "scalable", "apps")
	for _, name := range names {
		if icon := decodeFlatpakSVG(root, filepath.Join(scalable, name+".svg")); icon != nil {
			return icon
		}
	}
	return nil
}

// Root permits the relative export and AppStream symlinks Flatpak creates
// without following links outside the installation. Nonblocking open lets
// us reject special files (including FIFOs) without waiting on them.
func readFlatpakAsset(root *os.Root, path string, limit int64) []byte {
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = file.Close() }()
	st, err := file.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

func decodeFlatpakPNG(root *os.Root, path string) *ui.Bitmap {
	data := readFlatpakAsset(root, path, flatpakIconLimit)
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || min(cfg.Width, cfg.Height) < flatpakMinPNGSide || max(cfg.Width, cfg.Height) > flatpakMaxPNGSide {
		return nil
	}
	pixels, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return visibleFlatpakBitmap(pixels)
}

func decodeFlatpakSVG(root *os.Root, path string) (icon *ui.Bitmap) {
	data := readFlatpakAsset(root, path, flatpakSVGLimit)
	if !simpleFlatpakSVG(data) {
		return nil
	}
	// Keep parser or renderer panics from external artwork off the window
	// path. Render once here so both views get the same bounded bitmap.
	defer func() {
		if recover() != nil {
			icon = nil
		}
	}()
	svg, err := ui.ParseSVG(data)
	if err != nil {
		return nil
	}
	w, h := svg.Size()
	if w <= 0 || h <= 0 || math.IsNaN(float64(w+h)) || math.IsInf(float64(w+h), 0) {
		return nil
	}
	return visibleFlatpakBitmap(svg.Image(flatpakSVGSide, flatpakSVGSide, nil))
}

// Keep SVG a simple fallback. MyGo's compile budget does not bound repeated
// drawing of shared subtrees (in particular, masks). Check before ParseSVG:
// use and markers can expand during compilation, and images can embed SVGs
// that would bypass a check of the outer document alone.
func simpleFlatpakSVG(data []byte) bool {
	dec := xml.NewDecoder(bytes.NewReader(data))
	nodes, depth := 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nodes > 0
		}
		if err != nil {
			return false
		}
		switch el := tok.(type) {
		case xml.StartElement:
			nodes++
			depth++
			if nodes > 512 || depth > 32 {
				return false
			}
			switch el.Name.Local {
			case "mask", "marker", "use", "pattern", "image", "filter", "style", "text":
				return false
			}
		case xml.EndElement:
			depth--
		}
	}
}

func visibleFlatpakBitmap(pixels image.Image) *ui.Bitmap {
	b := pixels.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := pixels.At(x, y).RGBA()
			if a>>8 != 0 { // MyGo stores 8-bit alpha.
				return ui.NewBitmap(pixels)
			}
		}
	}
	return nil
}
