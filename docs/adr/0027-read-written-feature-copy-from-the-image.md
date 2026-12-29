# 0027 — Read written feature copy from the image

- **Status:** Accepted
- **Date:** 2026-12-29

## Context

The base image can carry a description for each feature before the
extension is downloaded. Updex already supplies the inventory, feature IDs
and origins, setting and update state. Its `.feature` description and
single documentation link remain useful on older images and for third-party
catalogues.

## Decision

Snow Manager reads Snosi's versioned `/usr/share/snosi/feature-catalog.json`
locally, on the worker that lists features. Join optional display copy by
exact ID only to listed definitions that updex reports as image features.
Show the written name and short summary on the row. Its disclosure contains
the full description, ID and typed HTTPS links. The catalogue does not
introduce rows, change what is on, or supply IDs for requests or versions
for updates. Keep the updex display fallback when suitable copy is absent.

## Consequences

The copy works offline and on a feature that is off. Either image or app
can ship first: a newer app can still use the updex listing on an old image,
and an older app ignores the extra file. A change to the copy ships with the
base image. Package inventories, download sizes and activation effects need
separate, version-matched evidence and are not inferred from this file.

## Alternatives considered

- **Add schema fields to updex:** The GUI is the only current consumer that
  needs the extra copy. Existing listing IDs and origins are sufficient for
  this join, so no updex library, CLI or service API changes are needed.
- **Read it from the extension or a website:** Neither is reliably present
  when choosing a feature for the first time, especially offline.

## References

- Shapes: [Features page](../design/overview.md#features-page)
- Builds on: [ADR-0026](0026-separate-feature-details-from-switches.md),
  [Snosi ADR-0061 (snosi#1573)](https://github.com/frostyard/snosi/pull/1573)
