package e2e

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	startupTimeout  = 30 * time.Second
	stabilityWindow = time.Second
	shutdownTimeout = 5 * time.Second
)

func TestApplicationHelp(t *testing.T) {
	app := filepath.Join(e2eBuildDir(t), "chairlift")
	requireExecutable(t, app)

	cmd := exec.Command(app, "--help")
	cmd.Dir = repoRoot(t)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s --help failed: %v\noutput:\n%s", app, err, output)
	}

	for _, want := range []string{
		"Usage:",
		"Application Options:",
		"--dry-run",
		"Preview changes without saving them.",
		"--first-run",
		"--check-updates",
		"--features",
		"--send-pending-reports",
	} {
		if !bytes.Contains(output, []byte(want)) {
			t.Errorf("%s --help output does not contain %q\noutput:\n%s", app, want, output)
		}
	}
}

// TestSendPendingReportsDryRunNeedsNoWindow proves the windowless mode of
// ADR-0015: `chairlift --send-pending-reports --dry-run` exits 0 with no
// window and no GTK on a machine with no consent, says that reporting is off,
// and writes no sent log.
func TestSendPendingReportsDryRunNeedsNoWindow(t *testing.T) {
	app := filepath.Join(e2eBuildDir(t), "chairlift")
	requireExecutable(t, app)

	home := t.TempDir()
	configHome := filepath.Join(home, "config")
	stateHome := filepath.Join(home, "state")
	cmd := exec.Command(app, "--send-pending-reports", "--dry-run")
	cmd.Dir = repoRoot(t)
	cmd.Env = append(os.Environ(),
		"LANG=C",
		"LC_ALL=C",
		"HOME="+home,
		"XDG_CONFIG_HOME="+configHome,
		"XDG_STATE_HOME="+stateHome,
		// Keep the GTK libraries out of the way: the mode needs no display.
		"DISPLAY=",
		"WAYLAND_DISPLAY=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s --send-pending-reports --dry-run failed: %v\noutput:\n%s", app, err, output)
	}
	if !bytes.Contains(output, []byte("problem reporting is off")) {
		t.Errorf("output does not say that reporting is off:\n%s", output)
	}
	for _, path := range []string{
		filepath.Join(stateHome, "chairlift", "reports.json"),
		filepath.Join(home, ".local", "state", "chairlift", "reports.json"),
	} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("the dry run wrote the sent log %s", path)
		}
	}
}

