---
status: todo
priority: p1
created: 2026-12-04
---
# Resume multipart migration after a watchdog interruption

## Summary

When the old installation starts during migration, the watchdog stops the copy to protect the source. After the owner stops the old installation, rerunning the same migration must resume safely. In the v0.32.0 release check, the resumed copy failed when the destination could not confirm a multipart upload checksum. This blocked publication. [Failed ARM64 job, step 16](https://github.com/MikD1/tag-files/actions/runs/47382253428/job/145213280619#step:16:1)

## Decisions

Keep the watchdog and checksum checks in force. Reuse an uploaded part only when its bytes can be verified against the recorded source hash.

## Outcome

<!-- When finished: what changed, decisions the agent made on its own, follow-up tasks. -->

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Start with `test_watchdog_stops_temporary_minio_when_old_installation_starts` in `scripts/test_migrate.py`. The watchdog tripped as expected. The failure occurred on the subsequent `self.migrate()`, during media copying. S3 `ListParts` returned HTTP 503 `MultipartChecksumUnavailable` after three attempts. The log does not identify which part or which checksum check failed.

On a disposable library, the same migration command must finish from its retained state after the source stops. Verify the destination media against the source hashes, the migrated catalog counts, and that the source library remains intact. A genuinely conflicting part must never be accepted as verified.

## Plan

- [ ] Reproduce the interruption deterministically and compare the affected part in SeaweedFS with the storage proof journal and the migration checkpoint.
- [ ] Fix recovery for the observed state and add regression coverage for both successful resumption and a conflicting part.
- [ ] Run the migration integration scenario on ARM64 and AMD64.

## Log

The same test passed on AMD64 at commit `0665975`. The ARM64 run passed the other five migration scenarios. [Release verification run](https://github.com/MikD1/tag-files/actions/runs/47382253428)
