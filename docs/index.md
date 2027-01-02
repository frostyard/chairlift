# Snow Manager

Snow Manager (ChairLift) is the command center of [Snow Linux](https://github.com/frostyard/snosi): a system-management app written in Go on [MyGo](https://mygo.egoist.dev), which draws its own widgets on GTK 4 loaded at run time — no CGO. One window manages the system image (bootc), system features (via updex), Flatpak apps, Homebrew packages, device firmware (fwupd), the problems recorded on the computer, and cleanups.

The UI is YAML-configuration-driven, making it portable to other Linux distributions by toggling feature groups on or off ([CONFIG.md](https://github.com/frostyard/chairlift/blob/main/CONFIG.md), [reference](reference.md)).

The user guide is on frostyard.org:
[frostyard.org/docs/tools/chairlift](https://frostyard.org/docs/tools/chairlift/).
This page is the user-facing overview in the repository. Contributor- and agent-facing
documentation — architecture, ADRs, specs, and plans — is indexed in
[docs/README.md](README.md), with
[docs/design/overview.md](design/overview.md) as the architecture entry
point.

## The window

The window is a command center: a top bar with a command palette (Ctrl K),
a left rail, a console that shows the commands Snow Manager runs
and their output (Ctrl J), and a status bar with the running image, the
running job, the updates and problems waiting and the free space. Every
change runs in one queue, one at a time. Installs, uninstalls, pins, feature
toggles, tap trust, bundles, cleanups and firmware ask first; updates start
when you click them.

| Page | Description |
|------|-------------|
| **Overview** | The system image with **Running now** and **Ready for restart**, the date of the other Snow when known, and its one main action (Check now, Update everything, or Review), figures for updates, problems, features and free space, live processor and memory use, the disk, the system details, and what Snow Manager changed recently. Always shown. |
| **Updates** | One update run across every source — the system image (shown as ready when a restart will apply it), features, Flatpak, Homebrew and firmware — drawn as a pipeline, then a card per source. "Update everything" leaves out held packages and firmware, which installs device by device after a confirmation. Homebrew trust banners offer to trust one named package or a count of packages, not a whole tap. If Snow Manager cannot check trust, it says so instead of showing those banners. On Snow images with the timer, **Update apps automatically** controls Snow’s background Flatpak checks for this account, without changing manual updates. |
| **What's new** | Read Snow or Snowfield release notes offline, by day. If an applicable staged image has new notes, the System image card links to this page. Package changes are shown when the image provides the comparison data. The page is hidden on images that do not have readable notes. |
| **Apps** | Installed: Flatpak apps and Homebrew formulae and casks in one sortable, filterable table, with an inspector to update, open, pin or unpin, and uninstall. Homebrew update badges match formulae by name and tap, and casks by name. Bundles: the Lodge command offer and curated Brewfiles to install, with **Set it up** for supported terminal and Fonts choices; a saved font choice can be turned off even if its Brewfile is missing. Search Homebrew: Homebrew search and install, pointing to Bazaar for apps with a window whenever the Apps page shows **Open Bazaar**. If Homebrew cannot list installed packages or complete a search, Apps shows plain words instead of the full error text while the log keeps the full diagnostic for a report. If Homebrew skips installed packages that still need trust, the Installed tab links to the Homebrew warning on Updates. Once you confirm and trust those packages, Snow Manager reloads the Homebrew list. Trust refusals and another account's Homebrew keep their own explanations. Not installed: missing defaults from the image’s core list and the first-run starter list, when available. Check the ones you want and select Install selected apps. Core apps install for everyone if allowed, otherwise for your account only when the user Flatpak group is enabled. Starter apps install for your account only. If you are offline, connect and try again. The software center (Bazaar by default) is for finding other Flatpak apps. |
| **Features** | Turn extra apps and tools on or off, and check for updates. After a change, Snow Manager checks the switch setting. A switched-on feature that is not installed or running is left out of the on count if a completed check finds no version for this Snow. |
| **Problems** | Problems recorded on this computer — Snow's system checks (`snosi-health`), crashes of your programs, and frostyard app problems — each with a hint, Copy details, Dismiss and Report…. Reporting is opt-in and off by default; then each report is either shown before it is sent or sent automatically, at most 20 a day plus one weekly count ([ADR-0015](adr/0015-problems-page-and-opt-in-reporting.md), [specs/problem-reporting.md](specs/problem-reporting.md)). |
| **Maintenance** | Clean up Homebrew, remove unused Flatpak runtimes, and run the configured maintenance scripts, one at a time or with Clean everything. See free space and deployments, and choose an older installed Snow on supported images. |

Overview and Maintenance can name the other installed Snow by date. On
supported images, Maintenance’s **Go back to Snow of…** button can name the
older build even before the first image check, and Overview names the same
Snow by date. While the return is queued, neither page says you can go back.
Both pages show that Snow under **Ready for restart**, or say **unknown
version**. The Deployments card also shows the restart notice.
**Help** and **Maintenance → Deployments** link to the [guide for going back](https://frostyard.org/docs/images/install-update/#roll-back).

**Check now** looks for app, feature and firmware updates without downloading
any updates. It only reads the last system image result. To check the system
image itself, use **Check and download** in the System image card on Updates.
If Go back is queued, restart first.
A dry run skips Flatpak and Homebrew checks.
When an update needs a restart, use the system menu at the top right of your
screen: open the power menu and choose **Restart**.

A configurable page is omitted when all of its groups are disabled. What's
new instead follows the running image's notes. The Overview always shows. **Help** is a dialog (F1, the main
menu or the palette) with links to the Frostyard documentation
(`https://frostyard.org/docs/`) and the issue tracker by default. It shows a
Community Discussions link only if a chat URL is configured. **About Snow
Manager** and **Keyboard shortcuts** are dialogs too.

## Keyboard Shortcuts

| Shortcut | Action |
|----------|--------|
| `Alt+1` … `Alt+N` | Open the first through Nth visible page in rail order; omitted pages leave no gaps. What's new moves the shortcuts below it by one when it appears. |
| `Ctrl+K` | Command palette |
| `Ctrl+J` | Show or hide the console |
| `Ctrl+R` | Check app, feature and firmware updates; read the last system image result |
| `Ctrl+?` | Keyboard shortcuts dialog |
| `F1` | Help |
| `Ctrl+Q` | Quit |

## Command-Line Flags

| Flag | Description |
|------|-------------|
| `--dry-run`, `-d` | Open a separate preview window without saving changes. Flatpak and Homebrew checks are skipped; the console shows previewed actions. |
| `--first-run` | Open the first-run setup window (application ID `org.frostyard.ChairLift.FirstRun`) instead of the main window. `chairlift-first-run` starts it once per user; ChairLift ships no autostart entry ([ADR-0014](adr/0014-first-run-mode.md)). |
| `--check-updates` | Open Updates and run its **Check now**: check app, feature and firmware updates and read the last system image result, without downloading anything. Used by the launcher's **Check for updates** action. |
| `--features` | Open Features. Used by the launcher's **Features** action. |
| `--send-pending-reports` | Send the problem reports that your consent allows, then exit; no window. |

When you right-click Snow Manager in the app grid or dash, the launcher offers **Check for updates** and **Features**. Either action opens the usual window when the configuration hides its page, with no error and with nothing closed. With the window already open and the action's page visible, the action closes the command palette, Help, Keyboard shortcuts or About first, and leaves a confirmation or the Report dialog exactly as it is.

## Optional Dependencies

Runtime visibility depends on the group:

- the system image source requires Snow’s SystemImage service or the legacy bootc stager;
- the firmware source stays out of the Updates page until `fwupdmgr` is
  installed;
- the Flatpak and Homebrew update sources, their kinds in the Apps table,
  and their cleanups are left out when the tool is not installed;
- when Homebrew belongs to another account and yours cannot write to it, the
  pages say so and offer no Homebrew actions;
- the Homebrew trust banners show only when the check finds installed packages still to trust;
- the Features page says that the feature manager is not available when
  updex has no features here.

Page omission is separate and static: it depends only on which groups
configuration enables, not on runtime tool availability.

| Tool | Used For |
|------|----------|
| Homebrew | Package management (formulae, casks, bundles) |
| Flatpak | List, update and uninstall installed apps. Install missing core and starter apps in **Apps → Not installed**; use the configured software center for other Flatpak apps. |
| fwupd (`fwupdmgr`) | Firmware updates |
| bootc + Snow’s SystemImage service (or the legacy stager) | System image updates that apply on restart |
| Updex | System feature toggles and updates |
| System monitor | Overview opens the first installed configured monitor: GNOME System Monitor or KDE System Monitor by default |

The window itself needs GTK 4 (4.14 or later) and Pango at run time. MyGo
loads them when the window opens. It draws with Vulkan on a GPU; without
one, GTK draws with its Cairo renderer on the CPU.

## Installation

Each [ChairLift release](https://github.com/frostyard/chairlift/releases)
provides `frostyard-chairlift_<version>_<arch>.deb` for `amd64` and `arm64`.
Download `checksums.txt` from the same release and verify the package before
installing it:

```bash
package='<downloaded-package-filename>'
grep -F "  $package" checksums.txt | sha256sum --check - && sudo apt install "./$package"
```

For other Linux distributions, use the Homebrew cask or
[build from source](#from-source).

Tag releases also publish the `.deb` packages to Frostyard's APT repository,
`https://repository.frostyard.org/debian/`, for Debian 13 (`trixie`) and
Debian 14 (`forky`). Snow Linux images install ChairLift from there. The debs
need `frostyard-updex` 2.6.1 or later from the same repository.

The full `frostyard-chairlift` package includes the GUI, desktop assets, PolicyKit policy, and package-maintainer
configuration. For distributions that install the GUI through a user-scoped
Homebrew cask, releases also provide a `frostyard-chairlift-system-integration`
`.deb`. It installs the PolicyKit policy and
maintainer configuration without installing the GUI. It intentionally
conflicts with the self-contained `frostyard-chairlift` package. Both packages
depend on the system's pkexec provider. Privileged actions also need a running
PolicyKit authentication agent in the desktop session. Bootc staging uses Snow’s SystemImage service. On an older image without
the service it can use a trusted `/usr/libexec/bootc-update-stage` helper;
the integration package supplies neither updater. Updating features needs updex's service from updex
2.5.0 or later, and turning them on and off from 2.6.0 or later, both on systemd 262
or later. The debs do not require that version of systemd.

Both debs carry the project licence at `/usr/share/doc/<package>/copyright`.
The full deb keeps `THIRD_PARTY_NOTICES.txt` beside it. The release archives
also include that file and `LICENSE`.

### From source

```bash
make build
sudo make install
```

`make build` produces two binaries in `build/`, both built with
`CGO_ENABLED=0`:

- `chairlift` — the main application (a MyGo production build: no inspector,
  no automation plugin)
- `chairlift-first-run` — pure-Go first-run gate; it loads no UI library

`make install` installs binaries, desktop entries (including the first-run window’s hidden entry), icons, PolicyKit policy, and maintainer configuration defaults to `PREFIX`
(default `/usr`), and no autostart entry. The maintainer configuration is installed at
`/usr/share/chairlift/config.yml`; `/etc/chairlift/config.yml` is reserved for
administrator overrides and is never created or overwritten by ChairLift's
source or nFPM packages.

PolicyKit integration requires the default prefix: `polkitd` reads `.policy`
files only from `/usr/share/polkit-1/actions`. Under any other
`PREFIX` (for example `make install PREFIX=$HOME/.local`) the policy lands
outside the system actions directory. Feature changes and updates do not depend
on `PREFIX`: they use updex's own socket and policy. ChairLift installs no
passwordless PolicyKit rules. `DESTDIR` layers underneath
`PREFIX` for staged installs (`make install DESTDIR=/path/to/stage
PREFIX=/usr`), which is what `.goreleaser.yaml`'s nFPM packaging uses. A
source install made before the `/usr` default is removed with
`sudo make uninstall PREFIX=/usr/local`.

### Development

The [quality dashboard](quality.md) links to live CI, coverage, build-artifact,
and release signals and explains how to reproduce the enforced checks locally.
The [public metrics catalog](metrics/) collects the public, read-only sources
and documents their interpretation and agent-provenance boundaries.

```bash
make run               # Build and run with --dry-run
make dev               # Debug build with race detector
make test              # Run tests (views headless with MyGo's Tester)
make lint              # Run golangci-lint
make build-automation  # A window that mygo-automation can drive and capture
```

Set `CHAIRLIFT_SNAPSHOT_DIR` to make the page snapshot tests write PNGs, for
example `CHAIRLIFT_SNAPSHOT_DIR=/tmp/shots go test ./internal/views -run Snapshot`.
