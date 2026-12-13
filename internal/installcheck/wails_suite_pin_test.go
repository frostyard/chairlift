package installcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const candidateWebDir = "cmd/chairlift-wails/_web/"

func TestCandidateSuitePinsMatch(t *testing.T) {
	goMod := readRepoFile(t, "go.mod")
	manifest := readRepoFile(t, candidateWebDir+"package.json")
	lockfile := readRepoFile(t, candidateWebDir+"pnpm-lock.yaml")
	if err := checkCandidateSuitePins(goMod, manifest, lockfile); err != nil {
		t.Fatal(err)
	}

	t.Run("Go-only bump", func(t *testing.T) {
		const bumped = "require github.com/frostyard/frostui/suite v999.0.0\n"
		if err := checkCandidateSuitePins(bumped, manifest, lockfile); err == nil || !strings.Contains(err.Error(), "does not match go.mod") {
			t.Fatalf("Go-only bump: got %v, want a Go and web version mismatch", err)
		}
	})
	t.Run("stale resolved version", func(t *testing.T) {
		const goMod = "require github.com/frostyard/frostui/suite v1.2.3"
		const manifest = `{"dependencies":{"@frostyard/frostui":"github:frostyard/frostui#suite/v1.2.3&path:suite/web"}}`
		const stale = `
importers:
  .:
    dependencies:
      '@frostyard/frostui':
        specifier: github:frostyard/frostui#suite/v1.2.3&path:suite/web
        version: resolved-suite(react@19.0.0)
packages:
  '@frostyard/frostui@resolved-suite':
    version: 1.2.2
`
		if err := checkCandidateSuitePins(goMod, manifest, stale); err == nil || !strings.Contains(err.Error(), "resolves") {
			t.Fatalf("stale resolved version: got %v, want a lockfile version mismatch", err)
		}
	})
}

func checkCandidateSuitePins(goMod, manifest, lockfile string) error {
	const webPackage = "@frostyard/frostui"
	const tagPrefix = "github:frostyard/frostui#suite/"
	const packagePath = "&path:suite/web"
	goPin := regexp.MustCompile(`(?m)^[ \t]*(?:require[ \t]+)?github\.com/frostyard/frostui/suite[ \t]+(v\S+)`).FindStringSubmatch(goMod)
	if goPin == nil {
		return fmt.Errorf("go.mod has no FrostUI suite requirement")
	}

	var web struct{ Dependencies map[string]string }
	if err := json.Unmarshal([]byte(manifest), &web); err != nil {
		return fmt.Errorf("candidate package.json: %w", err)
	}
	spec := web.Dependencies[webPackage]
	tag, hasPrefix := strings.CutPrefix(spec, tagPrefix)
	tag, hasPath := strings.CutSuffix(tag, packagePath)
	if !hasPrefix || !hasPath || tag != goPin[1] {
		return fmt.Errorf("candidate package.json suite pin %q does not match go.mod suite version %s", spec, goPin[1])
	}

	// pnpm writes a package-manager document before the application lock.
	decoder := yaml.NewDecoder(strings.NewReader(lockfile))
	for {
		var lock struct {
			Importers map[string]struct {
				Dependencies map[string]struct{ Specifier, Version string }
			}
			Packages map[string]struct{ Version string }
		}
		if err := decoder.Decode(&lock); err != nil {
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("candidate pnpm-lock.yaml has no %s dependency", webPackage)
			}
			return fmt.Errorf("candidate pnpm-lock.yaml: %w", err)
		}
		dep, ok := lock.Importers["."].Dependencies[webPackage]
		if !ok {
			continue
		}
		if dep.Specifier != spec {
			return fmt.Errorf("candidate pnpm-lock.yaml suite specifier %q does not match package.json %q", dep.Specifier, spec)
		}
		// The importer's version has peer qualifiers. The package entry
		// without those qualifiers holds the actual resolved version.
		resolution, _, _ := strings.Cut(dep.Version, "(")
		resolved := lock.Packages[webPackage+"@"+resolution].Version
		if want := strings.TrimPrefix(tag, "v"); resolved != want {
			return fmt.Errorf("candidate pnpm-lock.yaml resolves suite version %q, want %s", resolved, want)
		}
		return nil
	}
}
