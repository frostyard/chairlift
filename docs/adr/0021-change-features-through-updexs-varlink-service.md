# 0021 — Turn features on and off through updex's Varlink service

- **Status:** Accepted
- **Date:** 2026-12-28

## Context

[ADR-0020](0020-update-extensions-through-updexs-varlink-service.md) moved the
updex update from `pkexec` to updex's own root service and left turning a
feature on and off with ChairLift's helper until the service offered them.
updex 2.6.0 does
([updex ADR-0026](https://github.com/frostyard/updex/blob/main/docs/adr/0026-enable-and-disable-features-over-varlink.md)).
The helper had no other command left.

## Decision

1. `updex.EnableFeature` and `updex.DisableFeature`
   (`internal/updex/service.go`) call the methods of the same names on
   `org.frostyard.Updex`. updex's service asks polkit about the caller, with
   updex's own action `org.frostyard.Updex.change-features`.
2. At the time of this decision, ChairLift left out `now` for both enable and
   disable. "Update features" handled downloads. See
   [ADR-0023](0023-install-a-feature-when-turning-it-on.md) for the current
   requests and disable behavior.
3. The helper `/usr/bin/chairlift-updex-helper`, its parser and ChairLift's
   updex policy are removed. There is no fallback to them.
4. The debs depend on `frostyard-updex (>= 2.6.1)`, the first updex deb that
   tries to start the service's socket on install. The systemd requirement of
   ADR-0020 now covers these operations too. When ChairLift cannot connect to
   the socket and the running systemd says that it is older than 262, it says
   that this needs a newer system.
5. ADR-0020's rules for a call hold: one call, no time limit, and an unknown
   result when no readable answer comes back. ChairLift then lists the features
   again.
6. updex's answer does not say whether a restart is needed, so the message about
   the change does not either. updex's update check reports a waiting restart,
   and the page shows that.
7. `frostyard-chairlift-system-integration` keeps the bootc policy and the default configuration. It has no binary, so it is one
   package for every architecture.

## Consequences

- ChairLift ships no program that runs as root. OS staging and configured
  `sudo: true` maintenance scripts still use `pkexec`.
- The page can say that a change was refused, did not start, failed, or has an
  unknown result.
- Without updex 2.6.0 and systemd 262 on the system, ChairLift cannot turn a
  feature on or off. The rpm, the apk, the Homebrew cask and a source install do
  not bring updex.
- A user-scoped ChairLift that still calls the helper cannot turn features on or
  off after the integration package is upgraded, until ChairLift itself is
  upgraded.
- The staged-install test is now `TestInstalledBundle`; it had also run the
  helper.

## Alternatives considered

- **Keep the helper as a fallback:** two root paths for one operation, as
  ADR-0020 says.
- **Send `now`:** a switch would also download or remove software. Turning a
  feature off could then need a second question about files in use.
- **Drop the integration package:** a user-scoped install still needs the
  staging policy.

## References

- Shapes: [design/overview.md — Privileged operations](../design/overview.md#privileged-operations),
  [design/package-managers.md — Updex](../design/package-managers.md#updex-internalupdexupdexgo)
- Builds on: [ADR-0020](0020-update-extensions-through-updexs-varlink-service.md)
- Amends: [ADR-0001](0001-fixed-path-pkexec-privilege-boundary.md) (no updex
  helper or policy), [ADR-0002](0002-usr-prefix-is-the-only-supported-install-prefix.md)
  (`/usr` now matters for the policy only),
  [ADR-0006](0006-split-system-integration-package-with-mutual-conflicts.md)
  (contents of the integration package), and ADR-0020 (decisions 2 and 3)
- Contract: [updex — Varlink interface](https://github.com/frostyard/updex/blob/main/docs/specs/varlink-interface.md)
