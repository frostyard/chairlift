# Configuration Reference

ChairLift is configured via a YAML file that controls which UI groups are visible and their behavior.
The configuration keeps its page names (`system_page`, `applications_page`,
...); each section below says where in the command-center window its groups
show.

## File Locations

Configuration files are searched in order (first found wins):

1. `/etc/chairlift/config.yml` — system-wide (highest priority)
2. `/usr/share/chairlift/config.yml` — package maintainer defaults
3. `config.yml` — beside the executable when present, otherwise relative to
   the current working directory (development fallback)

Only a missing candidate advances the search. The first existing candidate is
authoritative. If it cannot be read or fails YAML/schema validation, ChairLift
hides every feature group, logs a `CONFIGURATION ERROR`, and displays a
persistent warning with the path and cause. The main window sends a screen reader
announcement once it is active and the warning remains available until dismissed.
Fix the file and restart ChairLift.
If no file is found, built-in defaults apply: all groups are enabled except
`maintenance_cleanup_group`.

Source and nFPM installs provide the repository's maintainer defaults at
`/usr/share/chairlift/config.yml`. Package upgrades may replace that file.
Administrators should put local changes in `/etc/chairlift/config.yml`, which
has higher precedence and is never created or overwritten by ChairLift's
packages.

## Format

```yaml
page_name:
  group_name:
    enabled: true/false
    # Optional per-group fields (see below)
```

Groups with `enabled: false` are hidden and don't request data. With both
`bootc_status_group` and `bootc_updates_group` disabled, ChairLift doesn't load
shared deployment status or show a system-image restart reminder. What's new
can still read staged image notes for its own page. Missing entries inherit
their built-in values. Unknown page, group, or field names and wrong field
types are errors. Changes require restarting ChairLift.

When every group of a configurable page is disabled, the page is omitted
from the rail, the command palette's "Go to" commands, the shortcuts dialog,
and the Alt+number bindings. What's new has no group; it appears only with a
readable notes file from the running Snow or Snowfield image. Alt+number is
compacted over the visible pages (Overview, Updates, What's new, Apps,
Features, Problems, Maintenance). The Overview always shows. Help is a
dialog, not a page, and is always reachable.

## Pages and Groups

### System Page (`system_page`): the Overview

| Group | Key | Description |
|-------|-----|-------------|
| System details | `system_info_group` | The System details card: this computer (host name, model, kernel, Secure Boot, uptime, image, build time, digest) and the operating system from `/etc/os-release`, with named links and technical metadata under **More** |
| Image status | `bootc_status_group` | The system image hero: OS name, channel, Secure Boot and **Running now**, **Ready for restart** and the date of the other Snow when known; also Maintenance’s Deployments card and supported Go back action |
| Health | `health_group` | The live processor and memory chart (sampled each second) and the button that launches a system monitor application |

`health_group` supports:

- `app_id` — desktop application ID or ordered list. The default tries GNOME
  System Monitor, then KDE System Monitor. The first installed
  entry visible in the desktop menu is used. An empty string or list uses
  the default order.

### Updates Page (`updates_page`): the Updates page

Each group is an update source of the Updates page; the features source
follows `features_page`'s `features_group`.

| Group | Key | Description |
|-------|-----|-------------|
| bootc Updates | `bootc_updates_group` | **Check and download** looks for a new system image. An image that can apply on restart is shown as ready; a live download-only image is not. Shown on a bootc host with Snow’s SystemImage service or a trusted legacy `/usr/libexec/bootc-update-stage` helper. ChairLift’s system-integration package supplies neither. |
| Flatpak Updates | `flatpak_updates_group` | Pending Flatpak application updates and, when supported, the per-account automatic update switch |
| Homebrew Updates | `brew_updates_group` | Outdated Homebrew packages with upgrade buttons, Update all, and the update of Homebrew itself; pinned formulae and packages flagged by the tap trust check are held |
| Untrusted Taps | `brew_trust_group` | Shows a banner when the Homebrew 6 trust check finds installed packages still to trust. The button names one package or counts several and trusts only those packages. Trust for a custom tap address does not carry over to a different address. If the trust check fails, Snow Manager reports the failed check instead of offering a trust button |
| Firmware Updates | `firmware_updates_group` | Device firmware updates from the Linux Vendor Firmware Service (fwupd), installed one device at a time after a confirmation that warns about power and the restart or shutdown the device needs, and never by "Update everything"; only one install runs at a time. A device that fwupd will not update now (for example a closed lid, a host on battery, or a recorded update error) stays in the list as held, with its reason and without an install button; held devices count in the Updates badge like every other item. After each install ChairLift reads the device's own state, not the update offer, so an update that fwupd did not apply is reported as an error and the device stays in the list; a staged update that needs a restart says so. Every call is unprivileged: the fwupd daemon authorizes the install with its own PolicyKit actions. Shown only when `fwupdmgr` is installed; enabled by default |

### Applications Page (`applications_page`): the Apps page

