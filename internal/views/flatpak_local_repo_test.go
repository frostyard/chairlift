package views

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// This opt-in check runs real update and uninstall jobs without a UI or
// system helper. Run it with Flatpak installed, inside a private D-Bus session:
//
//	CHAIRLIFT_TEST_LOCAL_FLATPAK=1 dbus-run-session -- go test -p 4 -count=1 -v ./internal/views -run '^TestFlatpakLocalRepoRowActions$'
func TestFlatpakLocalRepoRowActions(t *testing.T) {
	if os.Getenv("CHAIRLIFT_TEST_LOCAL_FLATPAK") != "1" {
		t.Skip("requires the opt-in local Flatpak repo; see test comment")
	}
	bus := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if bus == "" || os.Geteuid() == 0 {
		t.Fatal("run this test as an unprivileged user inside dbus-run-session")
	}

	root := t.TempDir()
	for _, key := range []string{
		"HOME", "XDG_DATA_HOME", "XDG_DATA_DIRS", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_CONFIG_DIRS",
		"XDG_RUNTIME_DIR", "FLATPAK_USER_DIR", "FLATPAK_SYSTEM_DIR", "FLATPAK_CONFIG_DIR", "FLATPAK_SYSTEM_CACHE_DIR",
	} {
		dir := filepath.Join(root, key)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, dir)
	}
	// Flatpak can contact D-Bus during user transactions, but it must never
	// reach the host's system helper, even if a job selects the wrong scope.
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", bus)
	t.Setenv("LC_ALL", "C")
	runLocalFlatpak(t, "--version")

	const app = "org.example.ChairliftTest"
	const runtime = "org.example.ChairliftRuntime"
	const remote = "local-test"
	const stable = "app/" + app + "//stable"
	const beta = "app/" + app + "//beta"
	const stableKey = "flatpak:user:" + app
	const betaKey = stableKey + "//beta"
	repo, build, runtimeBuild := filepath.Join(root, "repo"), filepath.Join(root, "app"), filepath.Join(root, "runtime")
	for _, dir := range []string{build + "/export", build + "/files", runtimeBuild + "/usr", runtimeBuild + "/files"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	arch := runLocalFlatpak(t, "--default-arch")
	write(build+"/metadata", fmt.Sprintf("[Application]\nname=%s\nruntime=%s/%s/stable\ncommand=unused\n", app, runtime, arch))
	write(runtimeBuild+"/metadata", "[Runtime]\nname="+runtime+"\n")
	publish := func(revision string) {
		write(build+"/files/revision.txt", revision)
		for _, branch := range []string{"stable", "beta"} {
			runLocalFlatpak(t, "build-export", "--disable-sandbox", "--no-update-summary", repo, build, branch)
		}
		runLocalFlatpak(t, "build-update-repo", repo)
	}
	runLocalFlatpak(t, "build-export", "--disable-sandbox", "--runtime", "--no-update-summary", repo, runtimeBuild, "stable")
	publish("1")
	uri := url.URL{Scheme: "file", Path: repo}
	runLocalFlatpak(t, "remote-add", "--user", "--no-gpg-verify", remote, uri.String())
	runLocalFlatpak(t, "install", "--user", "--no-deps", "--no-related", "-y", remote, "runtime/"+runtime+"//stable", stable, beta)
	stableV1 := runLocalFlatpak(t, "info", "--user", "--show-commit", stable)
	publish("2")
	betaV2 := runLocalFlatpak(t, "remote-info", "--user", "--show-commit", remote, beta)

	f := NewFlatpak(NewEnv(fpConfig(true, false, true), false, func(func()) {}))
	f.tool = fpToolPresent
	var err error
	f.userApps, err = f.listApps(true)
	if err != nil {
		t.Fatal(err)
	}
	f.updates, err = f.listUpdates(true)
	if err != nil {
		t.Fatal(err)
	}
	if keys := fpItemKeys(f.items()); len(keys) != 2 || !slices.Contains(keys, stableKey) || !slices.Contains(keys, betaKey) {
		t.Fatalf("update rows = %v, want both fixture branches", keys)
	}

	t.Run("update beta only", func(t *testing.T) {
		jobs := f.Source().Jobs(betaKey)
		if len(jobs) != 1 {
			t.Fatalf("%d jobs for beta, want 1", len(jobs))
		}
		if err := jobs[0].Run(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if got := runLocalFlatpak(t, "info", "--user", "--show-commit", beta); got != betaV2 {
			t.Errorf("beta deployed %s, want published commit %s", got, betaV2)
		}
		if got := runLocalFlatpak(t, "info", "--user", "--show-commit", stable); got != stableV1 {
			t.Errorf("stable was also updated: commit %s, want original %s", got, stableV1)
		}
		updates, err := f.listUpdates(true)
		if err != nil || len(updates) != 1 || updates[0].ApplicationID != app || updates[0].Branch != "stable" {
			t.Errorf("pending updates = %v, err = %v; want only stable", updates, err)
		}
	})
	t.Run("uninstall beta only", func(t *testing.T) {
		apps := f.Apps()
		i := slices.IndexFunc(apps, func(e AppEntry) bool { return e.Key == betaKey })
		if i < 0 {
			t.Fatalf("no installed beta row in %v", apps)
		}
		err := f.uninstallJob(apps[i]).Run(t.Context(), nil)
		if err != nil {
			t.Errorf("uninstall beta: %v", err)
		}
		remaining, err := f.listApps(true)
		if err != nil || len(remaining) != 1 || remaining[0].ApplicationID != app || remaining[0].Branch != "stable" {
			t.Errorf("installed apps = %v, err = %v; want only stable", remaining, err)
		}
	})
}

func runLocalFlatpak(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "flatpak", args...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("flatpak %q: %v\n%s", args, err, out)
	}
	t.Logf("flatpak %q\n%s", args, out)
	return strings.TrimSpace(string(out))
}
