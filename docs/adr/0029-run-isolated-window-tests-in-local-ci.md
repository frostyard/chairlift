# 0029 — Run isolated window tests in local CI

- **Status:** Proposed
- **Date:** 2026-12-30

## Context

[ADR-0016](0016-adopt-the-repository-baseline.md) originally ended `make ci`
with the build matrix. The hosted workflows also run a real window suite.
Running that suite locally fills the same gap, but a developer's desktop
can supply a Wayland display that GTK prefers to the Xvfb `DISPLAY`.

## Decision

Extend ADR-0016's `make ci` sequence: after `make verify`, the corrections
check, changelog advice and fixtures, race tests, the build matrix and the
native rebuild, run `make e2e` when the local runtime prerequisites are
present. A missing prerequisite produces one skip notice; a failure from
`make e2e` fails the gate. With `GITHUB_ACTIONS=true`, skip the nested run
and require the workflow to run `make e2e` separately.

The shared E2E launcher forces `GDK_BACKEND=x11` inside `xvfb-run`. This
applies to direct runs of the tests as well as the Makefile entry points;
it does not change the backend for ordinary ChairLift launches.

## Consequences

Developers with the runtime get real window checks against private Xvfb
displays without opening windows on their desktop. Other hosts get the
remaining checks and an explicit skip reason. Hosted workflows can provision
the runtime for their separate E2E step without imposing it on unit-test jobs.

## Alternatives considered

- **Keep E2E standalone everywhere:** a green local gate would still omit a
  check that the hosted gate runs.
- **Set the backend only in `make e2e`:** direct Go test invocations could
  still select the caller's Wayland display.

## References

- Shapes: [quality dashboard](../quality.md#enforced-checks),
  [MyGo parity baseline](../design/mygo-parity-baseline.md#operational-notes)
- Amends: [ADR-0016](0016-adopt-the-repository-baseline.md), Make triad only
