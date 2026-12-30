# 0026 — Separate feature details from switches

- **Status:** Accepted
- **Date:** 2026-12-29

## Context

The Features page gives technical IDs such as `debdev` more prominence than
what the feature does. Large toggle tiles for enabled features push the
complete list farther down. Reading about something that is on should not
start asking to turn it off. The installed catalog already supplies a
`Description` and `Documentation` field; it has no separate name, summary,
or package inventory.

## Decision

- Use the catalog's description as the human title. Where it already separates
  a name from a purpose, place the purpose on a second line. Otherwise keep the
  description whole and retain the ID underneath. With no description, use the
  ID. Do not maintain a second catalog in the application.
- Put a compact, wrapping **On now** strip above the single list. Each chip
  opens its feature's row and focuses the disclosure. The chip cannot change a
  setting. Keep the separate switch, confirmation, update button and status.
- In an open row, show the ID if it is not already under the title, and the
  supplied link if it is a usable HTTPS URL without credentials. Label links
  to the Frostyard home page **Frostyard website**. Never infer a link from an
  ID. A collapsed link is not in the keyboard order.

## Consequences

- A user can read about a feature without starting a system change. Switches
  still follow the effective settings from updex, not the result of a click.
- The page can explain only as much as the installed catalog says. Package
  inventories, download sizes, and activation behavior need their own data;
  the page does not guess them from the ID or URL.

## Alternatives considered

- **Keep toggle tiles:** these give enabled features two ways to change the
  setting, but cost space and make the shortest route to details ambiguous.
- **Add descriptions to this application:** the application and the catalog
  would drift. Future authored copy belongs with the catalog's source.
- **Group the list:** features can fit several categories; keep one list
  until there is evidence that it is hard to navigate.

## References

- Shapes: [Features page design](../design/overview.md#features-page)
- Builds on: [ADR-0021](0021-change-features-through-updexs-varlink-service.md),
  [ADR-0023](0023-install-a-feature-when-turning-it-on.md)