In the Apps header, the installed count leaves out any source whose list
failed. Below the header, ChairLift names the ways to add software that it
found on this computer and that the configuration lets it show. **Features** in that sentence opens the Features page. On Snow,
Snowfield, Sundog and Floe, **How this works** opens Frostyard's software
guide in the browser from either page, unless `help_resources_group` is off.

| Group | Key | Description |
|-------|-----|-------------|
| Software center | `applications_installed_group` | The button that opens the external software center used for discovery and installation |
| User Flatpak | `flatpak_user_group` | User-installed Flatpak applications in the Installed table, with update, open and uninstall actions |
| System Flatpak | `flatpak_system_group` | System-wide Flatpak applications in the Installed table, with update, open and uninstall actions |
| Homebrew | `brew_group` | Installed Homebrew formulae/casks in the Installed table with update and uninstall actions, formula pin/unpin actions, and the export to `~/Brewfile` |
| Brew Search | `brew_search_group` | The Search Homebrew tab: search and install Homebrew formulae and casks with an explicit package-type confirmation; it points to Bazaar for apps with a window whenever the Apps page shows **Open Bazaar** |
| Brew Bundles | `brew_bundles_group` | The Bundles tab: install the Lodge command or packages from Brewfile bundles |

`applications_installed_group` supports:

- `app_id` — Flatpak application ID to launch (default: `io.github.kolunmi.Bazaar`)

With `brew_group` and Updates' `brew_trust_group` enabled, the Installed tab
links to the Homebrew warning on Updates when the trust check finds skipped
installed packages. The link only opens the warning. After a successful
confirmed Trust on Updates, Apps reloads the Homebrew list on its own.

A Flatpak row's **Update** or **Uninstall** action targets that row's branch
and installation. If you have both `stable` and `beta` installed, updating or
removing `beta` leaves `stable` alone. The Updates row, Installed inspector,
and uninstall confirmation show the branch.

