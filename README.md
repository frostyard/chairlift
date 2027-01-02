<!-- readme-kind: app -->
<img src="data/icons/hicolor/scalable/apps/org.frostyard.ChairLift.svg" alt="ChairLift icon" width="112" align="right">

# ChairLift

**The command center of Snow Linux.**

**Snow Manager** is the on-screen name of ChairLift. The app keeps your [Snow Linux](https://github.com/frostyard/snosi) system image, features, apps, packages and firmware up to date and your computer tidy, from one window. It shows the commands it runs and makes one change at a time.

**Status:** in production. Snow Linux images install it from Frostyard's APT repository.

**Documentation:** [frostyard.org/docs/tools/chairlift](https://frostyard.org/docs/tools/chairlift/)

![The Overview page in the dark theme: the pages in the rail, the system image, the updates waiting, live processor and memory use, the disk and recent activity](data/screenshots/overview.png)

## What it does

- **Overview.** The running image and its deployment chain, the updates waiting, live processor and memory use, free space, and what Snow Manager changed recently. Overview and Maintenance name the other installed Snow by date when they can identify it, without asking for administrator rights. Live readings refresh without replacing the page’s action buttons. **System details** shows the operating system, its Debian base on Snow, and links for the website, documentation, help, and bug reports when the image provides them. Open **More** for technical fields. When the Homebrew check finds packages it skips for lack of trust, **Review Homebrew taps** opens the banner on Updates. The button names the package (for example, **Trust nsl**) or gives a count (for example, **Trust 2 packages**). It trusts only the listed packages, not the entire tap. For a tap added with its own address, changing that address requires trusting the packages again. If Snow Manager cannot check trust, it says so and offers no trust button.
- **Updates.** Update the system image (bootc), features, Flatpak and Homebrew in one run, with per-step status. Snow Manager can show when a metered connection put off the last scheduled system update, until a newer recorded check. Where supported, **Update apps automatically** controls Snow's background Flatpak checks for your account. Other accounts can still update shared apps, and you can still check and update by hand. Features can update without restarting. Firmware asks before each device update and reports completion, pending restart or failure.
- **What's new.** On Snow and Snowfield images that ship notes, see what changed in the running image and what comes with the next restart. The page works offline. When package history is available, expand its lists for details, including after going back to a previous image. Screen readers read each package name together with its version change and when it applies. With What's new in the rail, the shortcuts below it move by one (Apps is Alt+4 instead of Alt+3 when the preceding pages are visible).
- **Apps.** Browse Flatpaks and Homebrew. Installed Flatpaks show desktop names and local PNG icons when available; without a usable PNG, they show letters. Install Brewfile bundles or search Homebrew. Flatpak row updates and removals affect only the selected branch and installation. When Snow Manager names an app in its own Flatpak update or removal results, it uses the app name when known and adds only the branch, installation, ID or combination needed to distinguish known copies. If Homebrew cannot list its packages or complete a search, Apps shows plain words instead of the full error text; the log keeps the details for a report. A failed list leaves that source out of the count. Trust refusals and another account's Homebrew keep their own explanations. If Homebrew skips installed packages that still need trust, Apps links to the warning on Updates and refreshes the Homebrew list after you confirm and trust those packages. On images that publish defaults, go to **Apps → Not installed** to choose missing core or starter apps and install them from Flathub. If you cannot install a core app for everyone, Snow Manager can install it for your account only. The tab does not install any suggestions until you choose them and confirm. If a suggested app is already installed for everyone or for your account, the welcome Apps step shows **Already installed** with no switch and **Not installed** does not offer it again. Either Thunderbird Flatpak ID counts as an existing Thunderbird. If neither Thunderbird ID is found and an inventory read fails or is skipped in dry run, Welcome hides that suggestion instead of risking a second copy; successful empty inventories still offer it.
- **Features, Problems and Maintenance.** Read what a system feature does before turning it on. Snow’s offline catalogue supplies names, summaries, details and any listed main programs. Snow Manager checks the switch setting after you change it. If a completed check finds no version for this Snow and the feature is neither installed nor running, it doesn’t count as on, but you can still turn its switch off. If a feature’s app doesn’t appear in search, sign out and back in. **Connect your phone** controls Snow’s built-in phone link. See locally recorded problems and run cleanups.
- **Lodge.** In **Apps → Bundles**, choose **Install Lodge** to install the command and chezmoi with Homebrew. Choose **Open Lodge** on the installed card if the Lodge app is available; otherwise Snow Manager points to Terminal if you still need to set it up.
- **Terminal setup.** In **Apps → Bundles**, select **Set it up** for terminal tools or Fonts. A Lodge setup keeps Bash prompt and shortcut choices in Lodge. If an active Snow setup line remains, Snow Manager explains how to remove it. [See what changes](docs/design/package-managers.md#optional-snow-shell-setup).
- **Command palette, console and status bar.** Ctrl K finds and runs an action, Ctrl J shows the console, and the status bar shows the running job. Long progress messages wrap in the Overview card. The bar's free-space number can be out of date until the job ends; Overview still shows live free space. Screen readers can read the status bar and use its buttons without hearing the whole bar when a value changes. Orca’s **Present status bar** command does not read it.
- **Launcher actions.** Right-click Snow Manager in the app grid or dash for **Check for updates** (opens Updates and runs **Check now**) or **Features** (opens Features). A page hidden by the configuration leaves the usual window open and closes nothing. When Snow Manager is already open and the action's page is visible, an open confirmation or report dialog is left exactly as it is, and the command palette, Help, Keyboard shortcuts and About close first. Neither action installs, restarts or changes anything.
- **Dark and light.** ChairLift draws Frostyard's dark theme when the desktop is dark and its light theme otherwise, and follows the desktop's text size and high-contrast setting.
- **First run.** On images that start the wizard at login, its window is titled **Welcome**. The wizard checks the connection each time you open its network step. On the Apps step, suggestions already installed for everyone or for your account show **Already installed** with no switch and are not installed again. The count updates as you choose the remaining apps. Select **Install** to install them, or **Next** if none are selected. If every suggestion is hidden, the wizard skips Apps. If you’re offline, reconnect and choose **Check Again**, or continue without starter apps and install them later from **Apps → Not installed**.
- **Screen readers.** ChairLift announces the selected page. Page links, tiles and buttons move focus into the destination just like Alt+number and the command palette. Links to a specific part of a page take focus there. Selecting a page in the rail keeps focus in the rail. Check buttons (including Check and download, Check installed apps again, and the wizard's Check Again) keep focus while busy. Screen readers read the help for Check now, Check and download, and the top-bar refresh button once when you focus them. In Features, select an **On now** chip to jump to a feature’s details without changing it. The row’s name opens or closes details with Enter or Space. A feature confirmation returns focus to the separate switch that opened it. On Apps, closing an Install, Uninstall, Pin, Unpin, or **Export to ~/Brewfile** confirmation returns focus to the button that opened it if it is still present. This includes **Install selected apps** in **Not installed**. In Maintenance, canceling Go back at the confirmation or administrator password prompt returns focus to the Go back button if it is still present. In the first-run wizard, the focused Start button carries the welcome text. Activating Start opens the connectivity step, where Back receives focus during the check and Next receives it when the result arrives if Back still has it then. Later steps announce their titles and instructions. ChairLift also announces manual update checks (including Features-only checks), problem reload counts and expanded explanations, console opening and closing, and first-run install progress and failures.

**Check now** looks for app, feature and firmware updates without downloading them. For the system image it only reads the last result. To look for a new system image, go to **Updates → System image → Check and download**. A system image that's ready for restart is shown separately from the count of other updates. To apply a ready system image on GNOME, open the system menu at the top right, open the power menu and choose **Restart**. **Maintenance → Deployments** and **Help** link to [how to go back after an update](https://frostyard.org/docs/images/install-update/#roll-back); the link does not tell you whether an older image is available. On supported Snow images, **Maintenance → Deployments** offers **Go back to Snow of…** when it can identify an older installed build. When the button appears, Overview names the same earlier Snow by date. The question names a different Debian base (trixie or forky) when this computer’s boot records agree on the target build’s base. The question warns about the restart and any update it would discard before asking for an administrator password. Features turned on since that build may need turning on again, and features removed since then may come back. When the previous Snow is set to start next, Overview and Maintenance show it under **Ready for restart**, or say **unknown version**. Maintenance also shows the restart notice instead of offering Go back again.

On reopening, Snow Manager can note an unanswered system image check, feature
update, or feature installation beside the existing action. The note goes away
when a fresh check shows no work remains or you save the off setting for a
feature you tried to turn on. It is not a failure message. Nothing retries by itself.

On GNOME, the Log Out and Restart dialogs name Snow Manager when it is installing apps or updating the system image, features, Flatpaks, or Homebrew packages. While that work is running in GNOME, `systemctl reboot` from a terminal is refused. `systemctl reboot -i` ignores the session inhibitor and restarts after authentication.

On Snow, when either bootc group is enabled, Snow Manager checks system image status when you open it or return to its window. It shows an update already in progress and follows it until it finishes. Reading this status does not ask for a password. With both groups off, staged notes can still appear in What's new, but Overview and Updates won't show a restart reminder for the system image.

Dismissing the administrator password prompt while staging a system image, going back to the previous Snow, or running a privileged cleanup cancels that action without a failure notification.

Configuration groups let other distributions turn off what they do not ship; What's new instead follows the running image's notes file: [CONFIG.md](CONFIG.md).

![The Updates page in the light theme during an update run: each source's steps and state, with firmware waiting to be confirmed](data/screenshots/updates.png)

## Install

Each [release](https://github.com/frostyard/chairlift/releases) has Debian packages for amd64 and arm64. Download the `frostyard-chairlift` `.deb` for your architecture and `checksums.txt`, check the package, and install it:

```sh
grep -F "  frostyard-chairlift_<version>_amd64.deb" checksums.txt | sha256sum --check -
sudo apt install ./frostyard-chairlift_<version>_amd64.deb
```

Install `frostyard-chairlift-system-integration` instead only when the GUI comes from a user-scoped install such as the Homebrew cask: it holds the PolicyKit policy and the default configuration. The two packages conflict. Both depend on the system's pkexec provider; privileged actions also need a desktop PolicyKit authentication agent. [docs/index.md](docs/index.md#installation) covers both packages and installing from source.

## Remove

```sh
sudo apt remove frostyard-chairlift   # a source install: sudo make uninstall
```

## Requirements

- At run time: GTK 4 (4.14 or later) and Pango. ChairLift loads them when its window opens. It draws with Vulkan on a GPU; without one, GTK draws on the CPU.
- Optional, each enabling its part: `bootc` with Snow’s SystemImage service (or the legacy stager on older images); updex features (updating them needs updex 2.5.0 or later, turning them on and off 2.6.0 or later, and both need systemd 262 or later); Flatpak; Homebrew; fwupd; snosi-health.

## How it works

ChairLift is written in Go on [MyGo](https://mygo.egoist.dev), which draws its own widgets on GTK 4 loaded with purego, so it builds with no CGO. The main paths:

- `cmd/chairlift`, `cmd/chairlift-first-run` (the first-run gate)
- `internal/app` and `internal/window`: the application, the command-center window and the first-run wizard
- `internal/views`: the command-center pages and their state, drawn with the [frostui](https://github.com/frostyard/frostui) UI kit
- `internal/cmdlog`: the command tracer behind the console
- `internal/homebrew`, `flatpak`, `fwupd`, `bootc`, `updex`: the backends
- `internal/config`, `navigation`, `problems`, `reporting`, `whatsnew`: configuration, page inventory, problem records, reports, and local image notes

ChairLift asks Snow's SystemImage service to stage the image, with a fixed
PolicyKit helper only on older images without that service. Changes to updex features go through updex's service. System Flatpak changes use Flatpak’s existing authorization. The configuration is read from `/etc/chairlift/config.yml`, then `/usr/share/chairlift/config.yml`, then `config.yml` beside the executable or in the current working directory (a development fallback). See [docs/design/overview.md](docs/design/overview.md).

## Privacy

On the Problems page, filter by name, kind, or text, then use **Dismiss N shown** to dismiss the matches in one section. A Secure Boot disk unlock that succeeded after a measured boot-state change and fewer than 10 retries is not shown or counted as a problem. Crashes outside `/usr` from the same program and signal share a card. Open it to see the folders or dismiss the group until the program crashes with that signal again. The page picks up new system check results while ChairLift is open. A missing results file is not an all-clear. ChairLift sends nothing until you turn "Send problem reports" on. Then it asks before each report, or sends automatically within a daily limit: [docs/specs/problem-reporting.md](docs/specs/problem-reporting.md).

Run `chairlift --dry-run` to open a separate Snow Manager window for practice.
It does not save your reporting choice. It skips Flatpak and Homebrew checks
because those tools can write even when checking. Apps and links you open
from the rehearsal still open and can make their own changes.

## Credits

ChairLift began as an adaptation of [Vanilla OS First Setup](https://github.com/Vanilla-OS/first-setup). It has since been rewritten: none of First Setup's code, sentences or translations remain. The first run's single-word and short labels, such as Back and Next, are common UI words.

## Develop

<a id="building-from-source"></a>Go comes from `go.mod`; `mise install` provisions the pinned golangci-lint and Node.

```sh
mise install   # the pinned tools
make ci        # run the local CI checks
make run       # build and start the window in dry-run mode
```

`make ci` runs the window tests on a private Xvfb display, not on your
desktop. It prints a skip notice if the runtime is missing. See
[CONTRIBUTING.md](CONTRIBUTING.md#testing-constraints) for prerequisites,
snapshots, and automation.

## Where to go next

- [AGENTS.md](AGENTS.md): the rules for agents and contributors.
- [docs/README.md](docs/README.md): the decisions, designs, specs and plans.
- [SECURITY.md](SECURITY.md): report a vulnerability privately.
- [LICENSE](LICENSE): MIT.
