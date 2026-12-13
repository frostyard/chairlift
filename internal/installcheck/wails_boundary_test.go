package installcheck

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/chairlift/internal/cmdlog"
)

func TestCandidateTagsKeepShippedBinariesSeparate(t *testing.T) {
	for _, entry := range []struct {
		command     string
		shippedTags string
		myGo        bool
	}{
		{"chairlift-first-run", "", false},
		{"chairlift-updex-helper", "", false},
		{"chairlift", "mygo_noinspector", true},
	} {
		t.Run(entry.command+"/shipped", func(t *testing.T) {
			checkShippedDependencies(t, entry.command, entry.shippedTags, "0", entry.myGo)
		})
		t.Run(entry.command+"/candidate-tags", func(t *testing.T) {
			checkShippedDependencies(t, entry.command, "wails_candidate,production,mygo_noinspector", "1", entry.myGo)
		})
	}
}

func checkShippedDependencies(t *testing.T, command, tags, cgo string, wantMyGo bool) {
	t.Helper()
	args := []string{"list", "-deps", "-tags", tags, "./cmd/" + command}
	run := cmdlog.Start("go", args...)
	cmd := exec.Command("go", args...)
	cmd.Dir = RepoRoot()
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED="+cgo)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = run.Stdout(&stdout), run.Stderr(&stderr)
	err := cmd.Run()
	run.End(err)
	if err != nil {
		t.Fatalf("list dependencies: %v\n%s", err, &stderr)
	}
	deps := strings.Fields(stdout.String())
	if self := "github.com/frostyard/chairlift/cmd/" + command; !slices.Contains(deps, self) {
		t.Fatalf("go list omitted %s", self)
	}
	const myGo = "github.com/egoist/mygo"
	if got := slices.Contains(deps, myGo); got != wantMyGo {
		t.Errorf("links MyGo = %t, want %t", got, wantMyGo)
	}
	for _, dep := range deps {
		if strings.HasPrefix(dep, "github.com/wailsapp/wails/") ||
			dep == "github.com/frostyard/frostui/suite" ||
			strings.HasPrefix(dep, "github.com/frostyard/frostui/suite/") {
			t.Errorf("shipped binary links candidate dependency %s", dep)
		}
	}
}