func TestApplicationStartsInDryRun(t *testing.T) {
	app := filepath.Join(e2eBuildDir(t), "chairlift")
	requireExecutable(t, app)

	dbusRunSession := requireCommand(t, "dbus-run-session")
	xvfbRun := requireCommand(t, "xvfb-run")
	xwininfo := requireCommand(t, "xwininfo")

	cmd := exec.Command(dbusRunSession, underXvfb(xvfbRun, app, "--dry-run")...)
	cmd.Dir = repoRoot(t)
	cmd.Env = append(
		os.Environ(),
		"LANG=C",
		"LC_ALL=C",
		"NO_AT_BRIDGE=1",
		"GTK_A11Y=none",
		"GSETTINGS_BACKEND=memory",
		"HOME="+t.TempDir(),
		// Exercise the backend override without risking a real Wayland window
		// if it regresses. A Wayland-only GDK cannot fall back to X11.
		"GDK_BACKEND=wayland",
		"WAYLAND_DISPLAY="+filepath.Join(t.TempDir(), "no-wayland.sock"),
		"WAYLAND_SOCKET=",
		// The Problems page reads its sources from fixtures under
		// --dry-run (ADR-0015): no snosi-health file, coredumpctl or
		// journalctl of the host.
		"CHAIRLIFT_PROBLEMS_FIXTURES="+problemsFixtures(t),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output := &lockedBuffer{}
	cmd.Stdout = output
	cmd.Stderr = output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ChairLift dry-run smoke process: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	want := []string{
		"Running in dry-run mode",
		"ChairLift activated",
		"app: window presented",
		// 17 system problems, 1 merged into the apps group; 4 app record
		// groups and 3 crash groups of this user.
		"problems: page built system=16 apps=7 source=ok",
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(startupTimeout)
	defer timer.Stop()
	var readyAt time.Time

	for {
		select {
		case err := <-done:
			t.Fatalf("ChairLift exited before startup readiness: %v\noutput:\n%s", err, output.String())
		case <-ticker.C:
			if missingOutput(output.String(), want) != "" {
				continue
			}
			if readyAt.IsZero() {
				readyAt = time.Now()
				continue
			}
			if time.Since(readyAt) >= stabilityWindow {
				instances, identityProblem := windowIdentityProblem(xwininfo, output.String(), mainWindowClass, mainWindowTitle)
				stopProcessGroup(t, cmd, done)
				logLinesWith(t, output.String(), "problems: ")
				if identityProblem != "" {
					t.Error(identityProblem)
					return
				}
				t.Logf("e2e: startup: viewable main window has title %q and WM_CLASS instance %q; every window instance: %q", mainWindowTitle, mainWindowClass, instances)
				return
			}
		case <-timer.C:
			missing := missingOutput(output.String(), want)
			stopProcessGroup(t, cmd, done)
			t.Fatalf("ChairLift did not become ready within %s; missing %s\noutput:\n%s",
				startupTimeout, missing, output.String())
		}
	}
}

func TestInstalledBundle(t *testing.T) {
	root := repoRoot(t)
	buildDir := e2eBuildDir(t)
	stage := t.TempDir()

	// An earlier source install left ChairLift's root helper, its policy
	// and the policy for native A/B staging.
	former := []string{
		"usr/bin/chairlift-updex-helper",
		"usr/share/polkit-1/actions/org.frostyard.ChairLift.updex.policy",
		"usr/share/polkit-1/actions/org.frostyard.ChairLift.sysupdate.policy",
	}
	for _, path := range former {
		path = filepath.Join(stage, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command(
		"make",
		"install",
		"DESTDIR="+stage,
		"PREFIX=/usr",
		"BUILD_DIR="+buildDir,
	)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("staged make install failed: %v\noutput:\n%s", err, output)
	}

	executables := []string{
		"usr/bin/chairlift",
		"usr/bin/chairlift-wrapper",
		"usr/bin/chairlift-first-run",
	}
	for _, path := range executables {
		requireExecutable(t, filepath.Join(stage, path))
	}

	for _, path := range []string{
		"usr/share/chairlift/config.yml",
		"usr/share/applications/org.frostyard.ChairLift.desktop",
		"usr/share/applications/" + firstRunWindowClass + ".desktop",
		"usr/share/icons/hicolor/scalable/apps/org.frostyard.ChairLift.svg",
		"usr/share/icons/hicolor/symbolic/apps/org.frostyard.ChairLift-symbolic.svg",
		"usr/share/polkit-1/actions/org.frostyard.ChairLift.bootc.policy",
	} {
		if info, err := os.Stat(filepath.Join(stage, path)); err != nil {
			t.Errorf("staged install is missing %s: %v", path, err)
		} else if !info.Mode().IsRegular() {
			t.Errorf("staged install path %s has mode %s, want regular file", path, info.Mode())
		}
	}

	policies, err := filepath.Glob(filepath.Join(stage, "usr/share/polkit-1/actions/*"))
	if err != nil || len(policies) != 1 {
		t.Errorf("staged install has the policies %q (error %v), want exactly the one above", policies, err)
	}

	if _, err := os.Stat(filepath.Join(stage, "etc/chairlift/config.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staged install created administrator-owned /etc/chairlift/config.yml: %v", err)
	}

	// ChairLift's mark is the snowflake; the flower icon is gone.
	if _, err := os.Stat(filepath.Join(stage, "usr/share/icons/hicolor/scalable/apps/org.frostyard.ChairLift-flower.svg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staged install still ships the flower icon: %v", err)
	}

	// ChairLift starts nothing on its own: the image that wants a first run
	// ships the autostart entry (ADR-0014).
	if _, err := os.Stat(filepath.Join(stage, "etc/xdg/autostart")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("staged install created etc/xdg/autostart: %v", err)
	}
	if err := filepath.WalkDir(stage, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(entry.Name()), "autostart") {
			t.Errorf("staged install contains autostart path %s", path)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk staged install: %v", err)
	}

	// updex's service changes the features (ADR-0021).
	for _, path := range former {
		if _, err := os.Stat(filepath.Join(stage, path)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the install kept the former %s: %v", path, err)
		}
	}
}

func TestFirstRunStartsInDryRun(t *testing.T) {
	app := filepath.Join(e2eBuildDir(t), "chairlift")
	requireExecutable(t, app)

	dbusRunSession := requireCommand(t, "dbus-run-session")
	xvfbRun := requireCommand(t, "xvfb-run")
	xwininfo := requireCommand(t, "xwininfo")

	home := t.TempDir()
	configHome := filepath.Join(home, "config")
	cmd := exec.Command(dbusRunSession, underXvfb(xvfbRun, app, "--first-run", "--dry-run")...)
	cmd.Dir = repoRoot(t)
	cmd.Env = append(
		os.Environ(),
		"LANG=C",
		"LC_ALL=C",
		"NO_AT_BRIDGE=1",
		"GTK_A11Y=none",
		"GSETTINGS_BACKEND=memory",
		"HOME="+home,
		"XDG_CONFIG_HOME="+configHome,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output := &lockedBuffer{}
	cmd.Stdout = output
	cmd.Stderr = output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ChairLift first-run dry-run smoke process: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	want := []string{
		"Running in dry-run mode",
		"Running in first-run mode",
		"first-run: window presented",
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(startupTimeout)
	defer timer.Stop()
	var readyAt time.Time
	var identityProblem string
	var firstRunInstances []string

	for ready := false; !ready; {
		select {
		case err := <-done:
			t.Fatalf("ChairLift first run exited before startup readiness: %v\noutput:\n%s", err, output.String())
		case <-ticker.C:
			if missingOutput(output.String(), want) != "" {
				continue
			}
			if readyAt.IsZero() {
				readyAt = time.Now()
				continue
			}
			if time.Since(readyAt) >= stabilityWindow {
				instances, problem := windowIdentityProblem(xwininfo, output.String(), firstRunWindowClass, firstRunWindowTitle)
				identityProblem, firstRunInstances = problem, instances
				stopProcessGroup(t, cmd, done)
				ready = true
			}
		case <-timer.C:
			missing := missingOutput(output.String(), want)
			stopProcessGroup(t, cmd, done)
			t.Fatalf("ChairLift first run did not become ready within %s; missing %s\noutput:\n%s",
				startupTimeout, missing, output.String())
		}
	}
	if identityProblem != "" {
		t.Error(identityProblem)
	} else {
		// A passed run names the second app ID it found, not only the test.
		t.Logf("e2e: startup (Welcome step only): viewable first-run window has title %q and WM_CLASS instance %q; every window instance: %q", firstRunWindowTitle, firstRunWindowClass, firstRunInstances)
	}

	for _, marker := range []string{
		filepath.Join(configHome, "chairlift", "first-run.done"),
		filepath.Join(configHome, "snow-first-setup.done"),
		filepath.Join(home, ".config", "chairlift", "first-run.done"),
		filepath.Join(home, ".config", "snow-first-setup.done"),
	} {
		info, err := os.Stat(marker)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			t.Errorf("dry-run first run marker %s could not be checked: %v", marker, err)
		default:
			t.Errorf("dry-run first run left marker %s (mode %v)", marker, info.Mode())
		}
	}

	// The marker directory is untouched too: a dry run must not create the
	// 0700 <config home>/chairlift directory that MarkDone makes, and must not
	// write into a home-relative config home when XDG_CONFIG_HOME is set.
	for _, dir := range []string{
		filepath.Join(configHome, "chairlift"),
		filepath.Join(home, ".config", "chairlift"),
	} {
		info, err := os.Stat(dir)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			t.Errorf("dry-run first run marker directory %s could not be checked: %v", dir, err)
		default:
			t.Errorf("dry-run first run created the marker directory %s (mode %v)", dir, info.Mode())
		}
	}
	// Startup only reaches the Welcome step: these paths are what a Welcome-only
	// dry run leaves untouched, not proof of the completion gate, which
	// TestFirstRunDryRunWritesNoMarkers guards. Any marker above failed the test,
	// so this line prints only once every check passed.
	if !t.Failed() {
		t.Logf("e2e: startup (Welcome step only): untouched first-run marker locations: %q, %q", filepath.Join(configHome, "chairlift"), filepath.Join(home, ".config", "chairlift"))
	}
}

func TestFirstRunGateHelp(t *testing.T) {
	gate := filepath.Join(e2eBuildDir(t), "chairlift-first-run")
	requireExecutable(t, gate)

	cmd := exec.Command(gate, "--help")
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s --help failed: %v\nstderr:\n%s", gate, err, stderr.String())
	}
	for _, want := range []string{"Usage: chairlift-first-run", "--mark-done", "--dry-run", "--help"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("%s --help output does not contain %q\noutput:\n%s", gate, want, stdout.String())
		}
	}

	cmd = exec.Command(gate, "--bogus")
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Errorf("%s --bogus error = %v, want exit status 2", gate, err)
	}
}

