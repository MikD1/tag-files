---
status: done
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-11-29
---
# Recognize the EF Core SQLite migration lock table

## Summary

Legacy installations using EF Core 9 can have a standard SQLite migration lock table. Recognize the table during offline catalog checks so owners can migrate without editing their source databases.

## Decisions

Accept the standard optional lock table in the stopped source database. Keep its rows in the source snapshot.

## Outcome

The offline catalog accepts the EF Core lock table. The operations guide covers retrying an earlier refusal. A disposable SQLite/MinIO run reproduced the original error, migrated and served the test media with the corrected tool, preserved the source and the first report, and succeeded on rerun.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Recognize the EF Core SQLite provider's two-column lock table, empty or populated. Other unrecognized schema still blocks migration. Document how to restart a pre-target attempt with the corrected tool.

## Plan

- [x] Recognize the lock schema and cover it with regression tests.
- [x] Document recovery after a catalog refusal and validate a disposable migration.
- [x] Check the diff and prepare the operator's commands.

## Log

- Checked the two declared columns against the SQLite provider's EF Core 9.0.5 lock-table definition. The catalog keeps raw rows as evidence, including any leftover lock row.
- The recovery guide uses a fresh target path because the original operation recorded the previous migration image ID.
