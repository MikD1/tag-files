---
status: dropped  # todo | done | dropped
priority: p3  # p1 (high) | p2 | p3 (low)
created: 2026-11-24
---
# Show backup status in the UI

## Summary

The app knows nothing about backups and shows no last-backup status. A read-only info block was named as a later option. Backups themselves stay external tools under the recorded decision.

## Decisions

<!-- After brainstorming: 3–7 bullets, what was chosen and why. Plain language, no code. -->

## Outcome

The previous tool was removed in [93rm](93rm-remove-cold-backup-and-restore-tooling.md). Future work belongs to [if7d](if7d-design-and-implement-library-backup-and.md).

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

- `cold-backup` runs with both services stopped. It could leave a marker that the app reads on startup.
- Related: `88i9` (Publish the cold backup tool with releases).

## Plan

<!-- Checkboxes, ticked as work progresses. `bk` shows progress from this list. -->

## Log

<!-- Decisions made during the work: what — why — cost if wrong. -->
