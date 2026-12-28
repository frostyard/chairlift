package installcheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRetiredIssueHandoffStaysRemoved checks literal names in local GitHub
// configuration, not GitHub settings or historical documents (core ADR-0102).
func TestRetiredIssueHandoffStaysRemoved(t *testing.T) {
	config := os.DirFS(filepath.Join(RepoRoot(), ".github"))
	if _, err := fs.Stat(config, "workflows/ci.yml"); err != nil {
		t.Fatalf("locate repository CI workflow: %v", err)
	}
	retired := []string{"ai-fix-requested", "copilot_assignment_token", "copilot_agent_token", "copilot_assign_pat"}
	err := fs.WalkDir(config, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		dir, _, nested := strings.Cut(path, "/")
		if nested {
			switch dir {
			case "workflows", "actions", "ISSUE_TEMPLATE":
			default:
				return nil
			}
		} else {
			name, ext, _ := strings.Cut(path, ".")
			switch name {
			case "label", "labels", "label-sync", "labeler":
				if ext != "yml" && ext != "yaml" && ext != "json" {
					return nil
				}
			case "issue_template", "secrets-expiry":
			default:
				return nil
			}
		}
		data, err := fs.ReadFile(config, path)
		if err != nil {
			return err
		}
		filename, text := strings.ToLower(path), strings.ToLower(string(data))
		for _, name := range retired {
			if strings.Contains(filename, name) || strings.Contains(text, name) {
				t.Errorf(".github/%s refers to retired issue handoff name %q", path, name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan GitHub configuration: %v", err)
	}
}
