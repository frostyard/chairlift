# 0023 — Install a feature when turning it on

- **Status:** Proposed
- **Date:** 2026-12-28

## Context

[ADR-0021](0021-change-features-through-updexs-varlink-service.md) saves the
feature setting when a switch changes. To get the newly enabled extensions,
the user then has to run Update features and may have to authenticate again.
That update acts on every enabled feature, not just the one the user chose.

## Decision

Send `now: true` only on `EnableFeature`. updex's existing
`org.frostyard.Updex.change-features` action authorizes the setting change,
installation of the named feature's applicable extensions, and refresh in one
call. The client passes no source or execution path and makes no separate
`UpdateFeatures` call. `DisableFeature` still sends no `now`: it saves the
setting, and updex 2.8.0 and later also remove the feature's own sysext links
without it.

The switch follows the effective setting from the listing. A new check shows
the extension status. Neither a saved setting nor a successful refresh proves
that the extensions are active. Re-read after failures and unknown outcomes
too, because the setting can be saved before a download or refresh fails.
Never retry a mutation automatically.

## Consequences

- Turning on a feature needs at most one authentication prompt, and an
  installed, current feature no longer needs a separate Update click.
- The installation uses updex's compatibility and rollback checks and normal
  version cleanup. The guarded refresh can also activate other pending
  extension changes. The confirmation discloses that host-wide effect.
- An administrator override can keep the feature off. A hold, incompatible
  image, or other unmet requirement can leave an enabled extension inactive.
- No new helper, policy, service method, socket, or dependency is needed.

## Alternatives considered

- **Enable then call UpdateFeatures automatically:** still uses two
  authorizations and updates features the user did not select.
- **Send `now` in both directions:** turning off would also request unmerge and
  removal, which is outside the change.

## References

- Amends: [ADR-0021](0021-change-features-through-updexs-varlink-service.md)
- Shapes: [design/package-managers.md — Change results](../design/package-managers.md#change-results)
- Contract: [updex v2.6.1 — Varlink interface](https://github.com/frostyard/updex/blob/v2.6.1/docs/specs/varlink-interface.md)
