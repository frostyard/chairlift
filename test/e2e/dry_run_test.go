package e2e

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDryRunWritesNothing starts the real rehearsal window while the normal
// window is open. Both use the same runtime directory (and thus contend for
// the same MyGo keys if rehearsal tries to lock). Use a release version so
// the crash recorder would write a file if started in rehearsal.
func TestDryRunWritesNothing(t *testing.T) {
	normal := filepath.Join(e2eBuildDir(t), "chairlift")
	requireExecutable(t, normal)
	dbus := requireCommand(t, "dbus-run-session")
	xvfb := requireCommand(t, "xvfb-run")
	rehearsal := filepath.Join(t.TempDir(), "chairlift")
	build := exec.Command("go", "build", "-tags", "mygo_noinspector",
		"-ldflags", "-X github.com/egoist/mygo.production=1 -X main.buildVersion=1.0.0",
		"-o", rehearsal, "./cmd/chairlift")
	build.Dir = repoRoot(t)
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build release-version rehearsal binary: %v\n%s", err, output)
	}

	runtimeDir := t.TempDir()
	if err := os.Chmod(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fixtures := problemsFixtures(t)
	start := func(app, home string, args ...string) (stop func(), output *lockedBuffer, done <-chan error) {
		t.Helper()
		// Set HOME and XDG variables only for the application; xvfb-run
		// needs to be able to create and clean up its own authority file.
		appArgs := append([]string{
			"HOME=" + home,
			"XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
			"XDG_STATE_HOME=" + filepath.Join(home, "state"),
			"XDG_DATA_HOME=" + filepath.Join(home, "data"),
			"XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
			"XDG_RUNTIME_DIR=" + runtimeDir,
			"TMPDIR=" + home,
			"STATE_DIRECTORY=",
			app,
		}, args...)
		const pidLine = "e2e: application PID "
		printPID := `printf '` + pidLine + `%s\n' "$$"; exec env "$@"`
		cmd := exec.Command(dbus, underXvfb(xvfb, "sh", append([]string{"-c", printPID, "sh"}, appArgs...)...)...)
		cmd.Dir = repoRoot(t)
		cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C", "GTK_A11Y=none", "NO_AT_BRIDGE=1",
			"GSETTINGS_BACKEND=memory", "CHAIRLIFT_PROBLEMS_FIXTURES="+fixtures)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		output = &lockedBuffer{}
		cmd.Stdout, cmd.Stderr = output, output
		if err := cmd.Start(); err != nil {
			t.Fatalf("start %s: %v", app, err)
		}
		finished := make(chan error, 1)
		go func() { finished <- cmd.Wait(); close(finished) }()
		stop = func() {
			select {
			case <-finished: //nolint:errcheck // readiness has already reported an early exit
				return
			default:
			}
			// Signal only the app first so it can clean up before Xvfb and
			// D-Bus disappear. Kill the process group if it cannot exit.
			for _, line := range strings.Split(output.String(), "\n") {
				if value, ok := strings.CutPrefix(line, pidLine); ok {
					pid, err := strconv.Atoi(value)
					if err == nil && pid > 0 && syscall.Kill(pid, syscall.SIGTERM) == nil {
						select {
						case err := <-finished:
							if err != nil {
								t.Errorf("application did not exit cleanly: %v\n%s", err, output.String())
							}
							return
						case <-time.After(shutdownTimeout):
						}
					}
					break
				}
			}
			stopProcessGroup(t, cmd, finished)
		}
		return stop, output, finished
	}
	waitForWindow := func(output *lockedBuffer, done <-chan error, markers ...string) {
		t.Helper()
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		timeout := time.NewTimer(startupTimeout)
		defer timeout.Stop()
		for {
			select {
			case err := <-done:
				t.Fatalf("application exited before presenting its own window: %v\n%s", err, output.String())
			case <-tick.C:
				if missingOutput(output.String(), markers) == "" {
					return
				}
			case <-timeout.C:
				t.Fatalf("window not ready; missing %s\n%s", missingOutput(output.String(), markers), output.String())
			}
		}
	}
	paths := func(root string) []string {
		t.Helper()
		var found []string
		if err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
			if path != root && err == nil {
				found = append(found, path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return found
	}

	stopLive, liveLog, liveDone := start(normal, t.TempDir())
	defer stopLive()
	waitForWindow(liveLog, liveDone, "app: window presented")
	before := paths(runtimeDir)
	if len(before) == 0 {
		t.Fatal("normal window did not take its lock in the shared runtime directory")
	}

	home := t.TempDir()
	// Check after exit, including if the launch forwarded to the live window.
	defer func() {
		if left := paths(home); len(left) != 0 {
			t.Errorf("rehearsal left files or directories in HOME/XDG: %q", left)
		}
		if after := paths(runtimeDir); !slices.Equal(before, after) {
			t.Errorf("rehearsal changed the live app's runtime paths: before %q, after %q", before, after)
		}
	}()
	stopDry, dryLog, dryDone := start(rehearsal, home, "--dry-run")
	defer stopDry()
	waitForWindow(dryLog, dryDone, "Running in dry-run mode", "app: window presented", "problems: page built system=16 apps=7 source=ok")
}
