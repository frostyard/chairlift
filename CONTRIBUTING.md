# Contributing to ChairLift

Thank you for helping improve ChairLift.

## Before you start

- Search the [issue tracker](https://github.com/frostyard/chairlift/issues) for
  existing work.
- Open an issue before making a large behavioral or architectural change.
- Review [AGENTS.md](AGENTS.md) for repository invariants and development
  guidance.
- Follow the [AI security policy](docs/SECURITY-AI.md) for AI-assisted work,
  including its data, tool, automation, and human-review boundaries.

## Local setup

ChairLift requires Git, Make, the Go version declared in
[`go.mod`](go.mod), and the tools pinned in [`mise.toml`](mise.toml)
(golangci-lint and Node.js; run `mise install`) for the complete local
quality gate.
The application builds without CGO, but the race-detector gate requires a
working CGO toolchain. GTK 4 (4.14 or later) and Pango are runtime
dependencies (MyGo loads them when the window opens) and are needed for E2E
testing, not ordinary builds; the unit tests need only Pango and cairo.

Fork the repository, clone your fork, and register the upstream repository:

```sh
git clone git@github.com:YOUR-USER/chairlift.git
cd chairlift
git remote add upstream https://github.com/frostyard/chairlift.git
git fetch upstream
make deps
make build
```

Installation details and optional runtime dependencies are listed in the
[README](README.md) and [docs/index.md](docs/index.md).

## Development workflow

1. Start a focused branch from the current upstream default branch:

   ```sh
   git fetch upstream
   git switch -c TYPE/ISSUE-DESCRIPTION upstream/main
   ```

2. Keep the change limited to one issue and avoid unrelated refactors or
   generated artifacts.
3. Add or update regression tests for changed behavior. Use `make test` and
   `make lint` for a quick local iteration loop, and format Go changes with
   `make fmt`.
4. For a change that users can notice, add a release note as
   [`changelog.d/`](changelog.d/README.md) describes.
   Update the relevant current-state documentation. Changes to behavior,
   configuration, dependencies, or installation layout must follow the
   [documentation consistency checklist](docs/documentation-consistency.md).
5. Run `make ci` before pushing. Rebase onto the latest `upstream/main`, rerun
   the gate, then push the branch to your fork:

   ```sh
   git fetch upstream
   git rebase upstream/main
   make ci
   git push --set-upstream origin HEAD
   ```

Use an EditorConfig-compatible editor so new text follows the repository's
line-ending, indentation, final-newline, and whitespace conventions.

## Testing constraints

Views are tested headless with MyGo's `ui.NewTester`, which renders on the
CPU and needs Pango and cairo but no GTK and no display. Inject backends as
function fields, so no test runs brew, flatpak, bootc, fwupdmgr, updex or
pkexec, and keep decisions in the pure leaf packages under `internal/views/`.
Set `CHAIRLIFT_SNAPSHOT_DIR` to make the snapshot tests write PNGs of the
pages (`CHAIRLIFT_SNAPSHOT_DIR=/tmp/shots go test ./internal/views -run
Snapshot`). The README's pictures come from that run:
`overview-full-dark.png` is `data/screenshots/overview.png` and
`updates-running-light.png` is `data/screenshots/updates.png`. To drive the
real window, `make build-automation` builds `build/chairlift-automation`, which
`mygo-automation` can control and capture (`MYGO_AUTOMATION=<socket>`); release builds carry no automation plugin. Name ordinary unit tests so they do not begin with `TestI` or contain
`Integration`; CI reserves those names for tests requiring a real environment.

The enforced unit and race gates run tests under `internal/...`. Logic moved
outside that tree needs a separately enforced test path; do not rely on an
ad-hoc local test that CI never executes.

Use `make e2e` to rerun just the real-window, installation staging, and
command-line smoke tests. It requires GTK 4 (4.14 or later), Pango with
cairo, `dbus-run-session` and `dbus-daemon`, `xvfb-run` with `Xvfb` and
`xauth`, and `xwininfo` (x11-utils).

## Quality gates

`make ci` is required before opening or updating a pull request. It runs
`make verify` (the credential-free gate that changes no file) and then the
rest of the local checks mirrored from the repository's `Tests` workflow
(`.github/workflows/ci.yml`):

| Gate | What it checks |
|---|---|
| Verify | `go.mod`/`go.sum` remain tidy, `go vet` passes, Go files are formatted, and the template gate passes (instruction aliases, the `docs/README.md` index, risk paths, corrections, vendored files) |
| Lint | `golangci-lint` at the `mise.toml` pin reports no violations |
| Unit tests | Headless tests under `internal/...` pass with the CI name filters |
| Race detection | The same internal test scope passes with the race detector |
| Build | Linux amd64, Linux arm64, and the native binaries compile |
| Corrections | With `BASE` set (`make ci BASE=origin/main`), no record in `.memory/corrections/` is removed, renamed or changed, except a filled empty `promoted_to` |

On a local host, `make ci` finishes with `make e2e` if its prerequisites are
present and prints a skip line otherwise. A failed E2E test fails the gate.
With `GITHUB_ACTIONS=true`, `make ci` reports that the workflow runs
`make e2e` separately.
Codecov reports the same internal test scope and rejects project coverage
regressions greater than one percentage point; that remote signal is not
reproduced by `make ci`. See the [quality dashboard](docs/quality.md) for the
canonical description of every signal.

## Pull requests

- Target `main` from the branch on your fork and use a closing keyword for an
  issue the pull request fully resolves.
- Complete every section of the pull request template: explain what changed
  and why, list exact validation commands and results, and describe regression
  coverage and documentation changes.
- Keep the commit history and changed-files list focused on the issue.
- Ensure every required GitHub check passes, and inspect a failed job's logs
  rather than relying on the aggregate status.
- Review proposed changes against the
  [pull request review rubric](docs/review-rubric.md).

By contributing, you agree that your contributions are licensed under the
project's [MIT license](LICENSE). Do not copy code, text or translations
from a project under a copyleft or otherwise incompatible license, including
SNOW First Setup and Vanilla OS First Setup
([ADR-0018](docs/adr/0018-relicense-mit-and-drop-inherited-translations.md)).
The first run's sentences are ChairLift's own, and a test rejects First
Setup's; single-word and short labels such as Back and Next are common UI
words.
