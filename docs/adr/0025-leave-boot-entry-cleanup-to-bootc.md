# 0025 — Leave boot entry cleanup to bootc

- **Status:** Proposed
- **Date:** 2026-12-29

## Context

ChairLift offered `/usr/libexec/bls-gc` as a configured maintenance action
with `sudo: true`, so the generic script runner invoked it through `pkexec`.
The script was supplied by the image, not by ChairLift. In sample-directory
tests it deleted a directory still in use when old and new boot entry names
were mixed. Bootc now handles cleanup for its composefs deployments using
its own boot entries and keeps staged deployments in view.

## Decision

Leave boot entry cleanup to bootc. Do not ship an action for the old script
or invoke it as a fallback. After normal validation and merging, discard
maintenance actions whose `script` path cleans to `/usr/libexec/bls-gc`,
regardless of their title or `sudo` setting. Keep the generic maintenance
runner and its default PolicyKit authentication for other `sudo: true`
actions.

## Consequences

- A valid administrator configuration that still lists the old action loads
  without edits. ChairLift neither lists the action nor includes it in
  “Clean everything”. Removing the old entry from the file is optional.
- ChairLift does not offer manual boot entry cleanup on older images either.
  The PolicyKit action for legacy image staging is separate and stays in place.

## Alternatives considered

- **Disable the shipped action but still honor old configurations:** an
  existing enabled action could still run the script that deletes in-use files.
- **Repair the script or add a replacement:** ChairLift would have to duplicate
  bootc's decisions about which boot assets still belong to a deployment.

## References

- Shapes: [Maintenance action execution](../design/overview.md#maintenance-action-execution)
  and the [configuration reference](../reference.md#maintenance-page-maintenance_page-the-maintenance-page).
- Related: [ADR-0003](0003-two-tier-config-with-fail-closed-semantics.md) and
  [ADR-0024](0024-stage-system-images-through-snows-varlink-service.md).
- Upstream: [bootc's composefs garbage collection](https://github.com/bootc-dev/bootc/pull/2040).
