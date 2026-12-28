package installcheck

import (
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// scopeScript prints the paths of its standard input that the stable stream of
// .github/changelog.json covers, with the matcher of the changelog tool itself.
const scopeScript = `
import { readFileSync } from "node:fs";
import { globToRegExp, loadManifest } from "./scripts/changelog.mjs";
const stream = loadManifest(".github/changelog.json").streams.find((s) => s.name === "stable");
const matches = (path, globs) => globs.some((glob) => globToRegExp(glob).test(path));
for (const path of readFileSync(0, "utf8").split("\n")) {
  if (path && !matches(path, stream.ignore) && matches(path, stream.scope)) console.log(path);
}
`

func changelogCovers(t *testing.T, paths []string) []string {
	t.Helper()
	cmd := exec.Command("node", "--input-type=module", "--eval", scopeScript)
	cmd.Dir = RepoRoot()
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\n"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("match the changelog scope: %v\n%s", err, out)
	}
	return strings.Fields(string(out))
}

// shippedPaths are the sources of what the packages hold, without the
// documents: the Go code under cmd/ and internal/, the module files, the
// packaging configuration and every file .goreleaser.yaml puts in a package or
// an archive.
func shippedPaths(t *testing.T) []string {
	t.Helper()
	root := RepoRoot()
	paths := []string{"go.mod", "go.sum", ".goreleaser.yaml"}

	// installcheck holds the repository's own checks; no binary imports it.
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "installcheck" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				paths = append(paths, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	cfg := loadGoreleaserConfig(t)
	for _, nfpm := range cfg.Nfpms {
		for _, content := range nfpm.Contents {
			paths = append(paths, strings.TrimPrefix(content.Src, "./"))
		}
	}
	for _, archive := range cfg.Archives {
		for _, file := range archive.Files {
			if file == "README.md" || file == "LICENSE" {
				continue
			}
			// A trailing /**/* names every file below the directory.
			if dir, ok := strings.CutSuffix(file, "/**/*"); ok {
				file = dir + "/any/file"
			}
			paths = append(paths, file)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// TestChangelogScopeCoversWhatThePackagesShip keeps the advisory changelog
// check asking for a release note when something that users install changes.
func TestChangelogScopeCoversWhatThePackagesShip(t *testing.T) {
	shipped := shippedPaths(t)
	covered := changelogCovers(t, shipped)
	for _, path := range shipped {
		if !slices.Contains(covered, path) {
			t.Errorf("%s ships in a package but is outside the scope of .github/changelog.json", path)
		}
	}
}

// TestChangelogScopeLeavesOutDocsTestsAndCI keeps the check quiet about changes
// that no package ships.
func TestChangelogScopeLeavesOutDocsTestsAndCI(t *testing.T) {
	got := changelogCovers(t, []string{
		"README.md",
		"AGENTS.md",
		"docs/index.md",
		"data/screenshots/overview.png",
		"internal/views/updates_test.go",
		"internal/problems/testdata/schema/v1.json",
		"internal/installcheck/installcheck.go",
		"test/e2e/e2e_test.go",
		".github/workflows/ci.yml",
		"Makefile",
		"mise.toml",
		"scripts/changelog.mjs",
	})
	if len(got) != 0 {
		t.Errorf("the changelog scope covers %v, which no package ships", got)
	}
}
