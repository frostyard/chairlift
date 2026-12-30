package installcheck

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// PolicyKit's polkitd is compiled with fixed actions/rules directories and
// does not consult PREFIX or XDG_DATA_DIRS (see the Makefile's PREFIX
// comment and docs/design/overview.md's "Privileged operations" section). ChairLift
// installs policies under actions and removes its obsolete passwordless rules
// from rules.d during source installs.
const (
	polkitActionsDir = "/usr/share/polkit-1/actions"
	polkitRulesDir   = "/usr/share/polkit-1/rules.d"
)

// runMakeInstallDryRun runs `make -n install DESTDIR=<destDir> [extraArgs...]`
// from the repo root and returns its combined output. `-n` is a dry run:
// make prints the recipe's shell command lines without executing them, so
// this never compiles anything, writes outside destDir, or requires root
// (confirmed by hand during planning and again here: the real `install`
// target's first two recipe lines are `go build` invocations that a dry run
// only prints).
func runMakeInstallDryRun(t *testing.T, destDir string, extraArgs ...string) string {
	t.Helper()

	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("GNU make not installed; skipping Makefile install-layout consistency check")
	}

	args := append([]string{"-n", "install", "DESTDIR=" + destDir}, extraArgs...)
	cmd := exec.Command("make", args...)
	cmd.Dir = RepoRoot()

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("make %s failed: %v\noutput:\n%s", strings.Join(args, " "), err, out.String())
	}
	return out.String()
}

func TestRunMakeInstallDryRunSkipsWithoutMake(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	returned := false
	t.Run("missing make", func(t *testing.T) {
		runMakeInstallDryRun(t, t.TempDir())
		returned = true
	})
	if returned {
		t.Fatal("runMakeInstallDryRun returned when make was unavailable")
	}
}

// assertInstallsPackageLayout checks that a `make -n install` dry-run's
// output places the bootc PolicyKit policy under DESTDIR + the fixed polkit-1
// actions directory. It also requires removal of the legacy passwordless rules
// and of the former updex helper with its policy and the retired sysupdate policy, the package-owned
// maintainer config under /usr/share, and rejection of the administrator-owned
// /etc path.
func assertInstallsPackageLayout(t *testing.T, output, destDir string) {
	t.Helper()

	for _, rel := range []string{
		"/usr/bin/chairlift-updex-helper",
		filepath.Join(polkitActionsDir, "org.frostyard.ChairLift.updex.policy"),
		filepath.Join(polkitActionsDir, "org.frostyard.ChairLift.sysupdate.policy"),
	} {
		legacy := filepath.Join(destDir, rel)
		if want := "rm -f " + legacy + "\n"; !strings.Contains(output, want) || strings.Count(output, legacy) != 1 {
			t.Errorf("make install does not only remove %q\noutput:\n%s", legacy, output)
		}
	}

	for _, rel := range []string{
		filepath.Join(polkitActionsDir, "org.frostyard.ChairLift.bootc.policy"),
	} {
		want := filepath.Join(destDir, rel)
		if !strings.Contains(output, want) {
			t.Errorf("make -n install output does not target required package path %q\noutput:\n%s", want, output)
		}
	}

	for _, name := range []string{
		"org.frostyard.ChairLift.updex.rules",
		"org.frostyard.ChairLift.bootc.rules",
	} {
		legacyRule := filepath.Join(destDir, polkitRulesDir, name)
		if want := "rm -f " + legacyRule; !strings.Contains(output, want) {
			t.Errorf("make install does not remove legacy passwordless rule %q\nwant substring: %q\noutput:\n%s", legacyRule, want, output)
		}
		if unwanted := "install -Dm644 data/" + name; strings.Contains(output, unwanted) {
			t.Errorf("make install still installs passwordless rule %q\nunwanted substring: %q\noutput:\n%s", name, unwanted, output)
		}
	}

	maintainerConfig := filepath.Join(destDir, "/usr/share/chairlift/config.yml")
	if want := "config.yml " + maintainerConfig; !strings.Contains(output, want) {
		t.Errorf("make -n install output does not install config.yml at %q\nwant substring: %q\noutput:\n%s", maintainerConfig, want, output)
	}

	adminConfig := filepath.Join(destDir, "/etc/chairlift/config.yml")
	if strings.Contains(output, adminConfig) {
		t.Errorf("make install must not overwrite administrator config %q\noutput:\n%s", adminConfig, output)
	}
}

