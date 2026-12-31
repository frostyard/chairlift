package flatpak

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func installCapturingFlatpak(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	capture := filepath.Join(dir, "args")
	script := filepath.Join(dir, "flatpak")
	source := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CHAIRLIFT_FLATPAK_ARGS\"\n" + body + "\n"
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_ARGS", capture)
	return capture
}

func capturedFlatpakArgs(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read captured flatpak arguments: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestParseApplicationList(t *testing.T) {
	tests := []struct {
		name        string
		output      string
		installFlag string
		want        []Application
	}{
		{
			name:        "tab-separated system applications",
			output:      "Firefox\torg.mozilla.firefox\t120.0\tstable\tflathub\tapp/org.mozilla.firefox/x86_64/stable\n",
			installFlag: "--system",
			want: []Application{{
				Name: "Firefox", ApplicationID: "org.mozilla.firefox", Version: "120.0",
				Branch: "stable", Origin: "flathub", Installation: "system",
				Ref: "app/org.mozilla.firefox/x86_64/stable",
			}},
		},
		{
			name:        "space-separated user application",
			output:      "GIMP org.gimp.GIMP 2.10 stable flathub app/org.gimp.GIMP/x86_64/stable",
			installFlag: "--user",
			want: []Application{{
				Name: "GIMP", ApplicationID: "org.gimp.GIMP", Version: "2.10",
				Branch: "stable", Origin: "flathub", Installation: "user",
				Ref: "app/org.gimp.GIMP/x86_64/stable",
			}},
		},
		{
			name:        "malformed and blank rows are skipped",
			output:      "\nnot-enough-fields\n",
			installFlag: "--user",
			want:        nil,
		},
		{name: "empty output", output: "", installFlag: "--system", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseApplicationList(tt.output, tt.installFlag)
			if err != nil {
				t.Fatalf("parseApplicationList() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parseApplicationList() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestCommandWrappersUseExpectedArguments(t *testing.T) {
	SetDryRun(false)
	t.Cleanup(func() { SetDryRun(false) })

	body := `case "$1" in
list) printf 'Firefox\torg.mozilla.firefox\t120.0\tstable\tflathub\tapp/org.mozilla.firefox/x86_64/stable\n' ;;
remote-ls) printf 'Firefox\torg.mozilla.firefox\t121.0\tstable\tflathub\n' ;;
remotes) printf 'flathub\nvendor\n' ;;
info) printf 'name=Firefox\nversion=120.0\nbranch=stable\norigin=flathub\nruntime=org.freedesktop.Platform\n' ;;
esac`
	capture := installCapturingFlatpak(t, body)

	tests := []struct {
		name string
		run  func() error
		want []string
	}{
		{
			name: "list user applications",
			run: func() error {
				apps, err := ListUserApplications()
				if err == nil && (len(apps) != 1 || apps[0].Installation != "user") {
					return errors.New("user application result was not parsed")
				}
				return err
			},
			want: []string{"list", "--user", "--app", "--columns=name,application,version,branch,origin,ref"},
		},
		{
			name: "list system applications",
			run: func() error {
				apps, err := ListSystemApplications()
				if err == nil && (len(apps) != 1 || apps[0].Installation != "system") {
					return errors.New("system application result was not parsed")
				}
				return err
			},
			want: []string{"list", "--system", "--app", "--columns=name,application,version,branch,origin,ref"},
		},
		{name: "install app from remote for the user", run: func() error { return InstallApp("flathub", "org.example.App", true) }, want: []string{"install", "-y", "--user", "--app", "flathub", "org.example.App"}},
		{
			name: "add user remote",
			run:  func() error { return AddRemote(FlathubRemoteName, FlathubRepoURL, true) },
			want: []string{"remote-add", "--user", "--if-not-exists", "flathub", "https://dl.flathub.org/repo/flathub.flatpakrepo"},
		},
		{
			name: "add system remote",
			run:  func() error { return AddRemote("vendor", "https://example.org/vendor.flatpakrepo", false) },
			want: []string{"remote-add", "--system", "--if-not-exists", "vendor", "https://example.org/vendor.flatpakrepo"},
		},
		{name: "uninstall user beta", run: func() error { return Uninstall("org.example.App", "beta", true) }, want: []string{"uninstall", "-y", "--user", "app/org.example.App//beta"}},
		{name: "uninstall system stable", run: func() error { return Uninstall("org.example.App", "stable", false) }, want: []string{"uninstall", "-y", "--system", "app/org.example.App//stable"}},
		{name: "update user stable", run: func() error { return Update("org.example.App", "stable", true) }, want: []string{"update", "-y", "--user", "app/org.example.App//stable"}},
		{name: "update system beta", run: func() error { return Update("org.example.App", "beta", false) }, want: []string{"update", "-y", "--system", "app/org.example.App//beta"}},
		{
			// ListUpdates queries each remote; the capture keeps the last
			// invocation, the query of the second listed remote.
			name: "list user app updates",
			run: func() error {
				updates, err := ListUpdates(true)
				if err == nil && (len(updates) != 2 || updates[0].Installation != "user") {
					return errors.New("user update result was not parsed")
				}
				return err
			},
			want: []string{"remote-ls", "--updates", "--app", "--columns=name,application,version,branch,origin,commit", "--user", "vendor"},
		},
		{name: "remove unused", run: func() error { _, err := UninstallUnused(); return err }, want: []string{"uninstall", "--unused", "-y"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(); err != nil {
				t.Fatalf("wrapper returned error: %v", err)
			}
			if got := capturedFlatpakArgs(t, capture); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("flatpak arguments = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUpdateAndVerifyComparesInstalledCommits(t *testing.T) {
	const oldCommit = "1111111111111111111111111111111111111111111111111111111111111111"
	const newCommit = "2222222222222222222222222222222222222222222222222222222222222222"
	for _, tc := range []struct {
		name        string
		nextCommit  string
		wantChanged bool
	}{
		{name: "zero exit with an unchanged commit", wantChanged: false},
		{name: "zero exit with a new commit", nextCommit: newCommit, wantChanged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			SetDryRun(false)
			t.Cleanup(func() { SetDryRun(false) })
			capture := installAppendingFlatpak(t, `case "$1" in
info)
  IFS= read -r commit < "$CHAIRLIFT_FLATPAK_COMMIT"
  printf '%s\n' "$commit"
  ;;
update)
  printf 'Nothing to do\n'
  if [ -n "$CHAIRLIFT_FLATPAK_NEXT_COMMIT" ]; then
    printf '%s\n' "$CHAIRLIFT_FLATPAK_NEXT_COMMIT" > "$CHAIRLIFT_FLATPAK_COMMIT"
  fi
  ;;
esac`)
			commitPath := filepath.Join(filepath.Dir(capture), "commit")
			if err := os.WriteFile(commitPath, []byte(oldCommit+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CHAIRLIFT_FLATPAK_COMMIT", commitPath)
			t.Setenv("CHAIRLIFT_FLATPAK_NEXT_COMMIT", tc.nextCommit)

			changed, err := UpdateAndVerify("org.example.App", "stable", true)
			if err != nil {
				t.Fatalf("UpdateAndVerify returned error: %v", err)
			}
			if changed != tc.wantChanged {
				t.Errorf("UpdateAndVerify changed = %t, want %t", changed, tc.wantChanged)
			}
			data, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			wantArgs := []string{
				"info --user --show-commit app/org.example.App//stable",
				"update -y --user app/org.example.App//stable",
				"info --user --show-commit app/org.example.App//stable",
			}
			if got := strings.Split(strings.TrimSpace(string(data)), "\n"); !slices.Equal(got, wantArgs) {
				t.Errorf("flatpak arguments = %q, want %q", got, wantArgs)
			}
		})
	}
}

func TestUpdateAndVerifyDryRunSkipsCommitReads(t *testing.T) {
	SetDryRun(true)
	t.Cleanup(func() { SetDryRun(false) })
	capture := installCapturingFlatpak(t, "exit 99")

	changed, err := UpdateAndVerify("org.example.App", "stable", true)
	if err != nil || changed {
		t.Fatalf("UpdateAndVerify = changed %t, error %v; want an unchanged preview", changed, err)
	}
	if _, err := os.Stat(capture); !os.IsNotExist(err) {
		t.Errorf("a dry run executed flatpak; capture stat error = %v", err)
	}
}

// installAppendingFlatpak installs a fake flatpak that appends one line per
// invocation (its space-joined arguments) to the capture file, so tests can
// assert on every call of a wrapper that runs flatpak more than once.
func installAppendingFlatpak(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	capture := filepath.Join(dir, "args")
	script := filepath.Join(dir, "flatpak")
	source := "#!/bin/sh\necho \"$@\" >> \"$CHAIRLIFT_FLATPAK_ARGS\"\n" + body + "\n"
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_ARGS", capture)
	return capture
}

// TestUninstallUnusedCoversEveryInstallation pins the scope-less cleanup.
// flatpak parses `uninstall` with FLATPAK_BUILTIN_FLAG_ALL_DIRS: with no
// --user, --system or --installation flag, --unused visits the user
// installation, the default system installation and every extra system
// installation. A scope flag would narrow the cleanup, so there must be none.
// An incomplete target must never become a command that can change another
// branch (or, with no update target, an entire installation).
func TestFlatpakMutationRejectsIncompleteTarget(t *testing.T) {
	capture := installCapturingFlatpak(t, "")
	for _, action := range []struct {
		name string
		run  func(string, string, bool) error
	}{{"update", Update}, {"uninstall", Uninstall}} {
		for _, target := range []struct{ id, branch string }{
			{"", "stable"}, {"org.example.App", ""}, {"app/org.example.App", "stable"}, {"org.example.App", "/stable"},
		} {
			if err := action.run(target.id, target.branch, true); err == nil {
				t.Errorf("%s(%q, %q) succeeded without an exact app and branch", action.name, target.id, target.branch)
			}
		}
	}
	if _, err := os.Stat(capture); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an invalid target reached the CLI (capture stat error: %v)", err)
	}
}

func TestUninstallUnusedCoversEveryInstallation(t *testing.T) {
	SetDryRun(false)
	t.Cleanup(func() { SetDryRun(false) })
	capture := installAppendingFlatpak(t, `echo cleaned`)

	output, err := UninstallUnused()
	if err != nil {
		t.Fatalf("UninstallUnused() error = %v", err)
	}
	want := []string{"uninstall --unused -y"}
	if got := capturedFlatpakArgs(t, capture); !reflect.DeepEqual(got, want) {
		t.Fatalf("flatpak invocations = %v, want exactly %v with no scope flag", got, want)
	}
	if output != "cleaned\n" {
		t.Fatalf("output = %q, want the command's output", output)
	}
}

func TestQueryFailuresPropagate(t *testing.T) {
	SetDryRun(false)
	t.Cleanup(func() { SetDryRun(false) })
	installCapturingFlatpak(t, `echo 'query failed' >&2; exit 7`)

	tests := []struct {
		name string
		run  func() error
	}{
		{name: "applications", run: func() error { _, err := ListUserApplications(); return err }},
		{name: "updates", run: func() error { _, err := ListUpdates(false); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil || !strings.Contains(err.Error(), "query failed") {
				t.Fatalf("query error = %v, want propagated stderr", err)
			}
		})
	}
}

func TestDryRunSkipsRepositoryCommands(t *testing.T) {
	SetDryRun(true)
	t.Cleanup(func() { SetDryRun(false) })
	capture := installCapturingFlatpak(t, "exit 0")

	for command := range stateChangingCommands {
		t.Run(command, func(t *testing.T) {
			output, err := runFlatpakCommand(command, "--example")
			if err != nil {
				t.Fatalf("runFlatpakCommand dry-run error = %v", err)
			}
			want := "[DRY-RUN] Would execute: flatpak " + command + " --example"
			if output != want {
				t.Fatalf("dry-run output = %q, want %q", output, want)
			}
		})
	}
	for _, command := range []string{"list", "remotes", "remote-ls", "info"} {
		if output, err := runFlatpakCommand(command, "--user"); output != "" || err == nil {
			t.Errorf("dry-run %q returned %q, %v; want an unavailable result", command, output, err)
		}
	}
	if _, err := os.Lstat(capture); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Flatpak was called during rehearsal: %v", err)
	}
	if !IsDryRun() {
		t.Fatal("IsDryRun() = false after SetDryRun(true)")
	}
}

func TestUpdateListArgs(t *testing.T) {
	tests := []struct {
		name        string
		user        bool
		wantFlag    string
		notWantFlag string
	}{
		{name: "user installation", user: true, wantFlag: "--user", notWantFlag: "--system"},
		{name: "system installation", user: false, wantFlag: "--system", notWantFlag: "--user"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := updateListArgs(tt.user, "flathub")
			want := []string{"remote-ls", "--updates", "--app", "--columns=name,application,version,branch,origin,commit", tt.wantFlag, "flathub"}
			if !reflect.DeepEqual(args, want) {
				t.Errorf("updateListArgs(%v, flathub) = %v, want %v", tt.user, args, want)
			}
			if slices.Contains(args, tt.notWantFlag) {
				t.Errorf("updateListArgs(%v) = %v, must not contain %q", tt.user, args, tt.notWantFlag)
			}
		})
	}
}

func TestPerInstallationQueryArgs(t *testing.T) {
	for _, user := range []bool{true, false} {
		flag, name := "--system", "system"
		if user {
			flag, name = "--user", "user"
		}
		if got := installationFlag(user); got != flag {
			t.Errorf("installationFlag(%v) = %q, want %q", user, got, flag)
		}
		if got := installationName(user); got != name {
			t.Errorf("installationName(%v) = %q, want %q", user, got, name)
		}
		if got, want := updateRemoteListArgs(user), []string{"remotes", flag, "--columns=name,options"}; !reflect.DeepEqual(got, want) {
			t.Errorf("updateRemoteListArgs(%v) = %v, want %v", user, got, want)
		}
		if got, want := originListArgs(user), []string{"list", flag, "--app", "--columns=origin"}; !reflect.DeepEqual(got, want) {
			t.Errorf("originListArgs(%v) = %v, want %v", user, got, want)
		}
	}
}

func TestParseUpdateRemotesSkipsOnlyDisabledRemotes(t *testing.T) {
	output := "flathub\n" +
		"testhub\tuser,oci,no-gpg-verify\n" +
		"goose-origin\tdisabled,no-enumerate,no-gpg-verify\n" +
		"flathub-beta\tno-enumerate\n" +
		"\n"
	want := []updateRemote{
		{name: "flathub", oci: false},
		{name: "testhub", oci: true},
		{name: "flathub-beta", oci: false},
	}
	if got := parseUpdateRemotes(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("parseUpdateRemotes = %v, want %v", got, want)
	}
	if got := parseUpdateRemotes(""); len(got) != 0 {
		t.Fatalf("parseUpdateRemotes(\"\") = %v, want none", got)
	}
}

func TestParseOrigins(t *testing.T) {
	got := parseOrigins("flathub\n\n fedora \nflathub\n")
	want := map[string]bool{"flathub": true, "fedora": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseOrigins = %v, want %v", got, want)
	}
}

func TestAbortsUpdateQuery(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{name: "remote failure", ctx: context.Background(), err: &Error{Message: "Flatpak command failed: unreachable"}, want: false},
		{name: "per-query timeout", ctx: context.Background(), err: &Error{Message: "timed out", Err: context.DeadlineExceeded}, want: false},
		{name: "missing executable", ctx: context.Background(), err: &NotFoundError{Message: "Flatpak not found"}, want: true},
		{name: "canceled error", ctx: context.Background(), err: &Error{Message: "canceled", Err: context.Canceled}, want: true},
		{name: "canceled caller context", ctx: cancelled, err: &Error{Message: "Flatpak command failed"}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := abortsUpdateQuery(tt.ctx, tt.err); got != tt.want {
				t.Fatalf("abortsUpdateQuery = %v, want %v", got, tt.want)
			}
		})
	}
}

// fakeRemotesFlatpak installs a flatpak stand-in for the per-remote update
// query. It lists the remotes flathub, test-center and fedora; flathub offers
// a Firefox update, fedora a GIMP update, and test-center fails like a remote
// whose host no longer resolves. appOrigins are the origin remotes of the
// installed applications that `list --app --columns=origin` reports. Every
// invocation is appended to the returned log.
func fakeRemotesFlatpak(t *testing.T, appOrigins string) string {
	t.Helper()
	return fakeFlatpakScript(t, `case "$1" in
remotes) printf 'flathub\ntest-center\tno-gpg-verify\nfedora\nold\tdisabled\n' ;;
list) printf '`+appOrigins+`' ;;
remote-ls)
	case "$6" in
	flathub) printf 'Firefox\torg.mozilla.firefox\t131.0\tstable\tflathub\n' ;;
	fedora) printf 'GIMP\torg.gimp.GIMP\t3.0\tstable\tfedora\n' ;;
	*) echo "error: Unable to load summary from remote $6: Could not resolve hostname" >&2; exit 1 ;;
	esac ;;
*) exit 1 ;;
esac`)
}

// fakeFlatpakScript installs a fake flatpak on PATH that appends each
// invocation's arguments to a log before running body.
func fakeFlatpakScript(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	source := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$CHAIRLIFT_FLATPAK_LOG\"\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "flatpak"), []byte(source), 0o755); err != nil {
		t.Fatalf("write fake flatpak: %v", err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CHAIRLIFT_FLATPAK_LOG", logPath)
	return logPath
}

func loggedCalls(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read flatpak log: %v", err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

var healthyRemoteUpdates = []UpdateInfo{
	{Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "131.0", Branch: "stable", Origin: "flathub", Installation: "user"},
	{Name: "GIMP", ApplicationID: "org.gimp.GIMP", NewVersion: "3.0", Branch: "stable", Origin: "fedora", Installation: "user"},
}

// A remote left behind after its application was uninstalled made a
// remote-less `remote-ls --updates` fail for the whole installation. A broken
// remote no installed application comes from is ignored, the disabled remote
// is never queried, and every healthy remote's updates are still listed.
func TestListUpdatesIgnoresABrokenUnusedRemote(t *testing.T) {
	SetDryRun(false)
	logPath := fakeRemotesFlatpak(t, `flathub\nflathub\nfedora\n`)

	updates, err := ListUpdates(true)
	if err != nil {
		t.Fatalf("ListUpdates error = %v, want the unused broken remote ignored", err)
	}
	if !reflect.DeepEqual(updates, healthyRemoteUpdates) {
		t.Fatalf("ListUpdates = %#v, want %#v", updates, healthyRemoteUpdates)
	}
	want := []string{
		"remotes --user --columns=name,options",
		"remote-ls --updates --app --columns=name,application,version,branch,origin,commit --user flathub",
		"remote-ls --updates --app --columns=name,application,version,branch,origin,commit --user test-center",
		"remote-ls --updates --app --columns=name,application,version,branch,origin,commit --user fedora",
		"list --user --app --columns=origin",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("ListUpdates ran %q, want %q", got, want)
	}
}

// A broken remote an installed application still comes from hides that
// application's updates, so it is an error naming that remote only, returned
// alongside the updates the healthy remotes reported.
func TestListUpdatesReportsABrokenRemoteInUse(t *testing.T) {
	SetDryRun(false)
	fakeRemotesFlatpak(t, `flathub\ntest-center\nfedora\n`)

	updates, err := ListUpdates(true)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) {
		t.Fatalf("ListUpdates error = %v, want a *RemoteError", err)
	}
	if remoteErr.Remote != "test-center" || remoteErr.Installation != "user" {
		t.Fatalf("RemoteError = %+v, want test-center in the user installation", remoteErr)
	}
	var cause *Error
	if !errors.As(remoteErr, &cause) {
		t.Fatalf("RemoteError does not unwrap to the query's *Error: %v", remoteErr)
	}
	for _, want := range []string{`"test-center"`, "user installation", "Could not resolve hostname"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	for _, healthy := range []string{"flathub", "fedora"} {
		if strings.Contains(err.Error(), `"`+healthy+`"`) {
			t.Errorf("error %q names healthy remote %q", err, healthy)
		}
	}
	if !reflect.DeepEqual(updates, healthyRemoteUpdates) {
		t.Fatalf("ListUpdates = %#v, want the healthy remotes' updates %#v", updates, healthyRemoteUpdates)
	}
}

// When the origins cannot be read, no failed remote can be shown unused, so
// it is still reported together with the origin listing failure.
func TestListUpdatesReportsABrokenRemoteWhenOriginsAreUnreadable(t *testing.T) {
	SetDryRun(false)
	fakeFlatpakScript(t, `case "$1" in
remotes) printf 'test-center\n' ;;
*) echo "$1 failed" >&2; exit 1 ;;
esac`)

	_, err := ListUpdates(false)
	var remoteErr *RemoteError
	if !errors.As(err, &remoteErr) || remoteErr.Remote != "test-center" || remoteErr.Installation != "system" {
		t.Fatalf("ListUpdates error = %v, want test-center reported in the system installation", err)
	}
	if !strings.Contains(err.Error(), "list failed") {
		t.Fatalf("ListUpdates error = %v, want the origin listing failure too", err)
	}
}

func TestListUpdatesWithNoRemotesQueriesNothing(t *testing.T) {
	SetDryRun(false)
	logPath := fakeFlatpakScript(t, "")

	updates, err := ListUpdates(true)
	if err != nil || len(updates) != 0 {
		t.Fatalf("ListUpdates = %v, %v; want no updates and no error", updates, err)
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, []string{"remotes --user --columns=name,options"}) {
		t.Fatalf("ListUpdates ran %q, want only the remote listing", got)
	}
}

// A missing executable is not one remote's failure: it aborts the whole query.
func TestListUpdatesMissingExecutableAborts(t *testing.T) {
	SetDryRun(false)
	t.Setenv("PATH", t.TempDir())

	updates, err := ListUpdates(true)
	var notFound *NotFoundError
	if !errors.As(err, &notFound) || updates != nil {
		t.Fatalf("ListUpdates = %v, %v; want nil updates and a *NotFoundError", updates, err)
	}
}

// A cancelled caller context aborts the whole query instead of being judged as
// one remote's failure.
func TestListUpdatesCancellationAborts(t *testing.T) {
	SetDryRun(false)

	t.Run("before the first query", func(t *testing.T) {
		fakeRemotesFlatpak(t, `test-center\n`)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		updates, err := listUpdates(ctx, true)
		if !errors.Is(err, context.Canceled) || updates != nil {
			t.Fatalf("listUpdates(cancelled) = %v, %v; want nil updates and context.Canceled", updates, err)
		}
	})

	t.Run("during a remote query", func(t *testing.T) {
		dir := t.TempDir()
		started := filepath.Join(dir, "started")
		// The fake replaces PATH, so resolve the tools it needs first.
		touch, err := exec.LookPath("touch")
		if err != nil {
			t.Skip("touch not available")
		}
		sleep, err := exec.LookPath("sleep")
		if err != nil {
			t.Skip("sleep not available")
		}
		fakeFlatpakScript(t, `case "$1" in
remotes) printf 'flathub\nslow\n' ;;
remote-ls)
	case "$6" in
	flathub) printf 'Firefox\torg.mozilla.firefox\t131.0\tstable\tflathub\n' ;;
	*) "`+touch+`" "`+started+`"; exec "`+sleep+`" 30 ;;
	esac ;;
esac`)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(started); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
		updates, err := listUpdates(ctx, true)
		if !errors.Is(err, context.Canceled) || updates != nil {
			t.Fatalf("listUpdates = %v, %v; want nil updates and context.Canceled", updates, err)
		}
		var remoteErr *RemoteError
		if errors.As(err, &remoteErr) {
			t.Fatalf("cancellation was reported as a remote failure: %v", err)
		}
	})

	t.Run("during an OCI alt-id query", func(t *testing.T) {
		dir := t.TempDir()
		started := filepath.Join(dir, "started")
		// The fake replaces PATH, so resolve the tools it needs first.
		touch, err := exec.LookPath("touch")
		if err != nil {
			t.Skip("touch not available")
		}
		sleep, err := exec.LookPath("sleep")
		if err != nil {
			t.Skip("sleep not available")
		}
		fakeFlatpakScript(t, `case "$1" in
remotes) printf 'frostyard\tuser,oci\n' ;;
remote-ls) printf 'Frostnotes\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t6a4d13a462af\n' ;;
info) "`+touch+`" "`+started+`"; exec "`+sleep+`" 30 ;;
esac`)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(started); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
		updates, err := listUpdates(ctx, true)
		if !errors.Is(err, context.Canceled) || updates != nil {
			t.Fatalf("listUpdates = %v, %v; want nil updates and context.Canceled", updates, err)
		}
		var remoteErr *RemoteError
		if errors.As(err, &remoteErr) {
			t.Fatalf("cancellation was reported as a remote failure: %v", err)
		}
	})
}

func TestParseUpdateRows(t *testing.T) {
	system := func(name, id, version, branch, origin string) UpdateInfo {
		return UpdateInfo{Name: name, ApplicationID: id, NewVersion: version, Branch: branch, Origin: origin, Installation: "system"}
	}

	tests := []struct {
		name   string
		output string
		user   bool
		want   []updateRow
	}{
		{
			name:   "tab separated rows",
			output: "Firefox\torg.mozilla.firefox\t120.0\tstable\tflathub\nGIMP\torg.gimp.GIMP\t2.10.36\tstable\tflathub\n",
			user:   false,
			want: []updateRow{
				{info: system("Firefox", "org.mozilla.firefox", "120.0", "stable", "flathub")},
				{info: system("GIMP", "org.gimp.GIMP", "2.10.36", "stable", "flathub")},
			},
		},
		{
			name:   "tab separated rows with a commit column",
			output: "Frostnotes\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t6a4d13a462af\n",
			user:   false,
			want: []updateRow{
				{info: system("Frostnotes", "org.frostyard.Frostnotes", "0.6.0", "stable", "frostyard"), commit: "6a4d13a462af"},
			},
		},
		{
			name:   "empty commit column stays unknown",
			output: "Frostnotes\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t\n",
			user:   false,
			want: []updateRow{
				{info: system("Frostnotes", "org.frostyard.Frostnotes", "0.6.0", "stable", "frostyard")},
			},
		},
		{
			name:   "whitespace separated fallback leaves the commit unknown",
			output: "Firefox   org.mozilla.firefox   120.0   stable   flathub   6a4d13a462af",
			user:   false,
			want: []updateRow{
				{info: system("Firefox", "org.mozilla.firefox", "120.0", "stable", "flathub")},
			},
		},
		{
			name:   "short row is partially parsed",
			output: "Firefox org.mozilla.firefox 120.0",
			user:   false,
			want: []updateRow{
				{info: system("Firefox", "org.mozilla.firefox", "120.0", "", "")},
			},
		},
		{
			name:   "row with fewer than two fields is skipped",
			output: "Firefox\nGIMP\torg.gimp.GIMP\t2.10.36\tstable\tflathub",
			user:   false,
			want: []updateRow{
				{info: system("GIMP", "org.gimp.GIMP", "2.10.36", "stable", "flathub")},
			},
		},
		{
			name:   "blank and whitespace-only lines are skipped",
			output: "\n   \nFirefox\torg.mozilla.firefox\t120.0\tstable\tflathub\n\t\n",
			user:   false,
			want: []updateRow{
				{info: system("Firefox", "org.mozilla.firefox", "120.0", "stable", "flathub")},
			},
		},
		{
			name:   "empty output yields no updates",
			output: "",
			user:   false,
			want:   nil,
		},
		{
			name:   "user installation label",
			output: "Firefox\torg.mozilla.firefox\t120.0\tstable\tflathub",
			user:   true,
			want: []updateRow{
				{info: UpdateInfo{Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "120.0", Branch: "stable", Origin: "flathub", Installation: "user"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseUpdateRows(tt.output, tt.user)
			if len(got) != len(tt.want) {
				t.Fatalf("parseUpdateRows() = %+v, want %+v", got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Errorf("parseUpdateRows()[%d] = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// A Flatpak release before flatpak/flatpak@a819741d13 lists every installed
// OCI image as an update, because `remote-ls --updates` compares the remote
// digest with the installed commit only. A listed commit equal to the
// installed deployment's Alt-id is the image the installation already holds,
// so ListUpdates drops that row and keeps the rest.
func TestListUpdatesDropsTheInstalledOCIImage(t *testing.T) {
	SetDryRun(false)
	logPath := fakeFlatpakScript(t, `case "$1" in
remotes) printf 'frostyard\tuser,oci,no-gpg-verify\n' ;;
remote-ls) printf 'Frostnotes\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t6a4d13a462af\nFrostmail\torg.frostyard.Frostmail\t0.7.0\tstable\tfrostyard\ta28092da7134\n' ;;
info)
	case "$3" in
	org.frostyard.Frostnotes//stable) printf '      Commit: 873064a9ff32f6e529a9eb1a62badbe13fd06b0d9c703dc9c6cefaa40dff715c\n      Alt-id: 6a4d13a462afe0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b\n' ;;
	*) printf '      Commit: 4ca67169dc6cf6e529a9eb1a62badbe13fd06b0d9c703dc9c6cefaa40dff715c\n      Alt-id: ffff92da7134e0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b\n' ;;
	esac ;;
esac`)

	updates, err := ListUpdates(true)
	if err != nil {
		t.Fatalf("ListUpdates error = %v", err)
	}
	want := []UpdateInfo{{
		Name: "Frostmail", ApplicationID: "org.frostyard.Frostmail", NewVersion: "0.7.0",
		Branch: "stable", Origin: "frostyard", Installation: "user",
	}}
	if !reflect.DeepEqual(updates, want) {
		t.Fatalf("ListUpdates = %#v, want only the real update %#v", updates, want)
	}
	wantCalls := []string{
		"remotes --user --columns=name,options",
		"remote-ls --updates --app --columns=name,application,version,branch,origin,commit --user frostyard",
		"info --user org.frostyard.Frostnotes//stable",
		"info --user org.frostyard.Frostmail//stable",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("ListUpdates ran %q, want %q", got, wantCalls)
	}
}

// A remote without the oci option behaves exactly as before: the row is kept
// and no alt-id query runs for it.
func TestListUpdatesKeepsRowsFromANonOCIRemote(t *testing.T) {
	SetDryRun(false)
	logPath := fakeFlatpakScript(t, `case "$1" in
remotes) printf 'flathub\tno-gpg-verify\n' ;;
remote-ls) printf 'Firefox\torg.mozilla.firefox\t131.0\tstable\tflathub\t3f2a09c1de44\n' ;;
*) exit 1 ;;
esac`)

	updates, err := ListUpdates(true)
	if err != nil {
		t.Fatalf("ListUpdates error = %v", err)
	}
	want := []UpdateInfo{{
		Name: "Firefox", ApplicationID: "org.mozilla.firefox", NewVersion: "131.0",
		Branch: "stable", Origin: "flathub", Installation: "user",
	}}
	if !reflect.DeepEqual(updates, want) {
		t.Fatalf("ListUpdates = %#v, want %#v", updates, want)
	}
	wantCalls := []string{
		"remotes --user --columns=name,options",
		"remote-ls --updates --app --columns=name,application,version,branch,origin,commit --user flathub",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("ListUpdates ran %q, want exactly %q with no info call", got, wantCalls)
	}
}

// Every unknown case keeps the row: wrongly dropping one would hide a real
// update behind a failed or unhelpful `flatpak info`.
func TestListUpdatesKeepsAnOCIRowWhoseAltIDIsUnknown(t *testing.T) {
	SetDryRun(false)

	tests := []struct {
		name string
		info string
	}{
		{name: "the info query fails", info: `echo "error: not installed" >&2; exit 1`},
		{name: "the info output has no Alt-id line", info: `printf '      Commit: 873064a9ff32\n'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeFlatpakScript(t, `case "$1" in
remotes) printf 'frostyard\tuser,oci\n' ;;
remote-ls) printf 'Frostnotes\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t6a4d13a462af\n' ;;
info) `+tt.info+` ;;
esac`)

			updates, err := ListUpdates(true)
			if err != nil {
				t.Fatalf("ListUpdates error = %v, want the row kept", err)
			}
			want := []UpdateInfo{{
				Name: "Frostnotes", ApplicationID: "org.frostyard.Frostnotes", NewVersion: "0.6.0",
				Branch: "stable", Origin: "frostyard", Installation: "user",
			}}
			if !reflect.DeepEqual(updates, want) {
				t.Fatalf("ListUpdates = %#v, want the row kept as %#v", updates, want)
			}
		})
	}
}

// A row whose commit column is empty says nothing about the installed image,
// so it is kept without an alt-id query.
func TestListUpdatesKeepsAnOCIRowWithoutACommit(t *testing.T) {
	SetDryRun(false)
	logPath := fakeFlatpakScript(t, `case "$1" in
remotes) printf 'frostyard\tuser,oci\n' ;;
remote-ls) printf 'Frostnotes\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t\n' ;;
*) exit 1 ;;
esac`)

	updates, err := ListUpdates(true)
	if err != nil {
		t.Fatalf("ListUpdates error = %v", err)
	}
	want := []UpdateInfo{{
		Name: "Frostnotes", ApplicationID: "org.frostyard.Frostnotes", NewVersion: "0.6.0",
		Branch: "stable", Origin: "frostyard", Installation: "user",
	}}
	if !reflect.DeepEqual(updates, want) {
		t.Fatalf("ListUpdates = %#v, want the row kept as %#v", updates, want)
	}
	wantCalls := []string{
		"remotes --user --columns=name,options",
		"remote-ls --updates --app --columns=name,application,version,branch,origin,commit --user frostyard",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("ListUpdates ran %q, want exactly %q with no info call", got, wantCalls)
	}
}

// flatpak translates the Alt-id label with gettext, so the query must run in
// the C locale. The fake keeps the row unless LC_ALL is C, so a dropped row
// proves the variable arrived.
func TestListUpdatesAltIDQueryRunsWithTheCLocale(t *testing.T) {
	SetDryRun(false)
	fakeFlatpakScript(t, `case "$1" in
remotes) printf 'frostyard\tuser,oci\n' ;;
remote-ls) printf 'Frostnotes\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t6a4d13a462af\n' ;;
info)
	if [ "$LC_ALL" != C ]; then
		exit 1
	fi
	printf '      Alt-id: 6a4d13a462afe0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b\n' ;;
esac`)

	updates, err := ListUpdates(true)
	if err != nil {
		t.Fatalf("ListUpdates error = %v", err)
	}
	if len(updates) != 0 {
		t.Fatalf("ListUpdates = %#v, want the installed image dropped; the info query did not run with LC_ALL=C", updates)
	}
}

// Named without the TestI prefix: CI filters tests with -run "^Test[^I]"
// and internal/installcheck fails when that filter hides a hermetic test.
func TestFlatpakInstalledImage(t *testing.T) {
	const digest = "6a4d13a462afe0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b"

	tests := []struct {
		name   string
		commit string
		altID  string
		want   bool
	}{
		{name: "12-character prefix matches", commit: "6a4d13a462af", altID: digest, want: true},
		{name: "full-length digest matches", commit: digest, altID: digest, want: true},
		{name: "both carry a sha256 prefix", commit: "sha256:6a4d13a462af", altID: "sha256:" + digest, want: true},
		{name: "only the commit carries a sha256 prefix", commit: "sha256:6a4d13a462af", altID: digest, want: true},
		{name: "only the alt-id carries a sha256 prefix", commit: "6a4d13a462af", altID: "sha256:" + digest, want: true},
		{name: "surrounding space is trimmed", commit: " 6a4d13a462af ", altID: " " + digest + " ", want: true},
		{name: "short commit is unknown", commit: "6a4d13a462a", altID: digest, want: false},
		{name: "empty commit is unknown", commit: "", altID: digest, want: false},
		{name: "empty alt-id is unknown", commit: "6a4d13a462af", altID: "", want: false},
		{name: "different digest is an update", commit: "a28092da7134", altID: digest, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isInstalledImage(tt.commit, tt.altID); got != tt.want {
				t.Fatalf("isInstalledImage(%q, %q) = %v, want %v", tt.commit, tt.altID, got, tt.want)
			}
		})
	}
}

func TestParseAltID(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   string
	}{
		{
			name:   "labelled line among others",
			output: "Frostnotes\n          ID: org.frostyard.Frostnotes\n      Commit: 873064a9ff32\n      Alt-id: 6a4d13a462afe0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b\n",
			want:   "6a4d13a462afe0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b",
		},
		{name: "no Alt-id line", output: "      Commit: 873064a9ff32\n", want: ""},
		{name: "empty output", output: "", want: ""},
		{name: "empty value", output: "      Alt-id:\n", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseAltID(tt.output); got != tt.want {
				t.Fatalf("parseAltID(%q) = %q, want %q", tt.output, got, tt.want)
			}
		})
	}
}

func TestAltIDInfoArgs(t *testing.T) {
	tests := []struct {
		name   string
		user   bool
		appID  string
		branch string
		want   []string
	}{
		{
			name: "user installation with a branch",
			user: true, appID: "org.frostyard.Frostnotes", branch: "stable",
			want: []string{"info", "--user", "org.frostyard.Frostnotes//stable"},
		},
		{
			name: "system installation with a branch",
			user: false, appID: "org.frostyard.Igloo", branch: "stable",
			want: []string{"info", "--system", "org.frostyard.Igloo//stable"},
		},
		{
			name: "empty branch asks for the ref alone",
			user: true, appID: "org.frostyard.Frostmail", branch: "",
			want: []string{"info", "--user", "org.frostyard.Frostmail"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := altIDInfoArgs(tt.user, tt.appID, tt.branch); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("altIDInfoArgs(%v, %q, %q) = %v, want %v", tt.user, tt.appID, tt.branch, got, tt.want)
			}
		})
	}
}

func TestCommandTimeout(t *testing.T) {
	if len(stateChangingCommands) != 5 {
		t.Fatalf("stateChangingCommands has %d entries, want 5: update this test when the map changes", len(stateChangingCommands))
	}

	for cmd := range stateChangingCommands {
		t.Run("state-changing/"+cmd, func(t *testing.T) {
			if got := commandTimeout([]string{cmd, "-y", "org.example.App"}); got != mutationTimeout {
				t.Errorf("commandTimeout(%q) = %v, want %v", cmd, got, mutationTimeout)
			}
		})
	}

	readCases := []struct {
		name string
		args []string
	}{
		{name: "read/list", args: []string{"list", "--user", "--app"}},
		{name: "read/remote-ls", args: []string{"remote-ls", "--updates", "--app"}},
		{name: "read/info", args: []string{"info", "--show-metadata", "org.example.App"}},
		{name: "empty args", args: nil},
	}

	for _, tc := range readCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := commandTimeout(tc.args); got != readTimeout {
				t.Errorf("commandTimeout(%v) = %v, want %v", tc.args, got, readTimeout)
			}
		})
	}
}

func TestTimeoutConstants(t *testing.T) {
	if readTimeout != 30*time.Second {
		t.Errorf("readTimeout = %v, want 30s", readTimeout)
	}
	if mutationTimeout != 30*time.Minute {
		t.Errorf("mutationTimeout = %v, want 30m", mutationTimeout)
	}
}

func TestParseApplicationListPreservesEmptyCells(t *testing.T) {
	app := func(name, id, version, branch, origin, ref string) Application {
		return Application{Name: name, ApplicationID: id, Version: version, Branch: branch, Origin: origin, Ref: ref, Installation: "system"}
	}
	const ref = "app/org.example.App/x86_64/stable"
	tests := []struct {
		name   string
		output string
		want   []Application
	}{
		{"leading empty name, only row", "\torg.example.App\t1.2\tstable\tflathub\t" + ref,
			[]Application{app("", "org.example.App", "1.2", "stable", "flathub", ref)}},
		{"leading empty name, later row", "Other\torg.other.App\t3\tstable\tflathub\t" + ref + "\n\torg.example.App\t1.2\tstable\tflathub\t" + ref + "\n",
			[]Application{
				app("Other", "org.other.App", "3", "stable", "flathub", ref),
				app("", "org.example.App", "1.2", "stable", "flathub", ref),
			}},
		{"empty name and empty version", "\torg.example.App\t\tstable\tflathub\t" + ref,
			[]Application{app("", "org.example.App", "", "stable", "flathub", ref)}},
		{"empty last field with multiword name", "My Great App\torg.example.App\t1.2\tstable\tflathub\t",
			[]Application{app("My Great App", "org.example.App", "1.2", "stable", "flathub", "")}},
		{"missing optional cells stay positional", "\torg.example.App\t\tstable",
			[]Application{app("", "org.example.App", "", "stable", "", "")}},
		{"absent id is skipped, never shifted", "\t\t1.2\tstable\tflathub\t" + ref + "\nName\t\t1.2\tstable\tflathub\t" + ref + "\n", nil},
		{"CRLF", "\torg.example.App\t1.2\tstable\tflathub\t" + ref + "\r\n\r\nB\torg.b.B\t2\tstable\tflathub\t\r\n",
			[]Application{
				app("", "org.example.App", "1.2", "stable", "flathub", ref),
				app("B", "org.b.B", "2", "stable", "flathub", ""),
			}},
		{"non-tab fallback", "GIMP org.gimp.GIMP 2.10 stable flathub " + ref,
			[]Application{app("GIMP", "org.gimp.GIMP", "2.10", "stable", "flathub", ref)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseApplicationList(tt.output, "--system")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseUpdateRowsPreservesEmptyCells(t *testing.T) {
	up := func(name, id, version, branch, origin string) UpdateInfo {
		return UpdateInfo{Name: name, ApplicationID: id, NewVersion: version, Branch: branch, Origin: origin, Installation: "system"}
	}
	const commit = "6a4d13a462af"
	tests := []struct {
		name   string
		output string
		want   []updateRow
	}{
		{"leading empty name, only row", "\torg.example.App\t1.2\tstable\tflathub\t" + commit,
			[]updateRow{{info: up("", "org.example.App", "1.2", "stable", "flathub"), commit: commit}}},
		{"leading empty name, later row", "Other\torg.other.App\t3\tstable\tflathub\tabc\n\torg.example.App\t1.2\tstable\tflathub\t" + commit + "\n",
			[]updateRow{
				{info: up("Other", "org.other.App", "3", "stable", "flathub"), commit: "abc"},
				{info: up("", "org.example.App", "1.2", "stable", "flathub"), commit: commit},
			}},
		{"empty name and empty version", "\torg.example.App\t\tstable\tflathub\t" + commit,
			[]updateRow{{info: up("", "org.example.App", "", "stable", "flathub"), commit: commit}}},
		{"empty last field with multiword name", "My Great App\torg.example.App\t1.2\tstable\tflathub\t",
			[]updateRow{{info: up("My Great App", "org.example.App", "1.2", "stable", "flathub")}}},
		{"missing commit cell stays positional", "\torg.example.App\t1.2\tstable\tflathub",
			[]updateRow{{info: up("", "org.example.App", "1.2", "stable", "flathub")}}},
		{"absent id is skipped, never shifted", "\t\t1.2\tstable\tflathub\t" + commit + "\n", nil},
		{"CRLF", "\torg.example.App\t1.2\tstable\tflathub\t" + commit + "\r\n\r\n",
			[]updateRow{{info: up("", "org.example.App", "1.2", "stable", "flathub"), commit: commit}}},
		{"non-tab fallback infers no commit", "GIMP org.gimp.GIMP 2.10 stable flathub " + commit,
			[]updateRow{{info: up("GIMP", "org.gimp.GIMP", "2.10", "stable", "flathub")}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseUpdateRows(tt.output, false)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// An OCI row with an empty name still reaches the Alt-id filter with its real
// application ID, so the installed image is dropped and the other row kept.
func TestListUpdatesFiltersOCIRowWithEmptyName(t *testing.T) {
	SetDryRun(false)
	logPath := fakeFlatpakScript(t, `case "$1" in
remotes) printf 'frostyard\tuser,oci\n' ;;
remote-ls) printf '\torg.frostyard.Frostnotes\t0.6.0\tstable\tfrostyard\t6a4d13a462af\n\torg.frostyard.Frostmail\t0.7.0\tstable\tfrostyard\ta28092da7134\n' ;;
info)
	case "$3" in
	org.frostyard.Frostnotes//stable) printf '      Alt-id: 6a4d13a462afe0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b\n' ;;
	*) printf '      Alt-id: ffff92da7134e0e62a656f36c24bbe63d777b573dde6710dadab9114c487398b\n' ;;
	esac ;;
esac`)

	updates, err := ListUpdates(true)
	if err != nil {
		t.Fatalf("ListUpdates error = %v", err)
	}
	want := []UpdateInfo{{
		ApplicationID: "org.frostyard.Frostmail", NewVersion: "0.7.0",
		Branch: "stable", Origin: "frostyard", Installation: "user",
	}}
	if !reflect.DeepEqual(updates, want) {
		t.Fatalf("ListUpdates = %#v, want %#v", updates, want)
	}
	wantCalls := []string{
		"remotes --user --columns=name,options",
		"remote-ls --updates --app --columns=name,application,version,branch,origin,commit --user frostyard",
		"info --user org.frostyard.Frostnotes//stable",
		"info --user org.frostyard.Frostmail//stable",
	}
	if got := loggedCalls(t, logPath); !reflect.DeepEqual(got, wantCalls) {
		t.Fatalf("ListUpdates ran %q, want %q", got, wantCalls)
	}
}

func TestFlatpakRemovalReportsActualSystemDenial(t *testing.T) {
	const denial = "Flatpak system operation Uninstall not allowed for user"
	capture := installAppendingFlatpak(t, `echo "error: `+denial+`" >&2; exit 1`)
	if err := Uninstall("org.example.App", "stable", false); !errors.Is(err, ErrAdministratorRequired) {
		t.Errorf("system uninstall = %v", err)
	}
	if err := Uninstall("org.example.App", "stable", true); errors.Is(err, ErrAdministratorRequired) || err == nil || !strings.Contains(err.Error(), denial) {
		t.Errorf("user uninstall = %v", err)
	}
	want := []string{"uninstall -y --system app/org.example.App//stable", "uninstall -y --user app/org.example.App//stable"}
	if got := capturedFlatpakArgs(t, capture); !slices.Equal(got, want) {
		t.Errorf("commands = %v, want %v", got, want)
	}
}

func TestFlatpakCleanupFinishesUserWorkAfterActualSystemDenial(t *testing.T) {
	for _, tc := range []struct {
		name, message, userBody, wantError string
		retry                              bool
	}{
		{name: "system denied", message: "Flatpak system operation Uninstall not allowed for user", userBody: "echo user-cleaned", retry: true},
		{name: "user cleanup failed", message: "Flatpak system operation Uninstall not allowed for user", userBody: "echo disk-error >&2; exit 1", wantError: "could not clean up your runtimes", retry: true},
		{name: "other failure", message: "cannot read repo", userBody: "exit 1", wantError: "cannot read repo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := installAppendingFlatpak(t, `
case "$*" in *--user*) `+tc.userBody+`; exit 0;; esac
printf 'error: %s\n' '`+tc.message+`' >&2
exit 1`)
			out, err := UninstallUnused()
			want := []string{"uninstall --unused -y"}
			if tc.retry {
				want = append(want, "uninstall --unused -y --user")
			}
			if got := capturedFlatpakArgs(t, capture); !slices.Equal(got, want) {
				t.Errorf("commands = %v, want %v", got, want)
			}
			if tc.wantError == "" {
				if !errors.Is(err, ErrAdministratorRequired) || out != "user-cleaned\n" {
					t.Errorf("cleanup = %q, %v", out, err)
				}
			} else if errors.Is(err, ErrAdministratorRequired) || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("cleanup error = %v, want %q", err, tc.wantError)
			}
		})
	}
}
