### Changed
- Turning a feature on or off now goes through the updex service, as feature updates already do. It needs updex 2.6.0 or later and systemd 262 or later. On a system with an older systemd, ChairLift says that this needs a newer system, and changes nothing.
- If you use ChairLift from Homebrew with the `frostyard-chairlift-system-integration` package, update both. An older ChairLift cannot turn features on or off with the new package.
- After you turn a feature on, ChairLift says that it is set to on, that a feature update installs it, and that an administrator setting can keep it off.
- When ChairLift gets no answer about a feature change, it says that it does not know the result, and lists the features again.
### Fixed
- Turning a feature on or off no longer shows as an update run on the Updates page.
