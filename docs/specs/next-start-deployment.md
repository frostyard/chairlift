# Spec: Ready for restart

Snow Manager uses the same next-start deployment on Overview and Maintenance.
This slot describes an image change on restart, not an update count.

## Rules

- When the previous Snow is set to start next, **Ready for restart** shows its
  version. If that version is missing, it shows **unknown version**, not a
  digest or **nothing yet**. Both pages hide the Go back availability note;
  Maintenance shows the restart notice and keeps the guide.
- An applicable staged update takes the slot instead. On Snow's composefs
  boot, bootc finalizes an unlocked stage into the bootloader entries on
  shutdown; a download-only stage cannot do so. An old stage record cannot
  replace a queued return reported by live bootc or by a newer Snow deployment
  snapshot. With neither a queued return nor an applicable stage, the slot
  says **nothing yet**.
- Readable bootc status is authoritative for whether the return is still
  queued. On root-only bootc, Snow's deployment snapshot for the running image
  can report a queued return. A same-boot confirmation hint can bridge a stale
  snapshot; a snapshot newer than the reply can end the reminder. Canceling
  the Go back confirmation does not change the slot.

## References

- Rationale: [ADR-0030](../adr/0030-go-back-to-snow-through-its-system-image-service.md)
- Context: [Going back to the previous Snow](../design/overview.md#going-back-to-the-previous-snow)
- Boot order: [bootc rollback](https://github.com/bootc-dev/bootc/blob/v1.17.7/docs/src/man/bootc-rollback.8.md) and [composefs finalization](https://github.com/bootc-dev/bootc/blob/v1.17.7/crates/lib/src/bootc_composefs/finalize.rs)
