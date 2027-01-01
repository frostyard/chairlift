# 0022 — Publish only Debian packages

- **Status:** Accepted; package and archive contents amended by [0032](0032-generate-release-licence-notices.md) (licence texts)
- **Date:** 2026-12-28

## Context

[ADR-0006](0006-split-system-integration-package-with-mutual-conflicts.md)
specified Debian, RPM, and APK builds for both package shapes. Frostyard's
APT publication path uses the Debian builds. Release archives and the
Homebrew cask are separate from the distro packages.

## Decision

Build only `.deb` packages in tagged and nightly GoReleaser builds. Keep
both `frostyard-chairlift` and `frostyard-chairlift-system-integration`, their
contents and dependencies for Debian, and their mutual conflicts. Keep the
release archives and Homebrew cask unchanged.

The tag workflow attests `checksums.txt`, the archives, and the `.deb`
files before requesting APT publication. RPM and APK are no longer
attestation subjects.

## Consequences

- ChairLift no longer provides native packages for RPM- or APK-based
  distributions. Users can build from source or use the Homebrew cask for
  the GUI on systems that support it; the cask does not install the
  system-integration files.
- The APT publisher still requires provenance for every `.deb` from the tag.

## Alternatives considered

- **Keep RPM and APK builds:** this would retain native installs on those
  distributions but require maintaining two formats outside the APT
  publication path.

## References

- Shapes: [design/package-managers.md — Install-path consistency](../design/package-managers.md#install-path-consistency-internalinstallcheck)
- Amends: [ADR-0006](0006-split-system-integration-package-with-mutual-conflicts.md)
  (package formats only)