// firstRunHome is a home and config home for one gate run. When the test
// runs as root (a container), the gate runs as nobody, because the gate
// skips root on purpose; the directories are then world-writable.
type firstRunHome struct {
	home       string
	configHome string
	credential *syscall.Credential
}

func newFirstRunHome(t *testing.T) firstRunHome {
	t.Helper()
	dir, err := os.MkdirTemp("", "chairlift-first-run-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	h := firstRunHome{home: dir, configHome: filepath.Join(dir, "config")}
	if os.Geteuid() == 0 {
		if err := os.Chmod(dir, 0o777); err != nil {
			t.Fatal(err)
		}
		h.credential = &syscall.Credential{Uid: 65534, Gid: 65534}
	}
	return h
}

func (h firstRunHome) markers() []string {
	return []string{
		filepath.Join(h.configHome, "chairlift", "first-run.done"),
		filepath.Join(h.configHome, "snow-first-setup.done"),
	}
}

// run runs the gate binary and returns its exit code and output. The
// timeout proves that a skip exits at once.
func (h firstRunHome) run(t *testing.T, gate string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(gate, args...)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C", "HOME="+h.home, "XDG_CONFIG_HOME="+h.configHome)
	if h.credential != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: h.credential}
	}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", gate, err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), output.String()
		}
		if err != nil {
			t.Fatalf("%s %v: %v", gate, args, err)
		}
		return 0, output.String()
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		if err := <-waited; err != nil {
			t.Logf("%s %v killed: %v", gate, args, err)
		}
		t.Fatalf("%s %v did not exit within 10s\noutput:\n%s", gate, args, output.String())
	}
	return -1, ""
}