// TestMakefileInstallUsesUsrPrefix is a real, gated consistency check
// of the Makefile's install recipe: it fails if the Makefile's PREFIX default
// (or an explicit PREFIX=/usr) stops deriving the policy destinations from
// /usr.
func TestMakefileInstallUsesUsrPrefix(t *testing.T) {
	t.Run("default PREFIX", func(t *testing.T) {
		destDir := t.TempDir()
		out := runMakeInstallDryRun(t, destDir)
		assertInstallsPackageLayout(t, out, destDir)
	})

	t.Run("explicit PREFIX=/usr", func(t *testing.T) {
		destDir := t.TempDir()
		out := runMakeInstallDryRun(t, destDir, "PREFIX=/usr")
		assertInstallsPackageLayout(t, out, destDir)
	})
}

func TestMakeCIGatesWindowTests(t *testing.T) {
	makePath, err := exec.LookPath("make")
	if err != nil {
		t.Skip("GNU make not installed; skipping CI window-gate check")
	}

	const gtk = "\tlibgtk-4.so.1 (libc6) => /lib/libgtk-4.so.1\n"
	const pango = "\tlibpangocairo-1.0.so.0 (libc6) => /lib/libpangocairo-1.0.so.0\n"
	tools := []string{"dbus-run-session", "dbus-daemon", "xvfb-run", "Xvfb", "xauth", "xwininfo"}
	type scenario struct {
		name      string
		inActions string
		missing   string
		libs      string
		failE2E   bool
		wantSkip  string
	}
	cases := []scenario{
		{name: "local run", libs: gtk + pango},
		{name: "false is not actions", inActions: "false", libs: gtk + pango},
		{
			name: "missing gtk runtime", libs: pango,
			wantSkip: "missing libgtk-4.so.1 (required by make e2e)",
		},
		{
			name: "missing pango runtime", libs: gtk,
			wantSkip: "missing libpangocairo-1.0.so.0 (required by make e2e)",
		},
		{
			name: "workflow runs e2e", inActions: "true", libs: gtk + pango,
			wantSkip: "the GitHub Actions workflow runs make e2e separately",
		},
		{name: "e2e failure", libs: gtk + pango, failE2E: true},
	}
	for _, tool := range tools {
		cases = append(cases, scenario{
			name: "missing " + tool, missing: tool, libs: gtk + pango,
			wantSkip: "missing " + tool + " (required by make e2e)",
		})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			writeTool := func(name, script string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
					t.Fatalf("write %s stub: %v", name, err)
				}
			}
			writeTool("sed", "exit 0")
			writeTool("cut", "exit 0")
			for _, name := range tools {
				if name != tc.missing {
					writeTool(name, "exit 0")
				}
			}
			writeTool("ldconfig", "printf '%s' '"+tc.libs+"'")
			result := "exit 0"
			if tc.failE2E {
				result = "exit 1"
			}
			writeTool("submake", "case \"$*\" in *' e2e') echo 'called make e2e'; "+result+";; esac")

			// Use the real ci recipe, replacing unrelated gates and the E2E
			// suite itself so ordinary test hosts need no display runtime.
			cmd := exec.Command(makePath,
				"--no-print-directory",
				"-o", "verify",
				"ci",
				"GOCMD=:",
				"MAKE="+filepath.Join(bin, "submake"),
			)
			cmd.Dir = RepoRoot()
			cmd.Env = append(os.Environ(), "PATH="+bin, "GITHUB_ACTIONS="+tc.inActions,
				"MAKEFLAGS=", "MFLAGS=", "GNUMAKEFLAGS=", "MAKEFILES=")
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.failE2E {
				t.Fatalf("make ci: %v\n%s", err, out)
			}
			output := string(out)
			if called := strings.Contains(output, "\ncalled make e2e\n"); called != (tc.wantSkip == "") {
				t.Errorf("make e2e called = %t, want %t\n%s", called, tc.wantSkip == "", output)
			}
			var skips []string
			for line := range strings.SplitSeq(output, "\n") {
				if reason, ok := strings.CutPrefix(line, "==> E2E skipped: "); ok {
					skips = append(skips, reason)
				}
			}
			var wantSkips []string
			if tc.wantSkip != "" {
				wantSkips = []string{tc.wantSkip}
			}
			if !slices.Equal(skips, wantSkips) {
				t.Errorf("skip reasons = %q, want %q\n%s", skips, wantSkips, output)
			}
			if passed := strings.Contains(output, "==> CI mirror passed\n"); passed == tc.failE2E {
				t.Errorf("unexpected final CI status\n%s", output)
			}
		})
	}
}
