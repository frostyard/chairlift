# 0024 — Stage system images through Snow's Varlink service

- **Status:** Proposed
- **Date:** 2026-12-29

## Context

ChairLift's fixed `pkexec` command requires an application-owned PolicyKit
policy and returns a process exit status, not the result of that check. Snow
now ships an operation-specific service that runs the same stager. Extension
updates are a separate operation ([ADR-0020](0020-update-extensions-through-updexs-varlink-service.md)).

## Decision

Send one `org.frostyard.SystemImage.Upgrade` call to
`/run/frostyard/org.frostyard.SystemImage`, with `more: true` and
`allowInteractiveAuthentication: true`. The request has no path, image, or
other options. Snow's service authorizes `org.frostyard.SystemImage.upgrade`
and owns execution. Reuse the existing updex client's Varlink transport;
show continued replies as progress and use the final outcomes or error for
this invocation. Re-read deployments for the live display; that read does
not prove that this call succeeded.

A lost connection or unreadable reply after sending the request leaves the
result unknown: say the update may still be running, and never retry
implicitly. The job cannot stop an authorized stager and has no deadline.
Dry run only previews the call; it neither connects nor launches a command.

Keep the existing fixed `pkexec /usr/libexec/bootc-update-stage` path and
policy for old images that would otherwise lose their on-demand updater.
Use it only when the socket is absent (`ENOENT` on connect and no socket
entry), the service unit is absent, and the fixed helper exists. Explain the
switch to the older updater in progress and in the console. A stopped or
masked installed service, connection refusal, authorization failure, or any
reply failure must not switch to the old path. When no updater can start,
say so instead of presenting a successful check.

## Consequences

- On newer Snow images ChairLift does not launch `pkexec` for this action.
  Snow owns the prompt, lock, image verification and the stager's journal.
- Existing deployment reads, automatic staging by Snow's timer and the
  legacy PolicyKit assets are unchanged.
- The update call never rolls back an image; a queued rollback is only one
  of the stager's reported reasons for stopping a check.

## Alternatives considered

- **Drop the old path immediately:** older images that have the legacy
  updater but no service could no longer check and download on demand.
- **Fall back on any socket failure:** this could bypass a permission
  decision or start another update after the first request was accepted.
- **Start the timer's unit directly:** that needs authorization to manage a
  unit and does not provide the result of this check.

## References

- Amends: [ADR-0001](0001-fixed-path-pkexec-privilege-boundary.md) for image staging.
- Shapes: [System image staging](../design/overview.md#system-image-staging-the-image-source).
- Contract: [Snow's SystemImage Varlink spec](https://github.com/frostyard/snosi/blob/main/docs/specs/system-image-varlink.md).
