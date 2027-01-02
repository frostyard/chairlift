// Package shellsetup implements the unprivileged Snow shell setup contract.
// It never launches a shell, evaluates dotfiles or changes Homebrew packages.
package shellsetup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const assetPath = "/usr/share/snow/shell"
const marker = "# Snow shell setup"

// ErrLodge reports that Lodge owns Bash setup on this account.
var ErrLodge = errors.New("lodge sets up bash on this account")

// Shell is an index in Shells. The path and filename are never user input.
type Shell int

const (
	Bash Shell = iota
	Zsh
	Fish
	shellCount
)

var Shells = [shellCount]struct{ ID, Name string }{
	{"bash", "Bash"}, {"zsh", "Zsh"}, {"fish", "Fish"},
}

type Tool struct {
	ID, Name, Detail string
	Recommended      bool
}

// Tools is also the ordered inventory of installed snippet names.
var Tools = [...]Tool{
	{"10-starship", "Show a more useful prompt", "Starship replaces your current prompt.", true},
	{"20-bat", "Use bat for cat", "Add colours and line numbers.", false},
	{"25-eza", "Use eza for ls", "Change directory listings and options.", false},
	{"30-zoxide", "Jump to folders with z", "Keep cd as it is.", true},
	{"40-fzf", "Pick files with Ctrl+T", "Leave Tab alone.", true},
	{"85-direnv", "Load project environments", "You still approve each .envrc.", true},
	{"90-atuin", "Search history with Ctrl+R", "Keep history on this computer.", true},
}

type ToolState struct {
	On, Available bool
	Conflict      string
}

type State struct {
	Shell              Shell
	Path, Line         string
	Available, HasLine bool
	LineKnown          bool // could inspect the file for the exact line (or the file doesn't exist)
	HasMarkerLine      bool // non-comment Snow marker line; indentation and trailing spaces/tabs allowed
	HasLodgeSetup      bool // Bash only: the fixed marker is a readable ordinary file
	CopyOnly           string
	Tools              [len(Tools)]ToolState
	stamp              fileStamp
}

// HasChoices reports whether this shell has any saved choices, whether or not
// its startup file currently contains the line that uses them.
func (st State) HasChoices() bool {
	for _, tool := range st.Tools {
		if tool.On {
			return true
		}
	}
	return false
}

type States [shellCount]State

// Setup holds paths from this account's session. It is immutable after creation
// and intended for a worker. Production always fixes the image-assets path.
type Setup struct {
	home, config, data, zdot, assets string
}

func New() Setup {
	home, _ := os.UserHomeDir()
	return At(home, os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_DATA_HOME"), os.Getenv("ZDOTDIR"), assetPath)
}

// At supplies an isolated home and image tree to tests. An unset or relative
// XDG directory uses its specified home default.
func At(home, config, data, zdot, assets string) Setup {
	if !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
		return Setup{}
	}
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config")
	}
	if !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local/share")
	}
	if zdot == "" {
		zdot = home
	}
	return Setup{filepath.Clean(home), filepath.Clean(config), filepath.Clean(data), filepath.Clean(zdot), filepath.Clean(assets)}
}

func (s Setup) startup(sh Shell) string {
	switch sh {
	case Bash:
		return filepath.Join(s.home, ".bashrc")
	case Zsh:
		return filepath.Join(s.zdot, ".zshrc")
	default:
		return filepath.Join(s.config, "fish", "config.fish")
	}
}

func (s Setup) lodgeMarker() string {
	return filepath.Join(s.home, ".local", "share", "chezmoi", ".lodge.toml")
}

func (s Setup) snippet(sh Shell, id string) string {
	name := Shells[sh].ID
	return filepath.Join(s.assets, name, id+"."+name)
}

func (s Setup) linkDir(sh Shell) string {
	return filepath.Join(s.config, "snow", "shell", Shells[sh].ID+".d")
}

func (s Setup) linkName(sh Shell, index int) string {
	return Tools[index].ID + "." + Shells[sh].ID
}

// line uses only the fixed asset path, never a user's path or test override.
func line(sh Shell) string {
	name := Shells[sh].ID
	p := assetPath + "/" + name + "/load." + name
	if sh == Fish {
		return "test ! -r " + p + "; or source " + p + " " + marker
	}
	return "[ ! -r " + p + " ] || . " + p + " " + marker
}

func regular(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}

func (s Setup) InspectAll() (out States) {
	for sh := range Shells {
		out[sh] = s.Inspect(Shell(sh))
	}
	return out
}

