# 0019 — Switch both ChairLift windows to Wails together

- **Status:** Rejected
- **Date:** 2026-12-05
- **Rejected:** 2026-12-24

## Context

The proposal would have ported the command center and first-run wizard to
Wails v3 and switched both installed launch paths together. The probe opened
both modes but implemented none of the six pages or wizard steps.

## Decision

Keep both ChairLift windows on MyGo under
[ADR-0017](0017-mygo-command-center-window.md). ChairLift is a Linux-only
system tool with no web UI to reuse. A port would rebuild both interfaces,
add a Node build and a WebKitGTK runtime, and require requalifying both
package layouts, without a demonstrated benefit for ChairLift. The near-empty
probe used more memory than the existing application in the December 24
comparison.

This is not a toolkit rule for other apps: the Firn installer stays on MyGo
and Frostmail stays on Wails.

## Consequences

Remove the probe and its checks. The application, both installed launch paths
and the package layouts stay as they are. Reconsider the toolkit if MyGo
cannot meet accessibility or input needs on Snow, stalls, or breaks again
after 1.0. GTK 4 with libadwaita is the likely alternative to evaluate then;
no replacement is planned now.

## References

- [Closed port plan](../plans/0001-wails-port.md)
- [MyGo behavior baseline](../design/mygo-parity-baseline.md)
