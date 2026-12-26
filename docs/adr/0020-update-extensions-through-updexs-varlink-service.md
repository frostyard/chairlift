# 0020 — Update extensions through updex's Varlink service

- **Status:** Accepted
- **Date:** 2026-12-26

## Context

[ADR-0001](0001-fixed-path-pkexec-privilege-boundary.md) sends every root
mutation through `pkexec` to a fixed program. For updex that program is
ChairLift's own helper, so ChairLift ships code that runs as root, a policy for
it, and a private output and exit-code contract between the window and the
helper.

ADR-0001 rejected a system service as heavier: unit files, activation and
polkit checks of its own for three small operations. Two things changed. updex
now ships such a service itself
([updex ADR-0025](https://github.com/frostyard/updex/blob/main/docs/adr/0025-serve-extension-updates-over-varlink.md)),
and systemd does most of the work: it listens on the socket, starts one process
for each connection and nothing stays running. systemd's own tools offer their
root operations in the same way.

## Decision

Root work moves from `pkexec` to systemd services over Varlink, one operation
at a time. Extension updates are the first.

1. `updex.UpdateFeatures` (`internal/updex/service.go`) calls
   `org.frostyard.Updex.UpdateFeatures` on the fixed socket
   `/run/frostyard/org.frostyard.Updex`. updex's service asks polkit about the
   caller, with updex's own action `org.frostyard.Updex.update-features`.
2. The helper, its parser and ChairLift's policy lose `update`.
   `enable-feature`, `disable-feature` and OS staging stay on `pkexec` as
   ADR-0001 says, until a service for them exists.
3. Feature updates need systemd 262 or later, as updex's service does. There is
   no fallback to the helper. On an older systemd the service is missing, and
   ChairLift says so. The debs depend on `frostyard-updex (>= 2.5.0)`, the
   first release with the service, and not on a systemd version: the same deb
   goes to Debian 13 (trixie), and Snow is built from trixie with systemd from
   forky.
4. ChairLift sets no time limit on the call. The service limits the update, and
   its clock starts after the password question.
5. When the connection ends without a readable answer, ChairLift says that it
   does not know the result, and checks the features again. It never reports
   success and never repeats the update on its own.

This amends ADR-0001 in part. The rest of it stays in force.

## Consequences

- When the last operation has moved, ChairLift ships no code that runs as root.
- The update's result is a typed answer. ChairLift no longer reads it from a
  helper's output and exit code.
- An update that has started finishes even when ChairLift dies.
- polkit's refusal and a dismissed password question are the same answer to
  ChairLift, so both read as canceled: "Administrator permission was not
  given".
- The debs install on a plain Debian 13, whose systemd is older, but features
  cannot be updated from ChairLift there.
- The updex package starts the socket at boot. When the first
  updex with the service comes to a running system, "Update" needs a reboot or
  `sudo systemctl start updex-varlink.socket` once.
- The rpm, the apk, the Homebrew cask and a source install do not bring updex's
  service. Without updex 2.5.0 and systemd 262 on the system, "Update" on the
  Features page says that the service is not available.
- Until the other operations move, ChairLift has two ways to root.

## Alternatives considered

- **Keep the helper as a fallback:** two root paths for one operation, both to
  be tested, for systems with an older systemd than Snow has.
- **Run `varlinkctl`:** its output and exit codes would again be a text
  contract, and it stops after 45 seconds by default. The protocol is one JSON
  message each way.
- **A service of ChairLift's own:** root code in ChairLift for work that updex
  owns.

## References

- Shapes: [design/overview.md — Privileged operations](../design/overview.md#privileged-operations),
  [design/package-managers.md — Updex](../design/package-managers.md#updex-internalupdexupdexgo)
- Amends: [ADR-0001](0001-fixed-path-pkexec-privilege-boundary.md) (updex
  updates, and its rejection of a system service)
- Builds on: [ADR-0012](0012-firmware-updates-use-fwupds-own-polkit.md) (a
  daemon authorizes the caller with its own polkit action)
- Contract: [updex — Varlink interface](https://github.com/frostyard/updex/blob/main/docs/specs/varlink-interface.md)
