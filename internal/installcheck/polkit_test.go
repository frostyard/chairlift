package installcheck

import (
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/frostyard/chairlift/internal/bootc"
	"github.com/frostyard/chairlift/internal/sysupdate"
)

const execPathAnnotation = "org.freedesktop.policykit.exec.path"

type policyDocument struct {
	XMLName xml.Name       `xml:"policyconfig"`
	Actions []policyAction `xml:"action"`
}

type policyAction struct {
	ID          string             `xml:"id,attr"`
	Description string             `xml:"description"`
	Message     string             `xml:"message"`
	Defaults    policyDefaults     `xml:"defaults"`
	Annotations []policyAnnotation `xml:"annotate"`
}

type policyDefaults struct {
	AllowAny      string `xml:"allow_any"`
	AllowInactive string `xml:"allow_inactive"`
	AllowActive   string `xml:"allow_active"`
}

type policyAnnotation struct {
	Key   string `xml:"key,attr"`
	Value string `xml:",chardata"`
}

type expectedPolicyAction struct {
	ID          string
	Description string
	Message     string
	Path        string
}

func loadPolicy(t *testing.T, name string) policyDocument {
	t.Helper()

	path := filepath.Join(RepoRoot(), "data", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}

	var document policyDocument
	if err := xml.Unmarshal(data, &document); err != nil {
		t.Fatalf("parsing PolicyKit XML %s: %v", path, err)
	}
	if document.XMLName.Local != "policyconfig" {
		t.Fatalf("%s root element = %q, want policyconfig", path, document.XMLName.Local)
	}
	return document
}

func assertPolicyActions(t *testing.T, name string, expected []expectedPolicyAction) {
	t.Helper()

	document := loadPolicy(t, name)
	if len(document.Actions) != len(expected) {
		t.Fatalf("%s has %d actions, want %d", name, len(document.Actions), len(expected))
	}

	byID := make(map[string]policyAction, len(document.Actions))
	for _, action := range document.Actions {
		if _, exists := byID[action.ID]; exists {
			t.Fatalf("%s repeats action id %q", name, action.ID)
		}
		byID[action.ID] = action
	}

	wantDefaults := policyDefaults{
		AllowAny:      "auth_admin",
		AllowInactive: "auth_admin",
		AllowActive:   "auth_admin_keep",
	}
	for _, want := range expected {
		action, ok := byID[want.ID]
		if !ok {
			t.Errorf("%s is missing action %q", name, want.ID)
			continue
		}
		if action.Description != want.Description {
			t.Errorf("%s action %q description = %q, want %q", name, want.ID, action.Description, want.Description)
		}
		if action.Message != want.Message {
			t.Errorf("%s action %q message = %q, want %q", name, want.ID, action.Message, want.Message)
		}
		if !reflect.DeepEqual(action.Defaults, wantDefaults) {
			t.Errorf("%s action %q defaults = %+v, want %+v", name, want.ID, action.Defaults, wantDefaults)
		}

		annotations := make(map[string]string, len(action.Annotations))
		for _, annotation := range action.Annotations {
			if _, exists := annotations[annotation.Key]; exists {
				t.Errorf("%s action %q repeats annotation %q", name, want.ID, annotation.Key)
			}
			annotations[annotation.Key] = annotation.Value
		}
		wantAnnotations := map[string]string{execPathAnnotation: want.Path}
		if !reflect.DeepEqual(annotations, wantAnnotations) {
			t.Errorf("%s action %q annotations = %v, want %v", name, want.ID, annotations, wantAnnotations)
		}
	}
}

func TestPolkitPoliciesMatchPrivilegedHelpers(t *testing.T) {
	assertPolicyActions(t, "org.frostyard.ChairLift.bootc.policy", []expectedPolicyAction{
		{
			ID:          "org.frostyard.ChairLift.bootc.stage",
			Description: "Download and stage a system image update",
			Message:     "Authentication is required to stage a system update",
			Path:        bootc.StageScriptPath,
		},
	})

	assertPolicyActions(t, "org.frostyard.ChairLift.sysupdate.policy", []expectedPolicyAction{
		{
			ID:          "org.frostyard.ChairLift.sysupdate.stage",
			Description: "Download and stage a system image update",
			Message:     "Authentication is required to stage a system update",
			Path:        sysupdate.StageScriptPath,
		},
	})
}

func TestPolkitPasswordlessRulesAreAbsent(t *testing.T) {
	for _, name := range []string{
		"org.frostyard.ChairLift.updex.rules",
		"org.frostyard.ChairLift.bootc.rules",
		"org.frostyard.ChairLift.sysupdate.rules",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(RepoRoot(), "data", name)
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("os.Stat(%q) error = %v, want file absent", path, err)
			}
		})
	}
}