func TestFirstRunGateMarkersSkipTheFirstRun(t *testing.T) {
	gate := filepath.Join(e2eBuildDir(t), "chairlift-first-run")
	requireExecutable(t, gate)

	t.Run("mark-done then gate", func(t *testing.T) {
		h := newFirstRunHome(t)
		code, output := h.run(t, gate, "--mark-done")
		if code != 0 {
			t.Fatalf("--mark-done exit = %d\noutput:\n%s", code, output)
		}
		for _, marker := range h.markers() {
			if _, err := os.Stat(marker); err != nil {
				t.Errorf("--mark-done did not write %s: %v", marker, err)
			}
		}
		code, output = h.run(t, gate)
		if code != 0 || !strings.Contains(output, "first-run: already done") {
			t.Fatalf("gate after --mark-done = exit %d, output %q; want exit 0 and no exec", code, output)
		}
	})

	t.Run("legacy marker only", func(t *testing.T) {
		h := newFirstRunHome(t)
		legacy := h.markers()[1]
		if err := os.MkdirAll(filepath.Dir(legacy), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(legacy, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		code, output := h.run(t, gate)
		if code != 0 || !strings.Contains(output, "first-run: already done") {
			t.Fatalf("gate with only snow-first-setup.done = exit %d, output %q; want exit 0 and no exec", code, output)
		}
		if _, err := os.Stat(h.markers()[0]); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("gate wrote %s: %v", h.markers()[0], err)
		}
	})

	t.Run("mark-done dry run writes nothing", func(t *testing.T) {
		h := newFirstRunHome(t)
		code, output := h.run(t, gate, "--mark-done", "--dry-run")
		if code != 0 || !strings.Contains(output, "[DRY-RUN] would write first-run markers:") {
			t.Fatalf("--mark-done --dry-run = exit %d, output %q", code, output)
		}
		for _, marker := range h.markers() {
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("--mark-done --dry-run wrote %s: %v", marker, err)
			}
		}
	})
}

type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (buffer *lockedBuffer) Write(data []byte) (int, error) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.Buffer.Write(data)
}

func (buffer *lockedBuffer) String() string {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.Buffer.String()
}

// logLinesWith logs every output line that contains marker, so a passing
// run shows the Problems page's marker line.
func logLinesWith(t *testing.T, output, marker string) {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, marker) {
			t.Log(line)
		}
	}
}

func missingOutput(output string, markers []string) string {
	missing := make([]string, 0, len(markers))
	for _, marker := range markers {
		if !strings.Contains(output, marker) {
			missing = append(missing, fmt.Sprintf("%q", marker))
		}
	}
	return strings.Join(missing, ", ")
}

