package installcheck

import (
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// snapshotGuard is the whole condition of the snapshot publisher's job. A
// workflow_run trigger runs the file on the default branch, and its branches
// filter matches the Tests run's head branch, so a pull request whose head
// is named main matches it too: the publisher must follow only a
// successful Tests run that a push started.
const snapshotGuard = "${{ github.event.workflow_run.conclusion == 'success' && github.event.workflow_run.event == 'push' }}"

// TestSnapshotPublishesOnlyAfterAPushToMain pins the snapshot publisher to
// a successful Tests run from a push to main. It compares the complete
// guard, so a weakened operator (|| for &&) or a dropped clause fails.
func TestSnapshotPublishesOnlyAfterAPushToMain(t *testing.T) {
	path := filepath.Join(".github", "workflows", "snapshot.yml")
	var snapshot struct {
		On struct {
			WorkflowRun struct {
				Workflows []string `yaml:"workflows"`
				Types     []string `yaml:"types"`
				Branches  []string `yaml:"branches"`
			} `yaml:"workflow_run"`
		} `yaml:"on"`
		Jobs map[string]workflowJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, path)), &snapshot); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	run := snapshot.On.WorkflowRun
	if got, want := run.Workflows, []string{"Tests"}; !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot workflow_run workflows = %v, want %v", got, want)
	}
	if got, want := run.Types, []string{"completed"}; !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot workflow_run types = %v, want %v", got, want)
	}
	if got, want := run.Branches, []string{"main"}; !reflect.DeepEqual(got, want) {
		t.Errorf("snapshot workflow_run branches = %v, want %v", got, want)
	}
	if len(snapshot.Jobs) != 1 {
		t.Fatalf("snapshot workflow has %d jobs, want only snapshot", len(snapshot.Jobs))
	}
	job, ok := snapshot.Jobs["snapshot"]
	if !ok {
		t.Fatal("snapshot workflow is missing the snapshot job")
	}
	if job.If != snapshotGuard {
		t.Errorf("snapshot job guard = %q, want exactly %q", job.If, snapshotGuard)
	}
}
