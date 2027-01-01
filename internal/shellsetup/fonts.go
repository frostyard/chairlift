package shellsetup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

const fontStateFile = "state.json"

type FontStatus struct {
	Families                     []string
	Current                      string
	Family                       string // offered Nerd Font family matching the effective system setting
	Follows, Writable, Saved, On bool
	Err                          error
}

type savedFont struct {
	Previous *string `json:"previous"`
	Written  string  `json:"written"`
}

type fontKeyAccess struct {
	user      func() *string
	effective func() string
	writable  func() bool
	write     func(*string) error
	close     func()
}

func sameFontValue(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

type nerdFontInventory struct {
	families []string
	names    map[string]struct{}
}

func installedNerdFonts() (nerdFontInventory, error) {
	const exe = "/usr/bin/fc-list"
	args := []string{"--format=%{family}\\n", ":spacing=100"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	trace := cmdlog.Start(exe, args...)
	cmd.Stderr = trace.Stderr(os.Stderr)
	data, err := cmd.Output()
	trace.End(err)
	if err != nil {
		return nerdFontInventory{}, err
	}
	return nerdFamilies(string(data)), nil
}

func nerdFamilies(output string) nerdFontInventory {
	fonts := nerdFontInventory{names: make(map[string]struct{})}
	for line := range strings.SplitSeq(output, "\n") {
		var family string
		for name := range strings.SplitSeq(line, ",") {
			name = strings.TrimSpace(name)
			valid := !strings.ContainsAny(name, "\x00\r") && utf8.ValidString(name) && len(name) <= 256
			if !valid || !strings.Contains(name, " Nerd Font") {
				continue
			}
			if family == "" {
				family = name
				fonts.families = append(fonts.families, family)
			}
			fonts.names[name] = struct{}{}
		}
	}
	slices.Sort(fonts.families)
	fonts.families = slices.Compact(fonts.families)
	return fonts
}

func fontDescription(value string) (family, size string) {
	value = strings.TrimSpace(value)
	if i := strings.LastIndexByte(value, ' '); i >= 0 {
		if n, err := strconv.ParseFloat(value[i+1:], 64); err == nil && n > 0 && n <= 200 {
			return strings.TrimSpace(value[:i]), value[i+1:]
		}
	}
	return value, ""
}

func (fonts nerdFontInventory) currentFamily(value string) string {
	description, _ := fontDescription(value)
	var longest string
	for _, family := range fonts.families {
		if len(family) <= len(longest) {
			continue
		}
		if description == family || strings.HasPrefix(description, family+" ") {
			longest = family
		}
	}
	return longest
}

func (s Setup) fontDir(create bool) (*os.File, error) {
	if s.home == "" || os.Geteuid() == 0 {
		return nil, errors.New("font setup is available only in a user session")
	}
	return s.openDir(filepath.Join(s.home, ".config", "snow", "fonts"), create)
}

func readSavedFont(fd int) (savedFont, fileStamp, error) {
	data, stamp, why := readAt(fd, fontStateFile)
	var value savedFont
	if why != "" {
		return value, stamp, errors.New("cannot safely read the saved font setting")
	}
	if !stamp.exists {
		return value, stamp, nil
	}
	if err := json.Unmarshal(data, &value); err != nil || value.Written == "" || !validFontValue(value.Written) || (value.Previous != nil && !validFontValue(*value.Previous)) {
		return savedFont{}, stamp, errors.New("saved font setting is invalid")
	}
	return value, stamp, nil
}

func validFontValue(s string) bool {
	return !strings.ContainsRune(s, 0) && utf8.ValidString(s) && len(s) <= 4096
}

// InspectFont never changes settings or creates the state directory.
func (s Setup) InspectFont() FontStatus {
	g, err := bindFontSettings()
	if err != nil {
		return FontStatus{Err: err}
	}
	key, err := g.monospace()
	if err != nil {
		return FontStatus{Err: err}
	}
	defer key.close()
	st := FontStatus{Current: key.effective(), Follows: g.followsDesktop(), Writable: key.writable()}
	dir, err := s.fontDir(false)
	if err == nil {
		defer func() { _ = dir.Close() }()
		saved, stamp, err := readSavedFont(int(dir.Fd()))
		st.Saved, st.Err = stamp.exists && err == nil, err
		st.On = st.Saved && st.Current == saved.Written && sameFontValue(key.user(), &saved.Written)
	} else if !errors.Is(err, os.ErrNotExist) {
		st.Err = err
	}
	fonts, err := installedNerdFonts()
	st.Families = fonts.families
	st.Family = fonts.currentFamily(st.Current)
	st.Err = errors.Join(st.Err, err)
	return st
}

// SetFont rechecks eligibility after the confirmation. Empty family is Off
// and remains available if a terminal or a font was subsequently removed.
func (s Setup) SetFont(family string) error {
	g, err := bindFontSettings()
	if err != nil {
		return err
	}
	key, err := g.monospace()
	if err != nil {
		return err
	}
	defer key.close()
	if family != "" {
		if !g.followsDesktop() || !key.writable() {
			return errors.New("a supported terminal must follow a writable desktop font setting")
		}
		fonts, err := installedNerdFonts()
		if err != nil {
			return err
		}
		if _, installed := fonts.names[family]; !installed {
			return errors.New("that Nerd Font is no longer installed")
		}
	}
	dir, err := s.fontDir(family != "")
	if family == "" && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	fd := int(dir.Fd())
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return err
	}
	return setFont(fd, key, family)
}

func setFont(fd int, key fontKeyAccess, family string) error {
	saved, stamp, err := readSavedFont(fd)
	if err != nil {
		return err
	}
	if family == "" {
		if !stamp.exists {
			return nil
		}
		if ownsFont(key, saved) {
			if err := key.write(saved.Previous); err != nil {
				return err
			}
		}
		return unix.Unlinkat(fd, fontStateFile, 0)
	}
	if stamp.exists {
		return errors.New("turn off the previous font choice first")
	}
	_, size := fontDescription(key.effective())
	if size == "" {
		size = "11"
	}
	saved = savedFont{Previous: key.user(), Written: family + " " + size}
	if saved.Previous != nil && !validFontValue(*saved.Previous) {
		return errors.New("the earlier font setting cannot be saved safely")
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	if err := replaceAt(fd, fontStateFile, data, stamp); err != nil {
		return err
	}
	if err := unix.Fsync(fd); err != nil {
		return err
	}
	// Store the receipt first, then recheck the user's value before changing it.
	if !sameFontValue(key.user(), saved.Previous) {
		return errors.New("the font setting changed; clear the saved choice and try again")
	}
	return key.write(&saved.Written)
}

func ownsFont(key fontKeyAccess, saved savedFont) bool {
	return key.effective() == saved.Written && sameFontValue(key.user(), &saved.Written)
}
