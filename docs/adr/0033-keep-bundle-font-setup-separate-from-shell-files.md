# 0033 — Keep bundle font setup separate from shell files

- **Status:** Accepted
- **Date:** 2026-12-31

## Context

Installing a Brewfile makes tools and fonts available but doesn't decide how
people want to use them. A font, prompt or alias may already be configured.
The existing Snow shell setup loads per-tool links through a marked line in
Bash, Zsh or Fish, and startup files can be managed by other tools.

## Decision

Put opt-in setup on the relevant bundle rows. Change only the desktop
monospace setting for supported terminals that follow it; save the prior user
value (including unset) before applying. Restore it only if the effective and
user values still match the value Snow Manager wrote. Keep Off available
without the Fonts Brewfile.

Keep the marked shell line and its consent and copy-only flows. Optional
icons use separate links to fixed image snippets. Offer them only with the
line, the corresponding working shell choice and a supported Nerd Font in
use. A Lodge setup suppresses Bash icon offers but leaves saved icon choices
clearable. The desktop font choice is independent of Lodge. Font and icon actions do not edit startup files, Starship files, aliases
or terminal profiles.

## Consequences

Existing shell choices and lines need no migration. Removing the line stops
loading the choices in new shells without deleting their links. The desktop
font change also affects other apps that use that setting. An unsupported
terminal or image may offer fewer options, without changing how bundles
install.

## Alternatives considered

- **Apply setup on install:** would override preferences without consent.
- **Write terminal profiles and shell configs:** would require taking
  responsibility for separate applications and user-managed files.

## References

- Shapes: [shell and font setup](../design/package-managers.md#optional-snow-shell-setup)
- Builds on: [Snosi's optional shell setup](https://github.com/frostyard/snosi/blob/main/docs/adr/0064-opt-in-to-shell-setup-with-links.md)
