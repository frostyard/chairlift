### Fixed
- `chairlift --dry-run` opens a separate Snow Manager window, even when the normal window is open. Reporting choices made there are not saved.
- Dry runs skip Flatpak and Homebrew checks that could write to the computer.
- Links and apps opened from a dry run no longer use Snow Manager’s temporary cache.