For general Flatpak discovery and installation, use the configured external
manager. **Not installed** works independently of that manager: it offers
missing image-published core apps when `flatpak_system_group` is enabled,
and missing starter apps when both Flatpak groups and `first_run_apps_group`
are enabled and the starter list loads. An app already installed in either
scope is not offered. With `flatpak_user_group` enabled, a core app installs
for this account only if system installation is not allowed. See the
[default apps design](design/overview.md#default-apps-after-setup).

`brew_bundles_group` supports:

- `bundles_paths` — directories searched, without recursion, for
  `*.Brewfile` bundles (default: `["/usr/share/snow/bundles"]`). Missing
  directories are ignored; other path errors are shown while readable
  directories still contribute rows. Exact duplicate paths are collapsed,
  but same-named Brewfiles in different directories remain separate and show
  their absolute paths. The first-line `#` comment, when present, is displayed
  as the bundle description.

### Maintenance Page (`maintenance_page`): the Maintenance page

Each group is a row of the Clean up card; every cleanup asks first, and
shows its command and, as it runs, its output in the console.

| Group | Key | Description |
|-------|-----|-------------|
| Cleanup | `maintenance_cleanup_group` | Custom cleanup scripts |
| Homebrew Cleanup | `maintenance_brew_group` | `brew cleanup` (remove old versions and cache) |
| Flatpak Cleanup | `maintenance_flatpak_group` | `flatpak uninstall --unused` with no scope flag, so every installation (remove unused runtimes) |
| (deprecated) | `maintenance_optimization_group` | Renders nothing; the key stays valid so existing files still load |

`maintenance_cleanup_group` supports:

- `actions` — list of scripts to offer. There are no default scripts.
  ChairLift ignores entries whose `script` path normalizes to
  `/usr/libexec/bls-gc`. You can remove that entry from your file
  ([ADR-0025](adr/0025-leave-boot-entry-cleanup-to-bootc.md)).

Each action has:

| Field | Description |
|-------|-------------|
| `title` | Display name |
| `script` | Absolute path to the script |
| `sudo` | If `true`, runs via `pkexec` for elevated privileges |

### Features Page (`features_page`): the Features page

| Group | Key | Description |
|-------|-----|-------------|
| Features | `features_group` | Show the Features page (including the phone link where available) and the Updates page’s updex features source |

**On now** shows the features included in the on count. If a completed check
finds no version for this Snow and the feature is not installed or running,
its row says **No version for this Snow was found.** It is not counted as on,
but its switch still shows your setting and you can turn it off. Select a chip
to open and focus its row below. You can also select the name in **All features** (Enter or
Space on the keyboard) to show or hide the description, feature ID, and
available links. If the running Snow image supplies program names, the open
row also lists them under **Programs**. Neither action changes the switch.
The name and short line on Snow come from the running image's catalogue,
when present, and are available offline. Otherwise the page uses the
description and link from updex's listing.

Feature operations (enable, disable, update) require administrator
authentication through PolicyKit. updex's own service does the work; it needs
systemd 262 or later, and updex 2.5.0 or later to update or 2.6.0 or later to
enable and disable. Without them, ChairLift says that it cannot make the change.
Turning a feature on also asks updex to download and activate its extensions
under the same authorization. This can also apply other pending extension
changes. Turning it off saves the setting without deleting the extension
images. Updex 2.8.0 and later also remove the feature's own links for the next
boot; older versions leave those links in place. A feature that is still
running after you turn it off says so on its row, and says it keeps running
until the restart when updex reports no linked version and all component
states were read. Snow Manager reads the feature state back
after the operation and installs no passwordless authorization rule. An on
setting does not mean every part is running. If a feature adds an app and the
app doesn't appear in search, sign out and back in.

### Problems Page (`problems_page`): the Problems page

Local problem records, with opt-in reporting that is off until the user turns
it on
([ADR-0015](adr/0015-problems-page-and-opt-in-reporting.md),
[specs/problems-page.md](specs/problems-page.md),
[specs/problem-reporting.md](specs/problem-reporting.md)). The page sits
between Features and Maintenance, so with every page visible it is `Alt+6`
(`Alt+5` if only What's new is absent).

| Group | Key | Description |
|-------|-----|-------------|
| System | `problems_system_group` | Problems from `/var/lib/snosi-health/problems.json` (fixed path); "No system check results yet" without the file |
| Apps | `problems_apps_group` | The user's crashes (`coredumpctl`, last 90 days) and frostyard app problem records (user journal) |
| Reporting | `problems_reporting_group` | The reporting card: the opt-in switch, the Ask/Auto mode, "Sent reports", "What is sent" and the weekly count; `endpoint` may be set only in an administrator-owned file |

Each problem card expands to a hint, the recorded values, the local details,
**Copy details**, **Dismiss**, and **Report…** while reporting is on. A
dismissed problem is kept in `$XDG_STATE_HOME/chairlift/problems-seen.json`
and shows again when it happens again. Under `--dry-run`, Dismiss changes
nothing, and **Report…** shows the exact report without sending it.

The reporting card:

| Control | What it does |
|-----|--------------|
| Send problem reports | The per-user consent switch, saved in `$XDG_CONFIG_HOME/chairlift/reporting.json`. Off by default; every failure reads as off |
| When a problem is found | **Ask each time** (only the Report dialog sends) or **Send automatically** (at most 20 reports in 24 hours, paced at 7 seconds) |
| Sent reports | Each sent report with its date, kind and `report_id`; newest first, at most 50 |
| What is sent | Explains what reports include and leave out. **Read the full privacy notice online** opens `https://frostyard.org/privacy/problem-reports/`. |
| Weekly count | In Ask mode, while this ISO week's count was not sent: **Review…** shows the count (install age bucket and update channel only) |

`chairlift --send-pending-reports` runs the automatic send with no window and
exits 1 for a configuration error or a failed send; `--dry-run` prints the
reports instead of sending them.

### Help Page (`help_page`): the Help dialog

Help is a dialog (F1, the main menu, the command palette), not a page.

| Group | Key | Description |
|-------|-----|-------------|
| Resources | `help_resources_group` | The Help dialog's links to project resources |

`help_resources_group` supports:

| Field | Description |
|-------|-------------|
| `website` | Documentation or website URL (default `https://frostyard.org/docs/`) |
| `issues` | Issue tracker URL (default `https://github.com/frostyard/snosi/issues`) |
| `chat` | Community chat or discussions URL (empty by default) |

The dialog omits project links with empty URLs. Set `chat` to show the Community
Discussions link. The [rollback guide](https://frostyard.org/docs/images/install-update/#roll-back)
is always linked in Help, even without configured resources. The Deployments
card also links to it. Neither link implies a previous image is available.
On supported images, **Go back to Snow of…** names an older installed build
by date, with the build time if the running Snow was built the same day, and
Overview names the same Snow by date. The question names a different Debian
base (trixie or forky) when the computer’s boot records agree on the target
build’s base, and shows the short digest below the warnings. It warns about
the restart and any download that would be lost. Features turned on since
that build may need turning on again, and features removed since then may
come back. Snow Manager then asks for an administrator password. It does not
restart the computer. Once the return is set, Overview and Maintenance hide the
previous-Snow availability sentence. Maintenance replaces the Go back option
with the next-restart notice and keeps the guide. Reopening Snow Manager as
the same user before restarting still shows the return instead of a waiting
update it discarded.

### First-Run Page (`first_run_page`)

Not a page of the rail: it configures `chairlift --first-run`
([ADR-0014](adr/0014-first-run-mode.md)).

| Group | Key | Description |
|-------|-----|-------------|
| Apps step | `first_run_apps_group` | The first run's application picker |

`first_run_apps_group` supports:

| Field | Description |
|-------|-------------|
| `apps_path` | Application list (JSON); default `/usr/share/snow/first-run/apps.json` |

A disabled group, a configuration error, or a missing or invalid list hides
the Apps step; the user can still finish the first run.

## Example

A configuration that disables all Homebrew features:

```yaml
applications_page:
  brew_group:
    enabled: false
  brew_search_group:
    enabled: false
  brew_bundles_group:
    enabled: false

updates_page:
  brew_updates_group:
    enabled: false

maintenance_page:
  maintenance_brew_group:
    enabled: false
```

All other groups keep their built-in state since they are not listed: enabled,
except `maintenance_cleanup_group`.
