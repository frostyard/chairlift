# 0028 — Remember unanswered update requests

- **Status:** Proposed
- **Date:** 2026-12-30

## Context

If the window or the machine stops mid-update, Snow Manager can lose the
reply even when the work goes on and finishes. Snow's local image status and
updex's readback describe the machine now; neither identifies a request from
this window. Recent activity records finished work, not requests in flight.

## Decision

The live window saves one local receipt per kind just before calling the
existing system image checker or feature update/install backend. On reopening
it compares any unanswered request with the ordinary status reads. It says
only that it did not see the work finish, beside the existing action, if
that action can still help. It does not retry, change the available updates,
or make a new privileged request to find out what happened.

## Consequences

The notice survives a crash without mistaking a lost reply for a failed
update. Fresh evidence can make it unnecessary, including when work finished
outside Snow Manager. If the window dies during authorization, a receipt
cannot tell whether permission was granted; an observed refusal or
cancellation leaves no new receipt. The receipt is per user, not a system
lock or a job history. A dry run neither reads nor changes it. If user
state cannot be saved, the update can still run.

## Alternatives considered

- **Keep a job history or add a retry service:** neither is needed to explain
  why the same action may be useful, and replaying authorization or a request
  after losing its reply is unsafe.
- **Inspect only system status:** a failed or missing system record alone
  does not say whether Snow Manager ever asked for the work.

## References

- Shapes: [Updates page design](../design/overview.md#unanswered-update-requests)
- Builds on: [ADR-0020](0020-update-extensions-through-updexs-varlink-service.md),
  [ADR-0023](0023-install-a-feature-when-turning-it-on.md), and
  [ADR-0024](0024-stage-system-images-through-snows-varlink-service.md)
