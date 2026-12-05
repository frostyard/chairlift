# 0019 — Switch both ChairLift windows to Wails together

- **Status:** Proposed
- **Date:** 2026-12-05

## Context

The command center and first-run wizard have distinct application IDs, flows and close rules. Both launch through the packaged ChairLift GUI. The current [MyGo window decision](0017-mygo-command-center-window.md) covers the shipped application. The [FrostUI suite plan](https://github.com/frostyard/frostui/blob/main/docs/plans/suite.md) schedules the two shells and serial jobs in Phase 4 and Linux desktop integration in Phase 5.

## Decision

Develop and verify each Wails v3 entry point independently. Switch both installed launch paths in the same ChairLift release after verifying the packaged pair. Pin the Go and web halves to the released `suite/v0.12.0` before integrating the Linux runtime. Keep the existing Go actions, privilege boundaries, application IDs, configuration and first-run marker formats. Use private candidate builds while the released application remains on MyGo.

## Consequences

A clean host installs one GUI runtime. A rollback restores one previous release for both windows and can read the same configuration and completion markers. A defect in either window delays the switch for both. The verification matrix covers first installation, upgrade and downgrade. At cutover, mark ADR-0017 superseded for the window technology and carry its application behavior forward.

## Alternatives considered

Shipping the command center first would deliver its interface earlier. It would also require shipping and testing both desktop runtimes, choosing the renderer by launch mode, and supporting an intermediate package during rollback. Private candidate builds give each entry point independent test coverage without that intermediate release.

## References

- [ChairLift port and release gates](../plans/0001-wails-port.md)
- [First-run identity and markers](0014-first-run-mode.md)
- [System integration package](0006-split-system-integration-package-with-mutual-conflicts.md)
