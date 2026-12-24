package firstrun

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var imageIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// LoadCoreApps reads the running image's set, if it publishes one. There
// is no fallback to another product's set or to user configuration.
func LoadCoreApps() ([]App, error) {
	return loadCoreApps("/usr/lib/os-release", "/usr/share/frostyard")
}

func loadCoreApps(osRelease, dir string) ([]App, error) {
	data, err := os.ReadFile(osRelease)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var id string
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "IMAGE_ID="); ok {
			id = strings.Trim(value, `"'`)
		}
	}
	if id == "" {
		return nil, nil
	}
	if !imageIDPattern.MatchString(id) {
		return nil, fmt.Errorf("invalid image ID %q", id)
	}
	file, err := os.Open(filepath.Join(dir, id+".core-flatpaks.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err = io.ReadAll(io.LimitReader(file, MaxAppsFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxAppsFileSize {
		return nil, errors.New("core Flatpak list is too large")
	}
	return parseCoreApps(data)
}

// The version 1 shape is published in snosi's integration contracts.
func parseCoreApps(data []byte) ([]App, error) {
	var raw struct {
		Version  int `json:"version"`
		Flatpaks []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"flatpaks"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&raw); err != nil {
		return nil, err
	}
	if !errors.Is(decoder.Decode(&struct{}{}), io.EOF) {
		return nil, errors.New("data after the core Flatpak list")
	}
	if raw.Version != 1 || len(raw.Flatpaks) == 0 {
		return nil, errors.New("core Flatpak list must be a nonempty version 1 list")
	}
	seen := make(map[string]bool, len(raw.Flatpaks))
	apps := make([]App, 0, len(raw.Flatpaks))
	for _, entry := range raw.Flatpaks {
		name := strings.TrimSpace(entry.Name)
		if name == "" || !ValidFlatpakID(entry.ID) || seen[entry.ID] {
			return nil, fmt.Errorf("invalid or duplicate core Flatpak entry %q", entry.ID)
		}
		seen[entry.ID] = true
		apps = append(apps, App{ID: entry.ID, Name: name})
	}
	return apps, nil
}
