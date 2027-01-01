package shellsetup

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/unix"
)

var ToolCommands = [len(Tools)]string{"starship", "bat", "eza", "zoxide", "fzf", "direnv", "atuin"}

// InstalledTools checks executable presence without starting a shell or Brew.
func (s Setup) InstalledTools() (out [len(Tools)]bool) {
	for i, name := range ToolCommands {
		_, err := exec.LookPath(name)
		out[i] = err == nil
		for _, dir := range []string{"/home/linuxbrew/.linuxbrew/bin", filepath.Join(s.home, ".linuxbrew/bin")} {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && unix.Access(path, unix.X_OK) == nil {
				out[i] = true
			}
		}
	}
	return out
}

var IconOptions = [...]struct {
	ID, Name, ClearLabel string
	Tool                 int
}{
	{
		ID:         "11-starship-icons",
		Name:       "Show icons in the prompt",
		ClearLabel: "Clear saved prompt icon choice",
		Tool:       0,
	},
	{
		ID:         "26-eza-icons",
		Name:       "Show icons in ls",
		ClearLabel: "Clear saved ls icon choice",
		Tool:       2,
	},
}

func (s Setup) InspectIcons(sh Shell) (out [len(IconOptions)]ToolState) {
	if sh < Bash || sh >= shellCount || s.home == "" || os.Geteuid() == 0 ||
		s.config != filepath.Join(s.home, ".config") {
		return out
	}
	loader := regular(s.snippet(sh, "load"))
	dir, err := s.openDir(s.linkDir(sh), false)
	if err == nil {
		defer func() { _ = dir.Close() }()
	}
	for i, icon := range IconOptions {
		target := s.snippet(sh, icon.ID)
		state := ToolState{Available: loader && regular(target)}
		switch {
		case dir != nil:
			state.On, state.Conflict = linkAt(int(dir.Fd()), filepath.Base(target), target)
		case !errors.Is(err, fs.ErrNotExist):
			state.Conflict = "The shell links folder is not writable here."
		}
		if i == 0 && state.Conflict == "" && s.personalStarship() {
			state.Conflict = "Your Starship configuration takes priority."
		}
		out[i] = state
	}
	return out
}

func (s Setup) personalStarship() bool {
	if config, set := os.LookupEnv("STARSHIP_CONFIG"); set {
		// Match Snow's loaders: only a tagged, exact image fallback is Snow's.
		if os.Getenv("__SNOW_STARSHIP_FALLBACK") != "1" ||
			config != assetPath+"/starship.toml" && config != assetPath+"/starship-icons.toml" {
			return true
		}
	}
	for _, dir := range []string{s.config, filepath.Join(s.home, ".config")} {
		if _, err := os.Lstat(filepath.Join(dir, "starship.toml")); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

func (s Setup) SetIcons(sh Shell, index int, on bool) error {
	if index < 0 || index >= len(IconOptions) || sh < Bash || sh >= shellCount || s.home == "" || os.Geteuid() == 0 {
		return errors.New("unknown or unavailable shell option")
	}
	if s.config != filepath.Join(s.home, ".config") {
		return errors.New("icon setup needs the standard Snow shell links folder")
	}
	icon := IconOptions[index]
	if on {
		st := s.Inspect(sh)
		if st.HasLodgeSetup {
			return ErrLodge
		}
		if !st.HasLine {
			return errors.New("add the Snow setup line for this shell first")
		}
		tool := st.Tools[icon.Tool]
		status := s.InspectIcons(sh)[index]
		g, err := bindFontSettings()
		if err != nil {
			return err
		}
		key, err := g.monospace()
		if err != nil {
			return err
		}
		defer key.close()
		fonts, err := installedNerdFonts()
		if err != nil {
			return err
		}
		if !status.Available || status.Conflict != "" || !tool.Available || !tool.On || tool.Conflict != "" ||
			!s.InstalledTools()[icon.Tool] || !g.followsDesktop() || fonts.currentFamily(key.effective()) == "" {
			return errors.New("use an installed Nerd Font and turn on the matching shell switch first")
		}
	}
	return s.setSnippet(sh, icon.ID, on)
}
