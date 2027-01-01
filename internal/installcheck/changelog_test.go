package installcheck

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// changelogCovers returns the paths that the changelog check itself reports as
// in scope of the stable stream when a commit adds them all.
func changelogCovers(t *testing.T, paths []string) []string {
	t.Helper()
	for _, tool := range []string{"git", "node"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}

	dir := t.TempDir()
	commit := func(message string) {
		t.Helper()
		correctionsBaseGit(t, dir,
			"-c", "user.name=changelog-test",
			"-c", "user.email=changelog-test@example.invalid",
			"-c", "commit.gpgsign=false",
			"commit", "-q", "--allow-empty", "-m", message,
		)
	}
	correctionsBaseGit(t, dir, "init", "-q")
	commit("base")
	for _, path := range paths {
		file := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatalf("create the directory of %s: %v", path, err)
		}
		if err := os.WriteFile(file, []byte("changed\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	correctionsBaseGit(t, dir, "add", "--all", "--force")
	commit("change")

	cmd := exec.Command("node", filepath.Join(RepoRoot(), "scripts/changelog.mjs"), "check",
		"--manifest", filepath.Join(RepoRoot(), ".github/changelog.json"),
		"--base", "HEAD^", "--json")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run the changelog check: %v\n%s", err, out)
	}
	var report struct {
		Counts struct {
			Changed int `json:"changed"`
		} `json:"counts"`
		Streams []struct {
			Name    string   `json:"name"`
			InScope []string `json:"in_scope"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("decode the changelog report: %v\n%s", err, out)
	}
	if report.Counts.Changed != len(paths) {
		t.Fatalf("the changelog check saw %d changed paths, want %d", report.Counts.Changed, len(paths))
	}
	for _, stream := range report.Streams {
		if stream.Name == "stable" {
			return stream.InScope
		}
	}
	t.Fatalf("the changelog report has no stable stream\n%s", out)
	return nil
}

// releasePaths are the paths a release is made from: the files under cmd/ and
// internal/, embedded assets among them, the module files, the packaging
// configuration and every file .goreleaser.yaml puts in a package or an
// archive.
func releasePaths(t *testing.T) []string {
	t.Helper()
	root := RepoRoot()
	paths := []string{"go.mod", "go.sum", ".goreleaser.yaml", "scripts/license-notices.py"}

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
		if pattern == generatedNotices {
			return // release output; the generator is in paths above
		}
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
			packaged(file.Src)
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
