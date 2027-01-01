# MyGo behavior baseline

Behavior and test evidence for the shipped MyGo application.
Rationale: [ADR-0017](../adr/0017-mygo-command-center-window.md).
Contracts: [ADR-0008](../adr/0008-e2e-readiness-is-a-log-marker-contract.md)
(the readiness log markers) and
[ADR-0014](../adr/0014-first-run-mode.md) (the markers and the gate).

It is a baseline, not a claim about a desktop: every row below comes from the
checked-in Go source and the Go fixtures that run headless or under Xvfb. No
row is a GNOME, KDE, Wayland, real-GPU or Orca pass. [Issue
#289](https://github.com/frostyard/chairlift/issues/289) holds the MyGo desktop
evidence and its limits; see
[What #289 covers](#what-289-covers-and-what-stays-open).

## Overview

ChairLift is two windows over one Go core, serving org priority 5:

```
cmd/chairlift ──► internal/app ──► internal/window/main.go      command center
                               └─► internal/window/firstrun*.go  first-run wizard
                                   internal/views, navigation, config, firstrun
cmd/chairlift-first-run ────────► internal/firstrun.Gate ──► exec /usr/bin/chairlift --first-run
```

## Design

### The two windows and their application IDs

| Window | Launch | App ID (Wayland) / `WM_CLASS` instance (X11) | Window |
| --- | --- | --- | --- |
| Command center | `chairlift`, or `chairlift-wrapper` from the desktop entry | `org.frostyard.ChairLift` | 1360×880, minimum 1040×640 |
| First-run wizard | `chairlift --first-run`, started by the gate | `org.frostyard.ChairLift.FirstRun` | 760×680, minimum 640×560 |

`internal/launchmode/options.go` defines both IDs and selects one in
`Options.ID()` based on `--first-run`. It also parses the launcher switches
`--check-updates` and `--features`, which `Main.ApplyLaunch` applies to the
main window: Check for updates opens Updates and runs its own Check now, and
Features opens Features; a hidden page leaves the usual window with no error
and closes nothing. When the action's page is visible, a dialog waiting for a
decision (a confirmation or the Problems page's Report dialog) is left as it
is, and the command palette, Help, Keyboard shortcuts and About close first; a
switch that arrives before the window exists waits in `app.launchHandoff`
until it opens.
`cmd/chairlift/main.go` passes `os.Args[1:]` to `app.ParseArgs`, which
delegates to `launchmode.ParseArgs`.
`app.Run` gives `frostui.SetAppID` the mode's ID and display name and calls
`mygo.App.SetName(o.ID())` before opening either window. Live runs request
MyGo's single-instance lock; rehearsals open separately without taking it.
On Linux, `frostui.SetAppID` sets GLib's program name and
its separate display name. GTK derives the Wayland app ID and X11 `WM_CLASS`
from the program name. The Xvfb E2E tests check the mode's title (Snow Manager
or Welcome) and `WM_CLASS` instance on the same viewable window.

### The command-center pages and their visibility

`internal/navigation/navigation.go` is the only inventory; the window, the
palette and the shortcuts dialog all read it. A page shows when any of its
configuration groups is enabled. The Overview always shows, and What's new
shows with readable running-image notes. Shortcuts are assigned over the **visible** pages, so
`Alt+1`…`Alt+N` are compacted and change when a page disappears.

| Page | Config page key | Groups whose `enabled` shows it | Notes |
| --- | --- | --- | --- |
| Overview | `system_page` | `system_info_group`, `bootc_status_group`, `health_group` | Always shows; `system_page` configures its cards |
| Updates | `updates_page` | `bootc_updates_group`, `firmware_updates_group`, `flatpak_updates_group`, `brew_updates_group`, `brew_trust_group` | |
| What's new | — | — | Read-only; the running Snow or Snowfield notes file controls visibility. Waiting notes and package history are optional. |
| Apps | `applications_page` | `applications_installed_group`, `flatpak_user_group`, `flatpak_system_group`, `brew_group`, `brew_search_group`, `brew_bundles_group` | The Not installed tab is not a group of its own: core offers need the system Flatpak group and the image's manifest, starter offers need `first_run_apps_group` and both Flatpak groups. It does not show the page by itself. |
| Features | `features_page` | `features_group` | |
| Problems | `problems_page` | `problems_system_group`, `problems_apps_group`, `problems_reporting_group` | See [specs/problems-page.md](../specs/problems-page.md) |
| Maintenance | `maintenance_page` | `maintenance_cleanup_group`, `maintenance_brew_group`, `maintenance_flatpak_group` | `maintenance_optimization_group` is deprecated: schema-only, renders nothing, keeps no page visible |

Defaults are `internal/config/defaultConfig()`: every configurable group is
enabled except `maintenance_cleanup_group`. Help is not a page: `help_page` /
`help_resources_group` configures the F1/menu dialog, which is always
reachable. `first_run_page` is a non-navigation page: the wizard reads it, the
rail never lists it.

A configuration error is fail-closed (ADR-0003): `disabledConfig()` turns every
group of every page off, so only Overview and, if supported by the image,
What's new remain.

### The first-run wizard: ordered steps and branches

`internal/firstrun/flow.go` owns the order and every branch; the window only
draws what it decides.

| Order | Step | Shows when | Back / Next |
| --- | --- | --- | --- |
| 1 | Welcome | always | Next (Start) yes, Back no |
| 2 | Connectivity | always | Next waits for the check result; Back yes |
| 3 | Style | always | Back yes; the scheme writer is serial, latest choice wins |
| 4 | Reporting | `problems_reporting_group` enabled, the system problem file exists as a regular file (`firstrun.ReportingAvailable`), **and** the per-user consent path resolves (`reportingStepAvailable`) | Back/Next yes |
| 5 | Apps | the app list loaded, `first_run_apps_group` enabled, **and** the connectivity check said online | Back yes; Install when apps are selected, Next otherwise; offline omits the step |
| 6 | Progress | always | Back is refused before and after completion; Next only after every action, the scheme drain and the marker decision ended |
| 7 | Done | always | Next no, Back no; Exit quits |

Connectivity starts a fresh check on every entry. It is status only, not a
gate: `firstrun.Connectivity` is checking, online or offline, and an offline
user can finish. Each step draws its own controls
(`internal/window/firstrun_view.go`, `firstrun_reporting.go`): Start and, with
GNOME Settings available, Accessibility on Welcome; offline Check Again
(which stays visible and busy during retry) and, only with GNOME Settings,
Wi-Fi Settings; two scheme tiles on Style; a consent switch and the
privacy link on Reporting; category and app switches on Apps; the action rows
on Progress; Exit and a collapsible error log, focus on Exit, on Done. Outside
Welcome and Done the footer draws Next (Install on Apps when any are selected),
disabled until `Flow.CanNext` allows it, with Back beside it only while
`Flow.CanBack` allows it; no Cancel. The Apps footer counts only the apps that
will be installed and updates as category and app switches change. A suggestion
found in the user or system Flatpak inventory is marked **Already installed**,
has no app switch and contributes no install action. If neither Thunderbird
ID is found and either inventory read fails or is skipped in dry run, Welcome
hides that offer. Successful empty inventories still offer it. Categories
emptied by the filter are omitted before computing switch defaults, and Apps
is skipped if no rows remain.

Progress fixes its order on one worker goroutine (ADR-0014 decision 4). Only
the Flatpak actions depend on the selection: `PlanActions` plans the Flathub
remote add (`flatpak remote-add --user --if-not-exists flathub …`) and one
`flatpak install -y --user --app flathub <id>` per selected app, and nothing when none is
selected. The scheme drain and completion run regardless, so Done shows only
after the marker decision.

#### Markers and dry-run gating

`internal/firstrun/markers.go` and `completion.go` own the contract:

| Path | Role |
| --- | --- |
| `${XDG_CONFIG_HOME:-$HOME/.config}/chairlift/first-run.done` | ChairLift's marker; `MarkDone` creates `chairlift/` (0700) and writes it empty (0644) |
| `${XDG_CONFIG_HOME:-$HOME/.config}/snow-first-setup.done` | First Setup's marker: always **read**, and still **written** while `writeLegacyMarker` is true for the rollback window |
| `${XDG_CONFIG_HOME:-$HOME/.config}/autostart/org.frostyard.FirstSetup.autostart.desktop` | Legacy per-user autostart copy; `MarkDone` removes it |

`IsDone` is true when either marker exists; that is the gate's whole decision
and the wizard's `GateStateAt`. `DecideCompletion` is the single decision
struct: a live run writes the markers and logs `first-run: markers written:
<paths>`, a dry run writes nothing and logs `[DRY-RUN] would write first-run
markers: <paths>`. Under `--dry-run` the run also writes no gsettings scheme and
the Flatpak wrapper skips `remote-add` and `install`. A completion that cannot
be recorded (unknown config home, `MarkDone` error) shows the warning icon and
an error-log entry, and the Done text follows the real gate state rather than
promising another run.

`cmd/chairlift-first-run` is the pure-Go gate: an unknown argument exits 2,
`--help` 0, UID 0 0 (the markers are per-user), an unknown config home 1,
`--mark-done` writes the markers (or previews them with `--dry-run`) and exits
0/1, an existing marker 0, else it execs the fixed `/usr/bin/chairlift
--first-run [--dry-run]` and logs one `first-run: …` line per skip to stderr.

### Default close outcomes

The close guard is one rule per window, so the close button, `Ctrl+Q`/app quit
and SIGINT/SIGTERM (which MyGo routes through the same window close) all obey
it.

Command center (`internal/window/main.go` `Main.CanClose`, wired in
`internal/app/app.go` `attachMain`):

| State | Close | What the user sees |
| --- | --- | --- |
| Idle (no job) | allowed | — |
| Queued job(s) only, nothing running | allowed | — |
| A stoppable job (today only an unprivileged maintenance script) running | allowed; the guard itself does not call `CancelAll` | — |
| A job with `Unstoppable: true` running | **vetoed**; no deadline for pkexec, firmware and updex, the backends' 30-minute timeout for Homebrew and Flatpak package actions | one info toast: `Snow Manager cannot close yet: <job title> must finish first.` (toast ID `close-refused`, replaced not stacked) |

The veto is not cancellation: `attachMain` answers the close event and moves no
queue state, so a permitted close and an explicit Stop (`CancelAll`, which drops
queued jobs and lets an unstoppable one finish) are separate decisions.

Only the *running* job decides: the frostui queue's `Current()` is read, so an
unstoppable job still waiting in the queue does not veto a close
(`TestCloseAllowedWithoutARunningUnstoppableJob`). `Unstoppable` marks work a
cancel cannot stop: bootc staging, firmware, updex changes,
`sudo: true` maintenance scripts, the automatic app update setting, and
mutations through the Homebrew and Flatpak package backends (install, uninstall, upgrade, update, pin, unpin, trust, bundle install,
Brewfile export, metadata update, and the Maintenance page's Homebrew and
Flatpak cleanups). Only an unprivileged maintenance script stays stoppable.

The Homebrew and Flatpak backends run from their own context, so Stop cannot
cancel a running change. Their jobs are `Unstoppable`: the window stays open,
Stop drops only the jobs queued after them, and their running result still
applies (`internal/views/unstoppable_jobs_test.go`). Unlike the pkexec and
firmware jobs, they keep the backends' 30-minute mutation timeout.

First-run wizard (`internal/firstrun/flow.go` `Flow.CanClose`, wired in
`internal/app/app.go` `openFirstRun`):

| State | Close | Effect |
| --- | --- | --- |
| Before Progress (Welcome…Apps) | allowed | no marker is written, so the gate runs the first run again at the next login |
| During Progress, until the actions, the scheme drain and the marker decision ended | **vetoed** | all three finish before the window may close |
| Progress ended, Done shown | allowed | the completion decision is made |
| Completion failed | allowed | Done shows the warning and error log; the next login follows `GateStateAt` |

Only when the relevant markers are absent does an early close keep the first
run eligible for the next login. If a marker already exists — including one a
partly failed completion wrote — the gate skips the next login, and a dry run
never writes a marker, so it never changes that eligibility.

### Packages, desktop entries and the privilege boundary

Two mutually exclusive nFPM shapes come from one GoReleaser run
(`.goreleaser.yaml`; [ADR-0006](../adr/0006-split-system-integration-package-with-mutual-conflicts.md)):

| Shape | Build ids | Contents beyond binaries | Declares |
| --- | --- | --- | --- |
| `frostyard-chairlift` (self-contained) | `chairlift`, `chairlift-first-run` | both desktop entries, both icons, `/usr/share/chairlift/config.yml`, the bootc policy | `conflicts: frostyard-chairlift-system-integration` |
| `frostyard-chairlift-system-integration` (GUI-less companion for a cask-style user install) | none (`meta: true`) | `/usr/share/chairlift/config.yml` and the bootc policy; no GUI, no desktop assets | `conflicts: frostyard-chairlift` |

Both ship only as `.deb` packages and depend on `pkexec`. Only the
`frostyard-chairlift` deb declares the UI libraries: `libgtk-4-1 (>= 4.14)`
and `libpangocairo-1.0-0`. Users of the Homebrew cask need GTK 4 (4.14 or
later) and Pango with cairo on the host.

Fixed installed paths (`Makefile` `install`, `.goreleaser.yaml` contents):

| Path | Owner |
| --- | --- |
| `/usr/bin/chairlift`, `/usr/bin/chairlift-wrapper` | GUI package |
| `/usr/bin/chairlift-first-run` | GUI package only, never the companion |
| `/usr/share/applications/org.frostyard.ChairLift.desktop` | GUI package |
| `/usr/share/applications/org.frostyard.ChairLift.FirstRun.desktop` | GUI package |
| `/usr/share/chairlift/config.yml` | both; the administrator-owned `/etc/chairlift/config.yml` is never installed or overwritten |
| `/usr/share/icons/hicolor/{scalable,symbolic}/apps/org.frostyard.ChairLift*.svg` | GUI package |
| `/usr/share/polkit-1/actions/org.frostyard.ChairLift.bootc.policy` | both |

`PREFIX=/usr` is the only supported prefix (ADR-0002): polkitd reads actions
only from `/usr/share/polkit-1/actions`.

Desktop entries and autostart. The GUI package has two desktop entries.
`org.frostyard.ChairLift.desktop` launches `chairlift-wrapper` and offers
two right-click actions: **Check for updates** (`chairlift-wrapper
--check-updates`) and **Features** (`chairlift-wrapper --features`).
`org.frostyard.ChairLift.FirstRun.desktop` names `chairlift-first-run` as its
command and has `NoDisplay=true`, `Name=Welcome` and `Icon=computer`. The main
entry keeps `Name=Snow Manager` and `Icon=org.frostyard.ChairLift`. Each sets
`StartupWMClass` to its own app ID.
Neither package installs an autostart entry. `make e2e`'s staged install fails
on any `autostart` path. The image owns the trigger: snosi ships
`/etc/xdg/autostart/org.frostyard.ChairLift.FirstRun.desktop` with
`Exec=/usr/bin/chairlift-first-run` (ADR-0014 decision 6), so nothing starts on
its own on another distribution.

PolicyKit boundaries. ChairLift's own staging action runs through `pkexec`
at the fixed path below (ADR-0001). Changing and updating updex features has no
action here: both call updex's own service (ADR-0020, ADR-0021):

| Action | `exec.path` | Origin |
| --- | --- | --- |
| `org.frostyard.ChairLift.bootc.stage` | `/usr/libexec/bootc-update-stage` | image script, not shipped here |

The command center can also run a configured `sudo: true` maintenance
script through `pkexec` under its default policy, not ChairLift's
fixed-path policy.

Firmware installs and system Flatpak changes do not go through `pkexec`.
The unprivileged `fwupdmgr update --no-reboot-check` uses fwupd's own
PolicyKit actions (ADR-0012). System Flatpak installs, updates and uninstalls
use Flatpak's own PolicyKit authorization, including core app installs in the
Apps page and any system removals during unused-runtime cleanup. A desktop
session needs a running PolicyKit authentication agent for prompts. The
first-run wizard uses no `pkexec` or `sudo`; its Flatpak actions are per-user.

### What #289 covers and what stays open

The issue is a release checklist for the first MyGo release; its comments hold
the only desktop evidence so far.

Covered there (comment of 2026-11-17, source `origin/main` at `0281dc3`, built
with `make build`'s release flags, Go 1.27.4 linux/amd64, MyGo v0.9.1, frostui
v0.8.1):

- A Snow Linux 13 VM with a virtio GPU, Xvfb (X.Org 21.1.16, no window
  manager, Mesa llvmpipe), private D-Bus session, fresh per-run homes, and the
  installed `frostyard-chairlift` 0.17.1 config.
- Seven runs: X11 default, `MYGO_GPU=1`, no GLX (`-extension GLX`), no GLX
  forced, `GDK_GL=disable`, `GDK_GL=disable` forced, and one `--first-run
  --dry-run` with no GLX. The six command-center runs each drew a non-blank
  frame (6744–7176 distinct colors) and the window carried
  `WM_CLASS ("org.frostyard.ChairLift" "Org.frostyard.ChairLift")` at
  1360×880. The first-run run drew the Welcome step (1687 colors) but did
  **not** read its `WM_CLASS` and did **not** check the process after the
  frame.
- Scope taken by that comment: start and first frame only. It navigated no
  page, opened no dialog, ran no job, used no window manager, never used a real
  GPU, and ran on Xvfb/llvmpipe only. `make e2e` passed on that host
  (8 tests). Orca, KDE and Wayland were explicitly out of scope.

Outstanding on #289 and still open:

- The Orca pass over Overview, Updates and a confirmation dialog.
- A KDE Plasma (Sundog) start.
- The runtime dependency check for the shipped images raised in the issue's
  cross-owner note. For current builds, verify GTK 4 (4.14 or later) and
  Pango with cairo rather than using the issue's older library list.
- The host-library note (M9) and the release-note edits for `v0.16.0` or the
  next release. The issue still tracks both: as its 2026-11-17 report says,
  the drafts exist and no checklist box was ticked at that time. The
  host-library note now applies to the Homebrew cask.
- Real-GPU GL, a real window manager, and a Wayland session.

None of the checks on this page replace those: a passing E2E run is Xvfb with
no window manager and no screen reader.

### Recording a new desktop run

For each desktop observation, record the checked-out commit, package or source
build, architecture, compositor and session, the renderer actually used (from
the application's log line, not the intended one), the action, the result and
the evidence (log excerpt, frame, `xwininfo`, screenshot). Fixture and Xvfb runs
say so; they never count as a live desktop or Orca pass.

## Operational notes

Run these commands from the repository root. The window tests need GTK 4
(4.14 or later), Pango with cairo, `dbus-run-session`, `xvfb-run` and
`xwininfo` (x11-utils); `make e2e` installs nothing and needs no privileges.

| Command | What it proves |
| --- | --- |
| `make build` | Builds `build/chairlift` and `build/chairlift-first-run` pure-Go, with the production MyGo flags |
| `CHAIRLIFT_E2E_BUILD_DIR="$PWD/build" go test -v -count=1 ./test/e2e -run '^TestApplicationStartsInDryRun$'` | Dry-run startup of the command center: the four readiness markers, one second of stability, and a viewable window titled Snow Manager whose `WM_CLASS` instance is `org.frostyard.ChairLift`; the pass line names every window instance it read |
| `CHAIRLIFT_E2E_BUILD_DIR="$PWD/build" go test -v -count=1 ./test/e2e -run '^TestFirstRunStartsInDryRun$'` | First-run dry-run **Welcome-only startup**: `first-run: window presented`, a viewable window titled Welcome whose `WM_CLASS` instance is `org.frostyard.ChairLift.FirstRun`, and — at that moment, before Progress — no marker file and no marker directory under either the given config home or `$HOME/.config`; the pass lines say `startup` and name the instance and both untouched locations. It stops at Welcome, so it does not exercise the completion marker gate |
| `go test -v -count=1 ./internal/window -run '^TestFirstRunDryRunWritesNoMarkers$'` | **The completion marker gate**: the fixture walks to Done in dry-run; it writes no marker, creates no config home, logs `[DRY-RUN] would write first-run markers: …`, and its pass line names the absent config home |
| `CHAIRLIFT_E2E_BUILD_DIR="$PWD/build" go test -v -count=1 ./test/e2e -run '^TestFirstRunGateMarkersSkipTheFirstRun$/^mark-done_dry_run_writes_nothing$'` | **The standalone gate binary's dry-run marker guard**: `chairlift-first-run --mark-done --dry-run` against a temporary home (as `nobody` when the test runs as root) exits 0, logs `[DRY-RUN] would write first-run markers: …`, and leaves neither marker behind; it needs `make build`'s `build/chairlift-first-run` |
| `go test -v -count=1 ./internal/views -run '^TestMaintenanceAsksBeforeRunning$'` | A cancelled confirmation with the fake backend: Cancel leaves no dialog, queues no job and dispatches no backend command; the pass line prints `jobs busy = false, backend commands ran = 0` |

`-count=1` is required: the default test cache would report a cached startup
result instead of starting the windows.

Both windows run under a private D-Bus session and a private Xvfb display.
The shared launcher forces `GDK_BACKEND=x11` after `xvfb-run` sets `DISPLAY`
and `XAUTHORITY`, even for direct test invocations. The main-window smoke test
supplies `GDK_BACKEND=wayland` and a nonexistent Wayland socket before the
launcher to verify the override without reaching a real desktop if it fails.
`XDG_RUNTIME_DIR` passes through in both smoke tests, and config follows the
application's search: `/etc/chairlift`,
then `/usr/share/chairlift`, then the relative `config.yml` beside the
executable and then in the working directory (the repository root here), as
`internal/config/paths.go` resolves a relative candidate.
Here neither system path nor the executable directory had a config file, so both
startup runs used the checked-in config.yml in their working directory.

Reading the evidence:

- The two app IDs and the untouched marker paths come from a **Welcome-only
  startup** stopped before Progress: they prove the windows open with the right
  IDs and that startup alone writes nothing, and nothing about completion.
- The completion marker gate is `TestFirstRunDryRunWritesNoMarkers` in
  `internal/window`, which walks to Done; its pass line names the absent config
  home. An additional guard is `TestFirstRunGateMarkersSkipTheFirstRun` in
  `test/e2e`: its subtest `mark-done dry run writes nothing` runs the built
  `chairlift-first-run --mark-done --dry-run` against a temporary home,
  requires exit 0 and the `[DRY-RUN] would write first-run markers:` log line
  first, and only then fails when either marker appears there. In a
  scratch-only run that deliberately made `DecideCompletion` ignore `dryRun`
  (`internal/firstrun/completion.go`), that subtest first failed on the
  missing `[DRY-RUN] would write first-run markers:` line — the program
  logged `first-run: markers written:` instead — and the marker-absence
  checks follow that log check, so they did not cause that first failure. The
  same mutation leaves the startup E2Es green but fails that completion
  fixture and, in `internal/firstrun`, `TestDecideCompletion`,
  `TestCompleteDryRunWritesNothing`, `TestCompleteAtReportsMissingConfigHome`
  and `TestGate`: those unit guards and the fixtures prove the gate. The
  three are distinct: the Welcome-only startup stops before Progress and
  never reaches the gate, the `internal/window` fixture drives the in-process
  wizard to Done, and the `test/e2e` subtest runs the standalone gate binary.
- The cancelled confirmation is a **fixture** result from
  `internal/views/maintenance_test.go` with its fake backend, not a click in a
  live window: it proves no queue entry and no dispatch, not pixels or focus. A
  skipped E2E (`CHAIRLIFT_E2E_BUILD_DIR` unset) is not a pass.

#### Recorded fixture run

Behavior baseline: commit `d552f77335316b5334d00138900b2806b174f323`; the replay
ran on the documentation commit's tree, which changes no production code.

| Field | Value |
| --- | --- |
| Commit | `d552f77` behavior, replayed from the documentation commit |
| Build | source build, `make build` (production MyGo flags, `CGO_ENABLED=0`) |
| Architecture | linux/amd64 |
| Compositor / session | none: private Xvfb display and private D-Bus session inside the test, no window manager, no Wayland |
| Renderer | **not observed** — the E2E prints only its readiness and Problems markers and does not capture the drawing-path line, so no renderer is claimed and none is inferred from the host's Mesa packages |
| Config | neither `/etc/chairlift/config.yml` nor `/usr/share/chairlift/config.yml` existed, so the runs loaded the checked-in repository `config.yml` |
| Actions | command-center `--dry-run` startup (E2E); first-run `--first-run --dry-run` **Welcome-only** startup (E2E); first-run dry-run **completion** fixture (`internal/window`); cancelled-confirmation fixture (`internal/views`) |
| Result | the command center and the wizard each presented with their own `WM_CLASS`; the Welcome-only startup left no marker file or directory; the completion fixture wrote no marker and created no config home; cancel queued no job and ran no backend command |
| Evidence | the verbatim focused E2E and unit-test output of the replay, kept with the ticket's working files |

## References

- Rationale: [ADR-0006](../adr/0006-split-system-integration-package-with-mutual-conflicts.md),
  [ADR-0008](../adr/0008-e2e-readiness-is-a-log-marker-contract.md),
  [ADR-0014](../adr/0014-first-run-mode.md),
  [ADR-0017](../adr/0017-mygo-command-center-window.md)
- Contracts: [specs/problems-page.md](../specs/problems-page.md),
  [ADR-0001](../adr/0001-fixed-path-pkexec-privilege-boundary.md) and
  [ADR-0002](../adr/0002-usr-prefix-is-the-only-supported-install-prefix.md)
- Current architecture: [overview.md](overview.md),
  [package-managers.md](package-managers.md), [frostui.md](frostui.md)
- Desktop evidence: [issue #289](https://github.com/frostyard/chairlift/issues/289)
