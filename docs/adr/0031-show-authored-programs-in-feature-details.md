# 0031 — Show authored programs in feature details

- **Status:** Accepted
- **Date:** 2026-12-31

## Context

A feature's description says what the feature is for, but someone deciding
whether to enable it may also want to know the names of the main tools it
provides. The extension may not be installed and the machine may be offline.

## Decision

Read `programs` as an optional field of the running image's schema-1 feature
catalogue. Use the same exact-ID join to image features as the other written
copy. When the list is a nonempty array of nonblank, single-line plain-text
names, show it in catalogue order in a static **Programs:** line in the open
row. Decode the list independently: if absent or invalid, omit only the line.
Leave the closed row, switch, and keyboard order unchanged.

## Consequences

The image authors maintain the list alongside the recipe. It is an offline
preview of the main programs, not a version-matched inventory of all
packages or a promise about activation. Neither IDs nor links imply a list.
An older app ignores the new field; a newer app on an older image can still
show all the existing copy. Updex remains authoritative for feature inventory,
settings and status.

## Alternatives considered

- **Derive names from IDs or links:** An ID need not name a program, and a
  link can describe several tools or point to a general guide.
- **Read the installed packages:** An off feature can have no extension on
  disk; that read cannot tell a person what they would get.

## References

- Shapes: [Features page](../design/overview.md#features-page)
- Builds on: [ADR-0026](0026-separate-feature-details-from-switches.md),
  [ADR-0027](0027-read-written-feature-copy-from-the-image.md)
