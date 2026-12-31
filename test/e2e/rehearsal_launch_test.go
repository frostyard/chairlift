package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Drive real controls, but install only recording URI handlers, desktop
// entries and a Settings executable in the private desktop environment.
func TestRehearsalLaunchEnvironment(t *testing.T) {
	bin := t.TempDir()
	app, auto := filepath.Join(bin, "chairlift"), filepath.Join(bin, "automation")
	for _, args := range [][]string{
		{"-tags", "automation", "-o", app, "./cmd/chairlift"},
		{"-o", auto, "github.com/egoist/mygo/plugins/automation/cmd/mygo-automation"},
	} {
		cmd := exec.Command("go", append([]string{"build"}, args...)...)
		cmd.Dir = repoRoot(t)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build automation fixture: %v\n%s", err, output)
		}
	}

	for _, tc := range []struct {
		name, desktopKeys string
		unset, first, bus bool
	}{
		{name: "browser and desktop app"},
		{name: "terminal desktop app", desktopKeys: "Terminal=true\n", unset: true},
		{name: "session D-Bus activation", desktopKeys: "DBusActivatable=true\n", bus: true},
		{name: "first-run GNOME Settings", unset: true, first: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			// Unix socket paths have a small limit; avoid long subtest names.
			sockDir, err := os.MkdirTemp("", "cl-auto-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
			socket := filepath.Join(sockDir, "sock")
			write := func(path, content string, mode os.FileMode) {
				t.Helper()
				path = filepath.Join(home, path)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			probe := func(name, result string) {
				t.Helper()
				// Write atomically so an empty or partly written result cannot
				// be mistaken for the final environment value.
				write("bin/"+name, `#!/bin/sh
printf '%s\n' "${XDG_CACHE_HOME-unset}" "$@" > "$HOME/`+result+`.tmp"
/bin/mv "$HOME/`+result+`.tmp" "$HOME/`+result+`"
`, 0o700)
			}
			probe("fake-browser", "browser.env")
			probe("fake-monitor", "monitor.env")
			probe("gnome-control-center", "settings.env")
			if tc.bus {
				// A D-Bus-activated app has no inherited launch context.
				// Capture what the private bus gives its service process.
				probe("fake-service", "service.env")
				write("data/dbus-1/services/org.gnome.SystemMonitor.service", "[D-BUS Service]\nName=org.gnome.SystemMonitor\nExec="+filepath.Join(home, "bin/fake-service")+"\n", 0o600)
			}
			// GIO prefers xdg-terminal-exec on newer GLib; older versions
			// look for a known terminal. Neither may inherit our cache.
			for _, name := range []string{"xdg-terminal-exec", "kgx", "gnome-terminal", "xterm"} {
				probe(name, "terminal.env")
			}
			write("data/applications/org.gnome.SystemMonitor.desktop", "[Desktop Entry]\nType=Application\nName=Cache probe monitor\nExec=fake-monitor\n"+tc.desktopKeys, 0o600)
			write("data/applications/test-browser.desktop", "[Desktop Entry]\nType=Application\nName=Cache probe browser\nExec=fake-browser %u\nMimeType=x-scheme-handler/https;\n", 0o600)
			write("config/mimeapps.list", "[Default Applications]\nx-scheme-handler/https=test-browser.desktop\n", 0o600)
			// Set the originals before starting the bus, not just in the GUI.
			cache := filepath.Join(home, "cache")
			want := cache
			env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + cache,
				"XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_DATA_DIRS=" + filepath.Join(home, "none"),
				"XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_RUNTIME_DIR=" + home, "TMPDIR=" + home,
				"MYGO_AUTOMATION=" + socket,
				"GTK_A11Y=none", "NO_AT_BRIDGE=1", "LANG=C", "LC_ALL=C", "GSETTINGS_BACKEND=memory",
				"CHAIRLIFT_PROBLEMS_FIXTURES=" + problemsFixtures(t)}
			// Only the application uses the fixture PATH. In particular,
			// GIO must not find a real terminal or Settings executable.
			appArgs := []string{"PATH=" + filepath.Join(home, "bin"), app, "--dry-run"}
			if tc.first {
				appArgs = append(appArgs, "--first-run")
			}
			if tc.unset {
				// env unsets the variable before both D-Bus and the app run.
				env = append(env, "XDG_CACHE_HOME=")
				want = "unset"
			}
			args := append([]string{requireCommand(t, "dbus-run-session")}, underXvfb(requireCommand(t, "xvfb-run"), requireCommand(t, "env"), appArgs...)...)
			if tc.unset {
				args = append([]string{"-u", "XDG_CACHE_HOME"}, args...)
			}
			cmd := exec.Command("env", args...)
			cmd.Dir = repoRoot(t)
			cmd.Env = append(os.Environ(), env...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			logs := &lockedBuffer{}
			cmd.Stdout, cmd.Stderr = logs, logs
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			defer stopProcessGroup(t, cmd, done)
			waitFixture(t, socket, logs)
			act := func(args ...string) []byte {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), startupTimeout)
				defer cancel()
				cli := exec.CommandContext(ctx, auto, args...)
				cli.Env = append(os.Environ(), "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, "client-cache"),
					"XDG_RUNTIME_DIR="+home, "MYGO_AUTOMATION_SESSION=rehearsal-test")
				output, err := cli.CombinedOutput()
				if err != nil {
					t.Fatalf("automation %q: %v\n%s\n%s", args, err, output, logs.String())
				}
				return output
			}
			press := func(label, role string) {
				t.Helper()
				act("wait", "--text", label)
				var tree struct {
					Nodes []struct{ ID, Label, Role string }
				}
				if err := json.Unmarshal(act("snapshot", "--json"), &tree); err != nil {
					t.Fatal(err)
				}
				for _, node := range tree.Nodes {
					if node.Label == label && node.Role == role {
						act("press", "id="+node.ID)
						return
					}
				}
				t.Fatalf("%s %q not found\n%s", role, label, act("snapshot", "-i"))
			}
			check := func(name, argument string) {
				t.Helper()
				data := waitFixture(t, filepath.Join(home, name+".env"), logs)
				cache, args, _ := strings.Cut(string(data), "\n")
				if cache != want || (argument != "" && !strings.HasPrefix(args, argument+"\n")) {
					t.Errorf("%s received %q; want XDG_CACHE_HOME %q and argument %q", name, data, want, argument)
				}
			}
			act("open", "--socket", socket)
			if tc.first {
				press("Accessibility", "button")
				check("settings", "universal-access")
				return
			}
			press("Open Cache probe monitor", "button")
			switch {
			case tc.bus:
				check("service", "")
			case tc.unset:
				check("terminal", "")
			default:
				check("monitor", "")
			}
			if tc.desktopKeys == "" {
				act("key", "F1")
				press("Website", "link")
				check("browser", "https://frostyard.org/docs/")
				if err := os.Remove(filepath.Join(home, "browser.env")); err != nil {
					t.Fatal(err)
				}
				press("Report Issues", "link")
				check("browser", "https://github.com/frostyard/snosi/issues")
				if err := os.Remove(filepath.Join(home, "browser.env")); err != nil {
					t.Fatal(err)
				}
				act("key", "Escape", "Ctrl+k")
				act("type", "About Snow Manager")
				act("key", "Enter")
				press("Report an issue", "link")
				check("browser", "https://github.com/frostyard/chairlift/issues")
			}
		})
	}
}

func waitFixture(t *testing.T, path string, logs *lockedBuffer) []byte {
	t.Helper()
	deadline := time.Now().Add(startupTimeout)
	for time.Now().Before(deadline) {
		if st, err := os.Stat(path); err == nil {
			if st.Mode()&os.ModeSocket != 0 {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("rehearsal did not create %s\n%s", path, logs.String())
	return nil
}