func stopProcessGroup(t *testing.T, cmd *exec.Cmd, done <-chan error) {
	t.Helper()
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		t.Errorf("terminate ChairLift smoke process group: %v", err)
	}
	// A deliberate shutdown makes Wait report the signal, so the exit status
	// is logged rather than treated as a test failure.
	select {
	case waitErr := <-done:
		if waitErr != nil {
			t.Logf("ChairLift smoke process stopped: %v", waitErr)
		}
		return
	case <-time.After(shutdownTimeout):
	}

	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		t.Errorf("kill ChairLift smoke process group: %v", err)
	}
	if waitErr := <-done; waitErr != nil {
		t.Logf("ChairLift smoke process killed: %v", waitErr)
	}
}

// fixtureUIDPlaceholder is the uid of the crashes in
// testdata/problems/coredumps.json that belong to the user who runs the
// test; problemsFixtures replaces it with that user's uid.
const fixtureUIDPlaceholder = `"uid": 60999`

// problemsFixtures copies testdata/problems into a temporary folder for the
// CHAIRLIFT_PROBLEMS_FIXTURES hook and returns its absolute path.
func problemsFixtures(t *testing.T) string {
	t.Helper()
	src := filepath.Join(repoRoot(t), "test", "e2e", "testdata", "problems")
	dst := t.TempDir()
	for _, name := range []string{"problems.json", "details.json", "coredumps.json", "journal.json"} {
		data, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatalf("read problems fixture: %v", err)
		}
		if name == "coredumps.json" {
			if !bytes.Contains(data, []byte(fixtureUIDPlaceholder)) {
				t.Fatalf("%s has no %s placeholder", name, fixtureUIDPlaceholder)
			}
			data = bytes.ReplaceAll(data, []byte(fixtureUIDPlaceholder), []byte(fmt.Sprintf(`"uid": %d`, os.Getuid())))
		}
		if err := os.WriteFile(filepath.Join(dst, name), data, 0o644); err != nil {
			t.Fatalf("write problems fixture: %v", err)
		}
	}
	return dst
}

func repoRoot(t *testing.T) string {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate the E2E test")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func e2eBuildDir(t *testing.T) string {
	t.Helper()

	dir := os.Getenv("CHAIRLIFT_E2E_BUILD_DIR")
	if dir == "" {
		t.Skip("E2E prerequisites are prepared by `make e2e`")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("resolve CHAIRLIFT_E2E_BUILD_DIR %q: %v", dir, err)
	}
	return absolute
}

func requireExecutable(t *testing.T, path string) {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("required executable %s is unavailable: %v", path, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("required executable %s has mode %s", path, info.Mode())
	}
}

// The WM_CLASS instance of ChairLift's windows: GTK names it after GLib's
// program name, as it names the Wayland app ID, and GNOME matches it with
// the desktop entry's StartupWMClass. A window named after the executable
// ("chairlift") gets a generic icon in the dock and the taskbar.
const (
	mainWindowClass     = "org.frostyard.ChairLift"
	firstRunWindowClass = "org.frostyard.ChairLift.FirstRun"
	mainWindowTitle     = "Snow Manager"
	firstRunWindowTitle = "Welcome"
)

// xDisplayMarker starts the line the shell under xvfb-run prints before it
// runs ChairLift: the display and authority file xvfb-run chose, so the
// test can ask that X server about ChairLift's windows.
const xDisplayMarker = "e2e: X display "

// underXvfb returns xvfb-run's arguments that run app with args on a free
// display, through a shell that prints the display first and then becomes
// app, so the process group is unchanged. Force X11: xvfb-run sets DISPLAY,
// but GTK could otherwise prefer the caller's Wayland display.
func underXvfb(xvfbRun, app string, args ...string) []string {
	script := `printf '` + xDisplayMarker + `%s %s\n' "$DISPLAY" "$XAUTHORITY"
export GDK_BACKEND=x11
exec "$0" "$@"`
	return append([]string{"--", xvfbRun, "-a", "sh", "-c", script, app}, args...)
}

// xDisplay reads the display and authority file underXvfb's shell printed.
func xDisplay(output string) (display, xauthority string, ok bool) {
	for _, line := range strings.Split(output, "\n") {
		rest, found := strings.CutPrefix(line, xDisplayMarker)
		if !found {
			continue
		}
		display, xauthority, _ = strings.Cut(strings.TrimSpace(rest), " ")
		return display, xauthority, display != ""
	}
	return "", "", false
}

