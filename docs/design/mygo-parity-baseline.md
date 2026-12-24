# MyGo parity baseline

Living document. This is the behavior the Wails v3 port must preserve, captured
from the MyGo application at the base commit of
[P1-S1](../plans/0001-wails-port.md). Rationale:
[ADR-0017](../adr/0017-mygo-command-center-window.md),
[ADR-0019](../adr/0019-switch-both-chairlift-windows-to-wails-together.md).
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
cmd/chairlift-updex-helper ─────► privileged updex writes under PolicyKit
```

## Design

### The two windows and their application IDs

| Window | Launch | App ID (Wayland) / `WM_CLASS` instance (X11) | Window |
| --- | --- | --- | --- |
| Command center | `chairlift`, or `chairlift-wrapper` from the desktop entry | `org.frostyard.ChairLift` | 1360×880, minimum 1040×640 |
| First-run wizard | `chairlift --first-run`, started by the gate | `org.frostyard.ChairLift.FirstRun` | 760×680, minimum 640×560 |

Both IDs come from `internal/app/app.go` (`AppID`, `FirstRunAppID`, `Options.ID`).
`cmd/chairlift/main.go` passes `os.Args[1:]` to `app.ParseArgs`, which records
`--first-run`; `Options.ID()` then returns that mode's constant, and `App.Run`
calls `frostui.SetAppID(o.ID(), "ChairLift")` and `mygo.App.SetName(o.ID())`
before the single-instance lock and any window exists. `frostui.SetAppID` sets
the Wayland app ID and the GLib program name together, and GDK derives the X11
`WM_CLASS` from the program name — why the E2E test reads `WM_CLASS`.

### The six pages and their visibility

`internal/navigation/navigation.go` is the only inventory; the window, the
palette and the shortcuts dialog all read it. A page shows when any of its
configuration groups is enabled, except the Overview, which always shows so the
window always has a page. Shortcuts are assigned over the **visible** pages, so
`Alt+1`…`Alt+N` are compacted and change when a page disappears.

| Page | Config page key | Groups whose `enabled` shows it | Notes |
| --- | --- | --- | --- |
| Overview | `system_page` | `system_info_group`, `bootc_status_group`, `health_group` | Always shows; `system_page` configures its cards |
| Updates | `updates_page` | `bootc_updates_group`, `sysupdate_updates_group`, `firmware_updates_group`, `flatpak_updates_group`, `brew_updates_group`, `brew_trust_group` | |
| Apps | `applications_page` | `applications_installed_group`, `flatpak_user_group`, `flatpak_system_group`, `brew_group`, `brew_search_group`, `brew_bundles_group` | The Not installed tab is not a group of its own: core offers need the system Flatpak group and the image's manifest, starter offers need `first_run_apps_group` and both Flatpak groups. It does not show the page by itself. The Wails port must reproduce it ([plan P3-S4](../plans/0001-wails-port.md)) |
| Features | `features_page` | `features_group` | |
| Problems | `problems_page` | `problems_system_group`, `problems_apps_group`, `problems_reporting_group` | See [specs/problems-page.md](../specs/problems-page.md) |
| Maintenance | `maintenance_page` | `maintenance_cleanup_group`, `maintenance_brew_group`, `maintenance_flatpak_group` | `maintenance_optimization_group` is deprecated: schema-only, renders nothing, keeps no page visible |

Defaults are `internal/config/defaultConfig()`: every group of the six pages is
enabled except `maintenance_cleanup_group`. Help is not a page: `help_page` /
`help_resources_group` configures the F1/menu dialog, which is always
reachable. `first_run_page` is a non-navigation page: the wizard reads it, the
rail never lists it.

A configuration error is fail-closed (ADR-0003): `disabledConfig()` turns every
group of every page off, so the window keeps only the always-shown Overview,
and a persistent `Configuration error` toast stays until the file is fixed and
ChairLift restarts.

### The first-run wizard: ordered steps and branches

`internal/firstrun/flow.go` owns the order and every branch; the window only
draws what it decides.

| Order | Step | Shows when | Back / Next |
| --- | --- | --- | --- |
| 1 | Welcome | always | Next (Start) yes, Back no |
| 2 | Connectivity | always | Next waits for the check result; Back yes |
| 3 | Style | always | Back yes; the scheme writer is serial, latest choice wins |
| 4 | Reporting | `problems_reporting_group` enabled, the system problem file exists as a regular file (`firstrun.ReportingAvailable`), **and** the per-user consent path resolves (`reportingStepAvailable`) | Back/Next yes |
| 5 | Apps | the app list loaded, `first_run_apps_group` enabled, **and** the connectivity check said online | Back/Next yes; offline omits the step |
| 6 | Progress | always | Back is refused before and after completion; Next only after every action, the scheme drain and the marker decision ended |
| 7 | Done | always | Next no, Back no; Exit quits |

Connectivity is status only, not a gate: `firstrun.Connectivity` is checking,
online or offline, and an offline user can finish. Each step draws its own
controls (`internal/window/firstrun_view.go`, `firstrun_reporting.go`): Start
and, with GNOME Settings available, Accessibility on Welcome; no buttons while
Connectivity checks or is online, then offline Check Again and, only with GNOME
Settings, Wi-Fi Settings; two scheme tiles on Style; a consent switch and the
privacy link on Reporting; category and app switches on Apps; the action rows
on Progress; Exit and a collapsible error log, focus on Exit, on Done. Outside
Welcome and Done the footer always draws Next, disabled until `Flow.CanNext`
allows it, with Back beside it only while `Flow.CanBack` allows it; no Cancel.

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
| A job with `Unstoppable: true` running | **vetoed**; no deadline for pkexec, firmware and updex, the backends' 30-minute timeout for Homebrew and Flatpak | one info toast: `ChairLift cannot close yet: <job title> must finish first.` (toast ID `close-refused`, replaced not stacked) |

The veto is not cancellation: `attachMain` answers the close event and moves no
queue state, so a permitted close and an explicit Stop (`CancelAll`, which drops
queued jobs and lets an unstoppable one finish) are separate decisions.

Only the *running* job decides: the frostui queue's `Current()` is read, so an
unstoppable job still waiting in the queue does not veto a close
(`TestCloseAllowedWithoutARunningUnstoppableJob`). `Unstoppable` marks work a
cancel cannot stop: bootc/sysupdate staging, firmware, updex helper changes,
`sudo: true` maintenance scripts, and every Homebrew and Flatpak mutation
(install, uninstall, upgrade, update, pin, unpin, trust, bundle install,
Brewfile export, metadata update, and the Maintenance page's Homebrew and
Flatpak cleanups). Only an unprivileged maintenance script stays stoppable.

The Homebrew and Flatpak rows changed after this baseline was captured. At
the base commit those jobs were stoppable in name only: their backends run
the command from their own context, so Stop claimed to cancel a running
brew or flatpak change it could not reach, and the window could close over
it. They are now `Unstoppable`, so the window stays open and Stop drops only
the jobs queued after them; their running result still applies
(`internal/views/unstoppable_jobs_test.go`). Unlike the pkexec and firmware
jobs, they keep the backends' 30-minute mutation timeout. The port preserves
this behavior, not the base commit's.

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
| `frostyard-chairlift` (self-contained) | `chairlift`, `chairlift-updex-helper`, `chairlift-first-run` | desktop entry, both icons, `/usr/share/chairlift/config.yml`, all three policies | `conflicts: frostyard-chairlift-system-integration` |
| `frostyard-chairlift-system-integration` (GUI-less companion for a cask-style user install) | `chairlift-updex-helper` | `/usr/share/chairlift/config.yml` and exactly the three policies; no GUI, no desktop assets | `conflicts: frostyard-chairlift` |

Both ship `deb`, `rpm` and `apk`, and both depend on the system's pkexec
provider (`pkexec` for deb, `/usr/bin/pkexec` for rpm, `polkit` for apk). Only
the deb declares the UI libraries (`libgtk-3-0t64 | libgtk-3-0`,
`libpangocairo-1.0-0`, `libepoxy0`); a cask, rpm or apk user installs them on
the host.

Fixed installed paths (`Makefile` `install`, `.goreleaser.yaml` contents):

| Path | Owner |
| --- | --- |
| `/usr/bin/chairlift`, `/usr/bin/chairlift-wrapper` | GUI package |
| `/usr/bin/chairlift-first-run` | GUI package only, never the companion |
| `/usr/bin/chairlift-updex-helper` | both, the same privileged file |
| `/usr/share/applications/org.frostyard.ChairLift.desktop` | GUI package |
| `/usr/share/chairlift/config.yml` | both; the administrator-owned `/etc/chairlift/config.yml` is never installed or overwritten |
| `/usr/share/icons/hicolor/{scalable,symbolic}/apps/org.frostyard.ChairLift*.svg` | GUI package |
| `/usr/share/polkit-1/actions/org.frostyard.ChairLift.{bootc,updex,sysupdate}.policy` | both |

`PREFIX=/usr` is the only supported prefix (ADR-0002): polkitd reads actions
only from `/usr/share/polkit-1/actions`, and pkexec matches the helper's
absolute path.

Desktop entries and autostart. The packages carry exactly one desktop entry,
`data/org.frostyard.ChairLift.desktop`: `Exec=chairlift-wrapper`,
`Icon=org.frostyard.ChairLift`, `StartupWMClass=org.frostyard.ChairLift`. There
is no first-run `.desktop` file and no autostart entry in either package —
`make e2e`'s staged install fails on any `autostart` path. The image owns the
trigger: snosi ships
`/etc/xdg/autostart/org.frostyard.ChairLift.FirstRun.desktop` with
`Exec=/usr/bin/chairlift-first-run` (ADR-0014 decision 6), so nothing starts on
its own on another distribution.

PolicyKit boundaries. Every root mutation goes through pkexec at a fixed path
(ADR-0001), and the helper re-validates its full argv:

| Action | `exec.path` | `exec.argv1` | Who runs it |
| --- | --- | --- | --- |
| `org.frostyard.ChairLift.updex.enable-feature` | `/usr/bin/chairlift-updex-helper` | `enable-feature` | the GUI through pkexec |
| `org.frostyard.ChairLift.updex.disable-feature` | `/usr/bin/chairlift-updex-helper` | `disable-feature` | the GUI through pkexec |
| `org.frostyard.ChairLift.updex.update` | `/usr/bin/chairlift-updex-helper` | `update` | the GUI through pkexec |
| `org.frostyard.ChairLift.bootc.stage` | `/usr/libexec/bootc-update-stage` | — | image script, not shipped here |
| `org.frostyard.ChairLift.sysupdate.stage` | `/usr/libexec/snosi-sysupdate-stage` | — | image script, not shipped here |

Firmware installs ship no policy and no helper: they run the unprivileged
`fwupdmgr update --no-reboot-check` and fwupd's own PolicyKit actions authorize
the daemon (ADR-0012). The first run is user-level only: no pkexec, no sudo, no
PolicyKit change. Of the two windows, only the command center has actions that
go through PolicyKit — bootc and sysupdate staging (`pkexec` on the image
scripts), the updex helper, and `sudo: true` maintenance scripts — plus fwupd's
own authorization for firmware, so only those need a running authentication
agent in the desktop session.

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

- The Orca pass over Overview, Updates and a confirmation dialog (MyGo bridges
  its own widgets to ATK; libadwaita was native before).
- A KDE Plasma (Sundog) start.
- The snosi-images runtime dependency check for the shipped images (GTK 3,
  Pango with cairo, libepoxy, EGL/Mesa, ATK/AT-SPI), which the issue's
  cross-owner note raises.
- The Homebrew-cask, rpm and apk host-library note (M9) and the release-note
  edits for `v0.16.0` or the next release. The issue still tracks both: as its
  2026-11-17 report says, the drafts exist and no checklist box was ticked at
  that time.
- Real-GPU GL, a real window manager, and a Wayland session.

None of the checks on this page replace those: a passing E2E run is Xvfb with
no window manager and no screen reader.

### Recording a new desktop run

Every new desktop observation — MyGo baseline or Wails candidate — records, on
the same revision: the checked-out commit, package or source build, architecture,
compositor and session, the renderer actually used (from the application's log
line, not the intended one), the action, the result and the evidence (log
excerpt, frame, `xwininfo`, screenshot). Fixture and Xvfb runs say so; they never
count as a live desktop or Orca pass.

## Operational notes

All commands run from the repository root. They need GTK 3, Pango with cairo,
libepoxy, Mesa (llvmpipe under Xvfb), `dbus-run-session`, `xvfb-run` and
`xwininfo` (x11-utils); `make e2e` installs nothing and needs no privileges.

| Command | What it proves |
| --- | --- |
| `make build` | Builds `build/chairlift`, `build/chairlift-updex-helper` and `build/chairlift-first-run` pure-Go, with the production MyGo flags |
| `CHAIRLIFT_E2E_BUILD_DIR="$PWD/build" go test -v -count=1 ./test/e2e -run '^TestApplicationStartsInDryRun$'` | Dry-run startup of the command center: the four readiness markers, one second of stability, and a window whose `WM_CLASS` instance is `org.frostyard.ChairLift`; the pass line names every window instance it read |
| `CHAIRLIFT_E2E_BUILD_DIR="$PWD/build" go test -v -count=1 ./test/e2e -run '^TestFirstRunStartsInDryRun$'` | First-run dry-run **Welcome-only startup**: `first-run: window presented`, a window whose `WM_CLASS` instance is `org.frostyard.ChairLift.FirstRun`, and — at that moment, before Progress — no marker file and no marker directory under either the given config home or `$HOME/.config`; the pass lines say `startup` and name the instance and both untouched locations. It stops at Welcome, so it does not exercise the completion marker gate |
| `go test -v -count=1 ./internal/window -run '^TestFirstRunDryRunWritesNoMarkers$'` | **The completion marker gate**: the fixture walks to Done in dry-run; it writes no marker, creates no config home, logs `[DRY-RUN] would write first-run markers: …`, and its pass line names the absent config home |
| `CHAIRLIFT_E2E_BUILD_DIR="$PWD/build" go test -v -count=1 ./test/e2e -run '^TestFirstRunGateMarkersSkipTheFirstRun$/^mark-done_dry_run_writes_nothing$'` | **The standalone gate binary's dry-run marker guard**: `chairlift-first-run --mark-done --dry-run` against a temporary home (as `nobody` when the test runs as root) exits 0, logs `[DRY-RUN] would write first-run markers: …`, and leaves neither marker behind; it needs `make build`'s `build/chairlift-first-run` |
| `go test -v -count=1 ./internal/views -run '^TestMaintenanceAsksBeforeRunning$'` | A cancelled confirmation with the fake backend: Cancel leaves no dialog, queues no job and dispatches no backend command; the pass line prints `jobs busy = false, backend commands ran = 0` |

`-count=1` is required: the default test cache would report a cached startup
result instead of starting the windows.

Both windows run under a private D-Bus session and a private Xvfb display. The
tests override only the values they list (`LANG`, `LC_ALL`, `NO_AT_BRIDGE`,
`GTK_A11Y`, `GSETTINGS_BACKEND`, `HOME`, the wizard's `XDG_CONFIG_HOME`, and
`CHAIRLIFT_PROBLEMS_FIXTURES`), so inherited values such as `XDG_RUNTIME_DIR`
pass through and config follows the application's search: `/etc/chairlift`,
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
  [ADR-0017](../adr/0017-mygo-command-center-window.md),
  [ADR-0019](../adr/0019-switch-both-chairlift-windows-to-wails-together.md)
- Contracts: [specs/problems-page.md](../specs/problems-page.md),
  [ADR-0001](../adr/0001-fixed-path-pkexec-privilege-boundary.md) and
  [ADR-0002](../adr/0002-usr-prefix-is-the-only-supported-install-prefix.md)
- Current architecture: [overview.md](overview.md),
  [package-managers.md](package-managers.md), [frostui.md](frostui.md)
- Built in: [port plan — Phase 1, P1-S1](../plans/0001-wails-port.md)
- Desktop evidence: [issue #289](https://github.com/frostyard/chairlift/issues/289)
