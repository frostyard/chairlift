package installcheck

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// scopeScript prints the paths, a JSON array in and out, that the stable stream of
// .github/changelog.json covers, with the matcher of the changelog tool itself.
const scopeScript = `
import { readFileSync } from "node:fs";
import { globToRegExp, loadManifest } from "./scripts/changelog.mjs";
const stream = loadManifest(".github/changelog.json").streams.find((s) => s.name === "stable");
const matches = (path, globs) => globs.some((glob) => globToRegExp(glob).test(path));
const paths = JSON.parse(readFileSync(0, "utf8"));
console.log(JSON.stringify(paths.filter((path) => !matches(path, stream.ignore) && matches(path, stream.scope))));
`

func changelogCovers(t *testing.T, paths []string) []string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	in, err := json.Marshal(paths)
	if err != nil {
		t.Fatalf("encode the paths: %v", err)
	}
	cmd := exec.Command("node", "--input-type=module", "--eval", scopeScript)
	cmd.Dir = RepoRoot()
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("match the changelog scope: %v\n%s", err, out)
	}
	var covered []string
	if err := json.Unmarshal(out, &covered); err != nil {
		t.Fatalf("decode the covered paths: %v\n%s", err, out)
	}
	return covered
}

// releasePaths are the paths a release is made from: the files under cmd/ and
// internal/, embedded assets among them, the module files, the packaging
// configuration and every file .goreleaser.yaml puts in a package or an
// archive.
func releasePaths(t *testing.T) []string {
	t.Helper()
	root := RepoRoot()
	paths := []string{"go.mod", "go.sum", ".goreleaser.yaml"}

	// add appends name, or every file below it when it is a directory, without
	// what skip leaves out.
	add := func(name string, skip func(fs.DirEntry) bool) {
		err := filepath.WalkDir(filepath.Join(root, name), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if skip(d) {
					return filepath.SkipDir
				}
				return nil
			}
			if skip(d) {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			paths = append(paths, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", name, err)
		}
	}

	// installcheck holds the repository's own checks; no binary imports it.
	notReleased := func(d fs.DirEntry) bool {
		if d.IsDir() {
			return d.Name() == "testdata" || d.Name() == "installcheck"
		}
		return strings.HasSuffix(d.Name(), "_test.go")
	}
	for _, dir := range []string{"cmd", "internal"} {
		add(dir, notReleased)
	}

	// A trailing /**/* names every file below the directory. Any other glob
	// fails the walk: no file has that name.
	packaged := func(pattern string) {
		add(strings.TrimSuffix(pattern, "/**/*"), func(fs.DirEntry) bool { return false })
	}
	cfg := loadGoreleaserConfig(t)
	for _, nfpm := range cfg.Nfpms {
		for _, content := range nfpm.Contents {
			packaged(content.Src)
		}
	}
	for _, archive := range cfg.Archives {
		for _, file := range archive.Files {
			packaged(file)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// TestChangelogScopeCoversWhatThePackagesShip keeps the advisory changelog
// check asking for a release note when something that users install changes.
func TestChangelogScopeCoversWhatThePackagesShip(t *testing.T) {
	paths := releasePaths(t)
	covered := changelogCovers(t, paths)
	for _, path := range paths {
		if !slices.Contains(covered, path) {
			t.Errorf("%s is outside the scope of .github/changelog.json", path)
		}
	}
}

// TestChangelogScopeLeavesOutDocsTestsAndCI keeps the check quiet about changes
// that no package ships.
func TestChangelogScopeLeavesOutDocsTestsAndCI(t *testing.T) {
	got := changelogCovers(t, []string{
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