// xwininfoWindow captures the ID, quoted title (or lack of one), and
// WM_CLASS instance of a window listed by xwininfo -tree.
var xwininfoWindow = regexp.MustCompile(`(?m)^[ \t]*(0x[0-9a-f]+) ([^\n]*): \("([^"\n]*)" "[^"\n]*"\)`)

// windowIdentityProblem requires the instance and title on the same viewable
// window: GTK's unmapped client leader can have both the expected instance
// and the display name even when the real window has the wrong title.
// Return the problem instead of failing so the caller stops the app first.
func windowIdentityProblem(xwininfo, output, wantClass, wantTitle string) ([]string, string) {
	display, xauthority, ok := xDisplay(output)
	if !ok {
		return nil, fmt.Sprintf("the shell under xvfb-run printed no %q line\noutput:\n%s", xDisplayMarker, output)
	}
	query := func(args ...string) ([]byte, error) {
		cmd := exec.Command(xwininfo, args...)
		cmd.Env = append(os.Environ(), "DISPLAY="+display, "XAUTHORITY="+xauthority, "LC_ALL=C")
		return cmd.CombinedOutput()
	}
	tree, err := query("-root", "-tree")
	if err != nil {
		return nil, fmt.Sprintf("xwininfo -root -tree on %s failed: %v\n%s", display, err, tree)
	}
	windows := xwininfoWindow.FindAllStringSubmatch(string(tree), -1)
	var instances []string
	for _, w := range windows {
		instances = append(instances, w[3])
	}
	for _, w := range windows {
		id, title, instance := w[1], w[2], w[3]
		if instance != wantClass {
			continue
		}
		stats, err := query("-id", id, "-stats")
		if err != nil {
			return instances, fmt.Sprintf("xwininfo -id %s on %s failed: %v\n%s", id, display, err, stats)
		}
		if !bytes.Contains(stats, []byte("\n  Map State: IsViewable\n")) {
			continue
		}
		if title != fmt.Sprintf("%q", wantTitle) {
			return instances, fmt.Sprintf("viewable window %s with WM_CLASS instance %q has title %s, want %q\nX window tree:\n%s", id, wantClass, title, wantTitle, tree)
		}
		return instances, ""
	}
	return instances, fmt.Sprintf("no viewable window has WM_CLASS instance %q; X window tree:\n%s", wantClass, tree)
}

func TestXwininfoWindowReadsIdentity(t *testing.T) {
	tree := `
xwininfo: Window id: 0x1e8 (the root window) (has no name)

  Root window id: 0x1e8 (the root window) (has no name)
  Parent window id: 0x0 (none)
     3 children:
     0x800012 "ChairLift": ("mutter-x11-frames" "mutter-x11-frames")  882x839+1279+341  +1279+341
        1 child:
        0x60000c "ChairLift": ("org.frostyard.ChairLift.FirstRun" "Chairlift")  760x680+61+92  +1340+433
     0x600001 "Welcome": ("org.frostyard.ChairLift.FirstRun" "Chairlift")  1x1+0+0  +0+0
     0x400001 (has no name): ()  1x1+-1+-1  +-1+-1
`
	windows := xwininfoWindow.FindAllStringSubmatch(tree, -1)
	want := [][]string{
		{"0x800012", `"ChairLift"`, "mutter-x11-frames"},
		{"0x60000c", `"ChairLift"`, firstRunWindowClass},
		{"0x600001", `"Welcome"`, firstRunWindowClass},
	}
	if len(windows) != len(want) {
		t.Fatalf("parsed %d windows with identity, want %d", len(windows), len(want))
	}
	for i, w := range windows {
		if !slices.Equal(w[1:], want[i]) {
			t.Errorf("window %d = %q, want %q", i, w[1:], want[i])
		}
	}
	display, xauthority, ok := xDisplay("Running in dry-run mode\n" + xDisplayMarker + ":99 /tmp/xvfb-run.abc/Xauthority\nChairLift activated\n")
	if !ok || display != ":99" || xauthority != "/tmp/xvfb-run.abc/Xauthority" {
		t.Errorf("xDisplay = %q, %q, %v", display, xauthority, ok)
	}
}

func requireCommand(t *testing.T, name string) string {
	t.Helper()

	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("required E2E command %q is unavailable: %v", name, err)
	}
	return path
}
