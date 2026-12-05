# ChairLift Wails v3 port

Port the command center and first-run wizard to FrostUI for Linux, serving org priority 5. Build each window behind a private candidate target and switch both installed launch paths in one release. The [cutover decision](../adr/0019-switch-both-chairlift-windows-to-wails-together.md) covers the release trade-off. The [suite plan](https://github.com/frostyard/frostui/blob/2ae035c5bd4adc01cdcde98db68feb3d4e7f439e/docs/plans/suite.md) owns the shared controls. ChairLift owns the actions a user can take, the reasons actions are unavailable, and the effects on the host.

## Phase 1 — Establish parity and admit the released suite (S + S)

Use ChairLift [1504a62](https://github.com/frostyard/chairlift/tree/1504a627c024c29097517de5869ff7856357df7e) as the initial inventory. [Issue #289](https://github.com/frostyard/chairlift/issues/289) records a MyGo X11/Xvfb start and CPU rendering without GL. It leaves KDE and Orca unverified. Those observations describe MyGo only. For every desktop observation below, record the candidate commit, package, architecture, compositor/session, renderer, action, observed result and evidence. Use disposable `minideb:openbot-sandbox` guests for host changes (12 GiB total, at most two VMs).

**Done when** the parity inventory has a reproducible MyGo baseline and an empty consumer resolves both halves of the same released suite commit.

| Step | Repo | Work | Stop condition | Size | Depends on |
| --- | --- | --- | --- | --- | --- |
| P1-S1 | frostyard/chairlift | Capture the six pages and their visibility, first-run branches, package paths, both IDs, and default close outcomes against today's Go fixtures. Record #289's tested and outstanding cases. | A maintainer can replay dry-run startup, a cancelled confirmation, and a first-run dry run from the checked-in fixture instructions. Output identifies the two windows and an untouched marker directory. | S | — |
| P1-S2 | frostyard/chairlift | Record the dependency receipt when FrostUI P5-S8 releases `suite/v0.12.0`. Phase 4's v0.11.0 supplies shells and jobs. Phase 5 supplies the Linux native adapter, page policy and close arbitration. | Observe the published tag. From an empty directory, resolve the Go module and web package through Go and pnpm to its peeled commit. Record the tag, commit and both resolutions. Exercise the conditional-step and footer composition described in Phase 4 against the released exports. If composing the app-owned controls cannot preserve a single accessible rail/footer, record the missing contract upstream and keep admission closed pending a released fix and an approved pin revision. An absent tag leaves this step waiting. | S | — |

## Phase 2 — Prove the Linux host and its boundaries (small to medium steps)

The Wails host serves bundled assets. Go remains authoritative for configuration, operation selection, reports, jobs, markers and all system mutations. The UI sends typed intents. The helper continues validating its fixed paths and arguments under PolicyKit. Keep host content in text nodes, route approved links through the suite opener, and expose only the settings/desktop launchers ChairLift already permits. The release build keeps the suite page policy and network sink on every window.

**Done when** both private entry points open with their distinct desktop IDs, show real Go state after a page reload, and explain a close refusal without interrupting a running operation.

| Step | Repo | Work | Stop condition | Size | Depends on |
| --- | --- | --- | --- | --- | --- |
| P2-S1 | frostyard/chairlift | Add the candidate host, embedded web bundle and matching Go/web pins to the P1-S2 commit. Separate GUI build dependencies from the headless first-run gate and privileged helper. | A Linux sandbox opens both candidate modes under their existing app IDs. Both report the expected suite pin. Gate, helper and CLI help still run without a display. Standard install selects MyGo. | M | P1-S2 |
| P2-S2 | frostyard/chairlift | Wire the suite desktop page policy, approved opener, native chooser and typed settings actions. Preserve the fixed helper boundary. | In both windows, an external navigation and a new-window request leave the app on its page. Only approved link/desktop choices reach the OS. Cancel a chooser and verify zero operations. | M | P2-S1 |
| P2-S3 | frostyard/chairlift | Adapt the serial queue and command log to suite/jobs, its snapshot and sequenced events. Keep real stdout/stderr, dry-run markers, batch order and completion. | An interrupted event stream recovers via snapshot without duplicating a job. Cancel-all spares running unstoppable work. Console filter, follow, copy and clear operate on observed output. | M | P1-S1, P2-S1 |
| P2-S4 | frostyard/chairlift | Route title-bar/compositor close and app quit through each entry point's close rule. Preserve distinct IDs/processes and surface the reason for a refusal. | Test idle, queued-only, stoppable and running unstoppable jobs. Only the last vetoes main close and has no default deadline. In the wizard a held Progress operation vetoes close. After completion either window can quit. Timeout counts as refusal; a refusal leaves the window visible with a reason. | M | P2-S3 |
| P2-S5 | frostyard/chairlift | Use one queued web ConfirmDialog host for structured confirmations. Bind each request to frozen Go action IDs. Keep danger labels, safe cancel default, per-item gates, and the exact frozen action list in Go. | Two queued asks resolve in order. Escape and dismissal have zero effects. When the queue drains, focus returns to its trigger. Changing the selection while an ask is open cannot change what acceptance executes. | S | P2-S1 |
| P2-S6 | frostyard/chairlift | In each GUI process, install a Go signal receiver for SIGINT and SIGTERM before Wails begins handling lifecycle events. Translate each signal into the same role-aware system-quit request. The sole termination path waits for its decision. Keep the receiver installed after a veto; prevent a competing default signal handler or unconditional shutdown from ending the process. | In openbot-sandbox send each real signal to each role's PID in separate runs. Hold an unstoppable main job or a wizard completion, verify the refusal and that the same process/window/work survive, then release the hold and resend. Only now does each process exit cleanly. | S | P2-S4 |

## Phase 3 — Port the command center by behavior (medium steps)

Use the suite CommandCenter, ConsoleView, palette, cards, status, tabs and search. Every row below preserves configuration visibility, dry-run effects and the current disabled reason. Use the [source overview](../design/overview.md) and [package-manager behavior](../design/package-managers.md) to brief each step. The static shell never invents deployment, health or progress figures.

**Done when** a user can perform the six-page dry-run tour in one candidate window, inspect the exact planned work and console output, and return focus to the control that opened a dialog.

| Step | Repo | Work | Stop condition | Size | Depends on |
| --- | --- | --- | --- | --- | --- |
| P3-S1 | frostyard/chairlift | Wire rail, counts, host/current-job cards, status bar, compact palette, menu, Help and About. Share command identity across menu, keyboard and palette. | All six enabled pages are reachable. Overview remains with all groups off. Invalid config leaves a persistent diagnostic. Ctrl+K/J/R/Q, page shortcuts and F1 work; disabled or duplicate palette actions cannot run. | M | P2-S3, P2-S4 |
| P3-S2 | frostyard/chairlift | Port Overview deployment chain, OS details, activity, configured health launcher and live metrics. | A staged image and a rollback deployment appear distinctly. Visible-page sampling stops on navigation away. Missing data and dry-run activity agree with the Go store. | M | P3-S1, P2-S2 |
| P3-S3 | frostyard/chairlift | Port Updates for bootc, updex, firmware, Flatpak and Homebrew. Compute bulk work from the Go source gates. | Held items still count after a bulk update. A failed/late check cannot report everything current. Firmware stays outside the bulk queue and asks per device. | M | P3-S1, P2-S5 |
| P3-S4 | frostyard/chairlift | Port Apps inventories, search, configured store launch and row actions for Flatpak and Homebrew. | Fixtures distinguish user/system Flatpak and formula/cask. A stale inventory cannot resurrect a removed row. Cancelled or failed changes restore controls. | M | P3-S1, P2-S2, P2-S5 |
| P3-S5 | frostyard/chairlift | Port bundle selection, Brewfile preview, export and install. | With bundles enabled and inventory disabled the page works. Preview and confirmed batch match; dry-run records no file change and cancelling a chooser queues nothing. | M | P3-S4 |
| P3-S6 | frostyard/chairlift | Port installed/available Features, blockers and per-feature confirmation. | Failed or dry-run enable/disable restores the original switch. A successful helper result updates only the matching feature. | S | P3-S1, P2-S5 |
| P3-S7 | frostyard/chairlift | Port Problems lists, severity, details and source error/empty states. | Seeded system/application records match the existing readiness fixture. Journal and crash text display literally. Invalid records and missing sources retain their existing diagnostics. | M | P3-S1 |
| P3-S8 | frostyard/chairlift | Port Problems reporting preferences and exact report preview. Keep submission in Go. | Using a local test recipient, the submitted payload matches the approved preview. Decline sends nothing. Opt-in and existing limits survive restart. | S | P3-S7, P2-S5 |
| P3-S9 | frostyard/chairlift | Port Maintenance actions, configured scripts and Clean everything. | The displayed confirmation lists exactly what executes in order, including administrator scripts. Cancel runs nothing; privileged actions still use the fixed helper or their existing PolicyKit boundary. | M | P3-S1, P2-S5 |

## Phase 4 — Port the first-run wizard (medium steps)

Use the suite's controlled Wizard for its frame and running-state rules. ChairLift owns the adapter for the rail, footer and focus. It reads ordered visible step IDs, active ID and allowed actions from the existing Go flow, renders exactly that sequence, and maps Start/Back/Next/Exit to the allowed Go transitions. Compose app-owned navigation and buttons from released controls wherever the frame cannot express them; mount one accessible rail and one footer. On a transition, focus the active heading or Exit on Done. Do not add a Cancel action. Preserve Start and Exit, the availability of GNOME settings, current reporting and application gates, and the existing exit behavior. An early close must leave an unfinished setup eligible to run again according to the current gate.

**Done when** a fresh profile can finish offline, an online profile can select applications, and the next login follows the actual completion markers. A dry run leaves the profile untouched.

| Step | Repo | Work | Stop condition | Size | Depends on |
| --- | --- | --- | --- | --- | --- |
| P4-S1 | frostyard/chairlift | Port Welcome, Connectivity and Style. Wire the visible step rail and footer to Go, including Start, Back and staged scheme writes. | Next waits for the connectivity result, offline can advance, Back retains choices, and focus moves to the next page heading. Preserve the availability of accessibility and Wi-Fi settings actions. | M | P2-S2, P2-S4 |
| P4-S2 | frostyard/chairlift | Port reporting consent and optional Apps selection. | With each gate on/off, Back and Next follow only visible pages. Remove an optional step while navigating: its rail item disappears, Back/Next skip it, and focus lands on the active heading. The privacy link uses the approved opener. Online app/category selections persist on Back; offline omits the Apps step. | M | P4-S1 |
| P4-S3 | frostyard/chairlift | Port Progress and Done, including per-action failures, warnings and expandable errors. Keep marker handling and completion ordering in Go. | While work, the scheme-write drain or marker write is pending, navigation/close cannot interrupt completion. Test marker failure and partial writes against the gate's actual next-login outcome. Done focuses Exit. Dry-run writes neither scheme nor markers. | M | P4-S2 |

## Phase 5 — Qualify packages and switch both entry points (small to medium steps)

Qualify **private, production-shaped packages** with both Wails launch paths before changing the shipped defaults. Use a disposable candidate build profile for this purpose. Keep the production publication path intact until P5-S7. Complete each evidence row on the same candidate revision, or rerun affected rows and record the replacement revision and reason. A missing desktop or screen reader leaves its row open.

**Done when** both installed entry points pass the desktop and accessibility matrix, clean install and upgrade, and a paired rollback. Only then is the release candidate presented for a maintainer-authorized tag.

| Step | Repo | Work | Stop condition | Size | Depends on |
| --- | --- | --- | --- | --- | --- |
| P5-S1 | frostyard/chairlift | Produce private amd64/arm64 candidate packages and archive from production build inputs, with GTK 4/WebKitGTK 6 and the suite's cgo requirements. Preserve the two mutually exclusive package layouts, helper path, policies, desktop entries and ownership of autostart. | Package inspection on both architectures verifies ELF architecture, dependencies and fixed /usr paths, headless gate/help, no app-package autostart, and no overwriting /etc configuration. Snapshot build creates deb/rpm/apk and cask-consumable archives without publishing. | M | P2-S6, P3-S2, P3-S3, P3-S5, P3-S6, P3-S8, P3-S9, P4-S3 |
| P5-S2 | frostyard/chairlift | Automate X11 and software-rendering smoke for both packaged modes. Extend current E2E readiness/Problems fixtures and app-ID checks. | In openbot-sandbox under private Xvfb/D-Bus, both windows show content, report the established log markers and IDs, and accept keyboard input. Repeat on a software-rendered guest without GPU acceleration; record renderer and inspect a nonblank frame. | M | P5-S1 |
| P5-S3 | frostyard/chairlift | Run the packaged pair on GNOME Wayland and KDE Plasma Wayland (Sundog). Record compositor, session, app IDs and evidence for both. | In openbot-sandbox launch each entry from its installed path. Correct identities, working activation, decorations, resize, light/dark, focus restoration, veto during unstoppable work or wizard Progress, and successful close afterward on both desktops. | S | P5-S1 |
| P5-S4 | frostyard/chairlift | Exercise keyboard navigation and Orca on the installed pair. | In openbot-sandbox traverse rail, palette, console, dialog and wizard with keyboard only; capture order, visible focus, safe default, Escape and restored focus. Orca announces Overview, Updates, confirmation title/action, wizard progress and Done/error; record heard output. | S | P5-S1 |
| P5-S5 | frostyard/chairlift | Verify clean package install, upgrade and rollback from real candidate artifacts. | In openbot-sandbox install the deb on Trixie and Forky, start both modes and exercise a dry-run helper action. Upgrade from the last MyGo package and downgrade the pair; config, marker decisions, policy paths and headless help remain usable. Check rpm/apk dependency declarations or document the host prerequisites. | M | P5-S1 |
| P5-S6 | frostyard/chairlift | Verify downstream image and Linux Homebrew cask runtime closure. Record artifact identities and link any necessary downstream change before sign-off. | In openbot-sandbox verify Snow, Snowfield and Sundog image package/file manifests supply the candidate runtime. Install the candidate archive via a local cask with the documented host dependencies and system-integration package; launch both modes. Missing dependencies block the switch. | M | P5-S1 |
| P5-S7 | frostyard/chairlift | Select Wails for both production launch paths in one change. Promote the verified build inputs, update install/release notes and architecture docs, and supersede ADR-0017's toolkit decision. | Compare final package contents and runtime inputs to the qualified pair; rerun affected P5-S2–S6 rows against final artifacts. Both desktop IDs work and both headless binaries run. Record the previous release and recovery steps for both entry points. | M | P5-S2, P5-S3, P5-S4, P5-S5, P5-S6 |
| P5-S8 | frostyard/chairlift | Retire the old renderer, MyGo-only automation and obsolete build flags after the paired switch. Keep all observable regression coverage. | No production or test target imports the retired window toolkit. CI, package comparisons and installed E2E cover both modes at the proposed release commit. Repeat affected matrix rows for this commit and request release authorization only after the final evidence passes. | M | P5-S7 |

## Later / ideas

Shared-kit changes discovered during qualification belong in FrostUI with a reproducer, a released fix and a new reviewed pin if required. Stop the affected step and revise this plan before relying on such a change.

## Open questions

No product decision is outstanding. Desktop, screen-reader and package results are acceptance evidence to collect during execution.

## References

- [Current application architecture](../design/overview.md) and [first-run contract](../adr/0014-first-run-mode.md)
- [Fixed privilege boundary](../adr/0001-fixed-path-pkexec-privilege-boundary.md) and [split package contract](../adr/0006-split-system-integration-package-with-mutual-conflicts.md)
- [FrostUI versions and gates](https://github.com/frostyard/frostui/blob/main/docs/design/suite.md#versions-and-gates) and [MyGo desktop baseline](https://github.com/frostyard/chairlift/issues/289)
