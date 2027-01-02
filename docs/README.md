# Documentation

ChairLift keeps one documentation tree, `docs/`, in frostyard/core's
four-category shape
([core ADR-0025](https://github.com/frostyard/core/blob/main/docs/adr/0025-consolidate-repository-docs-into-docs.md);
the former `yeti/` AI-docs directory is folded in here). Docs are split by
the question they answer:

| Directory | Question | Contents |
| --- | --- | --- |
| [adr/](adr/) | **Why** did we choose this? | Repo-local Architecture Decision Records — immutable once accepted; superseded, never edited. Org-wide decisions go to frostyard/core instead (see [org-adrs.md](org-adrs.md)) |
| [design/](design/) | **How** does it fit together? | Living documents describing the current architecture; [design/overview.md](design/overview.md) is the entry point |
| [specs/](specs/) | **What exactly** is the contract? | Precise, testable interface definitions, changed only alongside implementing code |
| [plans/](plans/) | **When/in what order** do we build? | Phased plans with "Done when" outcomes |

The user guide is on frostyard.org:
[frostyard.org/docs/tools/chairlift](https://frostyard.org/docs/tools/chairlift/)
(core ADR-0084; its source is in frostyard/frostyard-org). This file is the
contributor-facing index of everything under `docs/`.

## Index

### Decisions (ADRs)

Repo-local decisions get the next free number from
[adr/TEMPLATE.md](adr/TEMPLATE.md); org-wide decisions that bind this repo
are listed in [org-adrs.md](org-adrs.md).

- [adr/0001-fixed-path-pkexec-privilege-boundary.md](adr/0001-fixed-path-pkexec-privilege-boundary.md)
  — root mutations go through pkexec at hardcoded absolute paths
  matching the polkit `exec.path`/`exec.argv1` annotations; the helper
  re-validates full argv; no passwordless rules ever ship (amended in part by
  ADR-0020 and ADR-0021)
- [adr/0002-usr-prefix-is-the-only-supported-install-prefix.md](adr/0002-usr-prefix-is-the-only-supported-install-prefix.md)
  — `PREFIX=/usr` is the only supported install prefix (polkitd's fixed
  actions directory, pkexec's absolute path match); `DESTDIR` layers under it
  (amended in part by ADR-0021)
- [adr/0003-two-tier-config-with-fail-closed-semantics.md](adr/0003-two-tier-config-with-fail-closed-semantics.md)
  — `/etc/chairlift` → `/usr/share/chairlift` → dev fallback; only absence
  advances the search; a present-but-broken file disables every feature group
- [adr/0004-configuration-error-diagnostic-vocabulary.md](adr/0004-configuration-error-diagnostic-vocabulary.md)
  — fixed greppable `CONFIGURATION ERROR` log prefix, persistent toast, and
  the stable `ErrorKind` classification vocabulary
- [adr/0005-config-schema-reflected-from-canonical-struct.md](adr/0005-config-schema-reflected-from-canonical-struct.md)
  — the config schema is reflected from `Config`/`defaultConfig()` yaml tags;
  unknown keys hard-error; files are field-by-field overlays (explicit empty
  clears, omitted inherits)
- [adr/0006-split-system-integration-package-with-mutual-conflicts.md](adr/0006-split-system-integration-package-with-mutual-conflicts.md)
  — self-contained `frostyard-chairlift` vs GUI-less
  `frostyard-chairlift-system-integration`, conflicting both ways, for
  user-scoped GUI installs such as the Homebrew cask (amended in part by
  ADR-0021 and ADR-0022)
- [adr/0007-pure-leaf-packages-route-around-untestable-gtk.md](adr/0007-pure-leaf-packages-route-around-untestable-gtk.md)
  — puregotk-importing packages stay test-free; all decidable logic lives in
  headless leaf packages with wiring tests proving the page builders use them
  (superseded by ADR-0017)
- [adr/0008-e2e-readiness-is-a-log-marker-contract.md](adr/0008-e2e-readiness-is-a-log-marker-contract.md)
  — E2E startup readiness is three exact stdout markers polled under
  dbus-run-session + xvfb-run; the log lines are a public API
- [adr/0009-dry-run-output-convention-and-single-decision-structs.md](adr/0009-dry-run-output-convention-and-single-decision-structs.md)
  — per-wrapper `SetDryRun`/`IsDryRun`, fixed `[DRY-RUN]` message prefixes,
  and single tested decision structs gating toast + UI mutation together
- [adr/0010-docs-are-a-ci-gated-artifact.md](adr/0010-docs-are-a-ci-gated-artifact.md)
  — documentation splits into current-state vs historical and is enforced by
  string-matching unit tests; prose is testable
- [adr/0011-unprivileged-feature-check-compares-with-the-booted-image.md](adr/0011-unprivileged-feature-check-compares-with-the-booted-image.md)
  — the unprivileged feature check gives updex a bootc runner that turns a
  root-only `bootc status` failure into the existing os-release fallback, so a
  row can show that it waits for a newer OS image; the root helper keeps the
  real bootc and fails closed
- [adr/0012-firmware-updates-use-fwupds-own-polkit.md](adr/0012-firmware-updates-use-fwupds-own-polkit.md)
  — firmware installs run the unprivileged `fwupdmgr update
  --no-reboot-check <DeviceId>` and fwupd's own PolicyKit actions authorize
  the daemon; ChairLift ships no policy file and no helper for firmware, and
  the group was off by default until a hardware test (that default is
  superseded by ADR-0013)
- [adr/0013-firmware-updates-are-on-by-default.md](adr/0013-firmware-updates-are-on-by-default.md)
  — `firmware_updates_group` is enabled by default after the test on real
  hardware passed (2026-11-03); the rest of ADR-0012 stays
- [adr/0014-first-run-mode.md](adr/0014-first-run-mode.md)
  — `chairlift --first-run` replaces SNOW First Setup: a pure-Go
  `chairlift-first-run` gate, its own application ID, one marker writer that
  also writes first-setup's marker until the dated end rule, no autostart in
  the deb, the `first_run_page` config, and embedded `.po` translations (the
  translations are amended by ADR-0018: the ported catalogs are deleted)
- [adr/0015-problems-page-and-opt-in-reporting.md](adr/0015-problems-page-and-opt-in-reporting.md)
  — a 7th page, Problems, shows snosi-health's system problems, the user's
  crashes and frostyard app records; every value is checked against
  `frostyard.problem/1` again; reporting is opt-in per user (ask each time or
  send automatically, 20 a day, one weekly count, an admin-only endpoint, and
  no `crash` report in phase 2); ChairLift records its own panics and 4 coded
  errors through std `problems`
- [adr/0016-adopt-the-repository-baseline.md](adr/0016-adopt-the-repository-baseline.md)
  — core's repository baseline: the template gate, `make verify`/`check`/`ci`
  with `mise.toml` pins, `ci.yml`, risk paths, core skills in
  `.agents/skills/`, the mill lessons folded into one design doc, and the
  framework trees deleted (amends ADR-0010's historical-docs list; the local
  `make ci` sequence is amended by ADR-0029)
- [adr/0017-mygo-command-center-window.md](adr/0017-mygo-command-center-window.md)
  — the window is a MyGo command center (Overview, Updates, Apps, Features,
  Problems, Maintenance, a palette, a console and a status bar), amended for
  MyGo 1.0 on GTK 4 (views run once and follow signals); puregotk is gone,
  views are tested with MyGo's Tester, the console streams real command
  output through `internal/cmdlog`, changes run in one serial
  job queue, and the UI kit is the `github.com/frostyard/frostui` module
  (supersedes ADR-0007)
- [adr/0018-relicense-mit-and-drop-inherited-translations.md](adr/0018-relicense-mit-and-drop-inherited-translations.md)
  — ChairLift is MIT-licensed (`LICENSE`, the package metadata, the About
  dialog); the first-run translations ported from SNOW First Setup are
  deleted because their translators' license cannot be changed, and the
  first run's sentences are written again; the `.po`
  machinery stays, reads an injectable `fs.FS`, and new catalogs must be
  contributed under MIT (amends ADR-0014's translations)

- [adr/0027-read-written-feature-copy-from-the-image.md](adr/0027-read-written-feature-copy-from-the-image.md)
  — enrich updex's image features with offline copy; keep updex authoritative
- [adr/0019-switch-both-chairlift-windows-to-wails-together.md](adr/0019-switch-both-chairlift-windows-to-wails-together.md) — rejected Wails port; both windows stay on MyGo
- [adr/0020-update-extensions-through-updexs-varlink-service.md](adr/0020-update-extensions-through-updexs-varlink-service.md)
  — extension updates call updex's root service over Varlink, with updex's own
  polkit action and no fallback to the helper; feature updates need
  systemd 262 or later; the other root operations follow later (amends ADR-0001
  in part)
- [adr/0021-change-features-through-updexs-varlink-service.md](adr/0021-change-features-through-updexs-varlink-service.md)
  — turning features on and off uses the same service; ChairLift's root helper
  and its policy are gone; the debs need updex 2.6.1 (amends ADR-0001, 0002,
  0006 and 0020 in part)
- [adr/0022-publish-only-debian-packages.md](adr/0022-publish-only-debian-packages.md)
  — tagged and nightly builds keep both Debian packages and retire RPM and
  APK; release archives and the Homebrew cask stay (amends ADR-0006 in part)
- [adr/0023-install-a-feature-when-turning-it-on.md](adr/0023-install-a-feature-when-turning-it-on.md)
  — enabling requests installation in the same authorized call; the page
  reads back the effective setting and extension status (amends ADR-0021)
- [adr/0024-stage-system-images-through-snows-varlink-service.md](adr/0024-stage-system-images-through-snows-varlink-service.md)
  — system image updates use Snow’s Varlink service; the fixed legacy
  stager remains only on images without the service (amends ADR-0001)
- [adr/0025-leave-boot-entry-cleanup-to-bootc.md](adr/0025-leave-boot-entry-cleanup-to-bootc.md)
  — retire ChairLift’s boot entry cleanup action without rejecting existing
  configuration files or changing other maintenance scripts
- [adr/0026-separate-feature-details-from-switches.md](adr/0026-separate-feature-details-from-switches.md)
  — open details from the feature name or an On now chip, not the switch;
  use the installed catalog's text and links

- [adr/0028-remember-unanswered-update-requests.md](adr/0028-remember-unanswered-update-requests.md)
  — keep at most one unanswered request per update kind and verify what is still needed before drawing a note
- [adr/0029-run-isolated-window-tests-in-local-ci.md](adr/0029-run-isolated-window-tests-in-local-ci.md)
  — run E2E as part of local `make ci` when available; confine test windows
  to Xvfb even from Wayland sessions (amends ADR-0016 in part)
- [adr/0030-go-back-to-snow-through-its-system-image-service.md](adr/0030-go-back-to-snow-through-its-system-image-service.md)
  — select the previous Snow through its authenticated, digest-checked service;
  keep the guide when no target is usable
- [adr/0031-show-authored-programs-in-feature-details.md](adr/0031-show-authored-programs-in-feature-details.md)
  — show the image's optional list of main programs only in open feature rows
- [adr/0032-generate-release-licence-notices.md](adr/0032-generate-release-licence-notices.md)
  — include licence texts in the debs and generate Go notices for each release target
- [adr/0033-keep-bundle-font-setup-separate-from-shell-files.md](adr/0033-keep-bundle-font-setup-separate-from-shell-files.md)
  — keep font and icon changes separate from shell files

### Design

- [design/overview.md](design/overview.md) — architecture entry point:
  purpose, the command-center window and its pages, dependency flow, key
  patterns (the UI thread, the serial job queue, dry run, the console, the
  palette, the status bar, live figures, recent activity), the Problems page,
  the first-run mode, configuration, build and release (formerly
  `yeti/OVERVIEW.md`)
- [design/package-managers.md](design/package-managers.md) — the Homebrew,
  Flatpak, fwupd, bootc, and updex wrappers and their view-layer
  leaf packages (formerly `yeti/package-managers.md`)
- [design/frostui.md](design/frostui.md) — where the frostyard desktop UI
  kit on MyGo lives now (the `github.com/frostyard/frostui` module), and what
  ChairLift draws itself
- [design/engineering-lessons.md](design/engineering-lessons.md) — the
  durable test, configuration-code and documentation rules learned from past
  defects and reviews (formerly the lesson files in `docs/agents/skills/`);
  code comments link its anchors
- [design/mygo-parity-baseline.md](design/mygo-parity-baseline.md) — the
  shipped MyGo behavior: both window IDs, the command-center pages
  and their visibility, the first-run steps, marker and dry-run rules, the
  default close outcomes, both package shapes and the PolicyKit boundaries,
  plus the fixture commands that replay them and what issue #289 leaves open

### Specs

- [specs/next-step-directions.md](specs/next-step-directions.md) — where the
  Fonts and phone link directions point and where the Overview image link goes

- [specs/problems-page.md](specs/problems-page.md) — the Problems page's
  sources and limits, the problems.json outcomes, the validation and
  reportable rules, the merge rule, the dismiss store, the reporting card
  and its Report dialog, the dry-run fixture hook, and the
  `problems: page built` log marker
- [specs/problem-reporting.md](specs/problem-reporting.md) — the opt-in
  sender: the per-user consent file and its schema generations, the sent log,
  the HTTP request and its limits, the automatic and manual run rules, the
  20-a-day budget, the 24-hour pause after a failure, the one-sender lock, the
  admin-only endpoint, and the `--send-pending-reports` exit codes

- [specs/next-start-deployment.md](specs/next-start-deployment.md) — the
  Ready for restart slot on Overview and Maintenance.

### Plans

- [plans/0001-wails-port.md](plans/0001-wails-port.md) — closed without a cutover.

A new plan starts from [plans/TEMPLATE.md](plans/TEMPLATE.md).
The finished plans of past automated runs were deleted with
[ADR-0016](adr/0016-adopt-the-repository-baseline.md); Git history keeps them.

### Process and policy docs (uncategorized, indexed in place)

- [index.md](index.md) — user-facing overview: pages, shortcuts, optional
  dependencies, building and installing
- [reference.md](reference.md) — user-facing configuration/behavior reference
- [quality.md](quality.md) — quality dashboard: CI, coverage, release signals
- [metrics.md](metrics.md) and [metrics/README.md](metrics/README.md) —
  metrics definitions and the public metrics catalog
- [documentation-consistency.md](documentation-consistency.md) — checklist
  for keeping current-state docs in sync with source; defines which docs are
  current-state vs historical
- [risk-tiers.md](risk-tiers.md) — change risk classification used by PRs
- [review-rubric.md](review-rubric.md) — pull request review rubric
- [SECURITY-AI.md](SECURITY-AI.md) — AI security policy
- [org-adrs.md](org-adrs.md) — frostyard/core ADRs that bind this repository
- [prompts/index.md](prompts/index.md) — reusable agent prompt catalog:
  [implement-issue.md](prompts/implement-issue.md),
  [review-change.md](prompts/review-change.md),
  [reconcile-documentation.md](prompts/reconcile-documentation.md)

## Conventions

- **New docs start from their category's `TEMPLATE.md`** (in each directory).
- New repo-local decision → new ADR with the next number; if it reverses an
  old one, mark the old one `Superseded by NNNN` rather than editing it.
  Org-wide decisions become ADRs in frostyard/core plus a line in
  [org-adrs.md](org-adrs.md).
- Design docs are updated in place to always reflect reality.
- Specs change only alongside the code that implements them.
- Cross-links between categories are mandatory in both directions.
- Adding a doc means adding it to the index above.
- Doc-consistency tests in `internal/installcheck` pin literal paths and
  claims in these docs; when docs and tests disagree, update both in the
  same commit.