// updex's service changes and updates the features under updex's own polkit
// actions (ADR-0021), so ChairLift has exactly the two OS staging policies, no
// root helper, and nothing else in its packages and archives.
func TestExactPoliciesProgramsAndPackageContents(t *testing.T) {
	equal := func(what string, got, want []string) {
		t.Helper()
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q, want exactly %q", what, got, want)
		}
	}
	glob := func(pattern string) (names []string) {
		t.Helper()
		paths, err := filepath.Glob(filepath.Join(RepoRoot(), pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			names = append(names, filepath.Base(path))
		}
		return names
	}
	equal("policies in data", glob("data/*.policy"), []string{"org.frostyard.ChairLift.bootc.policy", "org.frostyard.ChairLift.sysupdate.policy"})
	equal("programs in cmd", glob("cmd/*"), []string{"chairlift", "chairlift-first-run"})

	keys := func(m map[string]any, except ...string) []string {
		return slices.DeleteFunc(slices.Sorted(maps.Keys(m)), func(key string) bool { return slices.Contains(except, key) })
	}

	var cfg struct {
		Builds []struct {
			ID string `yaml:"id"`
		} `yaml:"builds"`
		Archives []map[string]any `yaml:"archives"`
		Nfpms    []map[string]any `yaml:"nfpms"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, ".goreleaser.yaml")), &cfg); err != nil {
		t.Fatalf("parsing .goreleaser.yaml: %v", err)
	}
	var builds []string
	for _, build := range cfg.Builds {
		builds = append(builds, build.ID)
	}
	equal("builds", builds, []string{"chairlift", "chairlift-first-run"})
	if len(cfg.Archives) != 1 {
		t.Fatalf("found %d archives entries, want 1", len(cfg.Archives))
	}
	equal("archive settings", keys(cfg.Archives[0]), []string{"files"})
	var files []string
	for _, file := range cfg.Archives[0]["files"].([]any) {
		files = append(files, fmt.Sprint(file))
	}
	equal("archive files", files, []string{
		"README.md",
		"LICENSE",
		"config.yml",
		"data/chairlift-wrapper.sh",
		"data/org.frostyard.ChairLift.desktop",
		"data/icons/**/*",
		"data/org.frostyard.ChairLift.bootc.policy",
		"data/org.frostyard.ChairLift.sysupdate.policy",
	})

	// What each package ships in each format: its builds, its contents, and any
	// setting that is not known to add no file.
	const mode0644, mode0755 = " file_info=map[mode:420]", " file_info=map[mode:493]"
	common := []string{
		"./config.yml -> /usr/share/chairlift/config.yml" + mode0644,
		"./data/org.frostyard.ChairLift.bootc.policy -> " + polkitActionsDir + "/org.frostyard.ChairLift.bootc.policy" + mode0644,
		"./data/org.frostyard.ChairLift.sysupdate.policy -> " + polkitActionsDir + "/org.frostyard.ChairLift.sysupdate.policy" + mode0644,
	}
	want := map[string][]string{
		integrationPackageName: append([]string{"meta=true"}, common...),
		fullPackageName: append([]string{
			"ids=[chairlift chairlift-first-run]",
			"./data/chairlift-wrapper.sh -> /usr/bin/chairlift-wrapper" + mode0755,
			"./data/org.frostyard.ChairLift.desktop -> /usr/share/applications/org.frostyard.ChairLift.desktop",
			"./data/icons/hicolor/scalable/apps/org.frostyard.ChairLift.svg -> /usr/share/icons/hicolor/scalable/apps/org.frostyard.ChairLift.svg",
			"./data/icons/hicolor/symbolic/apps/org.frostyard.ChairLift-symbolic.svg -> /usr/share/icons/hicolor/symbolic/apps/org.frostyard.ChairLift-symbolic.svg",
		}, common...),
	}
	if len(cfg.Nfpms) != len(want) {
		t.Errorf("found %d nfpms entries, want %d", len(cfg.Nfpms), len(want))
	}
	for _, nfpm := range cfg.Nfpms {
		name := fmt.Sprint(nfpm["package_name"])
		overrides, _ := nfpm["overrides"].(map[string]any)
		for _, format := range nfpm["formats"].([]any) {
			// GoReleaser replaces each setting that overrides.<format> has.
			built := maps.Clone(nfpm)
			override, _ := overrides[fmt.Sprint(format)].(map[string]any)
			maps.Copy(built, override)

			var ships []string
			for _, key := range keys(built, "id", "file_name_template", "package_name", "bindir", "description",
				"license", "conflicts", "dependencies", "overrides", "formats", "contents") {
				ships = append(ships, fmt.Sprintf("%s=%v", key, built[key]))
			}
			contents, _ := built["contents"].([]any)
			for _, entry := range contents {
				content := entry.(map[string]any)
				line := fmt.Sprintf("%v -> %v", content["src"], content["dst"])
				for _, key := range keys(content, "src", "dst") {
					line += fmt.Sprintf(" %s=%v", key, content[key])
				}
				ships = append(ships, line)
			}
			equal(fmt.Sprintf("%s %v", name, format), ships, slices.Clone(want[name]))
		}
	}
}
