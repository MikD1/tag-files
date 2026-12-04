---
status: done
priority: p1
created: 2026-12-04
---
# Keep the storage binding across Docker Desktop restarts

## Summary

Keep the same paired media library available after Docker Desktop restarts, including an installation already stopped by a stale storage fingerprint. Ordinary startup should require no recovery script, media copy or SQLite rewrite.

## Decisions

Keep the recorded volume ID when upgrading. A desktop file share identifies the directory by its share and backing path. Native filesystems keep the physical directory check. Verified restores receive a distinct volume ID.

## Outcome

The storage image upgrades an existing ready format 2 library in place. The backup tool can archive a stopped library with the old fingerprint and restore it for the original image. The operations guide covers that update path.

The Docker regression reproduced the v0.31.0 refusal on a disposable VirtioFS library. The normal updater brought it back, and two more root inode changes preserved the marker and the uploaded photo. The affected Mac was outside the test environment.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Recover the original format 2 paired library after a desktop file-share remount. Reject displaced format 3 markers, mismatched credentials, incomplete legacy evidence and incomplete restores. Keep storage format 2 backups bootable with their captured image.

## Plan

- [x] Find the previous incident and trace the storage and backup checks.
- [x] Implement the marker upgrade and backup compatibility.
- [x] Exercise the old failure and the update on disposable storage.
- [x] Run project checks, review and document the operational limits.

## Log

The December 2–3 incident occurred on macOS with Docker Desktop after a host restart. The repair script rewrote the volume ID in SQLite and storage. The old diagnostic recorded a digest mismatch and could not distinguish a changed filesystem ID from a changed inode.

Review added same-path checks for native volume/index pairs and the proof journal before starting a paired shared library. Live health probes avoid scanning files while SeaweedFS can rotate them. The startup lock is checked against the directory observed before acquisition. A full copy placed back at the original shared path cannot be distinguished from the original by its contents. Use cold restore for independent copies.

Validation passed with `scripts/check`, `scripts/check-storage`, `scripts/check-storage-image`, the targeted startup and pairing cases on the final image, the cold backup Docker drill, and the optional v0.31.0 host-data regression on VirtioFS. The drill verified ten objects and an outstanding multipart upload. Independent review found no remaining blocker.
