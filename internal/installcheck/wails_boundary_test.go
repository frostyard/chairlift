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
		command string
		myGo    bool
	}{
		{"chairlift-first-run", false},
		{"chairlift-updex-helper", false},
		{"chairlift", true},
	} {
		t.Run(entry.command, func(t *testing.T) {
			args := []string{"list", "-deps", "-tags", "wails_candidate,production,mygo_noinspector", "./cmd/" + entry.command}
			run := cmdlog.Start("go", args...)
			cmd := exec.Command("go", args...)
			cmd.Dir = RepoRoot()
			cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = run.Stdout(&stdout), run.Stderr(&stderr)
			err := cmd.Run()
			run.End(err)
			if err != nil {
				t.Fatalf("list dependencies: %v\n%s", err, &stderr)
			}
			deps := strings.Fields(stdout.String())
			if self := "github.com/frostyard/chairlift/cmd/" + entry.command; !slices.Contains(deps, self) {
				t.Fatalf("go list omitted %s", self)
			}
			const myGo = "github.com/egoist/mygo"
			if got := slices.Contains(deps, myGo); got != entry.myGo {
				t.Errorf("links MyGo = %t, want %t", got, entry.myGo)
			}
			for _, dep := range deps {
				if strings.HasPrefix(dep, "github.com/wailsapp/wails/") ||
					dep == "github.com/frostyard/frostui/suite" ||
					strings.HasPrefix(dep, "github.com/frostyard/frostui/suite/") {
					t.Errorf("shipped binary links candidate dependency %s", dep)
				}
			}
		})
	}
}
