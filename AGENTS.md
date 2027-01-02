# AGENTS

ChairLift is the command center of
[Snow Linux](https://github.com/frostyard/snosi): a system-management GUI
written in idiomatic Go on [MyGo](https://mygo.egoist.dev)
(`github.com/egoist/mygo`, 1.0), which draws its own widgets on GTK 4
loaded at run time with purego — **no CGO**
([ADR-0017](docs/adr/0017-mygo-command-center-window.md)). The window is a
command center: a top bar with a command palette, a left rail (Overview, Updates,
What's new when available, Apps, Features, Problems, Maintenance), a console that
streams every command ChairLift runs, and a status bar. The UI is
YAML-configuration-driven except for the read-only What's new page, which
comes from local Snow image data.

## Build, test, lint

The app builds pure-Go (`CGO_ENABLED=0`); the race detector needs CGO.

- `make build` — builds `build/chairlift` and
  `build/chairlift-first-run` (both `CGO_ENABLED=0`). The window is a MyGo
  production build (`-tags mygo_noinspector`, `-X
  github.com/egoist/mygo.production=1`): no inspector, no automation plugin.
  `make build-automation` builds `build/chairlift-automation`, which
  `mygo-automation` can drive and capture (`MYGO_AUTOMATION=<socket>`).
- `make test` — `go test ./...`. Views are tested headless with MyGo's
  `ui.NewTester`, which needs Pango and cairo (no GTK, no display); set
  `CHAIRLIFT_SNAPSHOT_DIR` to write PNGs of the pages from the snapshot
  tests.
- `make fmt` — `gofmt -s -w .`.
- `make lint` — `golangci-lint run`, after `make lint-version-check` proves
  the installed golangci-lint is the `mise.toml` pin.
- `mise install` provisions the pinned golangci-lint and Node
  (`mise.toml` and `mise.lock`; core ADR-0043). The Tests workflow selects
  them as needed.
  Go comes from go.mod's `go` line, the only Go pin, and CI's setup-go reads
  it there. After a Go bump run `mise lock`:
  `internal/installcheck.TestMiseLockGoMatchesGoMod` (in `make verify`) fails
  when `mise.lock`'s Go version or any platform's artifact URL is not go.mod's
  version, and `TestMiseLockKeepsOtherPins` checks the Node and golangci-lint
  entries against `mise.toml`.
- `make verify` — the credential-free gate that leaves `git status` unchanged
  (core ADR-0044, [ADR-0016](docs/adr/0016-adopt-the-repository-baseline.md)):
  `go mod tidy -diff`, `go vet`, the gofmt check, the pinned lint, the
  template gate (`make verify-template`: `scripts/check-template.mjs` and
  `test/check-template.test.mjs`, Node 22 or later), then the unit tests.
  The template gate checks the instruction aliases, that every doc under
  `docs/` is linked from `docs/README.md`, `.github/risk-paths.json`,
  `.memory/corrections/`, and the hashes of the 2 files vendored from
  core.
- `make check` — `make fmt`, then `make verify`.
- `make ci` — runs `make verify`, then the corrections check against `BASE`
  when it is set (`make ci BASE=origin/main`; `make corrections-base` fails
  when `BASE` does not resolve to a commit, and skips only a base that
  predates `scripts/check-corrections.mjs`), the changelog fixtures
  (`make test-changelog`), the race detector, the build and licence notice
  checks, and `make e2e` when the local runtime dependencies are present, in
  fail-fast order. A missing
  E2E prerequisite gets one skip line. With `GITHUB_ACTIONS=true`, the skip
  line says the workflow runs `make e2e` separately; every workflow that runs
  `make ci` must also run `make e2e` (see
  [ADR-0029](docs/adr/0029-run-isolated-window-tests-in-local-ci.md)).
  The build step reproduces CI's `linux/amd64` + `linux/arm64` matrix into
  `build/ci-linux-<arch>/`, checks the notices for both targets with Python 3,
  then rebuilds natively, so a cross-arch-only compile failure cannot pass
  locally and break CI. Run it before pushing;
  the Verify job of `.github/workflows/ci.yml` runs it. Codecov's remote project status
  additionally rejects coverage regressions greater than one percentage point;
  it has no fixed coverage target and cannot be mirrored locally.
- `make e2e` — builds the two executables, checks the application's real
  `--help` surface (including `--first-run`), starts the dry-run window
  under a private D-Bus/Xvfb session, stages `make install` (which must hold
  `usr/bin/chairlift-first-run` and its applications-directory desktop entry,
  no autostart path and none of the former updex helper). It also checks
  `chairlift-first-run --help`, runs `--mark-done` and the gate against
  temporary homes (as `nobody` when the test runs as root), and starts
  `chairlift --first-run --dry-run` until it logs `first-run: window
  presented`, with no marker written. Main-window startup runs with
  `CHAIRLIFT_PROBLEMS_FIXTURES` set to `test/e2e/testdata/problems/` and
  polls the four readiness log markers (the fourth is `problems: page built
  system=16 apps=7 source=ok`) for up to 30 seconds, requires one additional second of process stability, and
  terminates the private process group as soon as the smoke check passes.
  The common `underXvfb` launcher forces `GDK_BACKEND=x11` for every test
  window so GTK cannot use the caller's Wayland display.
  Before it stops either window, it reads the X server's windows with
  `xwininfo -root -tree` and `xwininfo -id … -stats`. It requires the mode's title
  (Snow Manager or Welcome) and `WM_CLASS` instance on the same viewable
  window, not GTK's hidden client leader. The instance is the app ID
  (`org.frostyard.ChairLift`, or `org.frostyard.ChairLift.FirstRun`):
  GTK names it, and the Wayland app ID, after GLib's program name, and GNOME
  matches it with the desktop entry, so a window named after the executable
  gets a generic icon. It
  also starts a release-version dry-run window beside a live one and checks
  its temporary HOME/XDG directories after exit. It requires GTK 4 (4.14 or
  later; with no GPU under Xvfb, GTK draws with its
  Cairo renderer on the CPU), Pango, `dbus-run-session` and `dbus-daemon`,
  `xvfb-run` with `Xvfb` and `xauth`, and `xwininfo` (x11-utils). The hosted
  E2E job installs its runtime dependencies explicitly because ordinary
  unit-test hosts carry only Pango and cairo for the Tester.
- `make install`'s default `PREFIX` is `/usr` — the only prefix under which
  the installed PolicyKit policy file lands where `polkitd` reads them
  (`/usr/share/polkit-1/actions`; see the privilege
  boundary invariant below). It installs maintainer defaults at
  `/usr/share/chairlift/config.yml` and must never install or overwrite the
  administrator-owned `/etc/chairlift/config.yml`. GoReleaser publishes both
  the self-contained `frostyard-chairlift` package and the mutually exclusive
  `frostyard-chairlift-system-integration` companion for user-scoped GUI
  installs; every nFPM entry must retain the same fixed policy
  path. Both ship only as `.deb` packages and depend on `pkexec`; a desktop
  session must supply a PolicyKit authentication agent.

Every Makefile target is a command, not a file, so every target is declared
`.PHONY`. Otherwise make compares the target with the file system: the
top-level `test/` directory once made `make test`, and therefore `make bump`,
print `'test' is up to date` and run no tests. When adding a target, add it
to `.PHONY`; `internal/installcheck/makefile_phony_test.go` fails when a
target is missing from `.PHONY` or `.PHONY` names a target that does not
exist.

CI (`.github/workflows/ci.yml`, workflow name `Tests`) filters tests with `-run "^Test[^I]"
-skip "Integration"`. That filter excludes *any* test whose name begins `TestI`
— not only `TestIntegration` — or contains `Integration` anywhere. Those names
are reserved for tests that require a real environment (a live `brew`,
`flatpak`, `bootc`, or GTK display). Ordinary unit tests must not use the
`TestI` prefix: a test that trips the filter is never executed by `make ci` or
by CI and therefore protects nothing. The accident is easy to make, because
plain unit-test names such as `TestIsValid`, `TestInitConfig`, or `TestIndexOf`
all start with `TestI` and would be silently skipped; name them so the first
letter after `Test` is not `I` (see
[engineering lessons](docs/design/engineering-lessons.md#no-tests-in-puregotk-packages)).
`internal/installcheck.TestGateFilterHidesNoHermeticTest` now fails when the
filter hides a hermetic test or when a test function sits outside `./internal/...`.
Its walk skips what the go tool's `./...` pattern skips — directories starting
with `.` or `_`, `testdata`, and nested modules — so agent worktrees under
`.claude/worktrees/` do not count as hidden tests.

The separately invoked tests under `test/e2e/` are outside the
`./internal/...` unit-test scope by design. They run via `make e2e`, called
by `make ci` on a host with the prerequisites and separately by the hosted
workflows. Do not assume adding a test outside
`internal/` is enough without that dedicated gate.

No generated release artifacts are committed, and there is no source
codegen step.

## Releases and dependencies

- **Tags.** Release tags are `vMAJOR.MINOR.PATCH` (`git tag -l 'v*'` lists
  them). `.svu.yml` sets `tag.prefix: "v"`, `v0: true` and `always: true`.
- **Version rule.** `make bump` first runs `make bump-guard`, which refuses
  any branch but `main`, a failed fetch, and a `HEAD` that is not
  `refs/remotes/origin/main` after the fetch (core ADR-0012;
  `internal/installcheck/makefile_bump_test.go`). The fetch takes the tags
  and force-updates only `dev*` tags, because `snapshot.yml` moves the
  rolling `dev` tag on every push to main; a moved release tag still fails
  it. Then it builds, tests,
  formats and lints, refuses a dirty tree, and tags
  `$(svu next)` with an annotated tag and pushes it to `origin`. [svu](https://github.com/caarlos0/svu) derives the next version
  from the commit messages since the last tag (Conventional Commits). `v0: true`
  keeps the major version at 0.
- **Who tags.** Brian. Agents never run `make bump`, create or push a tag, or
  cut a release.
- **What a tag does.** A tag push runs `.github/workflows/release.yml`:
  GoReleaser Pro (`release --clean`), build-provenance attestation, then a
  `publish-deb` dispatch to `frostyard/apt-publisher`. See the APT-publishing
  invariant above. `snapshot.yml` only refreshes the rolling `dev` prerelease.
- **Release licences.** Both debs carry the project `LICENSE` as
  `/usr/share/doc/<package>/copyright`. The full deb and the release archive
  also include `THIRD_PARTY_NOTICES.txt`, generated per target from both
  binaries by `scripts/license-notices.py`
  ([ADR-0032](docs/adr/0032-generate-release-licence-notices.md)).
- **Release notes.** On a `vMAJOR.MINOR.PATCH` tag, `scripts/release-notes.sh`
  passes GoReleaser the notes rendered from `changelog.d/`. When it renders
  nothing, the generated commit list is used. A change that users can notice
  needs a fragment; the check is advisory, never a required status. See
  [changelog.d/README.md](changelog.d/README.md).
- **External UI dependency:** `github.com/egoist/mygo` (direct, the window;
  pinned in go.mod). It is young and has one main author: keep its calls
  behind `github.com/frostyard/frostui` and the views, and read its source in
  `GOMODCACHE` after a bump (signals and `ui.Dynamic`, `Window.Update`
  semantics, the Tester). `github.com/frostyard/frostui` (direct, the UI kit
  on MyGo; pinned in go.mod) requires its own MyGo version, so bump the two
  together. Until its v1 a minor version may change its API: after a bump,
  read the `API changes` section of its `docs/design/frostui.md`.
- **Internal dependencies** (`go.mod`): `github.com/frostyard/updex/v2`
  (direct, feature SDK) and `github.com/frostyard/std`
  (direct since ADR-0015: its `problems` package writes ChairLift's own
  problem records and reads the user journal's records; updex also uses its
  `reporter`). Take versions from `go.mod`, never from
  prose. Other frostyard pins: the `frostyard/apt-publisher` dispatch in
  `release.yml`, and `docs/org-adrs.md` for org ADRs in frostyard/core. After
  an updex bump, read the SDK source in `GOMODCACHE` for changed behavior
  (the operation lock, image gates) before merging. After a std bump, read
  `problems` in `GOMODCACHE` (the reader's validation, and `Read`'s
  journalctl arguments, which `problems.JournalArgs` copies) and check that updex's `reporter` use still builds.
- **Consumers.** Snow Linux images (`frostyard/snosi`) install the `.deb` from
  `https://repository.frostyard.org/debian/` (README.md); apt-publisher
  dispatches the image rebuilds. The Homebrew cask (`frostyard/homebrew-tap`,
  `Casks/chairlift.rb`) installs from the release archive and names files in
  it by path, so moving or removing any of those files needs a matching
  cask change. It runs on the host's libraries, so its users need GTK 4 (4.14 or
  later) and Pango, which the deb declares and the cask cannot.
- **Debian codenames.** apt-publisher publishes the 1 unmarked build of each
  `.deb` to every codename it registers for chairlift: `trixie` and `forky`
  ([core Plan 0009](https://github.com/frostyard/core/blob/main/docs/plans/0009-debian-publication-through-apt-publisher.md),
  Phase 6). This works because the binaries are static and the deb's
  `Depends` name packages that both codenames have, from Debian or from
  Frostyard's own repository (`TestGoreleaserDebDeclaresUIDependencies` pins
  the UI libraries, `TestGoreleaserPackagesDependOnPkexec` checks `pkexec`, and
  `TestGoreleaserDebsDependOnUpdexService` pins updex). Feature changes and updates need
  systemd 262 (ADR-0020), which trixie does not have, but do not add a systemd
  version to `Depends`: Snow is built from trixie with systemd from forky.
  Before a change to those `Depends` merges, install the package and start its dry-run window on
  each codename; a name that differs between them needs `~deb13` and `~deb14`
  builds instead.

## Repository invariants

An agent must not break these:

- **Display name is not identity.** The main window and its launcher use
  Snow Manager (`launchmode.DisplayName` in Go). The first-run mode uses
  Welcome (`i18n.MsgWelcomeTitle`) and its `computer` icon. About includes
  ChairLift and the version in its details. Keep the desktop entry filenames
  and IDs, icons, commands, package names, settings, readiness log markers
  and problem report data unchanged. Keep
  `chairlift` as a search keyword so people can still find the app.

- **Privilege boundary.** Snow's `org.frostyard.SystemImage.Upgrade`
  authorizes system image staging ([ADR-0024](docs/adr/0024-stage-system-images-through-snows-varlink-service.md)).
  Only an older image without the socket or service unit can use the fixed
  `pkexec /usr/libexec/bootc-update-stage` path (action
  `org.frostyard.ChairLift.bootc.stage`), matching the installed policy's
  `org.freedesktop.policykit.exec.path` annotation. Feature changes and
  updates use updex's separate service and its policy
  ([ADR-0020](docs/adr/0020-update-extensions-through-updexs-varlink-service.md),
  [ADR-0021](docs/adr/0021-change-features-through-updexs-varlink-service.md)),
  with no helper, policy or fallback of our own. Maintenance selects the
  previous image through Snow’s separate `org.frostyard.SystemImage.RollBack`
  method ([ADR-0030](docs/adr/0030-go-back-to-snow-through-its-system-image-service.md)),
  without `pkexec`. Send the confirmed previous digest, and send a staged
  digest only after warning that the download would be lost; a live
  download-only slot is not waiting to install. Never repeat a mutation after
  a lost connection.
  Only Enable sends `now: true`, so the same authorization covers saving,
  installing and refreshing the named feature. Disable omits `now`; updex
  2.8.0 and later still remove the feature's own sysext links. Read the
  effective setting and extension state back; a saved drop-in proves neither
  ([ADR-0023](docs/adr/0023-install-a-feature-when-turning-it-on.md)).
  ChairLift ships no passwordless PolicyKit rules; normal
  administrator authentication applies. Homebrew tap trust (`brew trust`) is
  deliberately per-user and does **not** use pkexec. Firmware installs are
  another unprivileged mutation: they call
  `fwupdmgr update --no-reboot-check <DeviceId>` directly and fwupd's own
  PolicyKit actions authorize the daemon
  ([ADR-0012](docs/adr/0012-firmware-updates-use-fwupds-own-polkit.md)), so
  never route them through pkexec or add a helper or policy for them. The
  shared fwupd device decoder accepts both integer and string `UpdateState`
  values in `get-devices` and `get-updates` JSON. Do not add arbitrary
  privileged command execution, broaden what pkexec runs, or
  route new mutations around the fixed helper/policy pair. The 1 existing
  exception: a maintenance action with `sudo: true` runs `pkexec <script>`
  with the script path from the configuration
  (`pageview.MaintenanceCommand`), under PolicyKit's default `pkexec` action
  and its administrator authentication (see "Known limits" in
  `docs/design/overview.md`). Do not widen it. Both runners use `pkexec.Result`
  to report status 126 as cancellation, not a failure. Do not apply that
  convention to direct scripts or to status 127. The config loader skips
  the retired `/usr/libexec/bls-gc` maintenance action.
- **Lodge setup withdraws Snow Manager's Bash controls.** Recognition reads only
  whether `<home>/.local/share/chezmoi/.lodge.toml` is a readable ordinary file,
  at that fixed home-relative path rather than through `XDG_DATA_HOME`;
  group-writable folders are accepted, while links, non-regular files and
  unreadable paths mean no Lodge. Never run `lodge` or `chezmoi`, read the
  marker's choices or write their files. With a setup, the terminal-tool rows offer
  no Bash switches, recommendation, line copy or edit. They name Lodge and,
  when a non-comment line ends in `# Snow shell setup` (ignoring trailing spaces
  or tabs), explain manual deletion from `~/.bashrc` followed by `lodge save`.
  `SetTool` on, `RecommendInstalled`, `ChangeLoader` add and `SetIcons` on
  recheck the marker so a stale page cannot turn on a new Bash choice. The
  Fonts page hides both Bash icon switches but offers separate, named clear
  buttons for saved prompt and ls icon choices. The desktop font and the Zsh
  and Fish controls do not depend on Lodge. The Homebrew installed inventory
  uses only the same marker probe: with a Lodge setup, formula uninstall
  confirmations warn conditionally and point to `lodge remove`. Do not infer
  membership from a setup marker. Cask uninstall confirmations and the
  uninstall action itself do not change.
- **The Lodge offer installs only through Homebrew.** Apps → Bundles offers
  Lodge above chezmoi when this account can use Homebrew, independently of
  `brew_group`. Confirm the package trust and install in one question before
  queuing `brew install --cask frostyard/tap/lodge`; no separate trust command,
  live APT, or setup. Read command installation from the Homebrew cask inventory,
  not from the desktop entry or the setup marker. On the installed card,
  **Open Lodge** launches `org.frostyard.Lodge.desktop` when GIO resolves it;
  otherwise, before setup, keep the Terminal hint. Recheck the same read-only
  setup marker when the window regains focus in Bundles, without waiting for
  Homebrew inventory. Offer the manual mise step only if neither PATH nor
  `~/.local/bin/mise` has an executable. Never run the mise installer from the card.
- **First-run mode stays user-level, pure at its gate, and opt-in per image**
  ([ADR-0014](docs/adr/0014-first-run-mode.md)). `cmd/chairlift-first-run`
  imports no UI toolkit (no MyGo, no frostui, no GTK binding;
  guarded by `internal/installcheck.TestFirstRunGateImportsNoGTK`) and only
  calls `internal/firstrun.Gate`; it ships in `frostyard-chairlift` only.
  `chairlift --first-run` uses the application ID
  `org.frostyard.ChairLift.FirstRun` (set with `frostui.SetAppID` and its own
  single-instance lock for live runs) and the wizard in `internal/window/firstrun*.go`; the
  main pages and `internal/navigation` do not know it. While Progress runs,
  the app vetoes the window's close (`FirstRun.CanClose`) and shows a toast
  explaining when it can close. `firstrun.MarkDone` is the only writer of
  the markers (`chairlift/first-run.done` and, until ADR-0014's dated end
  rule, the legacy `snow-first-setup.done`), reached only through `firstrun.Complete`; reading
  the legacy marker never ends. The first run uses no pkexec and no sudo, and
  ChairLift ships no autostart entry: the image owns the trigger. The GUI
  package installs `org.frostyard.ChairLift.FirstRun.desktop` under
  `/usr/share/applications` with `Name=Welcome` and `NoDisplay=true` so GNOME
  can match the window without adding a launcher to the app grid. The
  `first-run: window presented` log line is a contract. First-run text goes
  through `internal/i18n`; a new msgid goes into `internal/i18n/msgids.go`.
  No `.po` catalog ships
  ([ADR-0018](docs/adr/0018-relicense-mit-and-drop-inherited-translations.md)):
  ChairLift is MIT, so a catalog added later is contributed under MIT and
  copies nothing from First Setup or another GPL-licensed source. The msgids'
  sentences are ChairLift's own (`TestNoMsgidCopiesFirstSetup`).
  The Apps page's Not installed tab (`internal/views/flatpak_defaults.go`)
  offers only missing core and starter apps. It uses the running image's
  core list and the configured first-run list, with no preselection. Core
  installs prefer the system Flathub remote. A non-interactive `pkcheck`
  before download selects the existing user install path on denial when the
  user Flatpak group is enabled. Either scope satisfies a core app. Flatpak
  still authorizes all system changes. Starter installs and remote setup
  remain per-user. In both the wizard and Not installed, either Thunderbird
  ID satisfies the Thunderbird offer without replacing it. The wizard checks
  both Flatpak scopes for every suggestion: a positive find in either scope
  marks it already installed without a switch or another action. When no
  Thunderbird ID is found and either inventory read fails or is skipped in dry
  run, Welcome hides the Thunderbird offer rather than risking a second copy;
  successful empty inventories still offer it. Drop categories emptied by the
  filter before computing switch defaults, and skip Apps if no rows remain.
  Installed rows still count toward category defaults, not toward installs.
  The tab adds no helper, policy, system remote or marker changes; it reuses
  the wizard's runner, action progress and `internal/i18n`. The separate software center action
  hides only when its desktop ID cannot be resolved by GIO and the enabled
  Flatpak inventories show no match or error. Keep `NoDisplay` desktop
  entries launchable. Recheck required inventories before any mutation;
  failed user Flathub setup blocks starter installs here. Only successful
  live install commands write Recent activity, not app recheck skips (see
  [design](docs/design/overview.md#default-apps-after-setup)).
- **System details presents image metadata, not its own URLs.** The
  Overview uses `pageview.OSReleaseDetails` for the link labels and Debian
  base line. Use those release fields for the base only on known Snosi
  products; a different derivative can report its own version. Files and
  image identity consumers are unchanged. Technical fields sit under More.
- **Rollback absence needs evidence.** Overview and Maintenance say “No
  previous version” only when readable bootc status reports an empty rollback
  slot. The `/run/snosi` fallback does not establish live absence. Its
  deployment snapshot is not live status; for a Go back offer, check
  running-image identity, require a strictly older build with known dates, and
  withdraw contradictory evidence. Both pages use `Maintenance.currentRollback`
  for the Go back offer, not the raw deployment candidate. When the button
  names a Snow, Maintenance omits the unknown-version sentence and Overview
  names the offered Snow even if the update check names a different date.
  When the button is withdrawn, both pages fall back to the shared deployment
  status. A busy stager does not invalidate the selection for the rest of
  the session. Keep deployment read and refresh errors visible. Only a
  confirmed live Go back reply records a boot-scoped, per-user display hint.
  Reopening on the same boot must not revive the unchanged discarded stage
  or offer Go back while the return is pending. When the return is what starts next,
  both pages show its version (or “unknown version”) in Ready for restart and
  hide the availability sentence. Maintenance shows the restart notice and
  guide, not another offer. A newer deployment snapshot can supersede the hint
  on root-only bootc; readable bootc status takes priority.
  Updates does not count the queued return as a check failure, but still
  reports actual check errors. The button and question name the build date
  (and time for same-day builds); only the question shows the short digest.
  For a suite change, the question can name the destination suite only from
  agreeing local boot records with the exact target build stamp, never from
  a tag. This is display evidence only, not part of rollback consent checks.
  The question also warns that turning on features again may be needed and
  that removed features may return; Snow Manager moves no feature settings.
  The hint is never authority for a service request, and neither it nor a
  failed state write can override newer stage evidence.
- **OS staging execution has one owner.** `internal/bootc` owns the fixed
  system image request, dry run and guarded legacy fallback. It shares the
  Varlink transport with updex. Status reads never call the service or take
  the stager lock: `internal/sysupdate` reads the local runtime state,
  including Snow's separate timer-deferral marker
  `/run/snosi-update-unmetered/bootc-update-stage/deferred`. A readable regular
  marker counts only if its modification time is newer than the stager's
  `checked_at`, or there is no usable check timestamp. A later manual check
  record supersedes the notice without deleting the marker. On the System
  image card, staged restart text, a queued Go back, an unconfirmed manual
  run and a held-rollback explanation win over the deferral note. In the
  Updates header and Overview update summary, a restart-ready image or
  queued Go back suppresses the deferral part. The marker is not a live
  connection reading and does not change update controls. Show a downloaded
  system image as ready only when it can apply on restart. A live
  download-only slot overrides stale stage records for display but does not
  remove the discard consent or digest check for Go back. The read-only
  observer checks at startup, on window focus, and after a busy
  Go back attempt, without polling for new runs. Queuing a stage or rollback
  request cancels the current observation; refocusing skips pending requests
  and leaves their errors alone, except for reconciling an unanswered update.
  `internal/stageexec` owns merged output and
  process handling only for the legacy path; its result tags stay in the
  raw progress events, not in display text.
- **Unanswered update notices are not update state.** A live image check,
  feature update or enable request can leave one user-local receipt per
  kind ([ADR-0028](docs/adr/0028-remember-unanswered-update-requests.md)).
  Only workers touch receipts; rehearsal does not read or write them.
  Reconcile them with fresh status, not a stale stage discarded by rollback.
  A confirmed save of an off setting
  retires only that feature's older enable receipt. A receipt cannot add or
  hide an offer, establish a failure or start a request.
- **System-integration split.** The
  `frostyard-chairlift-system-integration` nFPM package contains the legacy
  bootc PolicyKit policy, package-maintainer config and project copyright,
  but no binary: not the GUI, the service or the legacy stager. Never make a
  privileged socket,
  method or helper path configurable from ChairLift's user-writable config.
- **UI-thread safety.** Views and every state struct in `internal/views`
  and `internal/window` belong to the UI thread. All external tool calls run
  in goroutines that copy their inputs first, never read state, and hand
  results back with `Env.Post` (MyGo's `Window.Update`, through the app's
  `poster`, which keeps posts made before the window exists), which runs the
  function and then `Env.Changed`. So do desktop app launches
  (`Env.launchApp` or `Env.launchNamedApp`): `frostui.LaunchDesktopApp`'s GIO
  lookup and launch are synchronous and may block. The monitor lookup uses MyGo's menu-visible
  desktop entries and their localized names, selecting the first installed
  `health_group.app_id` candidate. Views run once and follow signals:
  `Window.Update` rebuilds nothing, so the page area reads `Env.Version()` in
  a `ui.Dynamic` and is remade when the state changes, and a handler that
  changes plain state calls `Env.Changed()`. The console wakes the window
  itself through its post, with at most one post pending. The live sampler buffers
  at most one minute of samples behind a mutex; only the UI thread applies
  them to chart history. It posts for each sample while Overview is selected,
  otherwise only for a displayed disk-space change, with at most one post
  pending. Navigation publishes the buffered history when Overview returns.
  Live posts through the underlying UI post, not `Env.Post`: its own
  revision updates the chart and disk without remaking the Overview's
  action buttons or figure buttons. The pinned frostui status bar rebuilds
  its whole end group when displayed free space changes and its whole start
  group when displayed uptime changes (about once a minute while sampling).
  Replacing a focused status button may cause it to be announced again.
  Memoize the item lists so an unrelated change that leaves their display
  unchanged does not replace their controls. The footer is a non-live
  group: its buttons expose their visible text as their accessible name
  and describe the action and any progress. Keep explicit job result
  announcements separate from the footer.
  The Overview card wraps the running job's progress message at its
  existing width, in both the side-by-side and stacked layouts.
  Only the status bar holds its free-space text while a job runs; it shows
  the latest sample when the job ends, including on failure or cancellation
  and when another job starts at once. The sampler and low-space indicators
  keep using live readings.
- **Changes run in the serial job queue.** In the command center, every
  mutation a page starts (install, update, stage, enable, clean, trust, flash)
  is a `frostui.Job` on `Env.Jobs`: one runs at a time, `Run` on a goroutine,
  `Done` on the UI thread. Only problem dismissals and report sends stay off
  the queue (ADR-0015's own lock and pacing); the first-run wizard keeps
  ADR-0014's own sequence of steps. Pages use `Env.Dialogs` when confirmation
  is required. A
  job whose `Run` does not end with its context is `Unstoppable`: Stop
  drops the jobs queued after it and lets it finish, and its `Done` gets its
  real result. The pkexec, firmware and updex jobs have no deadline, because
  a timeout would kill only the client and free the queue while the work
  goes on. Every mutation through the Homebrew or Flatpak package backend
  (the `Brew.enqueue` jobs,
  `Brew.upgradeJob`, `Flatpak.updateJob` and `uninstallJob`, and the
  Maintenance page's Homebrew and Flatpak cleanups) is `Unstoppable` too,
  because those backends run their commands from their own context, never
  the job's; they keep the backends' 30-minute mutation timeout, which kills
  the whole process group. The automatic app update setting job is also
  `Unstoppable`: stopping the client would not undo a user-manager request.
  Only an unprivileged maintenance script honours
  the job's context and stays stoppable. Do not queue a job without asking
  whether its `Run` honours the context. For the same reason the main window
  refuses to close while an `Unstoppable` job runs (`Main.CanClose` through
  `Env.RunningUnstoppable`, wired in `openMain` through `attachMain`) and a
  toast says why: MyGo fires `OnClose` for the close button and for
  `App.Quit`, which SIGINT and SIGTERM call, so one guard covers them. A
  stoppable job, or an `Unstoppable` one that only waits in the queue, does
  not hold the window. Submit protected software jobs with
  `Env.enqueueSoftwareChange` so GNOME can warn before logout or restart;
  the first-run worker holds its own inhibitor only while it runs app actions.
  Keep session D-Bus calls off the UI thread and never use a logind block
  inhibitor for this warning.
- **Every command shows in the console.** The backends announce each
  external command and its end through `internal/cmdlog`
  (`Start`/`End`, `DryRun` for previews) and tee its output when it is
  human-readable (`Stdout`/`Stderr`); machine output such as journal records
  and lsblk's JSON is not teed. Homebrew's installed inventory JSON stays
  out of the console, but the command trace and stderr remain. A new
  `exec.Command` under `internal/` must do
  the same (`internal/installcheck.TestEveryCommandIsTraced` parses each
  file and counts `cmdlog.Start` calls per function, closures included). The
  frostui module is outside that walk, and its `LaunchDesktopApp` runs no
  command: it launches the desktop entry in process through GIO. The views
  report each launch with `cmdlog.Launch` (`launchDesktopApp`), which the
  console shows as an in-process launch, not as a command, and the same
  test requires a `cmdlog.Launch` beside every `frostui.LaunchDesktopApp`
  call. The rail's job card and the palette stop the queue
  (`Jobs.CancelAll`); a job that finished despite the cancel keeps its result.
- **The UI kit is a module.** ChairLift depends on
  `github.com/frostyard/frostui` (version in go.mod) and holds no copy of it;
  never add one back under `internal/`. The module guards its own imports. Put
  ChairLift-specific UI in `internal/views` or `internal/window`, and propose
  a view helper that is not ChairLift-specific to the module. See
  [docs/design/frostui.md](docs/design/frostui.md).
- **The window draws in the kit's Frostyard look.** `frostui.Adapt` sets
  Frostyard or Frostyard light each frame, without the desktop's accent.
  Views take corners, text sizes and surfaces from the kit (its metrics,
  text styles, `frostui.TextSize`, `frostui.ColorsOf`), never a literal
  radius or font size, and draw no shadow. A main action is
  `frostui.PrimaryButton` or `frostui.LabeledButton` with `primary`, on the
  brand gradient, never MyGo's flat `ui.PrimaryButton`
  (`internal/installcheck.TestViewsDrawInKitMetrics`). See
  [the Frostyard look](docs/design/frostui.md#the-frostyard-look).
- **Views are tested headless.** `internal/views`, `internal/window` and
  `internal/app` hold tests that render with `ui.NewTester`; backends are
  injected as function fields. The opt-in Flatpak local-repo check exercises
  the CLI in a disposable user installation without rendering a view. A test
  that stands in for the UI thread posts to a `frostuitest.Loop`
  (`github.com/frostyard/frostui/frostuitest`). Decisions still live in the
  pure leaf packages (`pageview`, `actionmsg`, `actionstate`, `bundleview`,
  `featurestatus`, `flatpakstatus`, `trustmsg`). No package may load a UI
  library at init (`TestNoGTK4Bindings` keeps puregotk out).
- **The Problems page is local until the user opts in, and checks every
  value** ([ADR-0015](docs/adr/0015-problems-page-and-opt-in-reporting.md),
  [page spec](docs/specs/problems-page.md),
  [reporting spec](docs/specs/problem-reporting.md)). Its data lives in the pure
  `internal/problems` package, which imports no UI package and no network
  package (`net`, `net/...`, `crypto/tls`; guarded by
  `TestNoNetworkImports` and `TestNoNetworkDependencies`). The snosi-health
  paths (`/var/lib/snosi-health/problems.json`, `details.json`) are fixed
  constants, never configuration. ChairLift re-validates every detail value
  against `frostyard.problem/1` and never trusts the file's `reportable` flag
  alone; details.json text, `MESSAGE`, paths and trusted journald fields are
  local display text and never enter `BuildPayload`. Presentation omits only a
  valid `tpm_unlock` record with `outcome=ok_after_retry`,
  `tpm_rc=PCR_CHANGED` and a nonnegative integer `retries` below 10; it stays
  out of every shown count and attention, while the source inventory,
  readiness marker and report candidates stay unchanged. The live journal read
  is capped (`readJournal`, 8 MiB, kill at the cap); do not use std's
  unbounded `problems.Read`. A number or boolean must be that JSON token
  type, never JSON text. The vendored
  `internal/problems/testdata/schema/v1.json` is a pinned byte copy of core's
  schema: a new schema version is a new copy with new enums and hints, never
  an edit. Every enum value of the hinted fields and every known code needs a
  hint. Dismiss goes through `actionmsg.ProblemDismiss` (dry run writes and
  hides nothing). **Dismiss N shown** only covers the confirmed cards in one
  section, and its one store write must not evict earlier dismissals. Local
  crash cards use one dismissal ID per program name and signal, and older
  full-path dismissals still apply. **Dismiss group** uses the same eviction
  as single **Dismiss**. The filter is presentation only.
  `CHAIRLIFT_PROBLEMS_FIXTURES` is honored only with
  `--dry-run`, and `problems: page built ...` is a log contract (ADR-0008).
  Missing or unreadable system results must not become an all-clear.
  The window polls the system results file with the system group enabled;
  a change refreshes the lists without starting a report send.
  ChairLift's own problem records go through `internal/selfreport`: its code
  constants are the only spelling of each code, each code has 1 tested call
  site (`TestCodesAreRecordedAtTheirPaths`), and `main` defers
  `RecoverPanic` after `selfreport.Init(version.Version)` outside dry run.
- **Rehearsal is separate from live.** `--dry-run` keeps either window's
  desktop identity but skips MyGo's instance lock and self-report recording.
  GUI caches that honor `XDG_CACHE_HOME` use a temporary directory removed
  on normal exit. Keep that override out of launches for the person: use
  the rehearsal launchers for desktop entries, external links and Settings.
  Do not run package queries that can write during rehearsal, or treat a
  skipped check as an empty inventory. See the
  [write paths](docs/design/overview.md#dry-run-mode).
- **`internal/reporting` is the only sender.** Nothing is sent until the
  per-user consent (off by default, `reporting.Consent`) allows it for the
  current schema data generation, and in Ask mode only the Report dialog
  sends. The dialog shows `Report.Text()` and posts the same `Report.Body`
  bytes. `internal/reporting` is the only production importer of `net/http`
  and the only non-test Go file that names `report.frostyard.org`
  (`internal/installcheck/reporting_test.go`); `internal/problems` must not
  import it. One lock (`reports.lock`) keeps the GUI and `chairlift
  --send-pending-reports` apart; the budget is 20 reports in 24 hours, 1
  weekly count, and the first failure pauses automatic sending for 24 hours.
  A kind `crash` report is never sent in phase 2: the sender refuses it
  before any network call and the page offers no Report button for it. The
  endpoint comes from `problems_reporting_group.endpoint` only in an
  administrator-owned file (`config.Config.ReportEndpoint`); the
  user-writable development fallback must never choose where a report goes.
  `--send-pending-reports` runs before `app.Run` and loads no GTK (MyGo loads
  it only in `App.Run`). The
  first-run Reporting step is optional, keeps ADR-0014's `Steps` and markers
  unchanged, and is guarded by `internal/firstrun` tests in new files.
  Welcome and the Problems page share the inline, keyboard-focusable
  **What is sent** summary. Keep it in step with the report builders and
  the privacy notice; opening the notice is optional.
- **Navigation behavior has one authority.** Page order, titles, icons, and
  the advertised and bound shortcuts live in the pure `internal/navigation`
  package. It decides page visibility from static group configuration and
  the running image's notes: omit a configured page when all of its groups
  are disabled, show What's new only with readable running notes, always
  keep the Overview, and compact Alt+number over visible pages. Help is a dialog (F1), not a
  page, and `help_page` configures its links. The rail selects directly in
  the shell. Palette commands, page links (`Env.Navigate`) and shortcuts go
  through `Main.Navigate`, which applies `navigation.Resolve`. The palette
  posts a chosen command to run once it closes (`Palette.RunPending`); the
  command navigates at once, with no post of its own, so its page shows in
  the frame that runs it (`TestPaletteCommandShowsItsPageWhenItRuns`). The shortcuts
  dialog lists `navigation.Shortcuts` of the same visible inventory, and
  `TestEveryAdvertisedShortcutWorks` presses every one. Do not reintroduce a
  second page or shortcut inventory in `internal/window` or `internal/app`.
  Announce page changes from the shell selection, not from individual navigation
  triggers. Shortcuts, palette commands and links, tiles and buttons that
  navigate through `Main.Navigate` share page-entry focus. Rail selection
  keeps focus in the rail. Entry focus is a fallback and must not override
  an explicit target, such as the Homebrew search field, a tap warning or
  the Firmware section.
  Startup focuses the named Overview region. A redraw that restores focus
  must not scroll. Keep check, reload and feature update
  buttons focusable and busy even when their busy state replaces other content;
  reject repeat activation rather than using MyGo `Disabled`, which removes
  focus. MyGo includes `Tooltip` text in the accessible description; do not
  repeat that help with `Description` or `DescribedBy`.
  Feature chips only open a row and move focus to its disclosure.
  **Feature copy is optional and offline.** Read Snosi's fixed catalogue
  path in the listing worker. Join by ID only for image definitions from
  updex; a missing file or entry leaves the updex copy in place. The
  catalogue never controls availability, status or the ID sent to a job.
  Show authored program names only in the open row; a missing or invalid
  `programs` list leaves the rest of the copy intact. Do not infer programs
  from IDs or links. See [ADR-0027](docs/adr/0027-read-written-feature-copy-from-the-image.md)
  and [ADR-0031](docs/adr/0031-show-authored-programs-in-feature-details.md).
  A feature toggle's saved-setting reply is not proof of success. Use the
  fresh listing for its on/off result, and only that feature's fresh status
  for a restart hint. The switch means enabled and not masked, not running or
  visible. The on count and **On now** strip exclude a switched-on feature
  only when the current successful check for it finds no version and a
  readable listing shows no component linked or merged. Do not turn it off
  or treat a missing or failed check as that answer.
  An off feature whose extension is still merged says on its row that it keeps
  running; name the restart only when no component is linked for the next boot
  and every state was read.
  Return from a feature confirmation to its list switch; use that switch
  if a focused chip or update button disappears. Keep a row's disclosure
  state and focus across refreshes without scrolling. Return from Apps Install, Uninstall, Pin, Unpin and Brewfile
  export confirmations to the originating button when it is still present,
  without scrolling. This includes **Install selected apps** in **Not installed**.
  Keep these buttons focusable while busy and reject repeat activation;
  canceling restores action availability before the redraw. Canceling the
  Maintenance Go back confirmation or canceling/refusing its administrator
  password prompt restores focus without scrolling if the button still names
  the same Snow. The first-run wizard shares its visible
  step headings with its spoken introductions.
  Connectivity starts a fresh worker check on every entry, not on Welcome.
  Back remains usable during a check and an abandoned check must not publish
  into a later visit. When a check ends, Next takes focus only if focus is
  still on Back or Check Again after a retry; focus the person
  moved elsewhere stays put. Offline users can retry or continue without
  starter apps.
  The Apps step counts the apps that Progress will install. It offers **Install**
  when the selection is nonempty and **Next** otherwise. Progress labels an
  app **Installing** only while its action runs.
  Welcome uses the focused Start button's accessible
  description so it is available when a screen reader attaches after the
  first frame; unrelated redraws must not repeat later introductions.
  Announce console opens and closes from the shell's shared open state,
  without moving focus or reading lines.
- **Launcher actions only open pages.** `data/org.frostyard.ChairLift.desktop`
  keeps `Exec=chairlift-wrapper`, `Name`, `Icon` and `Keywords`, and offers
  `Actions=check-for-updates;features;`. Their `Exec` passes only
  `--check-updates` or `--features` through `chairlift-wrapper`; the switches
  live in `internal/launchmode`, and `Main.ApplyLaunch` resolves the page with
  `navigation.Resolve`. Check for updates opens Updates and runs that page's
  own Check now (no download); Features opens Features. Neither action
  installs, restarts or changes anything. A page the configuration hides
  leaves a normal launch with no error, and closes nothing. MyGo's
  single-instance lock forwards a later launch's command line, so an open
  window applies the same switches; a dry run keeps its separate window. When
  the target page is visible, a second launch deliberately differs from the
  window's navigation shortcuts, which leave an open overlay open and the
  page unchanged: a dialog waiting for a decision (a confirmation or the
  Problems page's Report dialog) is left exactly as it is, with no
  navigation, no check and no focus change, and is never answered or
  canceled; the dismissible overlays (command palette, Help, Keyboard
  shortcuts, About) close the normal way first, then the page opens. A switch
  that arrives before the main window exists is kept and applied when it
  opens.
- **Terminal and font setup are opt-in.** Shell setup belongs on the
  corresponding Bundles row and uses the existing marked line in Bash,
  Zsh or Fish. Only a confirmed Add or Remove edits a suitable startup
  file; managed files stay copy-only. Consent to add the line names the
  installed saved and newly selected shell tools it can activate. Never add
  it with no choice to activate or present a saved link without the line or
  an installed tool as active. Fonts setup ignores terminal launcher IDs
  with no host schema and changes only the desktop monospace setting, after
  persisting its prior user value or unset state. Off stays available without
  the Fonts Brewfile and restores only while the current value is still
  Snow Manager's exact write. Never edit a terminal profile. Optional icon
  links require the setup line and matching tool choice. For icon eligibility,
  strip the font size and match the longest offered family that equals the
  remaining text or starts it with a following space. This match is not used
  to decide whether to restore a saved font. Font and icon actions never
  edit the line.
- **Homebrew tap and package trust are separate.** Checks exclude individually
  trusted packages only when their trust matches the tap’s current address. A
  name-based entry does not cover a custom remote, except for a tap with no
  Git remote (an explicit null `remote`), whose entry is its name. Trust actions grant trust
  to the listed packages, not to the whole tap. The banner
  button names one package or counts several. A failed or unreadable package
  trust listing leaves trust unknown and withdraws the tap warnings and actions.
  The Apps Installed tab links to the Updates warning only while there are
  known packages to trust; the link does not grant trust. A confirmed
  live success reloads the installed inventory through `Brew.RefreshApps`.
  Failure, cancellation and dry-run previews do not reload it.
- **Installed Apps confirmations reserve the row without showing work.**
  Homebrew Pin, Unpin and Uninstall and Flatpak Uninstall block competing
  mutations on the row while the question is open, including across an
  inventory reload. Cancel and Escape release the reservation without
  starting a job. The table and inspector do not show Working for the
  reservation; confirming starts the existing job.
- **Homebrew update badges are Apps-only matches.** Match formulae by
  kind, known tap and short name; an unknown tap on either side means no
  Apps badge or Update button. Match casks by kind and exact reported name
  without requiring cask source or `outdated` evidence from `brew info`.
  Tap names are distinct from custom-remote trust addresses. Do not use
  badge keys to qualify mutation arguments, key jobs, or remove Updates
  rows.
- **Homebrew update actions preserve known state.** Per-package upgrades and
  the top-level metadata update use `internal/views/actionstate` gates before
  spawning work. Failures and dry-run previews restore their controls without
  changing rows or counts. A live package success removes a row by the
  reported upgrade name and refreshes; a failed refresh preserves that last
  known row/count state instead of replacing it with an invented zero.
- **Installed Flatpak presentation is local and scoped.** Publish rows and
  finish the inventory load before reading names or decoding artwork. Load
  presentation off the UI thread for enabled installations only, with no
  network requests, and publish it only on the current inventory generation.
  The list and inspector share the same name and bitmap, with the inventory
  name (or ID) and a letter tile as independent fallbacks. Try only exported
  PNGs and PNGs from the local Flatpak AppStream cache, in that order. PNGs
  with no visible pixels fall through; SVG-only artwork leaves the letter
  tile. Artwork never changes the row's identity. This does not enrich the
  first-run or Not installed lists.
- **Automatic app updates are Snow's per-account schedule.** In the Flatpak
  Updates card, read the running user timer and Bazaar's explicit Manual
  opt-out. Rehearsal has no control, and a missing vendor unit is not Off.
  Queue changes, then read the effective state back even after a failure.
  Only an explicit turn-on confirmation can clear Bazaar's opt-out; reset
  the key, never set Bazaar to Automatic. Do not start the updater directly,
  add authorization, or change manual updates.
- **The phone link is a separate per-account opt-in.** Features offers a switch only
  for Snow's guarded copy in a live GNOME session, not in rehearsal or first
  run. A different copy is shown without a switch. Only an explicit turn-on
  confirmation can opt in; turn-off does not ask. Use Shell's per-extension
  methods and change only the tile's own key.
  Never enable all add-ons, change a home copy, or start the service directly.
  Allow up to 15 seconds each for the Shell selection readback and the tile
  write; don't repeat the mutation. Retry failed selection reads within the
  window. Refresh the card after a failed change and clear its failure line
  when a check observes a different state. All four settings must
  allow it and its own TCP and UDP listeners must be present before the
  switch says On. Keep the card out of updex's counts.
- **Flatpak row mutations are scoped.** Update and uninstall take the app
  ID, branch (including `stable`), and user/system installation from the row.
  Never use a bare app ID or infer the branch from the row key. When Snow
  Manager names an app in its own result messages, job titles, Updates row job
  errors or Recent activity titles, it uses the reported app name (or its ID
  when no name is known), adding only the branch, installation, ID or combination
  needed to distinguish known copies. An unreadable post-update commit read uses
  that captured name in the toast and row error and keeps its cause; diagnostic
  logs keep the ID. Rows, removal questions, activity details
  and errors from Flatpak itself keep their existing identity text. These
  naming rules do not apply to Homebrew.
- **Flatpak update reloads are generation-guarded and preserve known
  state.** `Flatpak.loadUpdates` (`internal/views/flatpak.go`) takes an
  `actionstate.RefreshGate` generation on the main thread and every publication
  checks it, so a stale reload never replaces newer rows or counts.
  `flatpakstatus.ReconcileUpdates` merges each answer into the last known rows:
  a successful installation query replaces that installation's rows; a whole
  query failure keeps them; and a `RemoteError` keeps rows from its named
  failed remotes while replacing the healthy remotes' rows, including with an
  empty answer. An unknown origin stays because it cannot be matched to a
  healthy remote. When neither installation returned a usable answer
  (`flatpakstatus.Result.Authoritative == false`), the load keeps all the last
  known rows and count through `actionstate.OutdatedRefresh` and only reports
  that the check failed. A fully good check replaces everything. Because a
  partial load keeps unanswered rows, the per-app update button never waits for
  a reload to replace it: a failure or dry-run restores it, and a verified live
  success removes its row and decrements the Flatpak count before the reload, so
  the installed row does not return. Flatpak success requires the active commit
  read with `flatpak info --show-commit` to change, never merely a version change
  or a zero exit. An unchanged commit keeps the row, writes no Recent activity,
  starts no reload and says plainly that the app was not updated; an unreadable
  later commit says the outcome is unknown rather than guessing a cause. Single
  Update, Update all and Update everything all use this verification. A live
  uninstall removes the app's update row too and, when an update check is in
  flight, starts a newer one, so the older
  check (begun before the uninstall) cannot list the app again. Derive status
  text from the remaining rows without losing any check failure. An uninstall
  job has its own key so Updates never displays it as an update.
- **Homebrew application actions are typed and refresh-safe.** Search queries
  both formula and cask namespaces and carries the result kind into
  `brew install [--cask]`. A failed search logs its full diagnostic and shows
  `appsBrewSearchErrorMessage`; trust refusals keep their established text.
  Search and installed-package refreshes use separate
  `actionstate.RefreshGate` generations; stale workers must not replace newer
  rows. Confirmed installs use an `actionstate.Gate`, restore controls on
  failure/dry-run, and refresh installed rows only after a live success.
  Installed formula/cask rows likewise confirm uninstall, formula rows confirm
  pin/unpin, and every row shares one gate across its mutation controls so
  actions cannot overlap. A live success completes the old controls and starts
  a generation-guarded inventory refresh; failure or dry-run restores them.
  A refresh whose list of that kind failed keeps the completed controls
  (`brewKeepRows`); only a list that loaded resets them. An inventory failure
  keeps its full diagnostic in `AppsStatus.Err` and the log, while Apps shows
  `appsBrewErrorMessage` and a busy-safe **Try again** button that reloads only
  Homebrew. A failed inventory is not counted and does not establish an empty
  Apps list. Keep the loading line hidden while the error row is present and
  reserve the tab bar's slot so **Not installed** can appear without moving the
  retry's focus path. After a successful retry, move focus to **Refresh
  installed apps** only if it was still on **Try again**. Trust refusals and
  `brewOtherAccountText` keep their established text.
- **Update counts have one owner per source.** Each update source
  (`views.UpdateSource`: system image, features, Flatpak, Homebrew, firmware)
  owns its items, held items included. A verified live success removes its item
  before any reload; a failed reload keeps the last known items. Features retire
  only `ClassUpdated` outcomes of a successful live run; a failed or dry run
  retires nothing. Their completion markers survive failed checks and reset
  only on a successful current-generation check. Do not keep a separate
  counter. A restart-ready image stays outside the count. With no counted
  updates, the Overview figure shows Ready without replacing its existing
  status note, and the status bar says Restart to finish, or Shut down to
  finish when firmware needs a shutdown. With counted updates, the figure
  keeps their count and note; the deployment chain and the separate ready
  status button describe the image. The announcement for
  a user-requested check uses the finished Updates header or the Features
  result, even if the user has moved to another page. All manual update-check
  entry points share this tracker;
  automatic refreshes do not register announcements. **Check now** does not
  queue a download: it re-reads local image status and checks the other update
  sources. When the image has not been checked, the Overview links to the
  System image card, where **Check and download** can start staging. Restart
  instructions are text only, and the rollback guide is not evidence that a
  previous image exists.
- **What's new is read-only and offline.** `internal/whatsnew` reads Snosi's
  fixed files; no commands, writes or network calls belong in it. The
  running image file sets page visibility before shortcuts bind. Use a
  digest-matched sidecar only for a staged deployment that can apply;
  readable bootc status takes priority over the stager's local records.
  With both bootc groups off, What's new may take a private startup snapshot
  but must not publish shared deployments or stager activity. Missing staged
  files or package history must not hide the running notes
  or invent a package diff. Label boot history as package changes, not
  updates: the same comparison can show a return to a previous image. The
  System image card's link counts new note IDs, not packages or updates.
  Expose each package row as one static text label with the name, version
  change, and boot day or next-restart context.
  See [design](docs/design/overview.md#whats-new).
- **Config-driven visibility is real.** Any group can be disabled in config
  (`config.IsGroupEnabled(page, group)`), so its widgets may never be
  constructed. Code that runs after an async action must not assume a widget
  from another group exists — nil-guard cross-group widget access. In
  particular, `brew_bundles_group` is independent of `brew_group`; bundle
  discovery and installs must not assume the formulae/casks expanders exist.
- **Configuration precedence fails closed.** Only a missing candidate advances
  to the next configuration search path. A dangling symlink is present, not
  missing (`Load` checks it with `Lstat`), so it is authoritative and fails
  closed. The first file that exists is authoritative: read, YAML, or schema errors must disable every configurable
  group, emit the `CONFIGURATION ERROR` diagnostic, and show a warning that
  stays until dismissed. Fixing the configuration takes a restart.
- **CI actions are immutable.** Every external `uses:` reference under
  `.github/workflows/` (and `.github/actions/`, if added) must use a full
  40-character commit SHA with a trailing `# vX.Y.Z` comment, or `# vX.Y` when
  upstream's release tags have 2 parts; a major-only `# v7` is not enough. A
  frostyard/core reusable workflow needs only a comment that names the core
  commit on `main`. Each action keeps 1 SHA across every file, so update every
  copy together. Local actions referenced with `./` are exempt.
  `TestWorkflowActionsUseImmutableCommitSHAs` enforces all of this
  repository-wide (core ADR-0021, ADR-0090). Other tests check an action by its
  name and the 40-hex form, never by a SHA written in the test (core ADR-0088).
- **Debian packages publish only through frostyard/apt-publisher.**
  `.github/workflows/release.yml` runs on tag pushes. GoReleaser creates the
  GitHub release, then `actions/attest-build-provenance` attests
  `checksums.txt`, the archives and every package. The last step sends a
  `publish-deb` `repository_dispatch` to `frostyard/apt-publisher` with the
  repository and tag, authenticated by `APT_PUBLISH_TOKEN`. That step has no
  guard and is not `continue-on-error`
  ([frostyard/core ADR-0055](https://github.com/frostyard/core/blob/main/docs/adr/0055-publish-debian-packages-through-the-apt-publisher.md)).
  apt-publisher verifies each `.deb` against this tag's provenance and
  publishes it. It then dispatches `build` to the image repositories
  registered for chairlift
  ([ADR-0056](https://github.com/frostyard/core/blob/main/docs/adr/0056-rebuild-images-after-apt-publication.md)).
  No chairlift workflow holds signing or R2 credentials or dispatches `build`
  itself, and `snapshot.yml` publishes only the rolling `dev` prerelease, never
  to the APT repository. apt-publisher refuses a release containing a `.deb`
  whose package name is not registered for `frostyard/chairlift` in its
  `config/producers.tsv`, so register a new deb-producing `nfpms` entry there
  first. `internal/installcheck/release_workflow_test.go` pins this contract.

## Documentation

All documentation lives in the `docs/` tree, in frostyard/core's
four-category shape (core ADR-0025; the former `yeti/` AI-docs directory is
folded in). `docs/README.md` carries the category table, the index of every
doc, and the conventions — new docs start from their category's
`TEMPLATE.md`, and adding a doc means indexing it there:

- `docs/adr/` — why: repo-local decisions, immutable once accepted. Org-wide
  decisions go to frostyard/core instead, per
  [docs/org-adrs.md](docs/org-adrs.md).
- `docs/design/` — how it fits together: living architecture docs. The entry
  point is `docs/design/overview.md` (formerly `yeti/OVERVIEW.md`); read it
  and `docs/design/package-managers.md` (formerly `yeti/package-managers.md`)
  for architecture, patterns, and decision rationale before working. Write
  them to be maximally useful to an AI agent understanding the codebase —
  detailed architecture and rationale rather than user-facing guides.
- `docs/specs/` — exact contracts, changed only alongside implementing code.
- `docs/plans/` — phased plans with "Done when" outcomes.

After any change to source code, update relevant documentation in `AGENTS.md`,
`README.md`, and `docs/`. A task is not complete without reviewing
and updating relevant documentation. For behavior, configuration, dependency,
or install-layout changes, also follow
`docs/documentation-consistency.md`; current-state claims must be checked
against source/config/go.mod rather than copied from historical plans.

**.knowledge/ directory** is the repository's cross-session knowledge index.
Read `.knowledge/README.md` before working so prior corrections, handoffs,
durable lessons, and architecture guidance are discovered from their canonical
locations instead of duplicated into competing stores.

**.memory/ directory** is the repository's committed correction store for AI
agents. Read `.memory/README.md` and any learning artifacts in that directory
before working. Record verified corrections there when a session establishes
that a prior belief about ChairLift was wrong, and promote stable rules into
this file, `docs/design/engineering-lessons.md`, or `docs/design/` as appropriate. Never record
secrets or personal data because the directory is version-controlled.

## Learned lessons and skills

- **Lessons.** Read
  [docs/design/engineering-lessons.md](docs/design/engineering-lessons.md)
  before planning, implementing, or reviewing changes. Its rules (load UI
  libraries late, gates that run only `internal/` tests, tag-aware YAML
  key identity, a check for every collection entry, and others) are binding
  guidance, not suggestions. Code comments link its anchors; keep them stable.
  Add a lesson there when a defect or review shows a rule that a test cannot
  enforce; add a record file under `.memory/corrections/`.
- **Skills.** `.agents/skills/` holds the skills that frostyard/core syncs
  (core ADR-0026; each has a `.synced-from-core` marker: edit it in core, not
  here) and `TEMPLATE/` for a repo-local skill. `.claude/skills` is a symlink
  to it. `.agents` stays a real directory: core's sync follows an `.agents`
  symlink to its target. A sync pull request whose branch predates a skills
  layout change writes to the old path, so update it from `main` and check
  CI again before the merge.
  `internal/installcheck.TestSyncedSkillsLiveInAgentsSkills` fails when
  `.agents` is a symlink or a `.synced-from-core` marker lies outside
  `.agents/skills/<name>/`.
- **Working rules.** Run focused tests while you iterate and `make ci` before
  you push. Review `git status` and `git diff` for unrelated or generated
  files. When a review names a class of defect, fix every instance of the
  class, not only the one it quotes. Report exactly which checks ran; when a
  check cannot run, give the command and the reason. A fact carried from an
  old document or a research report becomes current-state text only after
  you read every call site it describes (`git grep` the function); a
  plausible claim about where a value comes from is not evidence. A doc that
  describes a dependency's field or rule follows its writer and its reader in
  the pinned source (every branch: optional, carried and fallback values), not
  only the field's doc comment
  (`.memory/corrections/2026-11-28-pr-337-updex-last-ok.json`).

## Security and risk paths

- Report vulnerabilities as `SECURITY.md` says (GitHub private vulnerability
  reporting).
- `.github/risk-paths.json` lists the high-risk paths (core ADR-0068, amended
  by ADR-0078): schema version 2, where each entry is a glob with a level, and
  `default_level` (L3) covers a path that no glob matches. The governance files
  (`Makefile`, workflows, the template gate, the risk list) are L2; the tool
  pins, `.svu.yml`, `.goreleaser.yaml`, the release-notes scripts
  (`scripts/changelog.mjs`, `scripts/release-notes.sh`), the licence notice
  generator (`scripts/license-notices.py`), the PolicyKit policy
  (`data/*.policy`) and the installed wrapper script are L1. The
  `risk-paths.yml` caller, workflow name `PR triage`, runs core's
  `pr-triage.yml` on every pull request (core ADR-0077, ADR-0078). It adds one
  level label `level:L1` to `level:L4`, from the list at the base, and
  `risk:high` for L1 and L2. It also removes `ready-for-human` when the head
  moves after the label. Keep the list in step when a release, install or
  privileged path is added.
- The PR template's `## Risk tier` section takes the tier from
  [docs/risk-tiers.md](docs/risk-tiers.md).

## Org-wide decisions

Org-level conventions this repo follows are recorded as ADRs in
frostyard/core — see [docs/org-adrs.md](docs/org-adrs.md) for the list that
binds this repo. Change the ADR (in core) before changing behavior it covers.