func (s Setup) Inspect(sh Shell) State {
	if sh < Bash || sh >= shellCount || s.home == "" || os.Geteuid() == 0 {
		return State{}
	}
	st := State{Shell: sh, Path: s.startup(sh), Line: line(sh), Available: regular(s.snippet(sh, "load"))}
	st.HasLodgeSetup = sh == Bash && s.HasLodgeSetup()
	if !st.Available {
		return st
	}
	body, stamp, why := s.readStartup(st.Path)
	st.stamp = stamp
	st.CopyOnly = why
	st.LineKnown = why == ""
	if !st.LineKnown {
		body, st.LineKnown = readCopyOnlyStartup(st.Path)
	}
	if st.LineKnown {
		st.HasLine, _ = loaderOffset(body, st.Line)
		st.HasMarkerLine = hasMarkerLine(body)
	}
	if st.CopyOnly == "" {
		st.CopyOnly = s.editBlock(sh, body, st.Line)
	}
	dir, err := s.openDir(s.linkDir(sh), false)
	if err == nil {
		defer func() { _ = dir.Close() }()
	}
	for i, tool := range Tools {
		target := s.snippet(sh, tool.ID)
		status := ToolState{Available: regular(target), Conflict: conflict(body, i)}
		if dir != nil {
			status.On, why = linkAt(int(dir.Fd()), s.linkName(sh, i), target)
			if why != "" {
				status.Conflict = why
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			status.Conflict = "The shell links folder is not writable here."
		}
		st.Tools[i] = status
	}
	return st
}

// conflict is a bounded, conservative hint, not a shell parser. The image
// snippets also skip recognized initializers that ran in sourced files.
func conflict(body []byte, i int) string {
	patterns := [...][]string{
		{"starship init", "oh-my-posh init", "powerlevel10k", "fish_prompt"},
		{"alias cat", "function cat", "cat()"},
		{"alias ls", "function ls", "ls()"},
		{"zoxide init", "alias z", "function z", "z()"},
		{"fzf --", ".fzf.", "key-bindings.", "fzf_configure_bindings", "tv init"},
		{"direnv hook"},
		{"atuin init", "tv init", "bash-preexec", "ble.sh", "fzf --", ".fzf.", "key-bindings."},
	}
	for row := range strings.Lines(string(body)) {
		row = strings.TrimSpace(row)
		if row == "alias ls='ls --color=auto'" || strings.HasPrefix(row, "#") {
			continue
		}
		for _, hint := range patterns[i] {
			if hasShellHint(row, hint) {
				return "Your shell file may already set this up."
			}
		}
	}
	return ""
}

// hasShellHint treats word-like parts of each hint as complete shell names.
// Punctuation in hints such as ".fzf." and "fzf --" intentionally matches
// prefixes/suffixes of file names and options.
func hasShellHint(row, hint string) bool {
	for rest := row; ; {
		i := strings.Index(rest, hint)
		if i < 0 {
			return false
		}
		start := len(row) - len(rest) + i
		end := start + len(hint)
		left := !shellNameByte(hint[0]) || start == 0 || !shellNameByte(row[start-1])
		right := !shellNameByte(hint[len(hint)-1]) || end == len(row) || !shellNameByte(row[end])
		if left && right {
			return true
		}
		rest = rest[i+1:]
	}
}

func shellNameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

// linkAt distinguishes an owned dangling link from an ordinary file or a
// foreign symlink. Only the exact image link records an on switch.
func linkAt(dir int, name, target string) (bool, string) {
	buf := make([]byte, 4096)
	n, err := unix.Readlinkat(dir, name, buf)
	if err == nil && string(buf[:n]) == target {
		return true, ""
	}
	if errors.Is(err, unix.ENOENT) {
		return false, ""
	}
	return false, "A file or link of your own is already here."
}

func (s Setup) SetTool(sh Shell, index int, on bool) error {
	if index < 0 || index >= len(Tools) {
		return errors.New("unknown shell option")
	}
	st := s.Inspect(sh)
	if !st.Available {
		return errors.New("this image doesn't provide shell setup")
	}
	if on && st.HasLodgeSetup {
		return ErrLodge
	}
	tool := st.Tools[index]
	if on && !tool.On && (!tool.Available || tool.Conflict != "") {
		return fmt.Errorf("cannot enable %s; check its switch for details", Tools[index].Name)
	}
	return s.setSnippet(sh, Tools[index].ID, on)
}

// RecommendedTools selects new links for installed tools with available,
// conflict-free snippets. Aliases and saved choices are left as-is.
func (st State) RecommendedTools(installed [len(Tools)]bool) (out [len(Tools)]bool) {
	for i, tool := range Tools {
		x := st.Tools[i]
		out[i] = installed[i] && tool.Recommended && !x.On && x.Available && x.Conflict == ""
	}
	return out
}

// RecommendInstalled saves new choices for the installed recommended tools.
func (s Setup) RecommendInstalled(sh Shell, installed [len(Tools)]bool) error {
	st := s.Inspect(sh)
	if !st.Available {
		return errors.New("this image doesn't provide shell setup")
	}
	if st.HasLodgeSetup {
		return ErrLodge
	}
	selected := st.RecommendedTools(installed)
	if selected == [len(Tools)]bool{} {
		return errors.New("no new recommended choices to turn on")
	}
	var issues []error
	for i, on := range selected {
		if on {
			if err := s.setSnippet(sh, Tools[i].ID, true); err != nil {
				issues = append(issues, fmt.Errorf("%s: %w", Tools[i].Name, err))
			}
		}
	}
	return errors.Join(issues...)
}

func (s Setup) setSnippet(sh Shell, id string, on bool) error {
	dir, err := s.openDir(s.linkDir(sh), on)
	if !on && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	fd := int(dir.Fd())
	target := s.snippet(sh, id)
	name := filepath.Base(target)
	current, why := linkAt(fd, name, target)
	if why != "" {
		return errors.New("kept your existing file or link")
	}
	if current == on {
		return nil
	}
	if on {
		return unix.Symlinkat(target, fd, name)
	}
	return unix.Unlinkat(fd, name, 0)
}
