---
status: todo  # todo | done | dropped
priority: p3  # p1 (high) | p2 | p3 (low)
created: 2026-11-24
---
# Full-text search

## Summary

Search matches tags only. Full-text search was deferred. Item descriptions are read-only.

## Decisions

<!-- After brainstorming: 3–7 bullets, what was chosen and why. Plain language, no code. -->

## Outcome

<!-- When finished: what changed, decisions the agent made on its own, follow-up tasks. -->

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

- Items have no titles by design.
- Would need an index (e.g. SQLite FTS5) through an additive migration.
- Useful for new items only with `zrxg` (Edit item descriptions). Brainstorm which text to search first.

## Plan

<!-- Checkboxes, ticked as work progresses. `bk` shows progress from this list. -->

## Log

<!-- Decisions made during the work: what — why — cost if wrong. -->
