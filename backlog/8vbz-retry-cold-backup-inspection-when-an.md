---
status: dropped  # todo | done | dropped
priority: p3  # p1 (high) | p2 | p3 (low)
created: 2026-12-04
---
# Retry cold backup inspection when an unrelated container disappears

## Summary

The optional cold backup can fail when another project removes a temporary container between Docker's container listing and inspection. Retry this transient race while preserving checks on the stopped library pair and every mounted library path.

## Decisions

<!-- After brainstorming: 3–7 bullets, what was chosen and why. Plain language, no code. -->

## Outcome

The previous tool was removed in [93rm](93rm-remove-cold-backup-and-restore-tooling.md). Future work belongs to [if7d](if7d-design-and-implement-library-backup-and.md).

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Reproduce the disappearance between `docker ps -aq` and `docker inspect` in the host wrapper. Keep genuine inspection errors and concurrent access to protected mounts visible. Routine Compose updates do not run the backup wrapper.

## Plan

<!-- Checkboxes, ticked as work progresses. `bk` shows progress from this list. -->

## Log

Observed while running two disposable host-data Docker suites concurrently for krre. The affected backup stopped safely with a missing-container error.
