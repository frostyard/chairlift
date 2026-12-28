package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShippedConfigsHaveNoCleanupActions(t *testing.T) {
	for _, name := range []string{"config.yml", "config.bootc-example.yml"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// Check the file before the legacy action is filtered out on load.
			raw, loadErr := parseAndValidate(path, data)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			if actions := raw.MaintenancePage["maintenance_cleanup_group"].Actions; actions != nil && len(*actions) != 0 {
				t.Errorf("shipped cleanup actions = %+v, want none", *actions)
			}
		})
	}
}

func TestLoadSkipsRetiredBootCleanup(t *testing.T) {
	path := writeConfigFile(t, `maintenance_page:
  maintenance_cleanup_group:
    enabled: true
    actions:
      - title: Clean Up Boot Old Entries
        script: /usr/libexec/bls-gc
        sudo: true
      - title: Local administrator script
        script: /usr/local/libexec/local-cleanup
        sudo: true
      - title: Renamed legacy action
        script: /usr/libexec/./bls-gc
        sudo: false
      - title: User cleanup
        script: /usr/local/libexec/user-cleanup
        sudo: false
`)
	withConfigPaths(t, []string{path})
	cfg, loadErr := Load()
	if loadErr != nil {
		t.Fatalf("Load() must accept legacy entries: %v", loadErr)
	}
	groupsEqual(t, "maintenance_page", "maintenance_cleanup_group",
		cfg.MaintenancePage["maintenance_cleanup_group"], GroupConfig{
			Enabled: true,
			Actions: []ActionConfig{
				{Title: "Local administrator script", Script: "/usr/local/libexec/local-cleanup", Sudo: true},
				{Title: "User cleanup", Script: "/usr/local/libexec/user-cleanup"},
			},
		})
}
