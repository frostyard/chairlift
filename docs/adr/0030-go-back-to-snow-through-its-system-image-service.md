# 0030 — Go back to Snow through its system image service

- **Status:** Proposed
- **Date:** 2026-12-30

## Context

Maintenance links to the rollback guide. Running `bootc rollback` blindly
would toggle the boot order on each activation and can discard a waiting
update. On Snow, the app cannot normally read live `bootc status` without
privilege. Snow publishes a world-readable deployment snapshot in `/run`,
which can be stale after a manual boot-order change.

## Decision

Offer one action in Maintenance when Snow's deployment record identifies a
strictly older image and the service socket is present. Both build times must
be known: after going back and restarting, the previous slot can contain the
newer Snow. Name the selection by its recorded build date on the button and
in the question, adding the time if both builds are from the same day. Show
the short digest below the question’s warning text, not on the button. Check
the running image's `IMAGE_VERSION`, any readable live bootc status and
newer stager evidence; withdraw the selection when the data do not agree.
Recheck what was shown before opening the confirmation and again when the confirmed job starts. A running update
blocks the attempt, but does not permanently reject the selection.

Warn about restarting and about losing a waiting download before asking for
administrator authentication. Call `org.frostyard.SystemImage.RollBack` once,
with the previous manifest digest and the exact staged digest only if that
loss was shown and accepted. Snow authorizes, locks, checks the live slots
and applies the desired boot order. Its separate policy asks for administrator
authentication without caching it. ChairLift does not offer a live call as
root, and installs no policy or helper for this action.

A confirmed selection does not reboot. A changed selection leaves no staged
update. Remember the confirmed selection for this user and kernel boot so
reopening the window does not offer it again or advertise unchanged discarded
stage records. While the return is queued, Overview and Maintenance hide the
previous-Snow availability sentence. Maintenance shows the next-restart
notice and keeps the guide. The Updates header does not report a check
failure just because a return is queued. New stage evidence still wins. A
lost or unconfirmed answer is neither a success nor a failure: save no hint
and do not offer a second call in that window.
The serial job cannot be stopped by closing its client.

## Consequences

- Older images and images without a usable target keep the guide but do not
  get a working button. The existing deployment display still requires live
  evidence before it claims there is no previous version.
- The snapshot identifies a candidate, not the current boot order. On
  root-only bootc, an out-of-band change may be detectable only by the
  service; a stale target or a different staged digest cannot authorize a
  blind toggle. The service does not refresh legacy files on our behalf.
- Dry run logs a preview only. Upgrade and its legacy fallback are unchanged.

## Alternatives considered

- **Run the CLI with pkexec:** duplicates privilege policy and cannot safely
  express selecting an exact digest with an exact discard authorization.
- **Require a readable live bootc status:** leaves the button unavailable on
  the intended Snow hosts.

## References

- Builds on: [ADR-0024](0024-stage-system-images-through-snows-varlink-service.md).
- Shapes: [bootc backend](../design/package-managers.md#rollback-privileged-single-reply)
  and [Maintenance](../design/overview.md#going-back-to-the-previous-snow).
- Contracts: [Snow's SystemImage Varlink spec](https://github.com/frostyard/snosi/blob/main/docs/specs/system-image-varlink.md)
  and [deployment snapshot](https://github.com/frostyard/snosi/blob/main/docs/integration-contracts.md#installed-bootc-deployment-snapshot).
