# 0032 — Generate release licence notices

- **Status:** Accepted
- **Date:** 2027-01-01

## Context

The Debian packages in v0.23.0 lacked licence files, and the release archive
carried the project's MIT licence but not the notices for its dependencies.
The release ships two Go executables in each architecture's archive and full
Debian package. The system-integration package ships no executable.

## Decision

Ship `LICENSE` as `/usr/share/doc/<package>/copyright` in both debs. Use
both finished binaries' build info and a local package graph to collect the
Go and bundled dependency texts into one `THIRD_PARTY_NOTICES.txt` per target.
Include it in the full deb's doc directory and at the root of the release
archive. This changes neither the deb dependencies nor the paths named by the
Homebrew cask.

## Consequences

- The post-build hooks use the toolchain and module cache already needed to
  build the binaries. A module without a licence text at its root fails
  collection by name. `make ci` tests that failure and generates both targets'
  notices without a GoReleaser key.
- Changes to bundled dependencies can change the notices without touching a
  generated file in version control.

## Alternatives considered

- **Commit a generated report:** dependency changes would also need to refresh
  and commit it. Generating it at build time keeps it tied to the binaries that
  are actually shipped.

## References

- Shapes: [design/package-managers.md — Install-path consistency](../design/package-managers.md#install-path-consistency-internalinstallcheck)
- Amends: [ADR-0006](0006-split-system-integration-package-with-mutual-conflicts.md),
  [ADR-0022](0022-publish-only-debian-packages.md) (licence files only)
