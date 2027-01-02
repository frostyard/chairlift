# Package Manager Wrappers

Living design document (formerly `yeti/package-managers.md`; folded into
`docs/` per [frostyard/core ADR-0025](https://github.com/frostyard/core/blob/main/docs/adr/0025-consolidate-repository-docs-into-docs.md)).

The Homebrew and Flatpak CLI wrappers live in their own packages under `internal/` and follow a consistent pattern: module-level dry-run flag, availability check with cached variant (`IsInstalledCached()`), and context-based timeouts in two classes — 30s for read-only commands, 30m for state-changing ones, selected per invocation by each package's `commandTimeout(args)` helper using its `stateChangingCommands` map. `internal/fwupd` needs no selector: each of its two read commands passes a 60s constant, and its one state-changing command, a firmware install, has no deadline (see its section below). The OS stage and rollback call Snow’s service (staging uses `pkexec` only on older images), and updex changes and updates call updex’s service. Those requests have no deadline: timing out the client would free the job queue while the work could still be running. Mutations through the Homebrew and Flatpak package wrappers keep their 30-minute deadline, which kills the command's whole process group, but their jobs are `Unstoppable` too: `runBrewCommand` and `runFlatpakCommand` run from `context.Background()`, never the job's context, so Stop cannot end them and the window stays open while one runs. All are called from the domain structs of `internal/views` (`Brew`, `Flatpak`, `Firmware`, `System`, `Features`, `Maintenance`), always on a worker goroutine — a loader started with `views.Go`, or a `frostui.Job`'s `Run` on the serial job queue — never on the UI thread. Every command a wrapper starts is reported through `internal/cmdlog`: `cmdlog.Start` announces it, its human-readable stdout and stderr are teed line by line through the returned trace, `End` reports its error and run time, and `cmdlog.DryRun` reports a command that dry-run mode skipped; the window streams these events into its console. Each runner's subsection below says where. Homebrew uses `sync.Once` for its cached availability check. Flatpak shares an in-flight probe across concurrent callers and caches only present or missing; after a failure, the next call probes again.

## Homebrew (`internal/homebrew/homebrew.go`)

Wraps the `brew` CLI. Uses JSON output (`--json=v2`) for structured data where available.

### Key types

- **`Package`** — kind, name as reported by Homebrew, formula tap (empty if unknown),
  installed version, pinned and outdated flags, `InstalledOnRequest`, and a
  `Dependencies` slice (not populated by the parser). `Latest` is
  `current_version` in `brew outdated --json=v2`. Updates shows
  `Version → Latest`.
- **`SearchResult`** — name plus a required `PackageKind` (`Formula` or
  `Cask`). The kind is not cosmetic: it selects whether installation adds
  `--cask`.

### Operations

| Function | CLI command | Timeout | Notes |
|----------|------------|---------|-------|
| `ListInstalledFormulae()` | `brew info --installed --json=v2 --formula` | 30s | JSON parsed |
| `ListInstalledCasks()` | `brew info --installed --json=v2 --cask` | 30s | JSON parsed |
| `ListOutdated()` | `brew outdated --json=v2` and, when formula sources need resolving, `brew info --installed --json=v2 --formula` | 30s per call | Keeps both namespaces, `Version` from `installed_versions` (joined with `, `), `Latest` from `current_version`, and formula `Pinned`; info may establish a core formula’s tap |
| `Search(query)` | `brew search --formula <query>`, then `brew search --cask <query>` | 30s each | Text output parsed into typed formula/cask results; one namespace's normal no-match exit is treated as empty |
| `Descriptions(names, kind)` | `brew desc --formula <names...>` or `brew desc --cask <names...>` | 30s | Optional named lookup for search rows, capped at 20 names; missing descriptions are omitted from the returned map |
| `Install(name, isCask)` | `brew install [--cask] <name>` | 30m | State-changing, dry-run aware |
| `Uninstall(name, isCask)` | `brew uninstall [--cask] <name>` | 30m | State-changing, dry-run aware |
| `Upgrade(name)` | `brew upgrade [<name>]` | 30m | State-changing; the upgrade job passes through the name reported by `brew outdated` |
| `Update()` | `brew update` | 30m | State-changing |
| `Pin(name)` / `Unpin(name)` | `brew pin/unpin <name>` | 30m | State-changing, dry-run aware |
| `Cleanup()` | `brew cleanup` | 30m | State-changing; returns output string |
| `BundleDump(path, force)` | `brew bundle dump [--file=<path>] [--force]` | 30m | State-changing; writes to file path |
| `BundleInstall(path)` | `brew bundle install [--file=<path>]` | 30m | State-changing, dry-run aware |
| `AvailableBundles(paths)` | none | — | Discovers immediate `*.Brewfile` entries from every configured directory |

### Homebrew of another account (`internal/homebrew/account.go`)

Homebrew belongs to the account that installed it. brew takes a lock in
`<prefix>/var/homebrew/locks` for reads such as `brew info` too, so an account
that cannot write there gets "Permission denied" from reads and changes alike.
`OtherAccountCached()` reports that case. It asks `brew --prefix` once, then
checks the locks directory, or the nearest existing directory above it up to
the prefix, with access(2). It reports true only when access is denied and the
directory has another owner. A Homebrew shared through a group or an ACL stays
usable. When it cannot tell, for example because `brew --prefix` failed, it
reports false and brew's own errors show as before.

`Brew.Start` asks it after the install check (`brewOtherAccount`) and then
loads only the bundle rows; `Maintenance.Start` asks it for the cleanup. Each
place that would show Homebrew says `brewOtherAccountText` instead: a line in
the Overview's hero (a card of its own when the hero is off), a card on Updates
(`Brew.UpdatesNotice`), the Installed (`AppsStatus.Notice`), Bundles and Search
Homebrew tabs (`Brew.SearchShown`), and the cleanup's row (`cleanup.Blocked`). The
Homebrew source is unavailable, but the update header says "Homebrew not
checked", never "Everything is up to date" (`Env.brewUnchecked`). No Homebrew
action or palette command is offered; a bundle's Install button stays, turned
off. Until the answer is known, Search Homebrew says that it looks for Homebrew and
its Search is off: no search, so no install, can start
(`Brew.SearchAvailable`). The answer holds until ChairLift restarts, like
`IsInstalledCached` (`TestOtherAccountsHomebrewIsExplainedAndNotOffered`,
`TestOtherAccountsHomebrewIsNeverUpToDate`,
`TestNoHomebrewSearchBeforeItsAccountIsKnown`, `TestOtherAccount`).

### State-changing commands

The `stateChangingCommands` map has exactly ten keys: `install`, `uninstall`, `remove`, `upgrade`, `update`, `pin`, `unpin`, `bundle`, `cleanup`, `trust`. `changesState(args)` checks the map, except that the exact `trust --json=v1` invocation only reads trust entries. Under dry-run, state-changing commands return a preview and queries return an unavailable result, without invoking `brew`. `commandTimeout(args)` returns `mutationTimeout` (30 minutes) for them and `readTimeout` (30 seconds) otherwise; `runBrewCommand` passes its result to `context.WithTimeout`. Read commands therefore keep the old 30-second budget while installs, upgrades and bundle operations — which download and build — get 30 minutes. `homebrew_test.go`'s `TestCommandTimeout` iterates the real map and asserts `len(stateChangingCommands) == 10`, so a newly added key cannot go untested.

### Configured Brew bundle discovery

`AvailableBundles(paths []string) ([]Bundle, error)`
(`internal/homebrew/bundles.go`) does no Homebrew invocation. It resolves each
non-empty configured directory to an absolute path and scans only its immediate
entries whose names end exactly in `.Brewfile`. A candidate must resolve to a
regular file. Its display name is the filename without `.Brewfile`, its
absolute path is retained for `brew bundle install --file=...`, and a
first-line `#` comment becomes its optional description. Reading the first
line is bounded to 64 KiB, so a malformed file cannot force an unbounded
description allocation.

The outcomes are deliberately lossless and deterministic:

- a configured directory that does not exist contributes no rows and no
  error, allowing one config to name paths for several distribution variants;
- an empty path, unreadable/non-directory configured path, broken candidate,
  or unreadable Brewfile contributes a joined diagnostic, while bundles from
  other readable paths are still returned;
- a readable directory with no immediate `*.Brewfile` regular files
  contributes no rows and no error;
- repeating the same cleaned absolute file path contributes one row;
- same-named Brewfiles from different directories both remain visible, sorted
  by name and then absolute path, so configuration order never silently hides
  a distinct bundle.

`Brew.loadBundles` (`internal/views/brew_bundles.go`) calls discovery on a
worker goroutine through `views.Go`, reads each Brewfile (at most 256 KiB,
`readBrewfile`) and lists its packages with `pageview.BrewfileEntries`, then
publishes the bundle rows and `bundleview.Present`'s text on the UI thread.
It runs after the startup Homebrew check whether or not Homebrew is
installed: without a Homebrew that this account can use, the bundles still
show, with their installs off.
`brew_bundles_group` is independent of `brew_group`: the Bundles tab of the
Apps page (`Brew.DrawBundles`) does not use the Installed tab's state, and
the `RefreshApps` a live install calls does nothing while `brew_group` is
off. `Brew.AskBundle` takes the bundle's `bundleview.InstallGate`
(`TryStart`) before it asks through `Env.Dialogs` (a `frostui.Confirm`
listing the Brewfile and its package count); cancel resets the gate. On
confirm, `runBundle` queues `homebrew.BundleInstall` as one job on the serial
queue (`Brew.enqueue`, source `brew`, key `bundle:<path>`), so a second request
cannot overlap a running install. Like every Homebrew job it is
`Unstoppable`: `runBrewCommand` runs brew from its own context with the
30-minute mutation timeout, so Stop cannot end it, and the window stays
open until it ends. A failure shows an error toast. A successful dry run uses
`actionmsg.BundleInstall(...).Complete == false` and shows the preview toast.
A live success records activity and reloads the installed inventory. The
bundle inventory is independent: on load, returning to Bundles, and after
an install attempt it compares simple `brew` and `cask` entries against the
local Homebrew inventory, without running a Brewfile to check its status.
The inventory reread keeps JSON out of the console so it does not push an
install diagnostic out of the buffer. `readBundleInventory` still logs read
failures.
Only a complete match shows **Installed**; a partial match counts missing
packages. An unsupported Brewfile or a failed relevant inventory check shows
**Install status unknown** and does not prevent an explicit install. No
Homebrew for the current account disables Install. Rows still show what can
be set up; installed tools and the desktop settings are checked separately.

**Export to ~/Brewfile** is available in Bundles when `brew_group` is enabled
and Homebrew is installed. Its confirmation uses `Env.askAppAction` to return
focus on either answer while the button is present. The palette runs the same
export without requesting focus on the Bundles button.

### Lodge command offer

When the Bundles group is enabled and Homebrew is usable for this account,
`Brew.DrawBundles` shows one Lodge card immediately before the first chezmoi
row (or at the top of the rows without one). The ordinary chezmoi Brewfile
stays in place. The command palette offers the same **Install Lodge** action.
`Brew.askLodge` reserves the action without starting a job or showing install
progress before confirmation. On confirmation the existing Homebrew install
job runs `brew install --cask frostyard/tap/lodge`. Rehearsal previews that
command without running it. A failed install reopens the action.

`brewBundles.applyInventory` recognises the `lodge` token from the installed cask
inventory. On live install success the job refreshes that inventory and checks
the existing Brewfiles again, so the plain chezmoi row reflects the installed
dependency. The cask installs the command; the separately shipped Lodge app
provides `org.frostyard.Lodge.desktop`. If GIO resolves that entry, the
installed card offers **Open Lodge**. It launches the entry on a worker and
reports a launch failure on screen. Before setup, without that entry, the
card still points to `lodge setup` in Terminal.

On returning focus to Snow Manager with Bundles selected, the card checks
its local status without waiting for the Homebrew inventory worker. It reads
the fixed Lodge setup marker, not its contents, and shows **Lodge is set up.**
when it finds the marker. It does not set up Lodge or write its files.

When mise is not executable on PATH or at `~/.local/bin/mise`, the installed
Lodge card shows a copyable mise install command for the user to run separately.
Returning to Bundles rechecks both locations without running mise, so the
command disappears after the script installs to `~/.local/bin` even if the
app's PATH did not change.

### Optional Snow shell setup

Apps → Bundles probes the per-shell loaders in `/usr/share/snow/shell` on a
worker. An image without any loaders (or a disabled Bundles group) does not
show shell setup. **Set it up** on **Everyday terminal** opens bat, eza and
zoxide, and **Shell workflow** opens Starship, fzf, direnv and Atuin as well as
**Use recommended**. A legacy `cli` row keeps the combined setup, and absent
Brewfiles get setup-only rows so previous choices can still be managed. A
missing executable leaves its switch off (and a saved choice clearable);
**Use recommended** is disabled unless at least one installed recommended tool
has a new, available and conflict-free choice. The set does not select cat or
ls aliases or clear saved choices. The panels do not require the
installed-package group, install tools, or run a shell or dotfile manager.

For Zsh and Fish, and for Bash without Lodge, use the existing marked startup
line. With the line, the
switches change only the exact links to the image's snippets; existing links
and lines keep working. Without the line, saved choices can be cleared or
activated by adding it. The confirmation shows the exact file and line and
names the installed saved and newly selected shell tools it can activate. A
job checks the preview again and adds the line only after saving any
requested choices. **Add the line** is disabled if it has no choice it could
load. **Remove the line** requires consent and leaves the saved links in
place. The setting describes what a new terminal can load, not a probe of a
running shell. See [Snosi ADR-0064](https://github.com/frostyard/snosi/blob/main/docs/adr/0064-opt-in-to-shell-setup-with-links.md)
for the image and symlink contract.

A readable ordinary file `<home>/.local/share/chezmoi/.lodge.toml` marks a
[Lodge](https://github.com/frostyard/lodge) setup for Bash. The path is fixed
from the home directory and ignores `XDG_DATA_HOME`. The probe pins directories
without following links. Group-writable directories are accepted; world-writable
ones are not. It opens the marker nonblocking and without following a final link,
and checks its type without reading its contents. A link, non-regular file or
unreadable path means no Lodge setup. Recognition runs neither `lodge` nor
`chezmoi`; chezmoi without this marker does not withdraw Bash setup.

The Homebrew inventory refresh (`Brew.RefreshApps`) also checks this marker
on its worker, independently of Bundles. If a Lodge setup was detected,
Homebrew formula uninstall confirmations explain that **if** the tool is in
Lodge, it stays in the setup and Lodge can reinstall it. They point to
`lodge remove` to remove the tool from the setup. The marker does not tell
Snow Manager which tools are listed: it does not read Lodge's choices. Cask
confirmations and the Homebrew uninstall job are unchanged.

For Bash with Lodge, both terminal-tool setup pages name Lodge and hide the
switches, recommendation, line controls and help. If a non-comment line ends
in `# Snow shell setup` (ignoring trailing spaces and tabs), the panel says
it can still load switched-on Snow tools and explains how to delete it manually
and run `lodge save`. This check is broader than the exact-line editing check:
Lodge can leave an indented line. Without a marked line, the panel reports any
saved Snow tool choices as inactive, provided it could read the file.
`SetTool` on, `RecommendInstalled` and `ChangeLoader` add recheck the marker
to refuse a new Bash choice from an older page.

When Snow still offers shell setup, managed, symlinked and unsuitable files
are copy-only. In that case users
can save their choices explicitly and copy the line to add themselves. A
bounded read-only probe follows symlinks to readable regular files for status
and conflict hints but never supplies a write target. The backend pins ordinary
directories below the resolved home, refuses foreign files, hard links and
metadata it cannot preserve, revalidates the preview, and atomically replaces
only a suitable startup file. New files are mode 0600 and never replace
another file. Returning to Bundles or focusing its window rereads the startup
files on a worker; an event during a read or write queues one more read.
Rehearsal writes nothing.

### Fonts bundle setup

See [ADR-0033](../adr/0033-keep-bundle-font-setup-separate-from-shell-files.md).
The Fonts row opens its own detail view. `internal/shellsetup` probes
Fontconfig for installed monospace Nerd Fonts. The picker uses the first Nerd
Font name on each `fc-list` line and deduplicates the resulting families.
For icon setup, strip the size from the current desktop font setting and
match the longest offered family that equals the remaining text or prefixes
it followed by a space. This lets weights such as `Semi-Bold` match without
adding picker choices.
It uses GIO on a worker to check Ptyxis and Igloo's desktop entries and
`use-system-font` settings.
The offered setting is GNOME's `org.gnome.desktop.interface`
`monospace-font-name`, not a terminal profile; other apps following it change
too. At least one resolvable terminal entry must have a host schema, and all
such terminals must follow the setting. Skip entries without a host schema,
including Forky's visible Ptyxis alias for Igloo and Flatpak exports; the
hidden canonical Igloo entry still counts when its schema is installed.
No font is applied by installing the bundle. Enabling preserves the prior
numbered font size when readable (otherwise uses 11) and saves the previous
*user* value, or unset, and the intended write in `~/.config/snow/fonts/state.json`
before applying. The receipt outlives the window and bundle installs. If the
Fonts Brewfile disappears, a setup-only Fonts row keeps Off or Clear saved font
choice available and also exposes any saved icon links. Off restores or resets
the setting only when the user and effective values still exactly match Snow
Manager's write. Otherwise it clears only the receipt. The state lives in a guarded
directory beneath the home; malformed or foreign state is
not replaced. Mutations use the serial jobs queue and are not run in dry run.

The Fonts page offers two optional per-shell exact links, `11-starship-icons`
and `26-eza-icons`, on images that provide the snippets, for accounts using the standard
`~/.config/snow/shell` link location. Both need an installed Nerd Font in use,
the matching shell tool switched on, and that shell's marked setup line.
The icon action does not add or remove the line. An unmet prerequisite
leaves the icon switch inactive and any saved choice clearable. With Lodge,
Fonts hides both Bash icon switches. A saved Bash choice can still be removed
with **Clear saved prompt icon choice** or **Clear saved ls icon choice**.
`SetIcons` rechecks Lodge before enabling a link; Lodge does not affect
the desktop font setting or the Zsh and Fish switches. Removing the line leaves
the icon links saved along with the tool links. The image rechecks conditions in
new shells and adds icons only to Snow's own Starship fallback and eza alias. It does not
replace a personal config or alias. The app ignores `STARSHIP_CONFIG` only for
an exact Snow fallback path tagged with `__SNOW_STARSHIP_FALLBACK=1`; an
existing personal file still takes priority. Older images still offer the
font setting where supported, without the icon snippets.

### Typed search and install

`Search` trims the query and delegates to the pure injected seam
`searchWith(run, query)`. It queries formulae and casks separately because
Homebrew's combined human-readable search output does not reliably label every
result, while `--formula` and `--cask` make the namespace unambiguous. Homebrew
exits non-zero when one namespace has no matches; only its specific
`No formulae or casks found` diagnostic becomes an empty category. Other
errors remain failures. `homebrew_test.go` drives a fake runner to assert both
argv sequences, type preservation, empty-category handling, error
propagation, blank-query behavior, and header filtering.

`Brew.Search` and `runSearch` (`internal/views/brew_search.go`, the Search
Homebrew tab of the Apps page, `brew_search_group`) give each query a generation
from the search's own `actionstate.RefreshGate`, so an older slow query cannot
replace newer results; a search and an inventory reload never retire each
other. An ordinary failed search logs its full diagnostic and draws
`appsBrewSearchErrorMessage` instead of the raw output. An `UntrustedTapError`
keeps its established trust text, and another account's Homebrew keeps its
notice instead of the search controls. The tab still links to Bazaar when
Apps shows **Open Bazaar**. Results keep their `Formula` or `Cask` kind,
and `pageview.BrewSearchStatus` says what the field searched for and found.
Each row first shows the exact install command (`pageview.BrewInstallCommand`).
Once the results arrive, `loadDescriptions` starts at most one background
`homebrew.Descriptions` call per kind, asking for at most
`homebrew.SearchDescriptionLimit` (20) names. A returned description replaces
the command on that row's second line; a pending, missing, failed or timed-out
lookup leaves the command there. Description keys include the package kind, so
a formula and a cask with the same name keep separate text. Failures and names
missing from an answer go to the log, not to the page. The query's generation
guards these answers too, so an older search's descriptions cannot land on a
newer result list. Results beyond the cap keep their commands. When a
description arrives, the row keeps its fixed height and single-line subtitle.
The redraw preserves scroll position, keyboard focus and any running install.
The install confirmation always shows the command.
`askInstall` takes the result's `brewAction` gate (an `actionstate.Gate`) and
asks through `Env.Dialogs`; cancel restores it. On confirm `runInstall` queues
`homebrew.Install(result.Name, result.Kind == homebrew.Cask)` as a job (key
`formula:<name>` or `cask:<name>`) and shows `Installing…`.
`actionstate.PackageInstall` is the tested authority for restore/complete/refresh:
a failure restores the control with an error toast, a dry run restores it with
the `actionmsg.Install` preview toast, and a live success completes it as
`Installed`, records an activity entry and calls `RefreshApps`.
`Brew.RefreshApps` (`brew_apps.go`) takes a generation from the inventory's own
`RefreshGate`, lists formulae and then casks on one worker, does nothing while
`brew_group` is off, and publishes only while its generation is the newest; a
list that fails keeps the rows it had, records its full error in
`AppsStatus.Err`, and writes that diagnostic to the log for a report.

### Installed Homebrew actions

The Apps page shows the formula and cask rows from the inventory with the
Flatpak apps, in one sortable table with an inspector (`internal/views/apps.go`).
An ordinary list failure shows `appsBrewErrorMessage` and **Try again**
instead of Homebrew's raw output. The button stays focusable while busy and
reloads only Homebrew. The loading line stays hidden and the tab bar keeps
its slot even before **Not installed** appears. When the retry succeeds,
**Refresh installed apps** inherits focus if it was still on **Try again**,
without scrolling. An `UntrustedTapError` keeps its established trust text,
and another account's Homebrew keeps `brewOtherAccountText`. `Brew.Apps`
gives the Homebrew rows and `Brew.Act` runs their actions. A formula offers
Pin or Unpin and Uninstall, a cask Uninstall, and an outdated package Update, which queues the same upgrade job as the Updates page. A
formula's pinned state shows in the table and the inspector. Each installed
row has one `brewAction` (an `actionstate.Gate` plus the label of what runs)
shared by all its controls, so a pin and an uninstall cannot overlap; an
upgrade of the same name and the row's action wait for each other
(`rowInUse`, `upgradeInUse`). Pin, Unpin and Uninstall ask first through
`Env.askAppAction` (`frostui.Confirm`): pin/unpin is a plain confirmation,
while uninstall is destructive and names whether the target is a formula or
a cask. The focus request identifies the row and its specific action.
A confirmation holds the shared gate without showing **Working** in the
row or **Working…** in the inspector. Cancel or Escape releases the gate
before the redraw, so the neighboring controls are usable again.

After confirmation the inspector shows **Working…**, and
`runPin`/`runUninstall` queue a job that calls
`homebrew.Pin`, `Unpin` or `Uninstall(name, isCask)` on the job's goroutine,
using the name from the installed listing without adding a tap.
`Brew.finishMutation` applies `actionstate.PackagePin` or
`PackageUninstall`: a failure restores the controls and shows an error toast;
a dry run restores them with the `actionmsg.Pin`/`actionmsg.Uninstall`
preview toast; a live success completes the old controls, records an activity
entry and starts both the generation-guarded `RefreshApps` and
`loadOutdated`, because a pin or an uninstall changes the outdated list. The
reload, rather than the action, owns row replacement, so overlapping loads
cannot publish stale installed state; `brewKeepRows` carries an action that
is still asked or running over a reload (`brewKeepRunning`), so the reloaded
row shares its gate, and keeps a completed control while the list of its kind
failed, so the last known row of a package uninstalled or pinned live never
offers the same action again (`TestBrewFailedRefreshKeepsCompletedControls`).

### Homebrew update source (`internal/views/brew_source.go`)

The Homebrew source of the Updates page (`brewSource`, a `views.UpdateSource`)
exists while `brew_updates_group` or `brew_trust_group` is on, and is
unavailable when Homebrew is missing or
[another account's](#homebrew-of-another-account-internalhomebrewaccountgo).
`Brew.loadOutdated` takes a generation
from the outdated list's `RefreshGate`, runs `homebrew.ListOutdated` on a
worker, and on the UI thread publishes only while that generation is current;
a `done` callback, when given, runs for every reload, the superseded ones too,
so a control waiting on it is never stranded. `actionstate.OutdatedRefresh`
decides the result: a failed check keeps the last known rows and count and
reports `Error refreshing updates: ...` as the source's error; a successful
one replaces them, including with none. The source's items are the outdated
packages (`From` the installed version, `To` `Package.Latest`). The note
comes from `pageview.BrewSourceNote`.

`brewSource.Status` reports untrusted taps separately from an unanswered
check. A skipped tap rules out an up-to-date summary, but does not count as
an update or a check failure. A failed tap check likewise rules out an
up-to-date summary and withdraws tap warnings and actions, including any
from the previous check. It does not discard the outdated package list.
**Review Homebrew taps** restores any dismissed trust banners and scrolls
to the first one on Updates. This action does not run a command or grant
trust. When `brew_trust_group` is off, the tap check and its banners stay
off; the summary points to `brew trust --help` in the terminal instead.

Apps joins installed and outdated formulae by kind, tap and short name.
The installed reader takes the tap from `tap` or a qualified `full_name`;
`parseOutdated` gets kind from the two arrays and a formula’s tap from its
qualified name. The tap identity is the local `owner/repo` name, including
for a custom Git remote. The address-based trust reference is separate.

For bare formulae, `ListOutdated` reads the installed formulae separately
from Apps. It accepts a unique installed core candidate with a reported
version that appears in the outdated entry and with `outdated` set. Missing,
failed or ambiguous source evidence leaves the formula on Updates but gives
it no Apps badge or Update button.

Apps matches casks by kind and exact reported name. `ListOutdated` does not
look up cask sources or require installed cask info to say `outdated`: a
self-updating cask can appear in `brew outdated` in greedy mode even when
`brew info` reports `outdated: false`.

The badge key is only for matching Apps offers. Each upgrade is one job
(`Brew.upgradeJob`), keyed by the unchanged name from `brew outdated`.
Badge matching does not qualify the argument, add a kind flag, or affect
which package Homebrew resolves.

`Brew.finishUpgrade` applies `actionstate.PackageUpgrade`: a failure restores
the control and leaves the item and the count unchanged (an untrusted-tap
failure gets the `trustmsg` text, see "Tap trust" below); a dry run shows the
`actionmsg.Upgrade` preview and restores the control without a refresh,
because nothing changed; a live success completes the control, removes the
first Updates row with the reported upgrade name, records an activity entry
and starts a full `loadOutdated`, then reloads the installed inventory once no
other upgrade waits. `Brew.UpdateMetadata` runs `brew update` as a job under
its own gate and applies `actionstate.MetadataUpdate`: a failure and a dry
run restore the control (with an error toast or the `actionmsg.SelfUpdate`
preview); a live success keeps the control busy and restores it from
`loadOutdated`'s `done` callback once the reload finished.

### Error handling

`runBrewCommand` is a thin wrapper: it applies the dry-run skip (before any `exec.Cmd` exists; skipped mutations log `[DRY-RUN] Would execute: brew ...` and report the command with `cmdlog.DryRun`), builds a context from `commandTimeout(args)`, and delegates to the unexported `runBrewCommandAt(ctx context.Context, exe string, args ...string) (string, error)`, always passing `"brew"`. The executable path and context are parameters purely so `runner_test.go` can drive a `#!/bin/sh` script from `t.TempDir()` and control the deadline — the same seam `stageexec.Run` gives OS staging. No exported function takes a `context.Context`: callers get deadlines, not cancellation.

`runBrewCommandAt` starts the command in its own process group (`cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`) and sets `cmd.Cancel` to `syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)`, so brew's helper processes (git, curl, download workers) are killed with the command instead of being orphaned when only the direct child is signalled. `cmd.WaitDelay` (5s) bounds the wait, because those helpers inherit the stdout/stderr pipes and a straggler would otherwise hold `Wait` open indefinitely. `cmd.Run` still reaps the child. It announces the command with `cmdlog.Start`, tees stdout and stderr through the trace (`trace.Stdout(&stdout)`, `trace.Stderr(&stderr)`) while still buffering both for parsing and diagnostics, and ends it with `trace.End(err)`. The JSON stdout of `brew trust --json=v1` and `brew info --installed --json=v2` (including `--formula` and `--cask`) is buffered without teeing it to the console. Command start, end and stderr are reported as before.

Failures classify into exactly five distinct outcomes, checked in this order — `errors.Is` against `context.DeadlineExceeded`/`context.Canceled`, never `==` on `ctx.Err()`, so a wrapped cause still classifies:

| Condition | Result |
|-----------|--------|
| The context deadline expired (`commandTimeout(args)` elapsed) | `*Error`, message `Command '<exe> <args>' timed out`, unwrapping to `context.DeadlineExceeded` |
| The context was cancelled by its owner | `*Error`, message `Command '<exe> <args>' was canceled`, unwrapping to `context.Canceled` |
| The command exited non-zero and its diagnostic text (see below) matches `isUntrustedTapMessage` | `*UntrustedTapError` carrying the diagnostic message (see "Tap trust" below) |
| The command exited non-zero otherwise | `*Error` carrying the diagnostic message, unwrapping to the `*exec.ExitError` |
| The executable is missing (`exec.ErrNotFound` for a bare name, `fs.ErrNotExist` for an explicit path) | `*NotFoundError` ("Homebrew not found…") |

**Non-zero-exit diagnostics (`internal/homebrew/diagnostic.go`).** What a non-zero exit carries depends on `changesState(args)`:

- **Read-only command** (`info`, `search`, `outdated`, `tap-info`, ...): the diagnostic text is the whole stderr, and the message is `Brew command failed: <stderr>` verbatim. Stdout is ignored and the runner adds no log line; `Brew.RefreshApps` and `Brew.runSearch` log inventory and search failures as described above. `searchKind` matches `"No formulae or casks found"` on this full text, and a namespace with no matches is an ordinary empty result, not a failure worth a log line.
- **State-changing command** (`install`, `upgrade`, `bundle`, `trust`, ...): the diagnostic text is `joinCommandStreams(stdout, stderr)` — both streams, stdout first, a blank stream omitted. `brew bundle` runs each entry's real installer (flatpak, mas, ...) with its stderr merged into stdout, buffers it, and replays it on stdout when the entry fails, while brew's own restatements ("Installing <name> has failed!", "`brew bundle` failed! N Brewfile dependencies failed to install") go to stderr. Reading stderr alone therefore discarded the only line naming the cause, and the bundle toast showed a progress line instead. The full joined text is logged as `Command '<exe> <args>' failed:` followed by the output, which is the evidence a bug report needs. The message is `Brew command failed: <summary>`, where `summarizeDiagnostic` picks one line: the first explicit error line (`isErrorLine`: a case-insensitive `Error:`/`error:` or `fatal:` prefix, or `Failure while executing`), else the first line reporting a failure (`isFailureLine`: contains `failed` or `failure`), else the last non-blank line. `diagnosticLines` keeps only the final state of carriage-return progress rewrites but treats a trailing CR as a CRLF line ending. `elideMiddle` cuts a line longer than 240 runes in the middle (keeping the last 60 runes, joined by ` … `), on rune boundaries, so both what failed and what it failed on survive. If both streams are blank, the message falls back to the exit status (`Brew command failed: exit status N`).

`isUntrustedTapMessage` is checked against the same diagnostic text, so for a state-changing command an untrusted-tap complaint on either stream still yields `*UntrustedTapError`. `diagnostic_test.go` calls `joinCommandStreams`, `summarizeDiagnostic`, `diagnosticLines`, `isErrorLine`, `isFailureLine` and `elideMiddle` directly; `runner_test.go` drives fake scripts through the bundle split-stream case, the one-line summary, the silent-exit fallback, untrusted-tap detection on stdout, and a read-only failure that keeps its full stderr.

A deadline and a cancellation never produce the same message, and neither surfaces as `signal: killed` — the process is killed by ChairLift's own `Cancel` func, so the raw wait error is replaced by the classified one. `Error` carries an `Err error` field and an `Unwrap() error` method, so `errors.Is(err, context.DeadlineExceeded)` works for callers while `Error` keeps satisfying `error` and keeps its human-readable `Message`; views use `errors.As` only where a trust refusal needs its established text. `internal/homebrew/runner_test.go` covers each outcome against a fake script, asserts the deadline and cancellation messages differ and contain no `signal: killed`, and `TestRunBrewCommandAtKillsProcessGroup` proves the process-group kill by having the fake script spawn a background `sleep`, recording its PID, and polling `syscall.Kill(pid, 0)` until it returns `ESRCH` — proving the helper is gone, not merely that the parent returned.

### Tap trust (Homebrew 6) (`internal/homebrew/trust.go`)

Homebrew 6 introduced trust for taps and for individual formulae and casks. Packages from an untrusted tap can still be loaded if they are individually trusted. Critically, **`brew list`/`brew info` also refuse to load untrusted-tap formulae**, so there is no supported `brew` command that lists what's installed-but-untrusted — ChairLift has to reconstruct that set itself from on-disk state.

**Detection (`ListUntrustedTaps`)** combines four sources:
1. `brew tap-info --installed --json` — parsed for each tap’s `name`, `trusted`, `remote` and `custom_remote` fields (`parseUntrustedTaps`). This gives the whole-tap trust verdict and Homebrew’s classification of each current remote, not what is installed or individually trusted. Taps without the flag on pre-6 Homebrew are left out, since tap trust does not apply there. `runBrewCommandAt` runs every `tap-info` invocation with `HOMEBREW_NO_GITHUB_API=1` appended to the inherited environment: the JSON also reports whether each tap is private, which brew asks the GitHub API, and on Linux that lookup's credential probe (into a nonexistent `git credential-osxkeychain`) intermittently kills the command with `Error: Broken pipe`. The fields ChairLift reads are local state, so no information needed for the check is lost. No other brew command gets the variable (`TestRunBrewCommandAtKeepsTapInfoOffTheGitHubAPI`).
2. Cellar keg receipts (`installedFormulaeByTap`) — walks `<prefix>/Cellar/<formula>/<version>/INSTALL_RECEIPT.json` and reads `.source.tap`, since brew's own listing commands can't see these formulae. One receipt per keg is enough to attribute the formula to a tap.
3. Cask install receipts (`installedCasksByTap`) — reads `<prefix>/Caskroom/<token>/.metadata/INSTALL_RECEIPT.json` and takes `.source.tap`, mirroring the formula path. Homebrew's `Cask::Tab.create` writes that receipt directly in the cask's `.metadata` container, one level above the versioned subdirectories, and it is the authoritative origin recorded at install time. Tokens with no readable receipt, malformed JSON, or an empty `source.tap` are skipped, as are hidden directories. API-installed casks record `homebrew/cask`, which `tap-info` reports as trusted, so they never reach the result. The earlier scan of versioned `.metadata/*/*/Casks/*.json` metadata could not see tap-sourced casks at all: a cask installed from a tap is saved as a `.rb` Caskfile, so no `Casks/<token>.json` exists for it, and the casks the remediation UI exists for were silently dropped.

4. `brew trust --json=v1` — reads the `formulae` and `casks` arrays from the object Homebrew prints, including empty arrays when there are no entries. This is a listing of stored entries, not a per-package trust verdict. For taps on their default GitHub remote, matching `tap/name` entries remove candidates of the same kind. For a custom remote, the package kind and name must match and the address in the `<remote>/name` entry must match the current remote. A bare `tap/name` entry cannot establish trust for a custom remote; missing or ambiguous address information leaves the package on the warning. The one exception is a tap with no Git remote, which Homebrew reports with an explicit null `remote`: its entry is the bare `tap/name`, and that matches. If the command fails (including an unsupported option) or does not return a usable listing, the check returns an error instead of assuming the candidates are either trusted or untrusted. Dry runs do not invoke the command.

Homebrew 6.0.22’s `cmd/trust.rb` only exposes the stored entries; `Trust.item_trust_name` and `Tap#reference` define the stored key, and `Tap.same_remote?` defines address equivalence. ChairLift uses their lowercased keys and the same known-host equivalences: GitHub SSH and HTTPS forms can refer to the same repository, and `.git` and trailing slashes are ignored on GitHub, GitLab.com and Codeberg, not on self-hosted Git. It does not call `brew ruby` (a developer command), load package definitions to probe trust, or read or modify the trust file itself. Homebrew can also accept an explicit `tap/name` package entry on a custom remote; ChairLift does not use that fallback, since it does not identify the address the person approved.

The result lists taps with remaining candidates (`UntrustedTap{Name, Formulae, Casks}`, with qualified names ready to pass to `brew trust`). The warning clears once a check finds all installed packages individually trusted at the current address, even if the tap’s `trusted` flag stays false.

Apps' Installed tab uses that same result, not the inventory returned by
`brew list`. When Homebrew inventory is enabled and there are warnings to
review, one line explains that skipped packages need trust. Its **Homebrew
warning on Updates** link calls `Brew.reviewTaps`, like the Overview action:
it restores dismissed banners and moves focus to the first one. There is
no trust action on the Apps page. If the trust group is off, a check fails,
or there are no packages left to trust, the line stays hidden.

**`TrustPackages(tap)`** runs `brew trust --formula <formulae...>` and/or `brew trust --cask <casks...>` for the listed packages. This is a **per-user** operation (Homebrew stores trust in `$XDG_CONFIG_HOME/homebrew/trust.json` if set, or `~/.homebrew/trust.json` otherwise) — it does not use `pkexec` and does not require root, unlike bootc staging or updex writes.

Because `brew trust --formula/--cask ...` has `args[0] == "trust"`, and `trust` is one of homebrew's ten `stateChangingCommands`, `TrustPackages` runs under the 30-minute mutation timeout rather than the 30-second read budget — granting trust can trigger substantial work — and, by the same map membership, no-ops under dry-run at the exec layer (see "Cross-cutting: dry-run" below). A nil error from a dry run therefore does not mean anything was trusted. The Updates page shows each tap flagged by the trust check as a warning banner in the Homebrew source's card (`brewSource.Extra`, text from `pageview.BrewTrustBanner`); the banner's close hides it until the next check, and the source's note counts the untrusted taps. The banner's action ("Trust <package>" or "Trust N packages") and the palette's "Trust <tap>" command call `Brew.AskTrust`, which takes the tap's gate and asks through `Env.Dialogs`, listing the packages (`pageview.UntrustedTap`). On confirm `runTrust` queues `homebrew.TrustPackages` as a job. On success it computes `decision := actionmsg.TapTrust(b.dryRun(), tap.Name)` once and gates every UI change on `decision.MutateUI` (exactly `!dryRun`): when true, the tap leaves the untrusted list (so its banner goes and its packages are no longer held), its gate completes, an activity entry is recorded, and `loadOutdated` and `RefreshApps` reload the outdated and installed packages, since newly trusted packages may now show. If a tap check was running, `loadTaps` starts a newer one so the pre-trust result cannot restore the warning. When `MutateUI` is false, the tap and its banner stay, the gate is restored, and neither package list is refreshed. `decision.Toast` — a preview string under dry-run, "Trusted %s. Its packages can update again." otherwise — is shown in both states. A failure restores the gate with an error toast; cancellation restores it without one. Neither refreshes the lists. This mirrors the `actionmsg.MaintenanceScript`/`ScriptDecision` pattern: the UI-mutation gate itself, not just the toast wording, is what `actionmsg_test.go` asserts.

**`UntrustedTapError`** — `runBrewCommandAt` (`internal/homebrew/homebrew.go`) inspects failed commands' diagnostic text (stderr for a read-only command; stdout and stderr joined for a state-changing one, see "Non-zero-exit diagnostics" above) for `"untrusted tap"` or `"taps are not trusted"` (`isUntrustedTapMessage`) and returns `*UntrustedTapError` instead of the generic `Error` — only on the non-zero-exit path, and only after the deadline and cancellation branches have been ruled out, so a timed-out or cancelled command is never misreported as a trust problem. The type is unchanged and unwrapped by the classification. The UI's three type-based dependencies all use `errors.As(err, &trustErr)`: `Brew.finishUpgrade` (`internal/views/brew_source.go`) turns the failure into a trust message, `Brew.AppsStatus` (`internal/views/brew_apps.go`) preserves the established inventory row, and `Brew.runSearch` (`internal/views/brew_search.go`) preserves the established search text. Ordinary inventory and search failures get their plain messages.

The upgrade-failure toast text adapts to whether the trust banner can show. `Brew.finishUpgrade` calls `trustmsg.UpgradeMessage(name, b.enabled(brewUpdatesPage, groupBrewTrust))` (`updates_page`/`brew_trust_group`) (`internal/views/trustmsg`, see "View-layer toast and decision helpers" below) and reloads the untrusted taps, so the banner can appear if the check confirms there are packages still to trust. With `brew_trust_group` on, the message points to the banner ("trust the tap in the Homebrew card of Updates"); with it off, the message is self-contained — it states the package can't be upgraded until its tap is trusted, with no reference to a part of the page that does not exist.

**Cross-group safety** — `brew_trust_group` and `brew_updates_group` are independent. `runTrust` (reachable with only `brew_trust_group` on) calls `loadOutdated`, which checks `brew_updates_group` first and does nothing (its `done` callback still runs, with false) when that group is off. `RefreshApps` checks Apps' `brew_group` before starting any work; `loadTaps` likewise returns at once when `brew_trust_group` is off, and the source's items are empty unless `brew_updates_group` is on. That is the config-driven-visibility invariant: code reachable from another group's action checks its own group before it touches that group's state.

### View-layer page presentation (`internal/views/pageview`)

`internal/views/pageview` is one of the seven pure leaf packages under
`internal/views/` (the others are `actionmsg`, `actionstate`, `bundleview`,
`featurestatus`, `flatpakstatus` and `trustmsg`, each in its own subsection
below). None of them imports a UI package. `pageview` owns the presentation
text and small decisions the command-center pages draw: the views draw it
with MyGo and compose no row text, status text, Help-link inventory,
os-release parsing or maintenance invocation of their own. Since
[ADR-0017](../adr/0017-mygo-command-center-window.md) the views themselves
hold headless tests (`ui.NewTester`), but the decisions stay in these
packages, where a table-driven test of a function is cheaper and clearer
than a frame ([engineering lessons](engineering-lessons.md#no-tests-in-puregotk-packages)).
The layout began as
[ADR-0007](../adr/0007-pure-leaf-packages-route-around-untestable-gtk.md),
which ADR-0017 supersedes.

Its exported outcomes are:

- `BrewBundle` returns the path alone or `description — path`, and
  `SearchResult` preserves the result's typed Formula/Cask label. The Apps
  table draws an app's version and pinned state in columns of its own, so the
  GTK rows' `FlatpakApplication` and `HomebrewPackage` are gone.
- `UntrustedTap` combines formulae and casks in that order, strips each
  tap-qualified package prefix for display, and includes the installed count;
  the trust confirmation lists it.
- `FlatpakName` returns the reported app name or, for a blank name, the
  application ID. `FlatpakUpdate` uses that title, always includes the
  application ID in its subtitle, adds the version arrow only when a new
  version exists, and adds the user-installation suffix only for user updates;
  the Flatpak source takes its title and keeps the ID detail. `FlatpakActionName`
  starts with the same name and, when another known copy has the same ID or
  name, adds the fewest fields that distinguish the target from every
  conflicting copy. It tries one field
  before a combination, in branch/installation/ID order; an empty branch means
  `stable` for this comparison, and the installation labels are `your account`
  and `system installation`. With no conflicting copy it adds nothing.
- `brew_text.go` holds the Homebrew text of the command center:
  `BrewfileEntries` lists the packages a Brewfile installs (every `brew`,
  `cask`, `mas`, `vscode`, `flatpak`, `whalebrew`, `go` and `cargo` line, in
  order; comments, blank lines, `tap` lines and unreadable lines are left out,
  and a formula's or cask's tap prefix is dropped), for the bundle rows;
  `BrewShortName` drops a tap prefix (`ublue-os/tap/bluefin-cli` is
  `bluefin-cli`); `BrewCount` gives "1 package" or "3 packages";
  `BrewTrustBanner` returns the Updates warning ("Homebrew skips <packages>
  because <tap> is not trusted."; more than four names are summed up as
  "a, b, c and N more") and action ("Trust <package>" or "Trust N packages";
  no action with an empty list); `BrewSourceNote` is the line under the
  Homebrew source's title
  ("3 outdated · 1 held · 1 untrusted tap", "Up to date", or nothing before
  the first check); `BrewSearchStatus` says what the search field searched
  for and found; and `BrewInstallCommand` is the exact `brew install
  [--cask] <name>` an install from a search result runs, which its
  confirmation shows and its row shows until an optional description arrives
  or when no description is available.
- `FirmwareUpdate` titles the row with the device name (falling back to
  `Unknown device`) and builds the subtitle from the parts that exist —
  `Vendor · 1.2 → 1.3` — omitting an empty vendor and keeping only the version
  that is known. `FirmwareUpdatesSubtitle(count, err, retainedRows)` returns a
  `Status`: `No firmware updates found` for an empty list, singular or plural
  "update available" text otherwise, and `Error checking firmware updates:
  <err>` when the query failed; the firmware source shows its text as its note
  or its error, and does not use the `Expandable` field. An empty list does not
  tell ChairLift whether fwupd found any devices it could check. The firmware
  card uses the full note instead of saying `Up to date`; `updatesPage.stage`
  uses the shorter `None found` in the Update run's single-line stage chip.
  `FirmwareInstallConfirmation` returns the confirmation dialog's heading and
  body; the body always carries the power warning, then the restart sentence,
  the shutdown sentence, or the "some devices restart or disconnect" sentence,
  and always ends with `Snow Manager will not restart the computer for you.`
  `FirmwareBlockedUpdate` returns the same row text for a device fwupd cannot
  flash now, appending the reason after ` · `; that item is held.
- `SysupdateUpdateSubtitle` words the stager's record as the system image
  source's note. When `sysupdate.Status.Deferred` is true it returns
  `DeferredUpdateNote` ("Last scheduled update was put off because the
  connection was metered") unless the staged restart instruction or the
  held-rollback explanation takes precedence. `System.imageNote` also gives
  priority to a queued Go back or an unconfirmed run (the latter does not
  replace a known hold). The wording names the past scheduled decision, not
  the live connection. The Updates header and Overview update summary add
  "scheduled update put off" when that flag is true and the image source
  applies and reports no running stager, staged restart or queued Go back. The Features card passes only its own source
  to the formatter and does not show this part.
- `PreviousSnow` names the other build by date: an earlier Snow to go back
  to, another Snow also installed, a confirmed empty slot, or an unknown
  version. Overview and Maintenance share the sentence; Maintenance omits
  the unknown-version case when the Go back button names a Snow, and
  Overview names that same Snow by date instead. When the update check and
  the offer disagree, both pages use the offer's Snow; without an offer,
  both use the shared deployment status. Both pages omit the whole sentence
  while the return is queued.
- `BootcUpdateSubtitle` distinguishes not staged, staged without a version,
  and staged with a version. `BootcStageResultSubtitle` returns that staged
  text after a staged action, otherwise preserves the stage script's final
  message when one exists and falls back to `System is up to date`.
- A system image run that staged nothing is not "up to date" by itself: the
  stager exits zero without writing a record when another job holds its
  lock, and writes `outcome=held-rollback` (exit zero) when the published
  digest equals the rollback deployment. `HeldRollbackSubtitle` words the
  hold neutrally (the match proves neither direction of version movement nor
  who started it; the check time is the last known one) and
  `UnconfirmedSubtitle` words a run with no affirmative record. A held
  source publishes the recorded check time as its `CheckedAt` (zero when the
  record has none), never the reload time, and an unconfirmed run keeps only a
  valid earlier current record as last known while the item is offered again.
  On both read paths, a recorded `outcome=failed` with no staged image
  still supplies a source error when the deferral note replaces the ordinary
  failed-check note.
- `system_overview.go` holds the system text of the Overview and the status
  bar: `ImageChannel` is the update channel an image reference names (its
  tag, looked for in the last path element only, so a registry port is not
  one; a reference by digest or without a tag names none), `StagedNote` is
  the Overview line for a restart-ready image ("VERSION is ready · applies
  on restart"), and `AppDisplayName` names a desktop application by
  its ID only until the Overview's desktop lookup supplies the installed
  entry's localized name ("Mission Center" of
  `io.missioncenter.MissionCenter`; an ID with no capitals stays as it is).
- `Feature` maps the updex description/name to title/subtitle. Its title is
  the fallback when a row has no written name (see
  [Features page](overview.md#features-page)).
- `HelpResources` emits Website, Report Issues, and Community Discussions in
  that fixed order while omitting every unconfigured URL; the Help dialog
  lists them.
- `MaintenanceCommand` returns a direct script invocation for an
  unprivileged action and the exact `pkexec <script>` shape for a privileged
  action.
- `ParseOSRelease` ignores comments, blank lines, and lines without `=`;
  splits a retained line at its first `=`; removes quote characters at the
  value's edges;
  preserves the key and a title-cased label; marks `*URL` fields as links;
  and returns scanner failures. `OSReleaseDetails` presents the OS name
  and labels the available image URLs Website, Documentation, Get help, and
  Report a bug. For a known Snosi product that lists Debian in `ID_LIKE`,
  it adds a Debian base line with the major version and codename when
  available, not the older sysext fallback version. It puts the other
  fields under **More**. `ShortDigest` leaves digests of 19 characters or fewer unchanged
  and truncates longer values to 19 characters plus an ellipsis.
- The Problems page ([ADR-0015](../adr/0015-problems-page-and-opt-in-reporting.md)):
  `FilterRoutineDiskUnlocks` leaves out only a valid `tpm_unlock` record with
  `outcome=ok_after_retry`, `tpm_rc=PCR_CHANGED` and a nonnegative integer
  `retries` below 10. It is presentation-only and leaves the source and
  reporting inventories unchanged. `FilterProblems` applies the separate text
  query. `Problem` returns an item's title (`problems.Title`) and a subtitle
  from `ProblemWhen` ("Today at 15:04", "Yesterday at 15:04", "On Nov 5 at
  15:04", "On Nov 5, 2025 at 15:04", "N times, last …", or "Time unknown")
  plus the unit, feature, version, code, or an unknown kind's name.
  `ProblemsSystemStatus` returns the system section's description and its
  single status row for each problems.json outcome: `SourceMissing` gives
  "No system check results yet"; `SourceUnreadable` and
  `SourceMalformed` give "System checks could not be read"; `SourceOK` with
  no item gives "No problems found" and "Last checked <when>"
  (`LastChecked`), and with items gives no row. `ProblemsAppsStatus` gives
  "No problems found" for an empty apps section, and both add the count of
  dismissed problems to the description. `ProblemDetails` returns the
  content of an open problem card: the hint, the recorded values (a field
  that failed its rule is marked "not valid", a missing one "not recorded"),
  and the local details when there are any. `problems_card.go` holds the
  command-center text: the section headers (`ProblemsSystemSection`,
  `ProblemsAppsSection` and their notes), `ProblemCardText` (a card's title,
  "<subject> · last seen <when>" subtitle from `ProblemSubject`, count
  "once"/"<n> times" from `ProblemCount`, "First seen <when>", and
  `ProblemSeverity`: an integrity error is danger, a TPM unlock that worked
  after a retry, an app error, a weekly count and an unknown kind only
  inform, every other kind is a warning), `ProblemsSubtitle` (the page
  header: how many problems and whether anything leaves the computer),
  `ProblemsSystemNotes` and `ProblemsAppsNotes` (the section headers' "Last
  checked" and dismissed-problem notes), `ReportingCardTitle`,
  `ReportingLimits`, `ReportingSentSummary` and `ReportingSendPending`, and
  `ReportingRunToast` (what a "Send pending reports" run did).
  `pageview/reporting.go` holds the rest of the reporting card:
  `ReportingDescription`, `SentRows`, `SentKindTitle`,
  `ReportingCountRow`, `ReportOffered` (the Report… button's rule),
  `ReportSummary`, `ReportButtonLabel` and `ReportedLabel`, so the phase-1
  promise row is gone. The mode control draws the
  `ReportingModeAsk`/`ReportingModeAuto` constants itself.
  `internal/views/problems_view.go` composes no text of its own.

The package's tests (`pageview_test.go`, `brew_text_test.go`,
`problems_test.go`, `problems_card_test.go`, `reporting_test.go`,
`system_overview_test.go`) call every exported function directly and
table-test every branch above. `wiring_test.go`
(`TestPageBuildersUsePurePresentations`) maps every non-test Go file of
`internal/views` to one domain (`viewDomains`: shared, apps, updates,
overview, features, problems, maintenance) and fails when a file belongs to
none. For the apps, updates, maintenance, features, problems and overview
domains it requires the `pageview`, `actionmsg`, `flatpakstatus`,
`bundleview`, `trustmsg`, `featurestatus` and `problems` calls that domain
must make, and rejects the retired inline implementations: an inline bundle
or Flatpak update `fmt.Sprintf`, a `"pkexec"` literal in the apps and updates
domains, an inline `pkexec`/script `exec.CommandContext` in Maintenance, the
inline feature count, the Problems page's own titles, hints, commands and the
phase-1 "nothing is sent" promise, and an inline os-release title-case or
digest cut.

### View-layer toast and decision helpers (`internal/views/actionmsg`, `internal/views/trustmsg`)

Two of the seven pure leaf packages under `internal/views/` hold the text
and, at the call sites that also change state on success, the accompanying
decision that the views use once a wrapper call returns. Each decision is one
tested function that gates the toast and the state change together, so a
table-driven test proves the mutation gate and the toast cannot drift apart.
Decision records: [ADR-0009](../adr/0009-dry-run-output-convention-and-single-decision-structs.md)
(the decision-struct rule these packages implement) and
[ADR-0017](../adr/0017-mygo-command-center-window.md) (the views are tested
headless, and the decisions stay in the leaf packages).

Every caller reads the dry-run flag once per decision: the Homebrew, Flatpak
and firmware domains read their wrapper's flag (`homebrew.IsDryRun`,
`flatpak.IsDryRun`, `fwupd.IsDryRun`, through a function field), the system
image reads `bootc.IsDryRun`, and the Maintenance,
Features and Problems domains read `Env.DryRun`, the `--dry-run` flag the
app passes to `views.NewEnv`.

- **`internal/views/trustmsg`** (added for issue #57) — `UpgradeMessage(pkgName string, trustGroupAvailable bool) string`, the toast shown when a Homebrew upgrade fails with an `*homebrew.UntrustedTapError`; `Brew.finishUpgrade` calls it (see "Tap trust" above).
- **`internal/views/actionmsg`** (added for issue #56 and extended for issue #8) — builds the toast text for every state-changing action the pages start, and, at each call site where the view also changes a row, a control or a list on success, the execute/complete/mutate/confirm decision itself, so the same table-driven test in `actionmsg_test.go` that checks the toast also checks the gate (see "Dry-run mode" in [overview.md](./overview.md#dry-run-mode) for the general rule this implements). Exported surface, with its callers:
  - `ScriptDecision{Execute bool; Toast string}` + `MaintenanceScript(dryRun bool, title string) ScriptDecision` — `Maintenance.job` (`internal/views/maintenance.go`) computes it once, on the UI thread, before it queues the job; when `Execute` is false the job constructs no `exec.Cmd` at all (c1)
  - `BundleDump(dryRun bool, path string) string` — the Brewfile export's toast (`Brew.runExport`) (c1)
  - `BundleInstallDecision{Complete bool; Toast string}` + `BundleInstall(dryRun bool, name string) BundleInstallDecision` — `Brew.runBundle`
  - `Cleanup(dryRun bool, tool, output string) string` — the Homebrew/Flatpak cleanup toast (`Maintenance.toolDone`) (c1)
  - `Install(dryRun bool, pkgName string) string` — the Homebrew search install toast (`Brew.runInstall`) (c2)
  - `Uninstall(dryRun bool, name string) string` — the Homebrew (`Brew.runUninstall`) and Flatpak (`Flatpak.finishUninstall`) uninstall toast (c2)
  - `Pin(dryRun bool, name string, pin bool) string` — the Homebrew formula pin/unpin toast (`Brew.runPin`) (c2)
  - `Upgrade(dryRun bool, pkgName string) string` — the Homebrew per-package upgrade toast (`Brew.finishUpgrade`) (c3)
  - `Update(dryRun bool, name string) string` — the Flatpak per-app update toast (`Flatpak.finishUpdate`) (c3)
  - `SelfUpdate(dryRun bool, tool string) string` — the `brew update` metadata toast (`Brew.UpdateMetadata`) (c3)
  - `TapTrustDecision{MutateUI bool; Toast string}` + `TapTrust(dryRun bool, tapName string) TapTrustDecision` — `Brew.runTrust`: gates whether the tap leaves the untrusted list (and its banner goes), its gate completes, and the outdated and installed packages reload (c3)
  - `ImageStage(ImageStageEvidence) ImageStageDecision` — the one decision of a finished system image run: dry run previews, a service result describes that run unless live download-only status contradicts unlock, and the legacy decision uses the deployment readback. Only affirmative evidence from a fresh current record can make `Current` true.
  - `FirmwareInstallDecision{Toast, ToastLog string; IsError bool; RestoreControl bool; PublishList bool; CompletedLabel string}` + `FirmwareInstall(dryRun bool, installErr error, report fwupd.InstallReport, name string, needsReboot, needsShutdown bool) FirmwareInstallDecision` — `Firmware.installJob` builds it on the job's goroutine and `Firmware.finishInstall` applies it, from the device's own report rather than from an exit status or the shape of the update offer. Decision table: an install error gives `Firmware install failed: <err>` with an error toast and the button restored; dry-run gives the `[DRY-RUN] Preview: firmware for <device> would be installed — no changes made` preview with the button restored; a flashed install gives the completion text naming the restart, the shutdown, or nothing afterwards; a staged install gives `Firmware for <name> is ready. Restart the computer to finish.`; a not-applied install gives `Firmware for <name> was not installed: <reason>` with an error toast; an unverified install gives `fwupdmgr finished for <name>, but Snow Manager could not check the result: <reason>` with an error toast. `PublishList` is true for every live result whose `report.ListErr` is nil. With a failed list the old items stay, so a flashed or staged install sets `CompletedLabel` (`Installed` or `Restart required`), which holds its item and keeps the install from being offered again, while a not-applied or unverified result restores the button
  - `ProblemDismissDecision{Persist bool; Hide bool; Toast string; Log string}` + `ProblemDismiss(dryRun bool, id, title string) ProblemDismissDecision` — `Problems.dismiss`: under dry-run nothing is written or hidden, the toast is `[DRY-RUN] Preview: dismiss <title> — no changes made` and the log line `[DRY-RUN] would dismiss problem <id>`; live, the page writes the dismissal and hides the card only after the write succeeds (`Dismissed: <title>`). `ProblemDismissFailed(title, err)` is the error toast of a failed write, which keeps the card, and `ProblemDetailsCopied(title)` the toast of "Copy details" (ADR-0015)
  - `ReportDecision` + `Report(dryRun bool, kind string)`, `ReportFailed(kind string, err error)`, and `ConsentDecision` + `ReportingConsent(dryRun, enabled bool, mode string)` — the Report dialog's send (`Problems.sendDialogReport`) and the consent switch (`Problems.applyReportingConsent` and the first-run Reporting step); see [specs/problem-reporting.md](../specs/problem-reporting.md)
  - `FeatureToggleDecision{Record bool; Toast, ToastLog string; Persistent bool; Recheck bool}` + `FeatureToggle(dryRun, on bool, title string, err error) FeatureToggleDecision` — `Features.toggled`: `Record` defers the result toast and activity until the fresh listing, which `FeatureToggleResult` reads. `Persistent` keeps a failure or unknown-result toast visible, and `Recheck` is set for every live attempt. The switches always follow the listing (c5)
  - `FeatureUpdateDecision{Toast, ToastLog string; Persistent bool; Recheck bool}` + `FeatureUpdate(dryRun bool, results []updex.FeatureUpdate, err error) FeatureUpdateDecision` — `Features.updated`: the features update's toast, whether it persists as an error toast, and whether the caller must run the update check again. `Recheck` is true for every outcome — errors and failures included, because a failed run can still change state in part — and false only for the dry-run preview, where nothing ran (see the `featurestatus` section's re-check paragraph). It reads the per-feature results because updex returns a nil error when a feature is held (see the Updex section's "Update results"). Decision table: dry-run gives the preview; `*updex.NotPermittedError` gives "Canceled: Updating features. Administrator permission was not given, so nothing changed." (not persistent); `*updex.NotStartedError` gives "Nothing was updated: <reason>." and `*updex.OutcomeUnknownError` gives "Snow Manager lost the connection to the update service and does not know whether the update finished. It checks the features again now." or, with `Unreadable`, "Snow Manager could not read the answer of the update service and does not know whether the update finished. It checks the features again now." (all persistent); an error with no results gives "Features merged, but activation did not finish. Reboot to finish." for `*updex.ActivationIncompleteError` or "Update failed: <err>" for any other error (both persistent); nil results with a nil error give the same unreadable text; empty results give "No enabled features to update."; only updated (and current) features give "Features updated.", with "Changes apply after reboot." after it only when updex advises a reboot (`UpdateSummary.RestartPending`); only current features give "Features are already up to date."; any other results give one sentence for each outcome. There, too, "Changes apply after reboot." needs a nil error, no failed feature and that advice. With a failed feature or an error, the advice gives "A restart may finish activation." instead, or nothing for `*updex.ActivationIncompleteError`, whose own sentence covers it.

  The plain-`string` functions (`BundleDump`, `Cleanup`, `Install`, `Uninstall`, `Pin`, `Upgrade`, `Update`, `SelfUpdate`, `BootcStage`) select toast wording only. Where an application action also changes row controls or requests an inventory refresh, the separate tested `actionstate` decision owns that effect. The decision-struct functions in `actionmsg` exist because their call sites have no wrapper- or `actionstate`-level gate for the *second* effect: script execution has no wrapper package; a bundle must distinguish a real completion from a dry-run wrapper success; removing a tap from the untrusted list and recording a feature setting in Recent activity are view decisions the wrappers do not make; the features update toast must read the per-feature results to tell a real update from a held one; a firmware install must publish a verified device list only when fwupd's own verification reported a real outcome; a Problems dismissal must hide its card only after a real write; and a report or a consent change must send or persist nothing in a dry run.

### View-layer update action state (`internal/views/actionstate`)

`internal/views/actionstate` is one of the seven pure leaf packages under
`internal/views`. It owns the state machines and complete outcome tables for
the Homebrew and Flatpak actions of the Apps and Updates pages:

- `Gate.TryStart` atomically moves idle to running and rejects every repeated
  callback while running; `Reset` makes a failed, previewed, or fully-refreshed
  action retryable; `Complete` permanently closes a live-upgraded row action.
  Every Homebrew control holds one (`brewAction` in `internal/views/brew.go`),
  and so does the firmware install (`Firmware.installGate`).
- `RefreshGate.Begin` assigns an increasing generation to each refresh and
  `IsCurrent` accepts only the newest, preventing a slower old query from
  publishing after a newer one. The Homebrew inventory, outdated packages,
  untrusted taps and search, the Flatpak installed apps and updates, the
  firmware list, the features listing and check, the system deployments and
  the Problems load each take their own.
- `PackageUpgrade(succeeded, dryRun)` returns exactly three outcomes: failure
  restores the control without changing rows; dry-run success also restores
  it without a refresh; live success requests both immediate row removal and
  a full refresh. `Brew.finishUpgrade` and `Flatpak.finishUpdate` use it.
- `PackageInstall`, `PackageUninstall`, and `PackagePin` share the installed
  inventory mutation outcomes: failure and dry-run success restore the row
  controls without a refresh; live success completes the old controls and
  requests a generation-guarded installed-package refresh.
  `Brew.runInstall`, `Brew.finishMutation` and `Flatpak.finishUninstall` use
  them.
- `MetadataUpdate(succeeded, dryRun)` returns exactly three outcomes: failure
  and dry-run success restore the top-level control without refreshing; live
  success requests a refresh and deliberately does not restore the control
  until that refresh completes (`Brew.UpdateMetadata`).
- `OutdatedRefresh(succeeded, currentCount, discoveredCount)` returns exactly
  two outcomes: failure keeps `currentCount` and does not authorize row
  replacement; success authorizes replacement and adopts `discoveredCount`,
  including zero. `Brew.loadOutdated` uses it, and the Flatpak update reload
  (`Flatpak.applyUpdates`) reuses it with the `Authoritative` result of
  `flatpakstatus.ReconcileUpdates` and the reconciled row count. Reconciliation
  derives that result from the actual query errors: a successful query or a
  partial `RemoteError` answer is usable, even when the healthy remotes returned
  no updates; a whole-query error without a `RemoteError` learned nothing about
  that installation. A load usable nowhere keeps all the last known Flatpak
  rows and count.
- The Homebrew source's note comes from `pageview.BrewSourceNote`; the GTK
  expander's `OutdatedPresentation` is gone.

`actionstate_test.go` table-tests every outcome, races 64 callers against one
action gate (requiring exactly one acquisition), and proves 64 concurrent
refresh requests receive unique generations with exactly one current.
`wiring_test.go` (`TestViewsUseTheActionStateDecisions`) reads
`internal/views`' source and requires, per file, the generation guards and
decisions above: `flatpak.go` (the apps and update `RefreshGate`s,
`ReconcileUpdates`, `OutdatedRefresh` with `status.Authoritative`,
`PackageUpgrade`, `PackageUninstall`), `brew_apps.go` (the inventory gate,
`PackagePin`, `PackageUninstall`), `brew_source.go` (the outdated and taps gates,
`OutdatedRefresh`, `PackageUpgrade`, `MetadataUpdate`), `brew_search.go`
(the search gate, `PackageInstall`, and the result kind carried into
`brew install [--cask]`) and `brew.go` (the shared `actionstate.Gate`). The
outcomes themselves are behavior-tested in `internal/views`
(`flatpak_test.go`, for example `TestFlatpakNonAuthoritativeReloadKeepsKnownRows`,
`TestFlatpakFailedInstallationKeepsRowsWhileTheOtherRefreshes`,
`TestFlatpakRemoteFailureRefreshesOnlyHealthyRemotes` and
`TestFlatpakLiveUpdateRemovesRowBeforeTheReload`, and `brew_test.go`, for
example `TestBrewFailedRefreshKeepsLastKnownRows` and
`TestBrewStaleGenerationsAreIgnored`).

### View-layer Brew bundle state (`internal/views/bundleview`)

`internal/views/bundleview` is one of the seven pure leaf packages under
`internal/views`. It owns the Bundles tab's load presentation and its
per-bundle concurrency state, leaving `internal/views/brew_bundles.go` to
draw the rows.

`Present(count, warning, homebrewAvailable) Presentation` enumerates the
tab's outcomes: zero bundles without a warning produces the
`No bundles available` placeholder; zero with a warning produces the
`Bundles unavailable` placeholder carrying that warning; one bundle uses a
singular available description; several use a plural description; partial
results append the warning while keeping their rows; and any of those states
with Homebrew unavailable appends that install actions are disabled.
`Brew.loadBundles` calls it once with the warning and once without (the
tab's plain description, which does not repeat the warning). The view
composes none of this text itself.

`InstallGate` is zero-value-ready. `TryStart` atomically moves idle to
running and rejects every concurrent caller; `Reset` releases it on cancel or
job completion. `Inventory.Check` decides whether a Brewfile's package status
is known and counts the installed and total entries when it is. This lets a
bundle become installable again after its packages are removed. Tests cover
concurrent acquisition, reset, complete and partial coverage, missing
packages, and unknown status for unreadable inventories or unsupported syntax.

### View-layer Flatpak update status (`internal/views/flatpakstatus`)

`internal/views/flatpakstatus` is one of the seven pure leaf packages under `internal/views/`. It turns the outcome of the two Flatpak update queries into the source's status line and reconciles partial answers with the last known rows. The status text uses only the standard library (`fmt`); reconciliation additionally imports `internal/flatpak` for `UpdateInfo` and `RemoteError`, not for any command execution. Neither part imports a UI package.

Exported surface:

- `Result{Subtitle string; Expandable bool; Authoritative bool}` — the state of one update load. `Authoritative` reports whether the load learned anything usable; false tells the caller to keep the known rows and count. `Expandable` is `count > 0`; the command-center source does not use it.
- `Subtitle(count int, userFailed, systemFailed bool) Result` — derives the text and a boolean-only authoritative estimate, `!userFailed || !systemFailed || count > 0`. `ReconcileUpdates` calls it and then replaces that estimate with the decision from the actual errors, which can identify a usable partial remote answer even when it returned no updates.
- `ReconcileUpdates(current, discovered []flatpak.UpdateInfo, userErr, systemErr error) ([]flatpak.UpdateInfo, Result)` — merges one check into the known rows and derives the merged inventory's status. A successful installation query replaces that installation's rows. A whole-query error without a `RemoteError` keeps that installation's rows and ignores its discovered slice. A `RemoteError` keeps current rows from each named failed remote and replaces every healthy remote's rows with the returned updates, including an empty answer; an empty origin stays because it cannot be matched to a healthy remote. Joined and wrapped errors are walked so every failed remote is known, while an accompanying origin-list error does not discard healthy answers. User rows precede system rows. The result is authoritative when either installation succeeded or returned a partial remote answer; two whole-query failures are not authoritative and keep all current rows.
- `Result.CurrentSubtitle(count int) string` — for an authoritative load, describes the remaining known rows using that load's saved query failures. For other results, returns their original text without presenting retained rows as new findings.

A failed query never invents updates. The distinguishable subtitle outcomes are: both queries ok with no updates → `All applications are up to date` (the only up-to-date claim); both ok with updates → `1 update available` / `%d updates available`; exactly one query failed with no updates → `No updates found in the <ok> installation; the <failed> installation could not be checked`; exactly one failed with updates → the count followed by `; the <failed> installation could not be checked`; both failed with no updates → `Could not check for updates`; both failed with updates → `<count> update(s) available; the user and system installations could not be fully checked`. For a reconciled authoritative load, the count is the merged row count, including retained rows. `<ok>`/`<failed>` are the literal words `user` and `system`. `flatpakstatus_test.go` table-tests every subtitle branch, pairwise-distinct text, singular and plural, the up-to-date claim and the boolean-only authoritative estimate. `reconcile_test.go` separately table-tests full, per-installation and per-remote coverage, empty healthy answers, unknown origins, joined errors and the no-answer case.

The package is pure and holds no state, so it is safe to call from a worker goroutine or on the UI thread.

`Flatpak.loadUpdates` (`internal/views/flatpak.go`) runs on the UI thread, takes a generation from `f.flatpakUpdatesRefresh.Begin()` (an `actionstate.RefreshGate`), and starts its worker with `views.Go`; the first load, `fpSource.Refresh` and a completed live per-app update all call it this way, so overlapping reloads take generations in the order they were requested. The worker keeps both `flatpak.ListUpdates` errors as values — each logged as `Error loading {user,system} flatpak updates: …` — and appends each installation's returned updates whether or not its error is nil (a `*flatpak.RemoteError` still carries the healthy remotes' updates; an aborted query returns none). `Flatpak.applyUpdates` runs on the UI thread through `Env.Post`; its first statement returns when `!f.flatpakUpdatesRefresh.IsCurrent(generation)`, so a slower, older reload can neither re-add a row a newer one retired nor overwrite a newer count. It calls `ReconcileUpdates` with the current rows, discovered rows and both errors, keeps the returned `Result` for the source's status, and replaces `f.updates` only when `actionstate.OutdatedRefresh(status.Authoritative, len(f.updates), len(updates))` authorizes it. The update count is the length of those rows: `fpSource.Items` lists them, and `Store.UpdateCount` sums every source's items, so the count and the rows cannot drift apart and no separate counter exists. A host without `flatpak` makes the source unavailable (`Flatpak not installed`). A probe that could not tell (`flatpak.Probe` returns `ProbeFailed`: a timeout or a nonzero `flatpak --version`) is not that: `applyUpdates` keeps the known rows, marks the source failed with "Flatpak could not be checked: …. Check now tries again.", holds the rows (no update jobs) and caches nothing, so Check now probes again; each probe outcome carries an order number taken when the underlying probe finished (`flatpak.ProbeOrdered`; callers that joined one probe share its number, however late they resume), and an outcome numbered lower than the one the tool state shows (`toolSeq`) never overrides it. The view holds no status text and makes no reconciliation decision of its own.

A total failure renders as `Could not check for updates`, not an all-clear, and keeps every known row. A partial failure still names the installation or installations that could not be checked, but only unanswered rows stay: healthy installations and remotes refresh, including removing rows really gone. A fully good check replaces everything. A live update retires its row before reconciliation and starts a newer generation, so a partial reload cannot bring that installed row back. `actionstate/wiring_test.go` pins the generation guard and decision routing; `flatpak_test.go` proves total failure, per-installation failure, per-remote failure, empty healthy answers, a later good check, overlapping reloads and the just-installed row; `flatpakstatus_test.go` and `reconcile_test.go` pin the pure text and merge outcomes.

### View-layer feature update status (`internal/views/featurestatus`)

`internal/views/featurestatus` is one of the seven pure leaf packages under `internal/views/`. It owns every string and every decision the Features page's updex update check and listing need: a feature's update-status line, whether that feature has an update, whether the check covered all of it, and whether an off feature is still running. The list's description is `updateHeader`'s (`internal/views/update_header.go`). Unlike the others it imports one non-standard-library package, `internal/updex`, for the `CheckResult` and `TransferStatus` types; `internal/updex` imports no UI package, so `go list -deps ./internal/views/featurestatus` names no MyGo or frostui package.

Exported surface:

- `Status{Subtitle string; HasUpdate bool; WaitingForImage bool; PendingReboot bool}` — the row state for one feature. `WaitingForImage` is true when a component of the feature needs a newer OS image; the callers count that feature separately from the updatable ones and never as an update, which is why `HasUpdate` is false in the same `Status`. `PendingReboot` is true when the feature has no update and no wait but a component whose new version is linked and becomes active at the next boot; such a feature is counted as neither an update nor a wait.
- `Feature(name string, results []updex.CheckResult) (Status, bool)` — derives that state from *all* of the feature's components. Both halves come from a single call so the wording and the update decision cannot drift apart, the same reason `flatpakstatus.Subtitle` returns a `Result`. The second return value is `false` when `len(results) == 0`, telling the caller not to derive a status from it and not to count the feature (`Summarize` leaves it out of `Rows`); putting that skip decision in the package is what makes the zero-components case table-testable at all.
- `Summary{Rows map[string]Status}` and `Summarize(names []string, checks []updex.FeatureCheck) Summary` — the whole check at once: one `Status` per feature the page lists and the check answered for. A check entry whose feature is not in `names` is ignored, and a feature whose check reported no components is absent from `Rows`. When several entries name one feature, the last one wins. `Features.load` stores each row's `baseSubtitle` in `f.baseSubtitles` when it lists the features (empty, as the switch says on or off and the version has its own column; "This computer's settings keep this feature off"; or, for an off feature still merged, `OffButRunning`'s fact).
- `OffButRunning(transfers []updex.TransferStatus) string` — the short fact for an off feature whose extension is still merged: `It keeps running until the restart.` when every component's state was read and no component is linked for the next boot, otherwise `It keeps running.`, and empty when no readable component is running. The row line (`Features.load`'s base subtitle) and `actionmsg.FeatureToggleResult` both use it, so the restart is promised only when the listing shows no link for the next boot.
- `Held(results []updex.CheckResult) bool` — whether a feature rollback record holds a component, also when the row says something else first, as a pending reboot.
- `Answered(transfers []string, results []updex.CheckResult, inactive []updex.InactiveTransfer) bool` — whether the check spoke for every transfer of a feature, with a result or by calling it inactive.
- `NoVersionFound(transfers []string, statuses []updex.TransferStatus, check updex.FeatureCheck) bool` — for a feature explicitly returned by a successful check, whether it has an active transfer, no results or component errors, and no listed linked or merged version. Missing or unreadable local state, and evidence of a staged version waiting for an image, rule out this outcome.

**The ANY-component rule:** a feature has an update when **any** of its components reports one — not the first, not all. `Status.HasUpdate` is an OR across every element of `results` (unless the waiting rule below applies), and `featurestatus_test.go` asserts it by iterating every element of each case's slice rather than special-casing index 0, with cases placing the update first, last, in the middle, and in several components at once.

**The waiting rule:** `updex.CheckResult.NeedsImage` is set when a component's newest *staged* image is not linked and the next `features update` will not link it, because its `UPDEX_MIN_IMAGE_VERSION` is above the image that boots next (updex ADR-0016). That is not an error and not an update: the feature stays unlinked until a newer OS image boots. Because updex links nothing of a feature when one of its transfers needs an image, one waiting component makes the whole feature wait, so the waiting branch has **precedence** over every update branch: the `Status` is `WaitingForImage: true` and `HasUpdate: false` even when another component reports `UpdateAvailable`. The subtitle names every waiting component with its image in input order, and a waiting feature counts as waiting (`SourceStatus.Waiting`), never as an update.

**The feature-counting rule:** the features source counts **features**, not components, as ready, held or waiting: a feature with three outdated components counts once.

**The pending-reboot rule:** updex reports `updex.CheckResult.PendingReboot` when a component's link names a version other than the merged one and it can compare the two, so the new version takes effect at the next boot. A linked version alone is not enough: when the merged version is `unknown`, the flag stays false. A reported flag is neither an update nor a wait, but it is not nothing either, so `Feature` reports it once neither of those applies and gives the row the subtitle `<name> — changes apply after reboot` — the same words as the update action's `Changes apply after reboot.` toast. A pending-reboot feature is counted as neither an update nor a wait.

The subtitle branches (the hold row, shown on an enabled feature's row, is not an update), in precedence order, for a feature named `<name>`:

| Situation | Subtitle |
|-----------|----------|
| at least one component needs a newer OS image (takes precedence over every row below) | `<name> — waiting for a newer OS image (<component>: needs image >= <version>[, ...])` |
| exactly one component has an update, non-empty `CurrentVersion` | `<name> — update available for <component> (v<cur> → v<new>)` |
| exactly one component has an update, empty `CurrentVersion` | `<name> — update available for <component> (→ v<new>)` |
| two or more components have updates | `<name> — updates available for <n> components` |
| no update, no wait, at least one component pends a reboot | `<name> — changes apply after reboot` |
| no update, no wait, no pending reboot, a component has a still-binding `RollbackRejected` (newest not newer than it) or `RollbackHeldBy` (`Status.Held`; not an update) | `<name> — held at v<version> by a feature rollback — [<component> ]rejected v<x> / held with a related component or feature[, ...]` (`held by a feature rollback` when versions disagree; the `RollbackHeldBy` text is never shown) |
| no update, every component agrees on a non-empty `CurrentVersion` | `<name> — v<version>` |
| no update, components disagree or any `CurrentVersion` is empty | `<name> — up to date` |

No branch emits a bare `v` with nothing after it, and no branch presents one component's version as the feature's version unless every component agrees on it. The Features page shows each subtitle under the feature's title through `featureLine` (`internal/views/features_page.go`), which drops the leading `<name> — ` (the row already shows the feature) and turns `v<version>` into "Up to date" with the version in the row's version column. The list's description is `updateHeader`'s line for the features source alone, in the words of the Updates page. When any listed feature has a component waiting for a restart, the Features page also shows the same keyboard-focusable system menu instruction as Updates, even if the row reports an update or a wait for a newer image first. `featurestatus_test.go` covers each branch as a table subtest and additionally asserts that the seven subtitle branches are pairwise distinct for a fixed feature name, that every case whose components need no image reports `WaitingForImage` false, and that no subtitle renders a bare `v`.

The package is pure and holds no state, so it is safe to call from a worker goroutine.

`Features.Refresh` lists the features again before each check (`Features.load`), because they are also turned on and off outside ChairLift. `updex.CheckFeatures` runs on a worker goroutine started by `recheckFeatureUpdates` through `views.Go`, and `checkFeatureUpdates` runs on the UI thread; its first statement drops the result when its generation is stale: `recheckFeatureUpdates` calls `f.featureCheck.Begin()` (an `actionstate.RefreshGate`) and passes the generation along, so a check that a newer one has already replaced — the startup check finishing after an update's re-check, for example — publishes nothing, neither a status nor the description. When the check failed, `log.Printf("Feature update check failed: %v", err)` runs, earlier update facts stay (but not the no-version status), and the features source reports the error, so the header names Features as not checked. When the check succeeded, the domain builds the names from `f.features`, adds the earlier results of each component that the check did not answer for (`keepUnanswered`; not for a feature updated since, and not a wait that would hide a new update), calls `featurestatus.Summarize(names, checks)` once, and replaces the last summary whole. So only an answer, a finished update, or a listing without the component or with the feature off takes an update back. A feature that is on and that the check did not fully answer for is named in the header, also when its earlier update is still offered. The counts are feature counts taken from `summary.Rows`, so a waiting feature is never counted as an update and a pending-reboot feature is counted as neither. The features update source (`featureSource`) lists the features with an update as its items (all updated by one call to updex's service) and adds the waiting count to its note. A disabled `features_group` loads nothing (`Features.Start` and `load` return first), and `recheckFeatureUpdates` returns at once when the group is off or nothing is listed.

**A check finds no version.** The SDK's `Client.CheckFeatures` returns the
feature with empty `Results` when the active transfers find no matching version;
a component that failed produces an error entry instead. A feature omitted
from the check and a feature with only inactive transfers do not establish this
outcome. `Features.checkFeatureUpdates` applies `NoVersionFound` to the current
check and a successful listing before retaining earlier results. An empty
answer that qualifies takes back an earlier offer, sets the row line
`No version for this Snow was found.`, and leaves the feature out of the on
counts and **On now** chips. A login page can produce the same empty answer,
so the line reports what was found, not whether a version exists. The switch,
confirmation, and receipt rules still follow the same settings and status
as before. A check in progress or one that failed cannot carry the no-version
status forward.

**The re-check after an update.** Before starting the re-check, a successful
live run marks each `updex.ClassUpdated` feature in `Features.completed`.
`updatable()` excludes those names, so the source's items, shared update count
and Update everything jobs immediately reflect what finished, even if the
re-check fails. Held, waiting, failed, current and unreported features keep
their items; an error from the run or a dry run marks nothing. Only a successful
check on the current generation clears the markers and replaces the summary;
a stale check cannot restore completed items.
`TestFeaturesCompletedItemsSurviveFailedRecheck` covers these outcomes and
check generations; `TestFeaturesUpdatedSourceOffersNoRepeatJob` runs the queued
update and verifies that a failed re-check offers no repeat job.

On the Updates page, `featureSource.Extra` explains that one update covers all
enabled features and can take effect immediately. Turning on a feature asks
updex to save its setting and install and activate its extensions in one
request; ChairLift does not queue a separate update. The update offer itself
does not predict a restart.

The startup check is not the only one: `Features.updated` runs the check again whenever `actionmsg.FeatureUpdate` sets `Recheck`, which is every outcome but the dry-run preview. Without it the rows kept the startup check's subtitles forever, because before an update nothing is staged, so that check read "update available"; the update then stages the image and updex links nothing of it while its `UPDEX_MIN_IMAGE_VERSION` is above the image that boots next (updex ADR-0016), so the row went on saying "update available" while the real state was "waiting for a newer OS image". With the re-check, `Summarize` reports the wait and the row says so; a feature with no wait and no update reads `changes apply after reboot` only when a component's result reports `PendingReboot`, which updex leaves false for a linked version when the merged version is `unknown`; a version that updex already merged does not get that subtitle. A failed run re-checks too, because it can change state in part. `featurestatus/wiring_test.go` (`TestFeaturesPageUsesSummarizeAndRechecks`) reads `features.go` and requires the generation guard before every publication in `checkFeatureUpdates`, the `Summarize` call, the base-subtitle fallback and the `if decision.Recheck` re-check, and rejects a per-entry `featurestatus.Feature(` call in the Features domain; `features_test.go` (`TestFeaturesCheckGenerationGate`, `TestFeaturesUpdateRunsOnceAndRechecks`, `TestFeaturesUpdateDryRunDoesNotRecheck`) proves the behavior.

## Flatpak (`internal/flatpak/flatpak.go`)

Wraps the `flatpak` CLI. Parses tabular (tab-delimited, falling back to whitespace) output.

### Key types

- **`Application`** — name, applicationID, version, branch, origin, installation (user/system), ref
- **`UpdateInfo`** — name, applicationID, newVersion, branch, origin, installation

### Operations

| Function | CLI command | Timeout | Notes |
|----------|------------|---------|-------|
| `ListUserApplications()` | `flatpak list --user --app --columns=name,application,version,branch,origin,ref` | 30s | Tabular parsed |
| `ListSystemApplications()` | `flatpak list --system --app --columns=name,application,version,branch,origin,ref` | 30s | Tabular parsed |
| `ListUpdates(user)` | `flatpak remotes [--user\|--system] --columns=name,options`, then `flatpak remote-ls --updates --app --columns=name,application,version,branch,origin,commit [--user\|--system] <remote>` per enabled remote, `flatpak info [--user\|--system] <app>//<branch>` with `LC_ALL=C` once per listed update of an OCI remote, and `flatpak list [--user\|--system] --app --columns=origin` only when a remote failed | 30s per query | Separate calls for user/system; `--app` excludes runtimes; see [Update queries run per remote](#update-queries-run-per-remote) and [OCI remotes list the installed image as an update](#oci-remotes-list-the-installed-image-as-an-update) |
| `InstallApp(remote, appID, user)` | `flatpak install -y [--user\|--system] --app <remote> <appID>` | 30m | State-changing; both the first run and the Not installed tab name `flathub` and match only apps |
| `Uninstall(appID, branch, user)` | `flatpak uninstall -y [--user\|--system] app/<appID>//<branch>` | 30m | State-changing; one app branch |
| `Update(appID, branch, user)` | `flatpak update -y [--user\|--system] app/<appID>//<branch>` | 30m | State-changing; one app branch |
| `UpdateAndVerify(appID, branch, user)` | `flatpak info [--user\|--system] --show-commit app/<appID>//<branch>`, then `Update`, then the same `info` | 30s per info; 30m for update | Reports whether the active commit changed; the update views use this, not the version string or exit status alone |
| `AddRemote(name, url, user)` | `flatpak remote-add [--user\|--system] --if-not-exists <name> <url>` | 30m | State-changing; the first run's Progress step adds `FlathubRemoteName`/`FlathubRepoURL` to the user installation before it installs applications |
| `UninstallUnused()` | `flatpak uninstall --unused -y` (no scope flag) | 30m | Maintenance cleanup of every installation; see below |
| `Probe()` | `flatpak --version` | 5s | Returns `ProbePresent`, `ProbeMissing` or `ProbeFailed` plus a `*ProbeError`; see below |
| `IsInstalled()` / `IsInstalledCached()` | `flatpak --version` | 5s | `bool` for unrelated callers (Maintenance); true only for `ProbePresent`; the cached form caches present/missing, never a failure |

### Snow's automatic Flatpak updates

`internal/appautoupdate` looks for Snow's vendor timer and reads the user
manager's load, mask and active states. The scheduled setting is on for a
loaded, active and unmasked timer unless Bazaar's Flatpak keyfile explicitly
saves `auto-update=false`. The reader uses GLib's keyfile boolean semantics
like the updater; a missing file, group or key is not an opt-out. A broken
read is not an off setting.

Turning it off masks and stops `snow-flatpak-update.timer` in this user's
manager, persistently; it does not stop a service run already in progress.
Turning it on removes a mask if present and starts the timer in this
session. If Bazaar saved Manual, it resets just the `auto-update` key with
`gsettings` inside the Bazaar Flatpak. It does not set Bazaar to Automatic.
The worker reads back the timer and effective preference rather than trusting
exit status. This job is not canceled by Stop; the client commands each have
a separate 15-second deadline. Partial changes are reported without a silent retry. Snow's
existing updater still owns its desktop-session, sandbox-permission and
metered-network checks. Other accounts can still update shared apps.

### Flatpak desktop names and icons

`internal/views/flatpak_presentation.go` enriches the **Installed** tab only.
`Flatpak.loadApps` publishes the inventory and makes Refresh available without
waiting for presentation. For each enabled installation whose list succeeded,
`loadAppsPresentation` then starts a worker and checks the same generation
before applying its result. A failed list keeps its previous rows and metadata.

The worker reads the installation's exported desktop entry, preferring its
localized `Name` when present. It looks for a hicolor PNG of at least 64 px on
both sides (using the entry's icon name or the app ID), then the installed
remote and architecture's local AppStream `active/icons` cache (`128x128`,
then `64x64`, trying `<id>.png` before `<id>.desktop.png` at each size).
Reads stay inside the installation root, and there are no network requests.
Desktop entries are capped at 64 KiB. PNGs are capped at 512 KiB and must be
64–512 px on each side. An unreadable, invalid, or fully transparent PNG falls
through. If neither source has a usable PNG, including when only SVG artwork
is available, the letter tile remains.

The CLI name (or ID) and letter tile remain independent fallbacks, including
while presentation loads. Both the row and its inspector use the same bitmap.
Homebrew and the first-run and Not installed lists are unchanged.

### Per-row Flatpak mutations

The job captures the branch and installation as well as the ID: updates
from `UpdateInfo`, uninstalls from the installed `AppEntry`. The branch is
not reconstructed from the display key, which omits the `stable` suffix.
The mutation wrappers use an app-only partial ref with an explicit branch
and the row's `--user` or `--system` flag. Missing ID or branch fails before
running Flatpak; there is no bare-ID or whole-installation fallback. **Update
everything** still queues one job per eligible known update row. An open
Uninstall confirmation reserves its scoped row key across inventory reloads
and blocks another Uninstall or Update for that key without showing
**Working…**. Cancel or Escape releases the key without a job; confirmation
hands it to the uninstall job. The existing Flatpak authorization and
related-ref handling are unchanged.

App-naming action results use `pageview.FlatpakActionName`: updates compare the
known update rows and enabled installed inventories, while uninstalls compare
the Apps rows. The captured name supplies the job title, completion and preview
messages, unchanged-commit and unknown-outcome results and their Updates row
job errors, and the Recent activity title, gaining a qualifier only when known
copies conflict. Mutation arguments still use the ID, branch and
installation; Recent activity details and the Updates row's ID line stay
unchanged, as do the rows, removal questions and errors from Flatpak itself.
Homebrew continues to pass its package name to `actionmsg.Uninstall` unchanged.
`TestFlatpakActionName` covers the qualifier choices, and
`TestFlatpakActionMessagesUseAppNames` exercises single and duplicate copies
for live and dry-run updates and uninstalls.

`UpdateAndVerify` reads the installed active commit before and after the
update. A zero exit with an unchanged commit is not success: single Update,
Update all and Update everything keep the row, write no Recent activity, start
no reload and say plainly that the app was not updated. If the later commit
read fails, the row likewise stays, with no activity or reload.
`OutcomeUnknownError.DisplayMessage` supplies the captured name to the toast
and recorded job error. The queue logs the original error before `Done`, and
`finishUpdate` logs that original error separately from the toast, so both
diagnostic paths keep the ID; the displayed sentences keep the commit-read
cause. Version strings do not decide the result: a rebuild with the same
version and a new commit is a real update. `TestUpdateAndVerifyComparesInstalledCommits`,
`TestFlatpakNoOpUpdateKeepsRowsForEveryEntryPoint`,
`TestFlatpakUnknownUpdateOutcomeKeepsRow` and
`TestFlatpakSameVersionNewCommitIsAnUpdate` cover these outcomes with fake
backends, including single and duplicate copies and the ID-preserving logs.

Unit tests cover row routing and CLI arguments for both scopes. To validate
against the real CLI, run this as an unprivileged user with Flatpak installed:

```sh
CHAIRLIFT_TEST_LOCAL_FLATPAK=1 dbus-run-session -- go test -p 4 -count=1 -v ./internal/views -run '^TestFlatpakLocalRepoRowActions$'
```

The test publishes two revisions of both `stable` and `beta` in a temporary
`file://` repo and checks the deployed commits and the remaining app/update
inventories. It logs the Flatpak version and the fixture commands it runs.
It does not use the system helper or an external remote.

### Probe recovery

The old `sync.Once` cache turned one timeout or nonzero `flatpak --version` into "Flatpak missing" for the session. `Probe` separates three outcomes: `ProbePresent` (exit 0), `ProbeMissing` (`exec.ErrNotFound` or `fs.ErrNotExist`: the executable is absent) and `ProbeFailed` (a deadline, a nonzero exit, a non-executable file or any other exec failure, wrapped in `*ProbeError` so `errors.Is(err, context.DeadlineExceeded)` works). A mutex-guarded `prober` caches only the first two and lets concurrent callers join one in-flight probe; a failure is delivered to every joined caller and forgotten, so the next explicit call (the user's Refresh or Check now) probes again. Each finished probe takes a number from a process-wide counter (`ProbeOrdered` returns it; a cached answer takes a fresh one), shared by every caller that joined it, so views order outcomes by when the probe finished, not by when a waiter resumed. Nothing retries on its own. Tests drive a `prober` with a fake script (`probe_test.go`): present cached, true not-found cached, nonzero then success, deterministic timeout, concurrent callers sharing one run, and a `-race` run.

### State-changing commands

`install`, `uninstall`, `remove`, `update`, `remote-add` — exactly five keys. As in Homebrew, dry-run mutations return a preview; repository queries are also skipped but return an unavailable result. The map selects the timeout class: `commandTimeout(args []string)` returns `mutationTimeout` (30 minutes) when `args[0]` is one of the five keys and `readTimeout` (30 seconds) otherwise, including for empty args, and `runFlatpakCommand` passes it to `context.WithTimeout`. Flatpak's read budget matches homebrew's 30 seconds, so both wrappers agree. `flatpak_test.go`'s `TestCommandTimeout` iterates the real map and asserts `len(stateChangingCommands) == 5`.

### Error handling

`runFlatpakCommand` is a thin wrapper that calls `runFlatpakCommandCtx(context.Background(), args...)`, which in turn calls `runFlatpakCommandEnv(ctx, nil, args...)`. `runFlatpakCommandEnv(ctx, env, args...)` is the single dry-run gate (it skips every command before any `exec.Cmd` exists: recognized mutations log `[DRY-RUN] Would execute: flatpak ...` and report the preview with `cmdlog.DryRun`, while other calls return an unavailable error), layers `commandTimeout(args)` onto the caller's `ctx` with `context.WithTimeout` (so the nearer deadline wins and cancelling `ctx` stops the command), and delegates to the unexported `runFlatpakCommandAt(ctx context.Context, exe string, env []string, args ...string) (string, error)`, always passing `"flatpak"`. A non-empty `env` is appended to `os.Environ()`, so a later value of a variable wins; a nil `env` leaves the child's environment as inherited. Only the OCI alt-id query passes one (`LC_ALL=C`). The executable path, the environment and the context are parameters purely so `runner_test.go` can drive a `#!/bin/sh` script from `t.TempDir()`, hand it a locale and control the deadline — the same seam `stageexec.Run` gives OS staging and `runBrewCommandAt` gives `internal/homebrew`. No exported function takes a `context.Context`: callers get deadlines, not cancellation. flatpak runs unprivileged; no `pkexec` is involved on this path.

`runFlatpakCommandAt` starts the command in its own process group (`cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`) and sets `cmd.Cancel` to `syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)`, so flatpak's download helpers (download workers, ostree pulls) are killed with the command instead of being orphaned when only the direct child is signalled. `cmd.WaitDelay` (5s) bounds the wait, because those helpers inherit the stdout/stderr pipes and a straggler would otherwise hold `Wait` open indefinitely. `cmd.Run` still reaps the child. Like `runBrewCommandAt`, it announces the command with `cmdlog.Start`, tees stdout and stderr through the trace while buffering both, and ends it with `trace.End(err)`, so the console shows every flatpak command and its output as it runs.

Failures classify into exactly four distinct outcomes, checked in this order — `errors.Is` against `context.DeadlineExceeded`/`context.Canceled`, never `==` on `ctx.Err()`, so a wrapped cause still classifies:

| Condition | Result |
|-----------|--------|
| The context deadline expired (`commandTimeout(args)` elapsed) | `*Error`, message `Command '<exe> <args>' timed out`, unwrapping to `context.DeadlineExceeded` |
| The context was cancelled by its owner | `*Error`, message `Command '<exe> <args>' was canceled`, unwrapping to `context.Canceled` |
| The command exited non-zero | `*Error` carrying the stderr text ("Flatpak command failed: …"), unwrapping to the `*exec.ExitError` |
| The executable is missing (`exec.ErrNotFound` for a bare name, `fs.ErrNotExist` for an explicit path) | `*NotFoundError` ("Flatpak not found…") |

A deadline and a cancellation never produce the same message, and neither surfaces as `signal: killed` — the process is killed by ChairLift's own `Cancel` func, so the raw wait error is replaced by the classified one. `Error` carries an `Err error` field and an `Unwrap() error` method, so `errors.Is(err, context.DeadlineExceeded)` works for callers while `Error` keeps satisfying `error` and keeps its human-readable `Message`; nothing in the views switches on its concrete type. `internal/flatpak/runner_test.go` covers each outcome against a fake script, asserts the deadline and cancellation messages differ and contain no `signal: killed`, and `TestRunFlatpakCommandAtKillsProcessGroup` proves the process-group kill by having the fake script spawn a background `sleep`, recording its PID, and polling `syscall.Kill(pid, 0)` until it returns `ESRCH` — proving the helper is gone, not merely that the parent returned.

`flatpak_test.go` separately drives every public CLI wrapper against a fake
`flatpak` on `PATH`, asserting exact user/system arguments, parsing, and query
failure propagation. It table-tests application and update parsing and
iterates all four real state-changing command keys to prove dry-run returns
before execution. This complements runner classification rather than chasing
a percentage in isolation.

### Non-interactive Flatpak permissions

In Flatpak 1.16.6, `-y` disables interaction in the CLI transaction, so the
system helper checks PolicyKit without allowing a password prompt. ChairLift
keeps `-y`. It probes `org.freedesktop.Flatpak.app-install` before a core app
install using `pkcheck` without `--allow-user-interaction`.
This is a read-only routing check; Flatpak's helper still authorizes the
actual system calls. A system app removal or global cleanup reports that an
administrator is needed only if Flatpak refuses a system uninstall. After
such a cleanup refusal, ChairLift runs the cleanup in the user installation
alone to finish any user work not yet done. User removal, Flatpak updates,
and dry-run command previews do not need the install permission check.

### Unused-runtime cleanup covers every installation

`UninstallUnused` starts with `flatpak uninstall --unused -y` with no scope flag, on
purpose. flatpak parses `uninstall` with `FLATPAK_BUILTIN_FLAG_ALL_DIRS`
(`app/flatpak-builtins-uninstall.c`): with no `--user`, `--system` or
`--installation` flag, `flatpak-main.c` selects the user installation, the
default system installation and every extra system installation from
`/etc/flatpak/installations.d`, and the `--unused` branch visits each of them.
This holds in flatpak 1.10, 1.14 and 1.16. Do not add a scope flag: running
`--user` then `--system` would skip the extra installations
(`.memory/corrections/2026-11-05-legacy-0008.json`). `flatpak_test.go`
(`TestUninstallUnusedCoversEveryInstallation` and the "remove unused" row of
`TestCommandWrappersUseExpectedArguments`) asserts exactly one invocation with
no scope flag on success.

### Update queries exclude runtimes

`ListUpdates` builds each remote's argument list with the unexported pure
helper `updateListArgs(user bool, remote string) []string`, the only place the
`remote-ls` command is spelled. It passes `--app` — matching the precedent set by `listApplications` —
so runtimes and extensions are deliberately excluded from the results. The
Flatpak update source's items, and with them the Updates count, therefore only
ever describe applications, which is what the user can act on from the Apps
and Updates pages.

### Update queries run per remote

A remote-less `flatpak remote-ls --updates` fails the whole installation when
any one remote is unreachable, so a remote left behind by an uninstalled
application failed the Updates check and hid every other remote's updates,
although `flatpak update` itself still succeeded. `ListUpdates(user)` therefore
delegates to the unexported `listUpdates(ctx, user)`, which:

1. lists the installation's remotes with `updateRemoteListArgs`
   (`remotes <scope> --columns=name,options`) and keeps, in listed order, every
   remote whose options do not include `disabled` (`parseUpdateRemotes`) — the
   set flatpak's own remote-less query visits. Each kept remote also records
   whether its options include `oci`;
2. queries each of those remotes with `updateListArgs(user, remote.name)`, each
   under its own 30-second read budget, so one slow remote cannot starve the
   others. The query asks for six columns; the sixth, `commit`, is only used
   for an OCI remote (see the next section);
3. only when at least one remote query failed, lists the origin of every
   installed **application** in the installation with `originListArgs`
   (`list <scope> --app --columns=origin`, parsed by `parseOrigins`). `--app`
   matches the inventory's own filter: a remote that still serves only
   runtimes — the usual leftover of an uninstall without `--unused` — can hide
   no update this inventory would list.

Outcomes, per installation:

| Situation | Updates returned | Error returned |
|-----------|------------------|----------------|
| Remote listing fails | `nil` | the listing's `*Error` / `*NotFoundError` |
| No enabled remotes | none | `nil` (only the listing runs) |
| Every remote query succeeds | all remotes' updates | `nil` (no origin listing) |
| A remote fails and no installed application comes from it | the healthy remotes' updates | `nil`; the failure is logged as `flatpak: ignoring <installation> remote "<name>", which no installed application uses: ...` |
| A remote fails and an installed application comes from it | the healthy remotes' updates | a `*flatpak.RemoteError{Remote, Installation, Err}` per such remote, joined with `errors.Join`; its message names the remote and installation and it unwraps to the query's `*Error` |
| A remote fails and the origin listing fails too | the healthy remotes' updates | the origin listing's error joined with a `*RemoteError` for every failed remote (none can be shown unused) |
| The caller's context is cancelled, or the executable is missing (`abortsUpdateQuery`) | `nil` | the cancellation / `*NotFoundError`; never judged as one remote's failure |

A per-query timeout (`context.DeadlineExceeded`) is a remote's own failure,
not an abort. The exported `ListUpdates` passes `context.Background()`; the
context parameter exists so cancellation is part of the contract and is
tested. `Flatpak.loadUpdates` (`internal/views/flatpak.go`) keeps the returned
updates and both errors for `flatpakstatus.ReconcileUpdates`. Healthy remotes'
items are shown and refreshed while rows from each failed remote stay; the
status names the failed installation or installations even when the healthy
answer is empty. A successful installation query is fully authoritative for
that installation, and partial remote answers are authoritative for remotes not
named as failed. Only two whole-query failures with no partial remote answer
learn nothing and keep all the last known rows and count.
`internal/flatpak/flatpak_test.go` covers each row of the table plus the argument
builders and parsers directly; the view and reconciliation tests cover how those
answers merge with earlier rows.

### OCI remotes list the installed image as an update

An OCI remote (options include `oci`, as in the Frostyard remote's
`user,oci,no-gpg-verify`) names each ref by its image digest. When Flatpak
installs one, it imports the image as a new local OSTree commit and keeps the
digest as the deployment's Alt-id. In Flatpak 1.16.6 — and in any release
before the fix below — `flatpak update` compares the remote commit with both
the installed commit and the Alt-id, but `remote-ls --updates` compares it
with the installed commit only, which never equals a digest. Every application
installed from an OCI remote is therefore listed as an update forever,
although an update to it does nothing. Upstream fixed `remote-ls` in flatpak/flatpak@a819741d13
([flatpak/flatpak#6875](https://github.com/flatpak/flatpak/pull/6875)), which is
in no release yet.

`ListUpdates` applies the same check `flatpak update` makes, for OCI remotes
only. `parseUpdateRows` keeps the `commit` column (the first 12 hex characters
Flatpak prints) in an unexported `updateRow`, so the exported `UpdateInfo` is
unchanged. For each row from an OCI remote, `isInstalledOCIUpdate` runs
`flatpak info <scope> <application>//<branch>` with `LC_ALL=C` — the Alt-id
label goes through gettext, so the locale must be the C one for
`parseAltID` to find the line — and `isInstalledImage(commit, altID)` drops the
row when the Alt-id starts with the commit, after trimming both and removing
an optional `sha256:` prefix.

Every unknown case keeps the row, because a wrong drop hides a real update:

- the commit column is empty;
- `flatpak info` fails; only a cancelled caller context or a missing
  executable ends the whole query, exactly as for a failed remote query;
- its output has no `Alt-id:` line.

A remote without the `oci` option is queried exactly as before: same
`remote-ls` arguments apart from the appended column, the same rows, and no
`flatpak info` call. The cost is one `flatpak info` per listed update from an
OCI remote — at most a handful today — and none when the installation has no
OCI remote. Remove the check once the oldest Flatpak that ChairLift supports
includes flatpak/flatpak@a819741d13; the comment at
`isInstalledOCIUpdate` says so. `flatpak_test.go`
(`TestListUpdatesDropsTheInstalledOCIImage`,
`TestListUpdatesKeepsRowsFromANonOCIRemote`,
`TestListUpdatesKeepsAnOCIRowWhoseAltIDIsUnknown`,
`TestListUpdatesKeepsAnOCIRowWithoutACommit`,
`TestListUpdatesAltIDQueryRunsWithTheCLocale`, `TestFlatpakInstalledImage`,
`TestParseAltID`, `TestAltIDInfoArgs`) covers this.

## fwupd (`internal/fwupd/fwupd.go`)

Wraps the unprivileged `fwupdmgr` client of the Linux Vendor Firmware Service.
Every call is a D-Bus request to the `fwupd` daemon; the daemon does the work
and authorizes it with its own PolicyKit actions (`org.freedesktop.fwupd.update-internal`,
`org.freedesktop.fwupd.update-hotplug`, and others). ChairLift ships no
PolicyKit policy file and no helper binary for firmware, and nothing on this
path uses `pkexec` — decision record
[ADR-0012](../adr/0012-firmware-updates-use-fwupds-own-polkit.md).

### Key types

- **`Update`** — `DeviceID`, `DeviceName`, `Vendor`, `CurrentVersion`,
  `NewVersion`, `Summary`, plus `NeedsReboot` and `NeedsShutdown`. The last two
  come from the device's `needs-reboot` and `needs-shutdown` flags; they drive
  the confirmation dialog and the completion toast, because ChairLift never
  restarts or shuts down the computer itself.
- **`Update.Installable` and `Update.Reason`** — the blocked-device pair.
  `Installable` is true only when the flags contain `updatable`, `Problems` is
  empty, and `UpdateError` is empty, which is exactly when `fwupdmgr update`
  would flash the device. `Reason` explains why it is false (see "Blocked
  devices" below) and is empty for an installable device.
- **`Error`** — message plus an underlying cause, so `errors.Is` classifies a
  deadline or a cancellation while the message stays readable.
- **`DeviceState`** — what the device itself reports: `Version` (the installed
  version now), `UpdateState` (`pending`, `success`, `failed`,
  `failed-transient`, `needs-reboot`, or absent) and `UpdateError`. It comes
  from `fwupdmgr get-devices --json`, which lists every device.
- **`InstallResult`** — the classification of the device's own report:
  `InstallUnverified` (the state could not be read or matches no rule),
  `InstallFlashed` (the device reports the new version), `InstallStaged` (the
  device reports `needs-reboot` or `pending`, so the flash applies at the next
  restart while the version is still the old one) and `InstallNotApplied` (the
  device still reports the old version). `InstallUnverified` is the zero value,
  so a report that nothing filled in fails closed. `InstallReport` carries the
  result, its reason, the `[]Update` list used to rebuild the rows, and that
  list's error.

### Operations

| Function | CLI command | Timeout | Notes |
|----------|------------|---------|-------|
| `ListUpdates()` | `fwupdmgr get-updates --json` | 60s | Read-only; parses `{"Devices":[…]}` |
| `Install(deviceID)` | `fwupdmgr update --no-reboot-check <deviceID>` | none | State-changing, dry-run aware; validates the id first |
| `GetDeviceState(deviceID)` | `fwupdmgr get-devices --json` | 60s | Read-only; validates the id first; exit 2 means the device is not listed |
| `InstallAndVerify(update)` | that install, then `get-devices --json` and `get-updates --json` | none for the install, 60s for each read | Install error returned as the error; dry-run returns a zero report and makes no query |
| `VerifyInstall(before, state, found, stateErr)` | none | — | Pure: classifies the device's own state |
| `ParseDeviceState(data, deviceID)` | none | — | Pure: JSON plus an id in, `DeviceState` and found out |
| `IsInstalled()` / `IsInstalledCached()` | `exec.LookPath("fwupdmgr")` | — | Cached with `sync.Once`; the firmware source is unavailable once it answered false |
| `ParseUpdates(data)` | none | — | Pure: JSON in, `[]Update` out |
| `SetDryRun(bool)` / `IsDryRun()` | none | — | Module-level flag set once by `app.SetDryRun` (called from `app.Run` with `--dry-run`) |

Unlike Homebrew and Flatpak, fwupd has no `stateChangingCommands` map and no
`commandTimeout(args)`: there are two read commands (`get-updates --json` and
`get-devices --json`, 60s each), which pass their own timeout constant, and one
state-changing command (`update`), which has no deadline: fwupd's daemon does
the flash, so a deadline would kill only this client and free the job queue
while the device is written. `Install` runs it through the `runInstall`
variable, so `TestFwupdInstallPassesNoDeadline` can see its context.
`InstallAndVerify` runs the install and then both reads in sequence, each read
with its own 60s budget.

### Parsing rules

`ParseUpdates` reads the devices in fwupd's order and keeps a device only when
it has at least one release and a well-formed `DeviceId`. Releases are newest
first, so `Releases[0]` is the offered version; its `Version` and `Summary`
become `NewVersion` and `Summary`, while the device's `Version` becomes
`CurrentVersion`. Unknown JSON keys are ignored: `fwupdmgr` emits far more
fields than the page shows, and a newer client must not break the parse. A
device with no `Releases` key or an empty one has nothing to install and is
skipped.

`ParseUpdates` and `ParseDeviceState` share the device JSON decoder. fwupd
releases such as [2.0.17](https://github.com/fwupd/fwupd/blob/2.0.17/libfwupd/fwupd-device.c#L3100-L3108)
emit integer `UpdateState` values: 1 is `pending`, 2 `success`, 3 `failed`,
4 `needs-reboot`, and 5 `failed-transient`. The decoder maps those integers
to the same names used by string-emitting versions. An absent or unknown
state supplies no classification on its own; the device's reported version
is still checked.

### Blocked devices

`fwupdmgr get-updates --json` lists devices that it will not flash now. Such a
device has no `updatable` flag (for example only `updatable-hidden`: the laptop
lid is closed, or the host is on battery), or a non-empty `Problems` array, or
a non-empty `UpdateError` string. `fwupdmgr update <id>` skips such a device and
still exits 0, so a view that reacts to the exit status alone would report a
flash that never happened.

`ParseUpdates` therefore keeps these devices in the list, sets `Installable`
false, and fills `Reason` from the most specific source available:
`UpdateError` when it is set, otherwise `Needs attention: ` plus the problems
joined with `, `, otherwise `This device cannot be updated now`. Only a device
fails the id or release check and is dropped; a blocked device is never
dropped, because removing it would hide an update without telling the user why
it cannot be applied.

### Verification after an install

`fwupdmgr update` can exit 0 without flashing a device: the lid closes, the host
leaves battery power, or an update error appears while the confirmation dialog
is open. Neither a missing update offer nor a different offered version proves a
flash either — a device can leave the update list without being written, and a
new offer can appear for a device that was never touched. Only the device itself
is evidence, so `InstallAndVerify` reads `fwupdmgr get-devices --json` after the
install and passes the result to `VerifyInstall`. The `get-updates` list is read
afterwards for one purpose only: rebuilding the rows.

`VerifyInstall` applies these rules in this order, first match wins:

| Rule | Condition | Result | Reason |
|------|-----------|--------|--------|
| a | the state query failed | `InstallUnverified` | the state query's error text |
| b | the device is not listed | `InstallUnverified` | `fwupd does not show the device now; it can be restarting` |
| c | `UpdateState` is `needs-reboot` or `pending` | `InstallStaged` | — |
| d | `UpdateState` is `failed` or `failed-transient` | `InstallNotApplied` | `UpdateError`, or `the update failed` |
| e | `Version` equals the offered new version (and is not empty) | `InstallFlashed` | — |
| f | `Version` equals the device's old version | `InstallNotApplied` | `UpdateError`, else the device's own blocked reason, else `fwupd did not install the update` |
| g | anything else | `InstallUnverified` | `the device now reports version <Version>` |

`InstallUnverified` is the zero value of `InstallResult`, so an unknown outcome
can never read as a success. A failed state wins over a matching version
(rule d before rule e), so the check fails closed: a device that reports the
target version together with `failed` is not called installed. A staged result is a real install that still needs
a restart: a UEFI capsule reports `needs-reboot` while its version stays the old
one.

`InstallAndVerify` returns the install error as its error, so a failed command
and a command that changed nothing stay distinguishable. Under dry-run it
returns a zero `InstallReport` and makes no query at all.

### Exit-code rule

`ListUpdates` treats exit status **2** as an empty list with a nil error:
older fwupdmgr versions use it for "no updatable devices" (stderr "No updatable
devices"), and `{"Devices":[]}` with exit 0 is the newer form. Any other
non-zero exit is an `*Error` whose message carries the command's stderr, so the
firmware source can say that the check failed instead of claiming the firmware
is up to date.

### Device-id validation

`Install` rejects any id that is not 40 lowercase hexadecimal characters
(`^[0-9a-f]{40}$`, the format fwupd itself accepts) before it builds a command;
the returned `*Error` names the id constraint and no process runs. PolicyKit
does not inspect the arguments of the daemon's actions, so a value such as
`--force` must never reach `fwupdmgr`'s argv. The validator is the argument
injection defense for this wrapper.

### View rules

`Firmware` (`internal/views/firmware.go`) holds the firmware update source
(`updates_page`/`firmware_updates_group`, on by default since
[ADR-0013](../adr/0013-firmware-updates-are-on-by-default.md)). Its load runs
`fwupd.IsInstalledCached` and then `fwupd.ListUpdates` on one worker
goroutine; the source shows as checking during the first load and goes when
that finds no `fwupdmgr`, and a load already in flight blocks a second
one. `Firmware.publish` is the single writer of the device list, used by a
load (`applyLoad`) and by a verified install (`finishInstall`): it replaces
the whole list. Every load takes a generation from `f.refresh`
(`actionstate.RefreshGate`), so a stale query cannot replace a newer list. A
failed load publishes nothing: the old items stay, and the source's error is
`pageview.FirmwareUpdatesSubtitle(0, err, len(f.updates)).Subtitle`, so it
never claims the firmware is up to date.

Every listed device is an item of the source, so it counts in the Updates
figure. An installable device is a `Confirm` item (its button reads
`Install…`): it installs one at a time, after a confirmation, and never through "Update everything" (`firmwareSource.Jobs`
with no keys returns nothing). A blocked device is a held item: it has no
install control, and its detail is `pageview.FirmwareBlockedUpdate(...)` — the
normal row text plus ` · ` plus the `Reason` — so the user reads why the
device waits. The source's note is
`pageview.FirmwareUpdatesSubtitle(len(updates), nil, 0)`, which counts every
listed update.

One `Firmware.installGate` (`actionstate.Gate`) allows a single firmware
install at a time, held from the click until the install ends: a click that
finds the gate busy shows the toast `Another firmware update is installing`
and does nothing else. `Firmware.ask` opens the confirmation through
`Env.Dialogs`: a destructive `frostui.Confirm` with
`pageview.FirmwareInstallConfirmation`'s heading and body, the device, vendor
and versions, and a note that fwupd may ask for administrator authentication
through its own PolicyKit action. Cancel resets the gate; confirm queues
`Firmware.installJob` on the serial job queue. The job calls
`fwupd.InstallAndVerify` on its goroutine and builds `actionmsg.FirmwareInstall`
there; `finishInstall` applies the decision on the UI thread and resets the
gate last, in every case, also when the queue dropped the job before it ran.

The install flow keeps no row identity and never patches the list: there is
no item removal and no count decrement. `actionmsg.FirmwareInstall` decides
`PublishList`, `RestoreControl`, `IsError` and `CompletedLabel`. When
`PublishList` is set — for every live result whose `report.ListErr` is nil —
`finishInstall` takes a fresh `f.refresh` generation (which makes any load
still in flight stale) and publishes `report.Updates`. That list is the
refresh, and it is why a device that still has an update appears again. When
the list could not be read, the items stay as they are, the source's error is
`pageview.FirmwareUpdatesSubtitle(0, report.ListErr, len(f.updates))`, and a
finished install records its `CompletedLabel` (`Installed` or `Restart
required`) on the device, which holds the item and keeps the install from
being offered again. A live flashed or staged install records an activity
entry. `actionstate.PackageUpgrade` is not used on this path.

### Dry-run behavior

`Install` validates the id first — an invalid id is an error even under
dry-run, because the id is a programming contract, not a mutation — then logs
`[DRY-RUN] Would execute: fwupdmgr update --no-reboot-check <id>` and returns
nil without constructing a command. fwupd reports no `cmdlog.DryRun` event of
its own: the console shows that log line through the log tee, which classifies
a `[DRY-RUN]` line as a dry-run line. `InstallAndVerify` makes no query under
dry-run, so `Firmware.finishInstall` shows the `actionmsg.FirmwareInstall`
preview and publishes nothing. `ListUpdates` has no dry-run branch: it only
queries the daemon.

### Test seam

`runCommandAt(ctx context.Context, exe string, args ...string) (string, int, error)`
is the unexported runner. It returns stdout, the process exit status, and a
classified error, and the executable is a package variable whose default is
`"fwupdmgr"`, so `runner_test.go` and `fwupd_test.go` drive a `#!/bin/sh` fake
script from `t.TempDir()` and assert the exact argv a real install would use.
Like `runFlatpakCommandAt`, it starts the command in its own process group and
sets `cmd.Cancel` to kill that group, so a helper process dies with fwupdmgr;
`cmd.WaitDelay` bounds the wait. Deadlines and cancellations are classified
first and never surface as `signal: killed`. It reports every command through
`cmdlog` (`Start`, the stdout and stderr tee, `End`), so the console shows
each `fwupdmgr` call and its output.

## Legacy OS stage executor (`internal/stageexec`)

Only the old-image fallback invokes `stageexec.Run`. It merges stdout and
stderr into progress events, strips stager result tags from displayed output,
and uses `cmdlog` for the command, output and exit. Success emits a single
completion event; failure returns the exit error, with the last displayable
line when available. Both paths close the channel.

`internal/pkexec.Result` interprets a `pkexec` process exit of 126 as the
launcher's documented prompt dismissal. Staging and privileged cleanup report
it through the command trace as `Administrator authentication was canceled`,
matching `context.Canceled` so the job queue does not mark it failed. This does
not apply to a direct script or to `pkexec` status 127 (denial or another
error). `pkexec` passes through the invoked program's own exit status, so a
program that returns 126 cannot be distinguished from dismissal by status.

Context cancellation deliberately kills and reaps only the direct child.
Legacy staging runs through `pkexec`, whose privileged child cannot be signaled by
ChairLift as an unprivileged process group. The unprivileged Homebrew and Flatpak executors
retain their separate process-group-kill behavior.

## bootc (`internal/bootc/`)

`bootc.go` reads unprivileged deployment status. `stage.go` requests an
image update through Snow’s Varlink service and owns the legacy fallback.
`rollback.go` selects the previous Snow through that service, with no legacy path.

### `GetStatus` (no elevation)

`GetStatus(ctx)` runs `bootc status --format json` with **no** `pkexec` — this is a plain read, safe to call from any goroutine (`internal/bootc/bootc.go`). Output is unmarshaled into `Status{Spec, Status: {Booted, Staged, Rollback}}`, where each of `Booted`/`Staged`/`Rollback` is a `*Deployment` (nil-safe accessors: `ImageRef()`, `Version()`, `Timestamp()`, `Digest()`).

`GetStatus` is a one-line wrapper: `return getStatusFrom(ctx, bootcCommand)`. The unexported `getStatusFrom(ctx context.Context, name string) (*Status, error)` runs `<name> status --format json`, classifies the error, and parses the output. The executable name is a parameter purely so `bootc_test.go` can drive a `#!/bin/sh` script from `t.TempDir()` on a host with no `bootc` installed. The seam is unexported and its only production call site passes the fixed `bootcCommand` constant, so no caller-supplied or user-derived string can reach it. `getStatusFrom` reports the command through `cmdlog` (`Start` before it runs, `End` with its error); its JSON output is not teed line by line.

Failures classify into exactly four distinct outcomes, checked in this order — `errors.Is` against `context.DeadlineExceeded`/`context.Canceled`, never `==` on `ctx.Err()`, so a wrapped cause still classifies:

| Condition | Result |
|-----------|--------|
| The context deadline expired | `*Error`, message `bootc status timed out`, unwrapping to `context.DeadlineExceeded` |
| The context was cancelled by its owner | `*Error`, message `bootc status was canceled`, unwrapping to `context.Canceled` |
| The command exited non-zero | `*Error`, message `bootc status failed (exit N): <stderr>`, unwrapping to the `*exec.ExitError` — matching neither context sentinel |
| The executable is missing (`exec.ErrNotFound` for a bare name, `fs.ErrNotExist` for an explicit path) | `*NotFoundError` (`bootc not found`) |

The deadline and cancellation messages differ, and neither surfaces as `signal: killed`: `exec.CommandContext` kills the child when the context ends, so the classified error replaces the raw wait error. `bootc.Error` carries an `Err error` field and an `Unwrap() error` method — matching `internal/homebrew` and `internal/flatpak` — so callers distinguish all four outcomes with `errors.Is`/`errors.As` while `Error` keeps its human-readable `Message`. `bootc_test.go` covers all four against fake scripts (plus the success parse), so the whole classification is exercised without a real `bootc` on the host.

### Boot gate semantics

`bootc status` exits 0 with a null `booted` field on hosts that aren't running a bootc deployment at all — so the gate cannot be the exit code. `Status.Booted()` returns `s.Status.Booted != nil`. `IsBootcBooted(ctx)` calls `GetStatus` and returns that boolean (treating any error as "not booted"). `IsBootcBootedCached()` wraps it in a `sync.Once` with a 5s timeout, computing the result once and caching it for the lifetime of the process — this lets the system domain's status reads (`System.readDeployments`, on a worker goroutine) call it repeatedly without triggering redundant `bootc` invocations. **Do not use `/run/ostree-booted`** as a substitute gate: it is absent on snow's composefs-based deployments, so checking for it would hide bootc UI on every snow host.

### `StageUpdate` (privileged, streaming)

[ADR-0024](../adr/0024-stage-system-images-through-snows-varlink-service.md) documents the
fixed `org.frostyard.SystemImage.Upgrade` request. `internal/varlink` dials,
sends one NUL-terminated call, checks reply envelopes and reads the stream
until a final reply. The same transport serves the unary feature calls in
`internal/updex`. The job shows each progress message, with no percentage;
unknown step names are legal. Server-side command output stays in the journal.

On an old image only, an absent socket and absent service unit allow the
existing `pkexec /usr/libexec/bootc-update-stage` path if a helper is present.
That path still streams script output and closes the progress channel.
Neither path runs under dry run, which reports `cmdlog.DryRunCall` and shows
a preview. The job has no deadline: leaving the connection or ending the
legacy launcher cannot stop a privileged stage in progress.

### Progress UI (`internal/views/system.go`)

`System` holds the system image update source (`imageSource`, "System
image"), which applies when the last status read found a host of an enabled
updates group's kind with a staging backend (`System.sourceAvailable`), and
shows as checking while the first read runs. The
card's "Check and download" button (the source's `Extra`, there while the source is available) and the "Check and download the system image" command queue
`System.stageJob`. A stage request does nothing while its job waits or runs
(`Jobs.Pending`), or while the observer shows an already-running
update. The job calls `bootc.StageUpdate`, sets each `EventMessage` as the job's progress status, and then
re-reads the deployments (`readImage`, which calls `readDeployments`) with a
fresh context, in both modes. Only the live path reconciles an unanswered
request with that readback (see [Updates page design](overview.md#unanswered-update-requests)). `System.finishStage` applies the result on the UI thread: it takes a
new generation from the deployments' `RefreshGate` (so an older status read
still in flight cannot replace it), publishes the re-read deployments to the
Overview's deployment chain, the status bar and the source's note, shows the
toast (`actionmsg.ImageStage` after a final outcome; a visible warning on
loss of the reply), and records a new staged image only with matching live
status evidence. The service answer describes this invocation; the deployment
read describes what is there now. Only the legacy path decides the toast from
deployment records alone. The source marks the image current for this session
only if a live run found nothing newer, left a fresh current record and no
image is ready for restart or reported as download-only by live bootc. A
restart-ready image offers no item; a download-only image is not counted as
ready. A job the queue dropped before it ran changes nothing.

Overview and Maintenance share the deployment state and use
`pageview.PreviousSnow` for the other Snow. If its build time is known, they
name its date and say it can be used to go back only when it is strictly
older than the running build. Otherwise a dated image is “also installed.”
Without a usable date they say they cannot identify which earlier Snow is
kept, unless live bootc status confirmed the slot was empty. A first failed
bootc status read replaces Overview’s deployment chain with the error; a
failed refresh shows the error alongside the last known chain. Maintenance’s
separate Go back action uses the snapshot described below, not this display
text or the guide link. When its button names a Snow, the card omits the
unknown-version sentence. Overview names that same Snow by date when the
update check names none. Both pages use the offer’s date rather than a
disagreeing update check while `Maintenance.currentRollback` supplies the
button’s offer. When that offer is withdrawn, both fall back to the shared
deployment status. When the return is what starts next, both pages show its
version under **Ready for restart**, or “unknown version,” without treating it
as an update. Maintenance also shows the next-restart notice.

When bootc status needs administrator rights, the shared display reads the
stager’s world-readable `rollback_version` from `/run/snosi/update-check`
without elevation. `previousFromStager` requires both version labels to carry
valid build dates, the recorded running version to match `IMAGE_VERSION` in
os-release, and a valid `checked_at` not before this boot when the boot time
is known. Without a usable check record (including on a fresh boot before the
stager has run), the display cannot identify the other Snow this way. An
empty `rollback_version` can mean missing metadata or a failed status read;
`rollback_queued=false` does not identify the other Snow.
Other local hints do not identify it either:

- Native composefs boots do not use `/run/ostree-booted`. The composefs
  marker `/run/composefs/staged-deployment` describes only the staged slot.
- On Snow’s systemd-boot setup, bootc matches deployment metadata under
  `/sysroot/state/deploy` against ordered boot entries on the EFI System
  Partition (ESP), excluding the booted and staged deployments. Neither
  a count of deployment directories nor an empty `/boot/loader/entries`
  listing is that inventory: the ESP can be unmounted or root-only.

### Rollback (privileged, single reply)

`bootc.RollBack` sends one `org.frostyard.SystemImage.RollBack` request with
`targetDigest`, optional `expectedStagedDigest` and interactive authentication
on the fixed SystemImage socket. It uses Snosi’s non-cached
`org.frostyard.SystemImage.roll-back` action; it does not run `bootc rollback`
itself. The bounded unary transport accepts only an unambiguous final reply
with all three booleans and `rollbackQueued: true` as a confirmed selection.
A loss after sending, `Failed`, or an unreadable result does not establish
success or failure. A canceled/refused password does not start the rollback.

`pageview.GoBackLabel` formats the button and question by UTC build date,
adding the time when the running Snow shares the date. The confirmation
shows a `pageview.ShortDigest` detail below the warnings; the exact digest
still goes to the service. `pageview.GoBackConfirmation` gives the restart
warning, adds the discard warning when a stage would be lost, and chooses
the password or dry-run note. If live bootc marks the stage as download-only,
the warning says the download will be lost without calling it ready. The
question also warns that features turned on since the target build may need
turning on again and features removed since then may come back.

When opening the question, `whatsnew.RecordedSuite` checks the local Snosi
package history filenames for the full target build stamp. It does not read
package lists or use a configured image tag. The question names the recorded
base only when matching records agree on one suite and it differs from the
running image's `VERSION_CODENAME` in `/usr/lib/os-release`. History does not
carry a digest and is not part of the selection or request.

`snow_rollback_state.go` derives the candidate from `ParseDeployments` of
`/run/snosi/deployments`. An explicit empty slot differs from a missing or
malformed record, but neither authorizes a call. The previous digest must
be distinct from the booted digest. `sysupdate.OlderBuild` requires both build
times to be known and the candidate to be strictly older, just as for the
deployment note. The running version must match `/usr/lib/os-release`’s `IMAGE_VERSION`. A readable bootc
result must agree with the candidate; on root-only bootc, contradictory
newer runtime evidence also withdraws the candidate. The snapshot cannot
detect all manual changes. Snow’s service holds the stager lock while
checking live status, comparing the exact digests and verifying the result.
A held stager lock is a busy result, not a changed selection. Maintenance
reports the busy result and lets the observer refresh the offer when the run
ends; it never retries the mutation.

The rollback worker writes `confirmed-rollback.json` under
`$XDG_STATE_HOME/chairlift` (default `~/.local/state/chairlift`) only after a
confirmed live reply. It stores the kernel boot ID from
`/proc/sys/kernel/random/boot_id`, selected version, and reply time. For a
changed selection it also stores the staged semaphore and `outcome=staged`
record read before the call. The in-memory
result still applies if saving fails. An unreadable hint, a different boot
ID or rehearsal uses no saved hint.

A matching hint cannot make the same discarded stage records advertise a
waiting update or settle an unanswered image request. Readable bootc status
decides whether the return is queued. On root-only bootc, a same-boot Snow
deployment snapshot for the running image can report a queued return. A
snapshot newer than the reply supersedes the hint; otherwise the hint bridges
an unchanged snapshot, including on reopen. Older hints without a reply time
cannot detect an undo from a snapshot. The hint cannot hide a newer applicable
stage. The update header treats a queued
return as pending restart, not a failed check; a real check error still
shows. The hint is not a live boot-order read and cannot see an unrecorded
change made outside Snow Manager. The service still checks exact digests
and authorizes every request; the hint supplies no parameters or authorization.
See [ADR-0030](../adr/0030-go-back-to-snow-through-its-system-image-service.md).

## Bootc stager records (`internal/sysupdate/`)

`GetStatus()` reads `/run/snosi/update-check`, `/run/snosi/update-staged` and
Snow's timer-deferral marker
`/run/snosi-update-unmetered/bootc-update-stage/deferred` without privileges.
Missing check and staged files count as absent, and their read errors are
logged. A marker that is missing, unreadable or not a regular file counts as
absent without a diagnostic. The staged semaphore takes precedence over the
check outcome for deployment presentation, but not for dating the deferral.
The dispatcher touches the marker on every deferred run. `Status.Deferred`
requires the marker's modification time to be strictly later than a parseable
`checked_at`, regardless of outcome, or no usable check timestamp. This is
not a live network check. A later manual check record replaces the notice
without clearing the file. The card's note explains the deferral unless a
staged restart, queued Go back, unconfirmed run or held-rollback explanation
has priority. The marker does not change update offers, counts or controls.

`StagerRunning()` compares the device and inode of Snow’s
`/run/snosi/update-stage.lock` with held exclusive flock entries in
`/proc/locks`. Lock-file presence is not proof of a running update: the file
persists. Neither the listening socket nor an active per-connection service
unit is evidence that the stager has started. The observer does not connect
to the socket, open the lock file or acquire the lock. If the opening read
cannot determine whether the lock is held, it logs the error and leaves
contention handling to the stager.

## Updex (`internal/updex/updex.go`)

Manages system features (add-on software/configuration modules). Unlike other wrappers, updex does **not** shell out to a CLI for reads. It uses the `github.com/frostyard/updex/v2/updex` Go library directly for read operations, with a singleton `*updexapi.Client`. Turning a feature on or off and updating the features are Varlink calls to updex's own root service (`internal/updex/service.go`, [ADR-0020](../adr/0020-update-extensions-through-updexs-varlink-service.md), [ADR-0021](../adr/0021-change-features-through-updexs-varlink-service.md)).

### Key types

Types based on `github.com/frostyard/updex/v2/updex`:
- **`Feature`** (`FeatureInfo`) — ID, origin, description, enabled flag and documentation URL. The Features page uses the listing's ID and origin to join optional image copy; its description and URL are the fallback (see [Features page](overview.md#features-page)).
- **`FeatureCheck`** — ChairLift's projection of `CheckFeaturesResult`: feature name, successful component `Results`, `Inactive` transfers, and `HasComponentError`. There is no feature-level update flag: a feature has an update when *any* of its components does (see [`internal/views/featurestatus`](#view-layer-feature-update-status-internalviewsfeaturestatus))
- **`CheckResult`** — component name, current/available versions, and a structured per-component error when that component could not be checked; `NeedsImage` is `"needs image >= <version>"` when the component's newest staged image is not linked and `features update` would not link it, which is a wait for a newer OS image and not an error (updex ADR-0016; see [`internal/views/featurestatus`](#view-layer-feature-update-status-internalviewsfeaturestatus))
- **`FeatureUpdate`** (`UpdateFeaturesResult`) — feature name plus `Results []TransferUpdate`, the per-feature result of the update command; `RefreshSkipped` is host-wide
- **`TransferUpdate`** (`UpdateResult`) — one component's update result: `Downloaded`, `Linked`, `Installed`, `Held`, `NeedsImage`, `NotLinked`, `Error`, `NextActionMessage`

### Operations

| Function | Implementation | Mode | Timeout | Notes |
|----------|---------------|------|---------|-------|
| `IsInstalled()` | Go library: `client.Features()` (through the unexported `featuresLister` test seam) | Direct | 3s | Checks if updex features are configured: requires `err == nil` **and** `len(features) > 0`, because updex v2's `Features` (checked at v2.4.0) returns an empty list with a nil error when no feature definitions exist; an empty list makes the Features page show "Feature Manager Not Available" and the features update source unavailable |
| `IsInstalledCached()` | Cached `IsInstalled()` | Direct | — | `sync.Once`, runs check at most once |
| `ListFeatures()` | Go library: `client.Features()` | Direct | 5min | Returns `[]Feature` |
| `CheckFeatures()` | Go library: `client.CheckFeatures()` | Direct | 5min | Preserves successful components when v2 reports structured partial failures, logs failed-component metadata, and returns `[]FeatureCheck`; true request failures still return an error |
| `EnableFeature(ctx, name)` | `org.frostyard.Updex.EnableFeature` on the same socket | Varlink call | caller's ctx; the job gives it no deadline | Saves the setting and asks updex to install and activate the feature (see "Change results") |
| `DisableFeature(ctx, name)` | `org.frostyard.Updex.DisableFeature` on the same socket | Varlink call | caller's ctx; the job gives it no deadline | Saves the setting; without `now`, updex 2.8.0 and later also remove the feature's own sysext links (see "Change results") |
| `UpdateFeatures(ctx)` | `org.frostyard.Updex.UpdateFeatures` on `/run/frostyard/org.frostyard.Updex` | Varlink call | caller's ctx; the job gives it no deadline | Updates enabled features; returns `([]FeatureUpdate, error)` (see "Update results") |

### Change results

`EnableFeature` and `DisableFeature` send one request with `feature` and
`allowInteractiveAuthentication`, and never repeat it. Enable also sends
`now: true`: `org.frostyard.Updex.change-features` authorizes the drop-in,
download, link and refresh in that call, not a separate `UpdateFeatures` call.
Disable does not send `now` or `force`.

| Reply | Result |
|-------|--------|
| success whose `steps` name the saved file (`drop_in`) and no `failed` step | nil error: updex saved the setting |
| any other success, or a reply that is not JSON or not final | `*OutcomeUnknownError` with `Unreadable` |
| `org.frostyard.Updex.FeatureChangeFailed` | `*Error` with the service's `message` |
| the connection ends | `*OutcomeUnknownError`: the change may have happened |

The errors that are not about a change (no permission, busy, no connection)
read as in the table under "Update results". An install or refresh can fail
after the enable setting was saved. Even without an error, a skipped step
(for example due to the image gate or a hold) and administrator overrides can
leave the effective state different from what was requested. After a live
call the page lists and checks again rather than inferring an installed,
active or pending-restart state from the reply.

### Update results

Since updex v2.1.0, `Client.UpdateFeatures` returns a nil error when the
next-boot image gate holds a feature or a rollback record holds it. The
transfer result then carries `NeedsImage` ("needs image >= X") or
`NotLinked` (with `Installed` false, nothing linked), or `Held` (the old links
stay; `Installed` is true when the held link names a version). A nil error
therefore does not mean every feature updated. updex v2.1.3 and later can also return an error that wraps
`sysext.ErrActivationIncomplete`: the extensions merged, but activation did
not finish, and a reboot finishes it. On a per-transfer failure updex returns
the results and an error together.

updex keeps a last-run record of its updates
(`/var/lib/updex/last-run.json`, updex ADR-0020). A failed write is only a warning; the
results and the error stay the same. updex also marks its errors with an error
class for that record; the mark keeps the error text byte for byte and
`errors.Is` sees through it.
Since updex v2.4.0 (frostyard/updex#532), a feature entry of that record can
also carry `last_ok`, the time of the feature's last successful run. A
successful outcome is `updated`, `current`, `held_by_rollback` or
`needs_image`. updex sets `last_ok` to the entry's own `at` when the outcome
is successful. Otherwise it carries the latest valid success time of the
feature's previous entry (that entry's `last_ok`, or its `at` when its outcome
was successful), and it leaves `last_ok` out when there is none.
`updex daemon status` lists a feature as stale (`StaleFeatures`) when the
latest success time of its entry, by the same rule, is more than
`LastOKWarnAge` (7 days) old, or when the entry has none and its outcome is `failed` or `skipped_unreachable`. It checks
only the features that are enabled and not masked, or every entry when the
feature domain does not load.
ChairLift reads neither `last_ok` nor `StaleFeatures`.
Since updex v2.3.1, the vacuum after an install also removes old staged images
of other suites (for a transfer whose target pattern holds `%w`), and a
`ProtectVersion=` with an empty specifier stops the vacuum of that transfer
with a warning. ChairLift requests neither `now` on disable nor a
suite-switch-only run. Disable removes no extension image, and the
suite-switch run of updex's boot unit is not part of ChairLift. Updex 2.8.0
and later also remove a feature's own sysext links on disable without `now`,
so the next boot does not merge them; older versions leave the links. Disable
writes the feature's setting in updex's own drop-in, which an administrator's
drop-in can override. The “Turn off” confirmation describes the request, the
activity title records it, and the result toast reports only what the fresh
listing confirmed. An off setting does not prove that software stopped: an
off feature still merged says on its row that it keeps running, and names the
restart only when no component is linked for the next boot and every state
was read. A dry run's
`RemovedOtherSuiteImages` is a new `UpdateResult` field; ChairLift's dry run
calls nothing, so ChairLift does not read it.

`UpdateFeatures` sends one request with `allowInteractiveAuthentication` and
waits for the one reply. It never repeats a call. The reply decides the result:

| Reply | Result |
|-------|--------|
| success with `features` | the results, nil error |
| success without readable `features` | `*OutcomeUnknownError` with `Unreadable`, logged and recorded: never a success |
| `org.frostyard.Updex.ActivationIncomplete` | the results and `*ActivationIncompleteError` |
| `org.frostyard.Updex.UpdateFailed` | the results so far and `*Error` |
| `org.varlink.service.PermissionDenied` | `*NotPermittedError`: the user dismissed the password question or may not update. It is a `context.Canceled`, so the job queue shows the job as canceled |
| `org.frostyard.Updex.OperationInProgress`, `io.systemd.InteractiveAuthenticationRequired`, any other `org.varlink.service.*` error | `*NotStartedError` |
| any other error | `*Error` with the error's name |
| no connection, or the request was not taken | `*NotStartedError`; without a connection, the reason is `NeedsNewerSystem` when the running systemd says that it is older than 262 |
| the connection ends, or the reply is not JSON, not final or malformed | `*OutcomeUnknownError`: the update may still run |

`parseEnvelope` refuses a reply that is not final or not well formed.
`decodeStrict` is the one place that checks results. It
walks updex's own result types at every depth: a field is optional only when
updex's JSON tag has `omitempty` or `omitzero`, which matches the `?` types of
the interface, and there null means absent. Every other field must be there
with its type, no list has a null element, and a feature or component has a
name. `encoding/json` alone would turn such faults into zero values, which read
as "already up to date". Unknown fields are ignored, because a newer updex may
add them.

Under dry-run nothing connects and the result is nil, nil. The call shows in
the console through `cmdlog.Call`, or `cmdlog.DryRunCall` under dry-run.

`SummarizeUpdate` (`internal/updex/summary.go`, no UI import) classifies
each feature as one `UpdateClass`, by this precedence: `ClassFailed` (any
transfer has `Error`; reason: the first `Error`) > `ClassWaitingForImage` (any
transfer has `NeedsImage` or `NotLinked`; reason: each `NeedsImage` transfer as
"component: needs image >= X" joined with ", ", or, when only `NotLinked`
transfers exist, the first `NextActionMessage` without its "not linked: "
prefix) > `ClassHeld` (any `Held`; reason: the first `NextActionMessage`) >
`ClassUpdated` (any `Downloaded` or `Linked`) > `ClassCurrent`. The summary
also keeps the host-wide `RefreshSkipped` text and says in `RestartPending`
whether updex advises a reboot for a version that this run linked. updex
activates new versions in the running system. Its reply has no field for a
pending restart: a linked transfer has a `NextActionMessage` only when that
activation was left out, failed or did not finish. The new version can be merged
in the last case, for example when only `systemd-sysusers` failed.
`actionmsg.FeatureUpdate` turns the summary into the toast.

The check side names the same wait. `CheckFeatures` sets `CheckResult.NeedsImage`
("needs image >= X") for a component whose newest *staged* image is not linked
and whose next `features update` will not link it (updex ADR-0016), and
`featurestatus.Feature` turns that into the row's "waiting for a newer OS
image" subtitle, which takes precedence over the update wording. Because the
check reads staged images only, it cannot know about a newer *published* image
that no update has downloaded yet: such a feature reads as update-available or
up to date until an update stages the image, and then the check that
`Features.updated` runs again after the update reports the wait (see the
`featurestatus` section).

**The unprivileged bootc fallback.** `CheckFeatures` runs as the ordinary,
unprivileged GUI user. The minimum image version gate compares a staged image
with the `IMAGE_VERSION` of the image that boots next, which updex reads with
`bootc status --json` (`imagecompat.NextBootImageVersion`); on a bootc host
that command refuses an unprivileged caller ("This command must be executed as
the root user"). Without a fallback the gate then errored on every component of
such a feature, `partitionFeatureChecks` dropped those components, and the
"waiting for a newer OS image" state never reached the page at all. The
read-only check client that `getClient` builds therefore uses
`updexapi.ClientConfig{BootcRunner: newCheckBootcRunner()}`: that runner
(`internal/updex/bootcrunner.go`) passes success, a missing bootc, a cancelled
context and root's own answer through unchanged, and turns any other
unprivileged failure into `exec.ErrNotFound`, which is exactly the answer
`NextBootImageVersion` falls back on — `IMAGE_VERSION` of the booted OS image
from os-release. Known limit: when bootc has staged a newer OS deployment, the
booted os-release is older than the image that boots next, so a row can read
"waiting for a newer OS image" although the next update would link; the reboot
into that OS clears it. Decision record:
[ADR-0011](../adr/0011-unprivileged-feature-check-compares-with-the-booted-image.md).

Updex v2 returns populated results plus an aggregate error when any component
check fails. `partitionFeatureChecks` removes only the error-bearing component
entries, returns their feature/component/error metadata for logging, and
suppresses that aggregate error. It keeps `HasComponentError` on each affected
feature so an all-failed check never looks like a successful empty one.
An error with no structured component failure means that the whole check
failed: previous update offers stay, any no-version status stops applying,
and the header names Features as not checked. Otherwise the components that
answered, also as inactive, still count. A feature with an unanswered
component (`featurestatus.Answered`) is named in the header unless its check
qualified for the no-version status. For unanswered components, earlier
update facts stay, so a known update keeps its button; the row says
"could not check" when none of those update facts shows there.

`service_test.go` tests `EnableFeature`, `DisableFeature` and the client behind
`UpdateFeatures` with a fake service;
`TestUpdateFeaturesEntryPointCallsTheService` goes through
`UpdateFeatures` itself. `summary_test.go` covers every `SummarizeUpdate` class and the precedence. Multi-component update aggregation remains in the pure
`internal/views/featurestatus` package, where every result is inspected and
the full decision table is tested as plain functions.

## Cross-cutting: dry-run

`--dry-run` (or `-d`) makes `app.Run` call `app.SetDryRun` before the
window exists. The flag also reaches the views as `Env.DryRun` through
`views.NewEnv`. Behavior varies by backend:

| Wrapper | Dry-run behavior | Set by `app.SetDryRun`? |
|---------|-----------------|------------------------|
| Homebrew | Looks for `brew` on `PATH` without executing it. Mutations log previews; package and trust checks are unavailable because a query can write caches or bootstrap Homebrew. | Yes |
| Flatpak | Keeps the `--version` probe. Mutations log previews; inventories and update checks are unavailable because listing can initialize or update a repository. | Yes |
| Automatic Flatpak updates | The view omits the switch and skips the timer and Bazaar reads and writes. | No (`Env.DryRun`) |
| fwupd | `Install` validates the id, then logs `[DRY-RUN] Would execute: fwupdmgr update ...` and runs nothing; `InstallAndVerify` makes no query | Yes |
| bootc | `StageUpdate` previews the SystemImage call without connecting or running the legacy stager; the toast previews the action while deployment status stays live | Yes |
| Updex | `EnableFeature`, `DisableFeature` and `UpdateFeatures` do not connect to updex's service, log `[DRY-RUN] would call: ...`, report `cmdlog.DryRunCall` and return a nil error, `UpdateFeatures` with nil results (the toasts are the `actionmsg.FeatureToggle` and `actionmsg.FeatureUpdate` previews) | Yes |
| firstrun (first-run mode) | `ApplyColorScheme` runs no `gsettings` and logs `[DRY-RUN] would execute: gsettings ...`; `Complete` writes no marker and logs `[DRY-RUN] would write first-run markers: ...`, and its `Completion` decision gives the Done step the preview text. The first run's `remote-add` and `install` go through the Flatpak wrapper's own flag (see [overview.md — First-run mode](./overview.md#first-run-mode)) | Yes |

Custom maintenance scripts (config.yml `actions` entries) have no wrapper
package of their own, so `Maintenance.job` (`internal/views/maintenance.go`)
reads `Env.DryRun`. The execution gate is not an inline `if` either:
`actionmsg.MaintenanceScript(m.env.DryRun, title)` returns a
`ScriptDecision{Execute, Toast}` computed once, on the UI thread, before the
job is queued, and both "does it execute" and the toast text come from that
single tested call. When `Execute` is false the job constructs no `exec.Cmd`
(no `pkexec`, no direct script exec): it logs `[DRY-RUN] Would execute: ...`
and reports `cmdlog.DryRun`. A live run goes through `runMaintenanceCommand`,
which streams the script's output to the console through `cmdlog`. See
"View-layer toast and decision helpers" above for the full
`actionmsg`/`trustmsg` function and type list.

The decisions that pair a toast with a state change follow the same rule in
every domain; each is described with its caller above:

- **Bundles** — `homebrew.BundleInstall` already skips `brew bundle install`
  under dry-run, but a nil wrapper error does not mean the bundle is
  installed: `actionmsg.BundleInstall` returns `Complete: false` with a
  preview (see "Configured Brew bundle discovery").
- **Homebrew installs, uninstalls, pins, upgrades and `brew update`** — the
  `actionstate` decisions restore the control after a dry run and request no
  refresh, because nothing changed; the toast is the `actionmsg` preview (see
  "Typed search and install", "Installed Homebrew actions" and "Homebrew
  update source").
- **Tap trust** — `actionmsg.TapTrust(b.dryRun(), tap)` keeps the tap, its
  banner and its held packages after a dry run (see "Tap trust").
- **Flatpak updates and uninstalls** — `Flatpak.finishUpdate` and
  `finishUninstall` use `actionstate.PackageUpgrade` and `PackageUninstall`
  with `flatpak.IsDryRun`: a dry run keeps the item and the installed app,
  shows the `actionmsg.Update`/`Uninstall` preview and reloads nothing. A live
  update removes its item before it reloads only when `UpdateAndVerify` found
  a new active commit, because a reload keeps old items for installations
  or remotes it could not check. An unchanged commit,
  failure or dry run keeps the item and records no activity
  (`flatpak_test.go`'s `TestFlatpakLiveUpdateRemovesRowBeforeTheReload`,
  `TestFlatpakNoOpUpdateKeepsRowsForEveryEntryPoint` and
  `TestFlatpakFailedOrDryRunUpdateRestores` pin this). A live uninstall drops
  the app's update item and, when an update check is in flight, starts a
  newer check whose generation retires the older one, which began before the
  uninstall and may list the app again
  (`TestFlatpakUninstallRetiresAnUpdateCheckInFlight`). The uninstall has a
  distinct job key so Updates does not keep the app as a completed update;
  both keys still block overlapping changes to the same app. The card's status
  reflects the remaining items even when no check follows the uninstall
  (`TestFlatpakUninstallRefreshesCardStatusWithoutChecking`).
- **Features** — `Features.toggled` computes
  `decision := actionmsg.FeatureToggle(f.env.DryRun, on, title, err)` once after
  the `updex.EnableFeature`/`DisableFeature` job. `AskToggle` asks first;
  a saved request waits for the next current listing before showing its
  toast and being recorded. Failed and unknown requests get their own
  messages and still trigger a read. Under dry-run
  nothing was called and the row keeps the listing. After an
  `*updex.OutcomeUnknownError` the toggle's job ends without an
  error and with a title
  that ends in "result unknown", because the queue
  would show an error as a failed change. `Features.updated` computes
  `decision := actionmsg.FeatureUpdate(f.env.DryRun, results, err)` and shows
  `decision.Toast` as an error toast when `decision.Persistent`, else as a
  plain toast; the job logs the error and every feature and transfer outcome
  (`logFeatureUpdate`), also to the console.
- **System image** — `System.finishStage` (see bootc's "Dry-run behavior").
- **Firmware** — `actionmsg.FirmwareInstall` with `fwupd.IsDryRun` (see
  fwupd's "View rules").

## Install-path consistency (`internal/installcheck`)

The source `make install` path (Makefile, `PREFIX` defaulting to `/usr`) and
the two `.deb` package layouts GoReleaser builds with nFPM from
`.goreleaser.yaml` ship this repository's privileged surface and maintainer
configuration. They are hand-maintained text — a Makefile recipe and YAML
blocks — with no shared code path, so nothing stops them from silently
drifting apart.

ChairLift packages the bootc `.policy` file. It no longer
ships its old `.rules` files, which returned `YES` for every active local
member of the `sudo` group and bypassed authentication. Source installation
explicitly removes those legacy rule paths; package upgrades remove them as
obsolete tracked files. The policy uses normal administrator
authentication. The former updex helper and its policy leave in the same two
ways.

All three layouts install the repository's `config.yml` as package-owned
maintainer defaults at `/usr/share/chairlift/config.yml`. None installs
`/etc/chairlift/config.yml`: that higher-precedence path belongs to the
administrator and must survive package installation and upgrades unchanged.

GoReleaser has two nFPM entries. `frostyard-chairlift` is self-contained and
selects the `chairlift` and `chairlift-first-run` builds.
`frostyard-chairlift-system-integration` has no build (`meta: true`)
and packages maintainer config, the bootc policy and project copyright, for
pairing with a user-scoped app installation. The two package names conflict to prevent
simultaneous ownership of the same fixed system files. The companion does not
ship the SystemImage service or `/usr/libexec/bootc-update-stage`. This split is decision
record [ADR-0006](../adr/0006-split-system-integration-package-with-mutual-conflicts.md).
[ADR-0022](../adr/0022-publish-only-debian-packages.md) limits both shapes
to Debian packages.
Both package names must be registered for `frostyard/chairlift` in
frostyard/apt-publisher's `config/producers.tsv`: apt-publisher publishes every
`.deb` of a tag release and refuses the whole release if one carries an
unregistered name.
`TestGoreleaserDebPackagesAreRegisteredForApt` fails when a deb-producing
`nfpms[]` entry is added or renamed, so the registration changes first.

Both packages install `LICENSE` under their own `/usr/share/doc/<package>/copyright`.
For the full deb and the release archive, both GoReleaser post-build hooks
register the finished binary in the target's directory under `dist/license-notices/`.
The second hook collects and combines the dependency texts for that target
as `THIRD_PARTY_NOTICES.txt` (see [ADR-0032](../adr/0032-generate-release-licence-notices.md)).
The generator uses the build info and local Go package graph, including
embedded asset directories; frostui's Inter and Lucide/Feather notices are
there too. GTK and Pango are external system libraries, not bundled in the debs.
`make ci` exercises a missing module licence and checks collection for both
architectures. `TestExactPoliciesProgramsAndPackageContents` pins the archive
and package mappings. `scripts/check-deb-licenses.sh PACKAGE.deb` checks
an assembled package for its required non-empty, mode-0644 files.

`internal/installcheck` holds regression tests, not production code, that turn
"verified by inspection" into real, gated checks. The first two guard the
installed layout itself:

- **`TestMakefileInstallUsesUsrPrefix`** runs `make -n install
  DESTDIR=<t.TempDir()>` — a dry run, so no compilation, no writes outside
  the temp dir, and no root — once with no `PREFIX` override and once with
  `PREFIX=/usr`, and asserts the printed recipe places the bootc
  policy under the fixed `/usr/share/polkit-1/actions` directory PolicyKit
  reads,
  removes the former updex helper and its policy and the retired sysupdate policy, removes both legacy rules from `DESTDIR/usr/share/polkit-1/rules.d`,
  installs maintainer defaults at
  `DESTDIR/usr/share/chairlift/config.yml`, and never targets the
  administrator-owned `/etc/chairlift/config.yml`. It shells out to
  the real `make` rather than parsing the Makefile textually because `make`
  itself is the authority on what a given `PREFIX`/`DESTDIR` combination
  actually resolves to (variable derivation, `$(DESTDIR)$(BINDIR)`
  concatenation, recipe ordering) — a hand-rolled Makefile parser would just
  be a second, divergence-prone implementation of `make`'s own substitution
  rules, and would stop being a regression test for the exact thing that
  broke (the *installed* path) the moment it disagreed with real `make`
  output. If `make` is not installed, the check skips with an explicit
  diagnostic; when `make` is available, command or layout failures remain hard
  failures.
- **`TestGoreleaserNfpmLayoutMatchesUsrPrefix`** parses the real, repo-root
  `.goreleaser.yaml` (not a fixture) with the already-vendored
  `gopkg.in/yaml.v3` and, iterating **every** `nfpms[]` entry (not just
  `nfpms[0]`, so adding or reordering a second package with the wrong layout
  still fails — per
  `docs/design/engineering-lessons.md#check-every-collection-entry`),
  asserts each entry's `bindir` is `/usr/bin`, its bootc policy
  `contents[].dst`
  equals the fixed polkit-1 actions path, the policy/config modes remain
  `0644`, and no `.rules` content remains. It also requires every package to
  map the repository `config.yml` to
  `/usr/share/chairlift/config.yml` and rejects any content entry targeting
  `/etc/chairlift/config.yml`.
- **`TestGoreleaserPublishesSystemPackage`** requires exactly one
  full package and one integration package, verifies their build filters,
  mutual conflicts, unique IDs, and the integration package's exact three
  content mappings. This prevents the companion from accidentally acquiring
  the GUI binary or losing one of the root-owned integration files. The test
  also requires every nFPM entry to build only `.deb`.

These tests fail — not skip — when the Makefile's `PREFIX` default or
`.goreleaser.yaml`'s `nfpms` block moves a file away from this layout. The package imports no UI package, directly or transitively,
and it lives under `internal/...` so `make verify`, `make ci`, and CI's identical
`go test ./internal/... -run "^Test[^I]" -skip "Integration"` filter all
exercise it on every run, per
`docs/design/engineering-lessons.md#gates-run-only-internal-tests`.

A third regression test, **`TestGoreleaserLicenseIsMIT`**, guards a related
but distinct drift: the package metadata naming a different license than the
project's. That once happened (`.goreleaser.yaml` declared one license in its
top-level `metadata:` block and its `nfpms[]` entry while `LICENSE` held
another), and it motivated the test. The project's license is MIT (`LICENSE`,
and the About dialog of `internal/window/main.go`, `Main.showAbout`, which
names "MIT"; [ADR-0018](../adr/0018-relicense-mit-and-drop-inherited-translations.md)).
Like the layout test above, it parses the
real, repo-root `.goreleaser.yaml` via the shared `loadGoreleaserConfig`
helper (no fixture) and asserts `cfg.Metadata.License` and, iterating
**every** `nfpms[]` entry with a per-index `t.Run` (not just `nfpms[0]`, per
`docs/design/engineering-lessons.md#check-every-collection-entry`),
each entry's `License` field equal the fixed SPDX identifier
`MIT` (`wantSPDXLicense`). `GoreleaserConfig.Metadata` (`MetadataConfig.License`)
and `NfpmConfig.License` (`internal/installcheck/installcheck.go`) exist
specifically to give `yaml.Unmarshal` somewhere to put these two values;
without those struct fields yaml.v3 silently drops them and the test would
pass vacuously regardless of what the YAML says. This test exists so an
edit that sets any other license in either location fails the gate instead
of shipping mislabeled package metadata again.

A fourth and fifth regression test guard the same class of drift for the
**repository URL**. `.goreleaser.yaml`'s `metadata.homepage`
(`https://github.com/frostyard/chairlift`) is the **single source of truth**
for that URL: GoReleaser Pro v2.13+ exposes the global `metadata:` block as
template context to every templated field, so `release.footer`'s "Full
Changelog" line derives its URL from `{{ .Metadata.Homepage }}` plus the
`/compare/{{ .PreviousTag }}...{{ .Tag }}` suffix. The footer therefore
contains no repository-owner literal at all, and `{{ .ProjectName }}` is
deliberately **not** concatenated onto it — the homepage already ends in the
repository name, so appending the project name would produce a doubled path.
The regression this guards: the footer used to hardcode the repository's
previous owner in that URL while `metadata.homepage` already named the
current one, so a single file identified one repository two disagreeing ways
and every generated release note's Full Changelog link pointed at the wrong
owner. Deriving the footer from the homepage removes the duplicate rather
than policing it, and the two tests keep the now-load-bearing source of truth
honest:

- **`TestGoreleaserMetadataHomepageIsFrostyardRepo`** asserts
  `cfg.Metadata.Homepage` still equals `https://github.com/frostyard/chairlift`,
  so the value the footer depends on cannot silently drift.
- **`TestGoreleaserReleaseFooterUsesMetadataHomepage`** asserts the parsed
  `release.footer` has exactly one "Full Changelog" line, that it references
  `{{ .Metadata.Homepage }}`, that it keeps the
  `/compare/{{ .PreviousTag }}...{{ .Tag }}` suffix, and that it contains no
  `.ProjectName`; a separate check rejects any `github.com/` literal anywhere
  in the footer, which catches a rewrite to a hardcoded *current*-owner URL
  just as surely as a stale one. An absent or empty footer, or any line count
  other than exactly one "Full Changelog" line, is a `t.Fatal`, not a silent
  pass, so the test cannot succeed vacuously against a config whose footer
  was deleted.

Both assert on the **template text** parsed out of the YAML — never a
rendered value. The footer is a Go template expanded by GoReleaser only at
release time, and GoReleaser Pro (this config sets `pro: true` and a
`nightly:` block) is not installed on the gate host or in `make ci`; it runs
only in `.github/workflows/{release,snapshot}.yml` via `goreleaser-action`
with a `GORELEASER_KEY` secret. `goreleaser check` is therefore deliberately
not run anywhere — locally, in `make verify`, or in `make ci` — and neither
test shells out or renders anything. As with the license guard,
`MetadataConfig.Homepage` and `ReleaseConfig.Footer` in
`internal/installcheck/installcheck.go` exist solely so `yaml.Unmarshal` has
somewhere to put those values, exactly as `MetadataConfig.License` does;
without the struct fields yaml.v3 drops them and both tests would pass
vacuously regardless of what the YAML says.

The window's own release build and runtime libraries are pinned the same way:

- **`TestGoreleaserBuildsMyGoProduction`** and
  **`TestMakefileBuildsMyGoProduction`** (`release_flags_test.go`) require
  every release build of `./cmd/chairlift`, in `.goreleaser.yaml` and in the
  Makefile's `build-app` and cross-arch targets (checked through `make -n`),
  to pass `-tags mygo_noinspector` and `-X github.com/egoist/mygo.production=1`,
  never the `automation` tag and no other MyGo `-X`.
  **`TestAutomationPluginNeedsItsTag`** keeps MyGo's automation plugin behind
  `//go:build automation`; **`TestMyGoProductionSwitchExists`** reads MyGo's
  source in the module cache, so a bump that renames the switch, the
  `mygo_noinspector` files or the updater API fails the gate; and
  **`TestNoMyGoUpdater`** keeps MyGo's self-updater out of ChairLift, which
  updates through the APT repository only.
- **`TestGoreleaserDebDeclaresUIDependencies`** pins the GUI package's deb
  dependencies (`libgtk-4-1 (>= 4.14)` and `libpangocairo-1.0-0`, which MyGo
  loads at run time with purego) and keeps them off the system-integration
  package.
- **`TestGoreleaserPackagesDependOnPkexec`** checks that each nFPM entry has
  only a Debian override and that it depends on `pkexec`.
