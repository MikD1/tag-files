---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-14
---
# Remove cold backup and restore tooling

## Summary

Remove the existing backup and restore utility, its integration with updates and release checks, and its documentation. Keep installation, updates and library ownership checks working independently.

## Decisions

Keep both Docker Compose updates and the pinned updater. Defer the replacement to [if7d](if7d-design-and-implement-library-backup-and.md).

## Outcome

Removed the standalone tool, archive tests, CI steps, guides and architecture references. Pinned updates now run directly, including after Compose removes the containers. They check for the database and storage marker before stopping services. Startup still refuses directories marked incomplete by earlier versions. Dropped six obsolete tasks, including 8vbz. A future design is tracked in [if7d](if7d-design-and-implement-library-backup-and.md).

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Remove the standalone tool, archive operations and related tests, dependencies and instructions. The pinned updater should check both images, stop the services and apply the update directly. Preserve update receipts, failure handling and existing protections against opening an inconsistent library. Leave existing data, archives and release tags untouched.

## Plan

- [x] Remove the tool and its links to the runtime, checks and release workflow.
- [x] Decouple pinned updates and keep installation and update coverage.
- [x] Revise guides and diagrams and retire obsolete tasks.
- [x] Run project and Docker checks and review the diff.

## Log

- Use the current update receipt to diagnose failures. Updates no longer make an independent copy of the library.
- Keep the legacy incomplete-directory check at startup. Older installations can still have partial files on disk. Neither service writes a marker.
- Review found that two empty mounts could initialize a new library during a pinned update. Require nonempty files on both configured mounts before stopping services. An uninitialized installation must start once before an update.
- Verified with scripts/check, the application image suite, focused storage tests and disposable Docker updates via Compose and the pinned updater. Also checked missing and existing named volumes using the previous Compose template. Follow-up review confirmed the fix.
