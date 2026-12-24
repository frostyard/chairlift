# frostui: frostyard's desktop UI kit

ChairLift's window is drawn with `github.com/frostyard/frostui`, a Go module
on MyGo ([ADR-0017](../adr/0017-mygo-command-center-window.md)). The kit began
in this repository as `internal/frostui` and moved out; ChairLift requires the
module (version in `go.mod`) and keeps no copy.

MyGo handles touchpad scrolling on Wayland. Its v1.0.0-beta.15 release
scales the scroll deltas and adds coasting after the fingers lift
([mygo#4259](https://github.com/egoist/mygo/pull/4259)).

The kit's parts, rules, tests and API changes are documented in the module:
[its design document](https://github.com/frostyard/frostui/blob/main/docs/design/frostui.md).

## Private Wails candidate

`make build-wails-candidate` builds `cmd/chairlift-wails` with cgo,
GTK 4 and WebKitGTK 6. The candidate links FrostUI suite v0.12.0 and
Wails v3.1.0. Vite bundles the web package from the same FrostUI tag
and the Go binary embeds that bundle. It reads the Go module version
from build information and checks it against the bundled web version
before starting the desktop host. The normal Go tests compare the Go pin with
the web manifest and its resolved lockfile version. The Go/web pin test in
`Tests` guards the pair, since the Dependabot `ignore` rule for the suite
web package likely has no effect on this Git ref pin based on
[Dependabot Core's version parsing](https://github.com/dependabot/dependabot-core/blob/main/common/lib/dependabot/config/ignore_condition.rb) [read].
`make clean` removes the embedded web build output (`_web/dist`) and keeps the
installed web dependencies.

Run `make verify-candidate` to check the web and Go builds together on Linux
amd64. GitHub's separate Candidate workflow runs this same gate on pull
requests to main and pushes to main. The Tests workflow still gates the
rolling MyGo snapshot.

Each mode uses the existing app ID from `internal/launchmode`. The page
shows its mode and both suite versions. The candidate makes no system
changes and writes no first-run marker. The ordinary build and install
still select MyGo, and the gate and privileged helper have no Wails
dependency. See [the port plan](../plans/0001-wails-port.md#phase-2--prove-the-linux-host-and-its-boundaries-small-to-medium-steps).

## What ChairLift adds

- **`Pipeline`'s name.** The module names a pipeline "Pipeline" for screen
  readers. The Updates page chains `.Label("Update run")`.
- **Launch tracing.** The kit cannot import `internal/cmdlog`, so a view that
  launches a desktop app through it reports the launch itself
  (`launchDesktopApp`, with `cmdlog.Launch`). Since frostui v0.5.1,
  `LaunchDesktopApp` starts no launcher program: it resolves the desktop
  entry and launches it in process through GIO, detached from ChairLift's
  stdout and stderr, and fails with GIO's reason when the entry is missing
  or cannot be launched. The lookup and the launch are synchronous, so the
  views call it on a goroutine (`Env.launchApp`) and post the result back.
- **Waking the window.** MyGo 1.0's `Window.Update` rebuilds nothing, so
  ChairLift uses no waker: the console wakes the window itself through its
  post, with at most one post pending, and the page area follows
  `Env.Version()` ([overview.md](./overview.md#the-application-and-the-window-internalapp-internalwindow)).
- **What stays here.** `internal/cmdlog` (the backends' command tracer),
  `internal/sysinfo` (host facts), `internal/activity` (ChairLift's own
  record), everything under `internal/views`, and the first run's frame and
  app lists in `internal/window`.

## The Frostyard look

ChairLift draws in the kit's two themes, Frostyard and Frostyard light
(frostui's ADR-0011, from frostui v0.5.0). `Shell.View`, which `Main.View`
calls, and the first run's `FirstRun.View` call `frostui.Adapt` once, when
the view first runs, and it sets the themes again whenever the desktop's
preferences change: it picks the theme that matches the desktop's light or dark
setting and applies the desktop's high contrast and text size, but not its
accent. ChairLift sets no theme of its own. The first run's Style step
changes MyGo's theme source (`forceAppearance`), and `Adapt` turns that
choice into Frostyard or Frostyard light.

Since frostui v0.10.0, with the desktop's high contrast on, `Adapt` also
sets the kit's own high-contrast values in both themes, so every text pair
holds 7:1 (frostui's ADR-0013); without high contrast nothing changes.
ChairLift has no high-contrast code: its views paint no literal color and
take their colors from the theme and `frostui.ColorsOf`, so they draw in
those values.

- **Corners, text and shadows.** Views take corners from the kit
  (`frostui.RadiusCard`, 0; `frostui.RadiusChip`, 2; the theme's `Radius`,
  4, for tiles) and text from its styles (`Title`, `Heading`, `Strong`,
  `Body`, `Muted`, `Caption`, `Mono`). Where no style has the size, they
  use `textSize(n)` (`frostui.TextSize` read in a binding), so the
  desktop's text size reaches them while the view shows. No view draws a
  shadow: a hairline (`Border`) separates.
  `internal/installcheck.TestViewsDrawInKitMetrics` fails on a `.Radius` or
  `.FontSize` call with a number literal, on a `FontSize` field (a
  `frostui.KeyValuesStyle`) that calls `frostui.TextSize` and so scales
  twice, and on any `.Shadow` call under `internal/`.
  `TestOverviewTextFollowsTheDesktopTextSize` draws the Overview at 1.5
  times the usual text size and checks that its own sizes grow;
  `TestOverviewFollowsTheTextSize` changes the size in an open Overview.
- **Surfaces.** Where a view paints its own surface, it takes the kit's
  role:
  - the Overview's booted deployment: `ToneFill(Accent)` inside an accent
    hairline;
  - its Recent activity icons: `frostui.IconTile`;
  - the hero's snowflake tile: the Frostyard theme's `PanelFrom` in both
    themes, so the pale snowflake reads, at the theme's `Radius`, in the
    accent's line;
  - a problem's recorded values: `ColorsOf(t).Code` inside a hairline, as
    the console;
  - a Brewfile bundle's package names: a tag, `TagText` inside the
    neutral line. A kit pill would show the names in capitals.
- **Key-value rows.** `KeyValues` scales `KeyValuesStyle.FontSize` to the
  desktop's text size itself, so the Overview's System details pass the
  usual size, `KeyValuesStyle{FontSize: 13}` (`detailsStyle`), and its
  os-release rows draw that size through `textSize`. The Apps inspector's
  facts pass 12.5 the same way.
- **The first run.** Its card is `frostui.Card`: the panel face over a
  hairline, square, with no shadow. The Style step's tiles sketch a window
  in `frostui.FrostyardTheme(dark)` with the desktop's preferences minus
  its accent (`schemePreview`), as `Adapt` will draw the window without
  high contrast; the chosen tile is the selected fill inside an accent
  hairline. Under high contrast the sketches keep MyGo's mix, because the
  kit does not export its high-contrast values.
  `TestFirstRunSchemeTilesDrawTheFrostyardThemes` reads both sketches'
  grounds.
- **The main action.** A view's main action is on the brand gradient with
  the kit's on-gradient text: `frostui.PrimaryButton` for a text label (a
  bundle's Install, the first run's Start, Next and Exit), and
  `frostui.LabeledButton` with `primary` for an icon and a label (Homebrew
  Search, Update everything). The kit draws the action of a
  non-destructive `frostui.Confirm` and of `frostui.CodeDialog` (the
  Problems page's Report dialog) the same way since frostui v0.8.0; a
  destructive confirmation keeps the danger fill.
  `TestViewsDrawInKitMetrics` fails on a `ui.PrimaryButton` call under
  `internal/`, MyGo's flat accent.

**Known gaps, which belong to the module.** The views' plain MyGo buttons
(`ui.Button`) keep MyGo's face, a surface, not the brand's ghost: the kit's
ghosts (`IconButton`, `LabeledButton` without `primary`) carry an icon, and
it exports no text-only one. Some of the kit's own sizes are literal too, as
`KeyValues`' default and the `Figures` notes, and do not follow the
desktop's text size.
